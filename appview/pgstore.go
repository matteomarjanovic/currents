package main

import (
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/bluesky-social/indigo/atproto/auth/oauth"
	"github.com/bluesky-social/indigo/atproto/syntax"
	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	pgvector "github.com/pgvector/pgvector-go"
	pgxvector "github.com/pgvector/pgvector-go/pgx"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

type PgStoreConfig struct {
	ExperimentSecret []byte
	DSN              string

	SessionExpiryDuration     time.Duration
	SessionInactivityDuration time.Duration
	AuthRequestExpiryDuration time.Duration
	MinConns                  int32
	MaxConns                  int32
	MaxConnLifetime           time.Duration
	MaxConnIdleTime           time.Duration

	// HiddenDIDs are author DIDs whose saves are filtered out of feed/search
	// results. Temporary stopgap until proper moderation exists.
	HiddenDIDs []string
}

// Implements the [oauth.ClientAuthStore] interface, backed by PostgreSQL via pgx
type PgStore struct {
	collectionCounts    atomic.Pointer[map[string]int]
	pool                *pgxpool.Pool
	cfg                 *PgStoreConfig
	hasHybridColorIndex bool
	hasHalfIndex        bool
	imageSearch         bool
	imageWrite          bool
	imageCodes          atomic.Pointer[imageSnapshot]
}

type BlobSourceCandidate struct {
	URI       string
	AuthorDID string
}

type SaveBackfillMetrics struct {
	MissingVisualIdentityCount       int64
	DistinctMissingBlobCIDCount      int64
	CollectionsMissingEmbeddingCount int64
	OldestMissingCreatedAt           *time.Time
	PendingEnrichmentCount           int64
	FailedEnrichmentCount            int64
	UnsupportedMediaCount            int64
	InvalidMediaCount                int64
	UnavailableSourceCount           int64
	OldestPendingCreatedAt           *time.Time
}

type annSavePage struct {
	Rows    []SaveRow
	HasMore bool
}

type BackgroundMetrics struct {
	Saves SaveBackfillMetrics
}

type RepairStats struct {
	BlobCandidates        int64
	BlobEnriched          int64
	CollectionCandidates  int64
	CollectionsRecomputed int64
}

var _ oauth.ClientAuthStore = &PgStore{}

func NewPgStore(ctx context.Context, cfg *PgStoreConfig) (*PgStore, error) {
	if cfg == nil {
		return nil, fmt.Errorf("missing cfg")
	}
	if cfg.DSN == "" {
		return nil, fmt.Errorf("missing DSN")
	}
	if cfg.SessionExpiryDuration == 0 {
		return nil, fmt.Errorf("missing SessionExpiryDuration")
	}
	if cfg.SessionInactivityDuration == 0 {
		return nil, fmt.Errorf("missing SessionInactivityDuration")
	}
	if cfg.AuthRequestExpiryDuration == 0 {
		return nil, fmt.Errorf("missing AuthRequestExpiryDuration")
	}
	if cfg.MinConns < 0 {
		return nil, fmt.Errorf("MinConns must be >= 0")
	}
	if cfg.MaxConns < 0 {
		return nil, fmt.Errorf("MaxConns must be >= 0")
	}
	if cfg.MaxConns > 0 && cfg.MinConns > cfg.MaxConns {
		return nil, fmt.Errorf("MinConns cannot be greater than MaxConns")
	}

	poolCfg, err := pgxpool.ParseConfig(cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("failed parsing db config: %w", err)
	}
	if cfg.MinConns > 0 {
		poolCfg.MinConns = cfg.MinConns
	}
	if cfg.MaxConns > 0 {
		poolCfg.MaxConns = cfg.MaxConns
	}
	if cfg.MaxConnLifetime > 0 {
		poolCfg.MaxConnLifetime = cfg.MaxConnLifetime
	}
	if cfg.MaxConnIdleTime > 0 {
		poolCfg.MaxConnIdleTime = cfg.MaxConnIdleTime
	}
	poolCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		if _, err := conn.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS vector"); err != nil {
			return err
		}
		return pgxvector.RegisterTypes(ctx, conn)
	}

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("failed connecting to db: %w", err)
	}

	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("failed pinging db: %w", err)
	}

	store := &PgStore{pool: pool, cfg: cfg}
	if err := store.migrate(ctx); err != nil {
		return nil, fmt.Errorf("failed migrating db: %w", err)
	}
	// Staging builds optional indexes concurrently, outside migrations.
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT FROM pg_index WHERE indexrelid = to_regclass('idx_vic_hybrid_cells') AND indisvalid),
		       EXISTS (SELECT FROM pg_index WHERE indexrelid = to_regclass('idx_vi_embedding_half') AND indisvalid)
	`).Scan(&store.hasHybridColorIndex, &store.hasHalfIndex); err != nil {
		pool.Close()
		return nil, err
	}

	return store, nil
}

func (s *PgStore) migrate(_ context.Context) error {
	src, err := iofs.New(migrationsFS, "migrations")
	if err != nil {
		return err
	}
	dsn := s.cfg.DSN
	for _, prefix := range []string{"postgresql://", "postgres://"} {
		if strings.HasPrefix(dsn, prefix) {
			dsn = "pgx5://" + dsn[len(prefix):]
			break
		}
	}
	m, err := migrate.NewWithSourceInstance("iofs", src, dsn)
	if err != nil {
		return err
	}
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return err
	}
	return nil
}

type UserRecord struct {
	DID         string
	Handle      string
	DisplayName string
	Description string
	Pronouns    string
	Website     string
	Avatar      string
	Banner      string
	CreatedAt   time.Time
	PDSEndpoint string
}

func (m *PgStore) CreateUser(ctx context.Context, u UserRecord) error {
	_, err := m.pool.Exec(ctx, `
		INSERT INTO "user" (did, handle, display_name, description, pronouns, website, avatar, banner, created_at, pds_endpoint)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (did) DO UPDATE
			SET handle       = EXCLUDED.handle,
			    display_name = EXCLUDED.display_name,
			    description  = EXCLUDED.description,
			    pronouns     = EXCLUDED.pronouns,
			    website      = EXCLUDED.website,
			    avatar       = EXCLUDED.avatar,
			    banner       = EXCLUDED.banner,
			    pds_endpoint = EXCLUDED.pds_endpoint
	`, u.DID, u.Handle, u.DisplayName, u.Description, u.Pronouns, u.Website, u.Avatar, u.Banner, u.CreatedAt, u.PDSEndpoint)
	return err
}

func (m *PgStore) UpdateUserHandle(ctx context.Context, did, handle string) error {
	_, err := m.pool.Exec(ctx, `UPDATE "user" SET handle = $2 WHERE did = $1 AND handle IS DISTINCT FROM $2`, did, handle)
	return err
}

type ActorRow struct {
	DID         string
	Handle      string
	DisplayName string
	Description string
	Pronouns    string
	Website     string
	Avatar      string
	Banner      string
	CreatedAt   *time.Time
}

func (m *PgStore) GetActorByDID(ctx context.Context, did string) (*ActorRow, error) {
	var row ActorRow
	err := m.pool.QueryRow(ctx,
		`SELECT did, COALESCE(handle, ''), COALESCE(display_name, ''), COALESCE(description, ''), COALESCE(pronouns, ''), COALESCE(website, ''), COALESCE(avatar, ''), COALESCE(banner, ''), created_at FROM "user" WHERE did = $1`,
		did,
	).Scan(&row.DID, &row.Handle, &row.DisplayName, &row.Description, &row.Pronouns, &row.Website, &row.Avatar, &row.Banner, &row.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

func (m *PgStore) GetSession(ctx context.Context, did syntax.DID, sessionID string) (*oauth.ClientSessionData, error) {
	expiryThreshold := time.Now().Add(-m.cfg.SessionExpiryDuration)
	inactiveThreshold := time.Now().Add(-m.cfg.SessionInactivityDuration)
	_, _ = m.pool.Exec(ctx,
		`DELETE FROM oauth_sessions WHERE created_at < $1 OR updated_at < $2`,
		expiryThreshold, inactiveThreshold,
	)

	row := m.pool.QueryRow(ctx,
		`SELECT data FROM oauth_sessions WHERE account_did = $1 AND session_id = $2`,
		did.String(), sessionID,
	)
	var raw []byte
	if err := row.Scan(&raw); err != nil {
		return nil, err
	}
	var data oauth.ClientSessionData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("deserializing session data: %w", err)
	}
	return &data, nil
}

func (m *PgStore) SaveSession(ctx context.Context, sess oauth.ClientSessionData) error {
	raw, err := json.Marshal(sess)
	if err != nil {
		return fmt.Errorf("serializing session data: %w", err)
	}
	_, err = m.pool.Exec(ctx, `
		INSERT INTO oauth_sessions (account_did, session_id, data, created_at, updated_at)
		VALUES ($1, $2, $3, now(), now())
		ON CONFLICT (account_did, session_id) DO UPDATE
			SET data = EXCLUDED.data, updated_at = now()
	`, sess.AccountDID.String(), sess.SessionID, raw)
	return err
}

func (m *PgStore) DeleteSession(ctx context.Context, did syntax.DID, sessionID string) error {
	_, err := m.pool.Exec(ctx,
		`DELETE FROM oauth_sessions WHERE account_did = $1 AND session_id = $2`,
		did.String(), sessionID,
	)
	return err
}

// LatestOAuthSessionID returns the most recently updated OAuth session for did,
// or "" when the user has none stored. The background import worker uses this to
// always act under the user's current session rather than a session id pinned
// when the job was created — which may since have been rotated by re-login.
func (m *PgStore) LatestOAuthSessionID(ctx context.Context, did string) (string, error) {
	var sid string
	err := m.pool.QueryRow(ctx,
		`SELECT session_id FROM oauth_sessions WHERE account_did = $1 ORDER BY updated_at DESC LIMIT 1`,
		did,
	).Scan(&sid)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return sid, err
}

func (m *PgStore) GetAuthRequestInfo(ctx context.Context, state string) (*oauth.AuthRequestData, error) {
	threshold := time.Now().Add(-m.cfg.AuthRequestExpiryDuration)
	_, _ = m.pool.Exec(ctx,
		`DELETE FROM oauth_auth_requests WHERE created_at < $1`,
		threshold,
	)

	row := m.pool.QueryRow(ctx,
		`SELECT data FROM oauth_auth_requests WHERE state = $1`,
		state,
	)
	var raw []byte
	if err := row.Scan(&raw); err != nil {
		return nil, err
	}
	var data oauth.AuthRequestData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("deserializing auth request data: %w", err)
	}
	return &data, nil
}

func (m *PgStore) SaveAuthRequestInfo(ctx context.Context, info oauth.AuthRequestData) error {
	raw, err := json.Marshal(info)
	if err != nil {
		return fmt.Errorf("serializing auth request data: %w", err)
	}
	_, err = m.pool.Exec(ctx,
		`INSERT INTO oauth_auth_requests (state, data, created_at) VALUES ($1, $2, now())`,
		info.State, raw,
	)
	return err
}

func (m *PgStore) DeleteAuthRequestInfo(ctx context.Context, state string) error {
	_, err := m.pool.Exec(ctx,
		`DELETE FROM oauth_auth_requests WHERE state = $1`,
		state,
	)
	return err
}

func (m *PgStore) UpsertCollection(ctx context.Context, uri, cid, authorDID, name, description, parentURI string, createdAt *time.Time, coverSaves ...string) error {
	var parent *string
	if parentURI != "" {
		parent = &parentURI
	}
	_, err := m.pool.Exec(ctx, `
		INSERT INTO collection (uri, cid, author_did, name, description, parent_uri, created_at, cover_saves)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (uri) DO UPDATE
			SET cid = EXCLUDED.cid, name = EXCLUDED.name, description = EXCLUDED.description, parent_uri = EXCLUDED.parent_uri, cover_saves = EXCLUDED.cover_saves
	`, uri, cid, authorDID, name, description, parent, createdAt, coverSaves)
	return err
}

type CollectionRow struct {
	URI            string
	CID            string
	AuthorDID      string // populated by search; empty for single-actor listings
	Name           string
	Description    string
	ParentURI      string // empty for root collections
	CreatedAt      *time.Time
	LastSavedAt    *time.Time // newest save in this collection or its sub-collections
	SaveCount      int
	SectionCount   int      // number of child collections (sections); populated by GetActorCollectionsPage
	CoverSaves     []string // ordered save URIs from the collection record
	PreviewBlobs   []string // up to 4; each is "save URI,blob CID"
	FavouriteCount int      // total favourites of this collection across the network
	FavouriteURI   *string  // AT-URI of the viewer's favourite record; nil if not favourited / unauthenticated
	Pinned         bool     // whether the viewer pinned this own collection in organize mode
}

func (m *PgStore) GetCollectionsPage(ctx context.Context, authorDID string, limit int, cursor string) ([]CollectionRow, string, error) {
	var args []any
	args = append(args, authorDID)
	args = append(args, limit)

	cursorClause := ""
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err == nil {
			parts := strings.SplitN(string(raw), "|", 2)
			if len(parts) == 2 {
				ts, err := time.Parse(time.RFC3339Nano, parts[0])
				if err == nil {
					args = append(args, ts.UTC(), parts[1])
					cursorClause = fmt.Sprintf(" AND (c.created_at < $%d OR (c.created_at = $%d AND c.uri > $%d))", len(args)-1, len(args)-1, len(args))
				}
			}
		}
	}

	query := fmt.Sprintf(`
		SELECT
			c.uri,
			c.cid,
			c.name,
			COALESCE(c.description, ''),
			COALESCE(c.parent_uri, ''),
			c.created_at,
			(SELECT COUNT(*) FROM save WHERE collection_uri = c.uri
			   OR collection_uri IN (SELECT uri FROM collection WHERE parent_uri = c.uri))::int AS save_count,
			ARRAY(
				SELECT s2.uri || ',' || s2.pds_blob_cid
				FROM save s2
				WHERE (s2.collection_uri = c.uri
				       OR s2.collection_uri IN (SELECT uri FROM collection WHERE parent_uri = c.uri))
				  AND s2.content_nsid = 'is.currents.content.image'
				  AND s2.pds_blob_cid <> ''
				  AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s2.pds_blob_cid AND b.harm_state = 'blocked')
				ORDER BY (s2.collection_uri = c.uri) DESC, s2.quality_score DESC NULLS LAST, s2.uri ASC
				LIMIT 4
			) AS preview_blobs, c.cover_saves
		FROM collection c
		WHERE c.author_did = $1
		  AND c.cid IS NOT NULL
		  %s
		ORDER BY c.created_at DESC NULLS LAST, c.uri ASC
		LIMIT $2
	`, cursorClause)

	rows, err := m.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	var result []CollectionRow
	for rows.Next() {
		var row CollectionRow
		if err := rows.Scan(&row.URI, &row.CID, &row.Name, &row.Description, &row.ParentURI, &row.CreatedAt, &row.SaveCount, &row.PreviewBlobs, &row.CoverSaves); err != nil {
			return nil, "", err
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	var nextCursor string
	if len(result) == limit {
		last := result[len(result)-1]
		ts := ""
		if last.CreatedAt != nil {
			ts = last.CreatedAt.UTC().Format(time.RFC3339Nano)
		}
		nextCursor = base64.RawURLEncoding.EncodeToString([]byte(ts + "|" + last.URI))
	}
	return result, nextCursor, nil
}

// GetActorCollectionsPage lists an actor's collections. parent filters the
// result: "" returns all collections, "root" returns only root-level
// collections (no parent), and any other value returns the children of that
// parent collection URI.
func (m *PgStore) GetActorCollectionsPage(ctx context.Context, actorDID, viewerDID, parent string, limit int, cursor string) ([]CollectionRow, string, error) {
	var args []any
	args = append(args, actorDID)
	args = append(args, limit)
	args = append(args, viewerDID) // $3 — empty string means unauthenticated

	parentClause := ""
	switch parent {
	case "":
		// no filter
	case "root":
		parentClause = " AND c.parent_uri IS NULL"
	default:
		args = append(args, parent)
		parentClause = fmt.Sprintf(" AND c.parent_uri = $%d", len(args))
	}

	cursorClause := ""
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err == nil {
			parts := strings.SplitN(string(raw), "|", 2)
			if len(parts) == 2 {
				ts, err := time.Parse(time.RFC3339Nano, parts[0])
				if err == nil {
					args = append(args, ts.UTC(), parts[1])
					cursorClause = fmt.Sprintf(" AND (c.created_at < $%d OR (c.created_at = $%d AND c.uri > $%d))", len(args)-1, len(args)-1, len(args))
				}
			}
		}
	}

	// Correlated subqueries per collection (save_count / last_saved / previews, each with
	// an OR-rollup into sections) are O(collections × save-scans) and collapse on users
	// with many collections. Instead: page the collections first, map each collection and
	// its sections to the page collection it feeds ("scope"), then aggregate saves once.
	query := fmt.Sprintf(`
		WITH cols AS (
			SELECT c.uri, c.cid, c.name, c.description, c.parent_uri, c.created_at, c.cover_saves
			FROM collection c
			WHERE c.author_did = $1
		  AND c.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $3)
			  AND c.cid IS NOT NULL
			  AND (c.parent_uri IS NULL OR EXISTS (
			      SELECT 1 FROM collection p WHERE p.uri = c.parent_uri AND p.author_did = c.author_did AND p.parent_uri IS NULL AND p.cid IS NOT NULL))
			  AND NOT EXISTS (SELECT 1 FROM collection_delete_job j WHERE j.collection_uri = c.uri OR j.collection_uri = c.parent_uri)
			  %s
			  %s
			ORDER BY c.created_at DESC NULLS LAST, c.uri ASC
			LIMIT $2
		),
		scope AS (
			SELECT uri AS curi, uri AS root FROM cols
			UNION ALL
			SELECT ch.uri, ch.parent_uri FROM collection ch WHERE ch.parent_uri IN (SELECT uri FROM cols)
		),
		save_stats AS (
			SELECT sc.root, count(*)::int AS cnt, max(s.created_at) AS last_saved
			FROM save s JOIN scope sc ON sc.curi = s.collection_uri
			GROUP BY sc.root
		),
		preview AS (
			SELECT sc.root, s.uri || ',' || s.pds_blob_cid AS blob,
				ROW_NUMBER() OVER (
					PARTITION BY sc.root
					ORDER BY (sc.curi = sc.root) DESC, s.quality_score DESC NULLS LAST, s.uri ASC
				) AS rn
			FROM save s JOIN scope sc ON sc.curi = s.collection_uri
			WHERE s.content_nsid = 'is.currents.content.image'
			  AND s.pds_blob_cid <> ''
			  AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s.pds_blob_cid AND b.harm_state = 'blocked')
		),
		preview_agg AS (
			SELECT root, array_agg(blob ORDER BY rn) AS blobs FROM preview WHERE rn <= 4 GROUP BY root
		),
		section_counts AS (
			SELECT parent_uri AS root, count(*)::int AS cnt
			FROM collection WHERE parent_uri IN (SELECT uri FROM cols) GROUP BY parent_uri
		)
		SELECT
			c.uri,
			c.cid,
			c.name,
			COALESCE(c.description, ''),
			COALESCE(c.parent_uri, ''),
			c.created_at,
			ss.last_saved AS last_saved_at,
			COALESCE(ss.cnt, 0) AS save_count,
			COALESCE(secc.cnt, 0) AS section_count,
			COALESCE(pa.blobs, ARRAY[]::text[]) AS preview_blobs, c.cover_saves,
			(SELECT COUNT(*) FROM favourite_collection WHERE collection_uri = c.uri)::int AS favourite_count,
			fc.uri AS favourite_uri,
			EXISTS (
				SELECT 1 FROM pinned_collection pc
				WHERE pc.viewer_did = NULLIF($3, '') AND pc.collection_uri = c.uri
			) AS pinned
		FROM cols c
		LEFT JOIN save_stats ss ON ss.root = c.uri
		LEFT JOIN section_counts secc ON secc.root = c.uri
		LEFT JOIN preview_agg pa ON pa.root = c.uri
		LEFT JOIN favourite_collection fc ON fc.collection_uri = c.uri AND fc.viewer_did = NULLIF($3, '')
		ORDER BY c.created_at DESC NULLS LAST, c.uri ASC
	`, parentClause, cursorClause)

	rows, err := m.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	var result []CollectionRow
	for rows.Next() {
		var row CollectionRow
		if err := rows.Scan(&row.URI, &row.CID, &row.Name, &row.Description, &row.ParentURI, &row.CreatedAt, &row.LastSavedAt, &row.SaveCount, &row.SectionCount, &row.PreviewBlobs, &row.CoverSaves, &row.FavouriteCount, &row.FavouriteURI, &row.Pinned); err != nil {
			return nil, "", err
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	var nextCursor string
	if len(result) == limit {
		last := result[len(result)-1]
		ts := ""
		if last.CreatedAt != nil {
			ts = last.CreatedAt.UTC().Format(time.RFC3339Nano)
		}
		nextCursor = base64.RawURLEncoding.EncodeToString([]byte(ts + "|" + last.URI))
	}
	return result, nextCursor, nil
}

// GetFavouriteCollectionsPage returns collections that actorDID has favourited,
// most recently favourited first. viewerDID is the requesting account, used to
// hydrate each collection's FavouriteURI (may be empty when unauthenticated).
// AuthorDID is populated since favourited collections span many authors.
func (m *PgStore) GetFavouriteCollectionsPage(ctx context.Context, actorDID, viewerDID string, limit int, cursor string) ([]CollectionRow, string, error) {
	args := []any{actorDID, viewerDID}
	cursorClause := ""
	if cursor != "" {
		if raw, err := base64.RawURLEncoding.DecodeString(cursor); err == nil {
			parts := strings.SplitN(string(raw), "|", 2)
			if len(parts) == 2 {
				if ts, err := time.Parse(time.RFC3339Nano, parts[0]); err == nil {
					args = append(args, ts.UTC(), parts[1])
					cursorClause = fmt.Sprintf(" AND (ofc.created_at < $%d OR (ofc.created_at = $%d AND c.uri > $%d))", len(args)-1, len(args)-1, len(args))
				}
			}
		}
	}
	args = append(args, limit)
	limitParam := len(args)

	// Same aggregate-once rewrite as GetActorCollectionsPage (avoids per-collection
	// correlated save subqueries): page the favourited collections, map them + their
	// sections to a scope, then aggregate saves in one pass.
	query := fmt.Sprintf(`
		WITH cols AS (
			SELECT c.uri, c.cid, c.author_did, c.name, c.description, c.parent_uri, c.created_at, c.cover_saves,
				ofc.created_at AS favourited_at
			FROM favourite_collection ofc
			JOIN collection c ON c.uri = ofc.collection_uri
			WHERE ofc.viewer_did = $1 AND ofc.viewer_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $2) AND c.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $1)
		  AND c.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $2)
			  AND c.cid IS NOT NULL
			  %s
			ORDER BY ofc.created_at DESC NULLS LAST, c.uri ASC
			LIMIT $%d
		),
		scope AS (
			SELECT uri AS curi, uri AS root FROM cols
			UNION ALL
			SELECT ch.uri, ch.parent_uri FROM collection ch WHERE ch.parent_uri IN (SELECT uri FROM cols)
		),
		save_stats AS (
			SELECT sc.root, count(*)::int AS cnt, max(s.created_at) AS last_saved
			FROM save s JOIN scope sc ON sc.curi = s.collection_uri
			GROUP BY sc.root
		),
		preview AS (
			SELECT sc.root, s.uri || ',' || s.pds_blob_cid AS blob,
				ROW_NUMBER() OVER (
					PARTITION BY sc.root
					ORDER BY (sc.curi = sc.root) DESC, s.quality_score DESC NULLS LAST, s.uri ASC
				) AS rn
			FROM save s JOIN scope sc ON sc.curi = s.collection_uri
			WHERE s.content_nsid = 'is.currents.content.image'
			  AND s.pds_blob_cid <> ''
			  AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s.pds_blob_cid AND b.harm_state = 'blocked')
		),
		preview_agg AS (
			SELECT root, array_agg(blob ORDER BY rn) AS blobs FROM preview WHERE rn <= 4 GROUP BY root
		)
		SELECT
			c.uri,
			c.cid,
			c.author_did,
			c.name,
			COALESCE(c.description, ''),
			COALESCE(c.parent_uri, ''),
			c.created_at,
			ss.last_saved AS last_saved_at,
			COALESCE(ss.cnt, 0) AS save_count,
			COALESCE(pa.blobs, ARRAY[]::text[]) AS preview_blobs, c.cover_saves,
			(SELECT COUNT(*) FROM favourite_collection WHERE collection_uri = c.uri)::int AS favourite_count,
			vfc.uri AS favourite_uri,
			c.favourited_at
		FROM cols c
		LEFT JOIN save_stats ss ON ss.root = c.uri
		LEFT JOIN preview_agg pa ON pa.root = c.uri
		LEFT JOIN favourite_collection vfc ON vfc.collection_uri = c.uri AND vfc.viewer_did = NULLIF($2, '')
		ORDER BY c.favourited_at DESC NULLS LAST, c.uri ASC
	`, cursorClause, limitParam)

	rows, err := m.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	var result []CollectionRow
	var lastFavAt time.Time
	for rows.Next() {
		var row CollectionRow
		var favAt time.Time
		if err := rows.Scan(&row.URI, &row.CID, &row.AuthorDID, &row.Name, &row.Description, &row.ParentURI, &row.CreatedAt, &row.LastSavedAt, &row.SaveCount, &row.PreviewBlobs, &row.CoverSaves, &row.FavouriteCount, &row.FavouriteURI, &favAt); err != nil {
			return nil, "", err
		}
		result = append(result, row)
		lastFavAt = favAt
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	var nextCursor string
	if len(result) == limit {
		last := result[len(result)-1]
		nextCursor = base64.RawURLEncoding.EncodeToString([]byte(lastFavAt.UTC().Format(time.RFC3339Nano) + "|" + last.URI))
	}
	return result, nextCursor, nil
}

// Navigation context for one page of favourites. A favourite root exposes
// its sections. A favourite section exposes only its parent, never siblings.
func (m *PgStore) GetFavouriteHierarchy(ctx context.Context, favourites []CollectionRow) ([]CollectionRow, error) {
	uris := make([]string, len(favourites))
	for i, fav := range favourites {
		uris[i] = fav.URI
	}
	rows, err := m.pool.Query(ctx, `
		WITH related AS (
			SELECT DISTINCT c.uri
			FROM collection f
			JOIN collection c ON c.author_did = f.author_did
			  AND ((f.parent_uri IS NULL AND c.parent_uri = f.uri)
			    OR (c.parent_uri IS NULL AND c.uri = f.parent_uri))
			WHERE f.uri = ANY($1) AND c.cid IS NOT NULL AND c.uri <> ALL($1)
			  AND NOT EXISTS (SELECT 1 FROM collection_delete_job j WHERE j.collection_uri IN (c.uri, c.parent_uri))
		)
		SELECT c.uri, c.cid, c.author_did, c.name, COALESCE(c.parent_uri, ''), c.created_at,
		  (SELECT count(*) FROM save s WHERE s.collection_uri = c.uri)
		FROM related JOIN collection c USING (uri)
		ORDER BY c.name, c.uri
	`, uris)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []CollectionRow
	for rows.Next() {
		var c CollectionRow
		if err := rows.Scan(&c.URI, &c.CID, &c.AuthorDID, &c.Name, &c.ParentURI, &c.CreatedAt, &c.SaveCount); err != nil {
			return nil, err
		}
		result = append(result, c)
	}
	return result, rows.Err()
}

// SearchCollections returns collections whose name matches q (case-insensitive
// substring), ranked by save count. Offset-based pagination. Each row carries its
// AuthorDID so the caller can hydrate per-collection author profiles.
func (m *PgStore) SearchCollections(ctx context.Context, q, viewerDID string, limit, offset int) ([]CollectionRow, error) {
	// Rank using the collection_uri index alone. Fetch timestamps and previews
	// only for the page: computing max(created_at) across all matches can force
	// a scan of the entire save table even for a three-result suggestion.
	rows, err := m.pool.Query(ctx, `
		WITH matched AS (
			SELECT c.uri, c.cid, c.author_did, c.name, c.description, c.parent_uri, c.created_at, c.cover_saves
			FROM collection c
			WHERE c.cid IS NOT NULL
		  AND c.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $2)
			  AND c.name ILIKE '%' || $1 || '%'
		),
		scope AS (
			SELECT uri AS curi, uri AS root FROM matched
			UNION ALL
			SELECT ch.uri, ch.parent_uri FROM collection ch WHERE ch.parent_uri IN (SELECT uri FROM matched)
		),
		save_stats AS MATERIALIZED (
			SELECT sc.root, sum((SELECT count(*) FROM save s WHERE s.collection_uri = sc.curi))::int AS cnt
			FROM scope sc
			GROUP BY sc.root
		),
		page AS (
			SELECT m.*, ss.cnt AS save_count
			FROM matched m
			JOIN save_stats ss ON ss.root = m.uri
			ORDER BY save_count DESC, m.created_at DESC NULLS LAST, m.uri ASC
			LIMIT $3 OFFSET $4
		),
		page_scope AS (
			SELECT uri AS curi, uri AS root FROM page
			UNION ALL
			SELECT ch.uri, ch.parent_uri FROM collection ch WHERE ch.parent_uri IN (SELECT uri FROM page)
		),
		preview AS (
			SELECT sc.root, s.uri || ',' || s.pds_blob_cid AS blob,
				ROW_NUMBER() OVER (
					PARTITION BY sc.root
					ORDER BY (sc.curi = sc.root) DESC, s.quality_score DESC NULLS LAST, s.uri ASC
				) AS rn
			FROM save s JOIN page_scope sc ON sc.curi = s.collection_uri
			WHERE s.content_nsid = 'is.currents.content.image'
			  AND s.pds_blob_cid <> ''
			  AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s.pds_blob_cid AND b.harm_state = 'blocked')
		),
		preview_agg AS (
			SELECT root, array_agg(blob ORDER BY rn) AS blobs FROM preview WHERE rn <= 4 GROUP BY root
		)
		SELECT
			p.uri,
			p.cid,
			p.author_did,
			p.name,
			COALESCE(p.description, ''),
			COALESCE(p.parent_uri, ''),
			p.created_at,
			(SELECT max(s.created_at) FROM page_scope sc JOIN save s ON s.collection_uri = sc.curi
			 WHERE sc.root = p.uri) AS last_saved_at,
			p.save_count,
			COALESCE(pa.blobs, ARRAY[]::text[]) AS preview_blobs, p.cover_saves,
			(SELECT COUNT(*) FROM favourite_collection WHERE collection_uri = p.uri)::int AS favourite_count,
			fc.uri AS favourite_uri
		FROM page p
		LEFT JOIN preview_agg pa ON pa.root = p.uri
		LEFT JOIN favourite_collection fc
			ON fc.collection_uri = p.uri AND fc.viewer_did = NULLIF($2, '')
		ORDER BY p.save_count DESC, p.created_at DESC NULLS LAST, p.uri ASC
	`, q, viewerDID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []CollectionRow
	for rows.Next() {
		var row CollectionRow
		if err := rows.Scan(&row.URI, &row.CID, &row.AuthorDID, &row.Name, &row.Description, &row.ParentURI, &row.CreatedAt, &row.LastSavedAt, &row.SaveCount, &row.PreviewBlobs, &row.CoverSaves, &row.FavouriteCount, &row.FavouriteURI); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

// GetImageCollectionsPage returns the distinct collections that contain a save
// of the same image (exact pds_blob_cid) as the given save URI, ordered by
// favourite count descending. Unsorted saves (collection_uri = ”) and blocked
// blobs are excluded. viewerDID hydrates each collection's FavouriteURI;
// AuthorDID is populated so the caller can flag the viewer's own collections.
// Offset-based pagination.
func (m *PgStore) GetImageCollectionsPage(ctx context.Context, saveURI, viewerDID string, limit, offset int) ([]CollectionRow, error) {
	// Same aggregate-once rewrite as GetActorCollectionsPage. The ordering is by
	// favourite count (cheap per match), so save stats and previews run only for
	// the returned page.
	rows, err := m.pool.Query(ctx, `
		WITH target AS (
			SELECT pds_blob_cid FROM save WHERE uri = $1 AND author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $2) LIMIT 1
		),
		page AS (
			SELECT c.uri, c.cid, c.author_did, c.name, c.description, c.parent_uri, c.created_at, c.cover_saves,
				(SELECT COUNT(*) FROM favourite_collection WHERE collection_uri = c.uri)::int AS favourite_count
			FROM collection c
			WHERE c.cid IS NOT NULL
		  AND c.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $2)
			  AND c.uri IN (
				SELECT DISTINCT s.collection_uri
				FROM save s, target t
				WHERE s.pds_blob_cid = t.pds_blob_cid
				  AND s.pds_blob_cid <> ''
				  AND s.collection_uri <> ''
				  AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s.pds_blob_cid AND b.harm_state = 'blocked')
			  )
			ORDER BY favourite_count DESC, c.created_at DESC NULLS LAST, c.uri ASC
			LIMIT $3 OFFSET $4
		),
		scope AS (
			SELECT uri AS curi, uri AS root FROM page
			UNION ALL
			SELECT ch.uri, ch.parent_uri FROM collection ch WHERE ch.parent_uri IN (SELECT uri FROM page)
		),
		save_stats AS (
			SELECT sc.root, count(*)::int AS cnt, max(s.created_at) AS last_saved
			FROM save s JOIN scope sc ON sc.curi = s.collection_uri
			GROUP BY sc.root
		),
		preview AS (
			SELECT sc.root, s.uri || ',' || s.pds_blob_cid AS blob,
				ROW_NUMBER() OVER (
					PARTITION BY sc.root
					ORDER BY (sc.curi = sc.root) DESC, s.quality_score DESC NULLS LAST, s.uri ASC
				) AS rn
			FROM save s JOIN scope sc ON sc.curi = s.collection_uri
			WHERE s.content_nsid = 'is.currents.content.image'
			  AND s.pds_blob_cid <> ''
			  AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s.pds_blob_cid AND b.harm_state = 'blocked')
		),
		preview_agg AS (
			SELECT root, array_agg(blob ORDER BY rn) AS blobs FROM preview WHERE rn <= 4 GROUP BY root
		)
		SELECT
			p.uri,
			p.cid,
			p.author_did,
			p.name,
			COALESCE(p.description, ''),
			COALESCE(p.parent_uri, ''),
			p.created_at,
			ss.last_saved AS last_saved_at,
			COALESCE(ss.cnt, 0) AS save_count,
			COALESCE(pa.blobs, ARRAY[]::text[]) AS preview_blobs, p.cover_saves,
			p.favourite_count,
			fc.uri AS favourite_uri
		FROM page p
		LEFT JOIN save_stats ss ON ss.root = p.uri
		LEFT JOIN preview_agg pa ON pa.root = p.uri
		LEFT JOIN favourite_collection fc
			ON fc.collection_uri = p.uri AND fc.viewer_did = NULLIF($2, '')
		ORDER BY p.favourite_count DESC, p.created_at DESC NULLS LAST, p.uri ASC
	`, saveURI, viewerDID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []CollectionRow
	for rows.Next() {
		var row CollectionRow
		if err := rows.Scan(&row.URI, &row.CID, &row.AuthorDID, &row.Name, &row.Description, &row.ParentURI, &row.CreatedAt, &row.LastSavedAt, &row.SaveCount, &row.PreviewBlobs, &row.CoverSaves, &row.FavouriteCount, &row.FavouriteURI); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

// SearchActors returns users whose handle or display name matches q
// (case-insensitive substring). Offset-based pagination.
func (m *PgStore) SearchActors(ctx context.Context, q string, limit, offset int, viewer string) ([]ActorRow, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT did, COALESCE(handle, ''), COALESCE(display_name, ''), COALESCE(description, ''),
		       COALESCE(pronouns, ''), COALESCE(website, ''), COALESCE(avatar, ''), COALESCE(banner, ''), created_at
		FROM "user"
		WHERE did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $4) AND (handle ILIKE '%' || $1 || '%' OR display_name ILIKE '%' || $1 || '%')
		ORDER BY (handle ILIKE $1 || '%') DESC, handle ASC
		LIMIT $2 OFFSET $3
	`, q, limit, offset, viewer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []ActorRow
	for rows.Next() {
		var row ActorRow
		if err := rows.Scan(&row.DID, &row.Handle, &row.DisplayName, &row.Description, &row.Pronouns, &row.Website, &row.Avatar, &row.Banner, &row.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func (m *PgStore) DeleteCollection(ctx context.Context, uri string) error {
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM pinned_collection WHERE collection_uri = $1`, uri); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM collection WHERE uri = $1`, uri); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SetCollectionPinned stores organize-mode pin state in the appview until
// private AT Protocol data is available. Only indexed collections owned by the
// viewer can be pinned. Unpinning is idempotent.
func (m *PgStore) SetCollectionPinned(ctx context.Context, viewerDID, collectionURI string, pinned bool) (bool, error) {
	if !pinned {
		_, err := m.pool.Exec(ctx,
			`DELETE FROM pinned_collection WHERE viewer_did = $1 AND collection_uri = $2`,
			viewerDID, collectionURI)
		return true, err
	}
	tag, err := m.pool.Exec(ctx, `
		INSERT INTO pinned_collection (viewer_did, collection_uri, pinned_at)
		SELECT $1, c.uri, now() FROM collection c
		WHERE c.uri = $2 AND c.author_did = $1
		ON CONFLICT (viewer_did, collection_uri) DO UPDATE SET pinned_at = EXCLUDED.pinned_at
	`, viewerDID, collectionURI)
	return tag.RowsAffected() > 0, err
}

// --- Seen features (one-time "new feature" indicators, per user) ---

func (m *PgStore) GetSeenFeatures(ctx context.Context, viewerDID string) ([]string, error) {
	rows, err := m.pool.Query(ctx, `SELECT feature_key FROM seen_feature WHERE viewer_did = $1`, viewerDID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []string{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// SeedSeenFeatures marks several features seen at once, for a brand-new
// account that was never going to find them "new" in the first place.
func (m *PgStore) SeedSeenFeatures(ctx context.Context, viewerDID string, featureKeys []string) error {
	_, err := m.pool.Exec(ctx,
		`INSERT INTO seen_feature (viewer_did, feature_key)
		 SELECT $1, unnest($2::text[])
		 ON CONFLICT (viewer_did, feature_key) DO NOTHING`,
		viewerDID, featureKeys)
	return err
}

func (m *PgStore) MarkFeatureSeen(ctx context.Context, viewerDID, featureKey string) error {
	_, err := m.pool.Exec(ctx,
		`INSERT INTO seen_feature (viewer_did, feature_key) VALUES ($1, $2)
		 ON CONFLICT (viewer_did, feature_key) DO NOTHING`,
		viewerDID, featureKey)
	return err
}

// --- Polar subscriptions (supporter tier) ---

type PolarSubscription struct {
	CreatedAt      time.Time
	SubscriptionID string
	DID            string
	CustomerID     string
	Status         string
	ProductID      string
	Complimentary  bool
	EndsAt         *time.Time
}

// Serialize webhook/reconciliation writes with deletion. A late delivery
// from an old plan must not restore billing data even after a fresh login.
func (m *PgStore) UpsertPolarSubscription(ctx context.Context, sub PolarSubscription) error {
	unlock, err := m.lockRepository(ctx, sub.DID)
	if err != nil {
		return err
	}
	defer unlock()
	_, err = m.pool.Exec(ctx,
		`INSERT INTO polar_subscription (subscription_id, did, customer_id, status, product_id, complimentary, ends_at)
		 SELECT $1, $2, $3, $4, $5, $6, $7
		 WHERE NOT EXISTS (SELECT 1 FROM jetstream_repo WHERE did=$2 AND billing_deleted_at >= $8)
		 ON CONFLICT (subscription_id) DO UPDATE SET
		   did = EXCLUDED.did,
		   customer_id = EXCLUDED.customer_id,
		   status = EXCLUDED.status,
		   product_id = EXCLUDED.product_id,
		   complimentary = EXCLUDED.complimentary,
		   ends_at = EXCLUDED.ends_at,
		   updated_at = now()`,
		sub.SubscriptionID, sub.DID, sub.CustomerID, sub.Status, sub.ProductID, sub.Complimentary, sub.EndsAt, sub.CreatedAt)
	return err
}

// HasSupporterSubscription reports whether the DID has a subscription in an
// access-granting status. past_due keeps access while Polar retries payment;
// a mid-period cancel stays `active` (with ends_at set) until it takes
// effect, so it needs no special case.
func (m *PgStore) HasSupporterSubscription(ctx context.Context, did string) (bool, error) {
	var ok bool
	err := m.pool.QueryRow(ctx,
		`SELECT EXISTS (
		   SELECT 1 FROM polar_subscription
		   WHERE did = $1 AND status IN ('active', 'trialing', 'past_due')
		 )`, did).Scan(&ok)
	return ok, err
}

// GetPolarCustomerID returns the Polar customer id from the DID's most
// recently updated subscription row, or "" if they never subscribed. Canceled
// rows count — the portal is also where past subscribers see invoices and
// resubscribe.
func (m *PgStore) GetPolarCustomerID(ctx context.Context, did string) (string, error) {
	var id string
	err := m.pool.QueryRow(ctx,
		`SELECT customer_id FROM polar_subscription
		 WHERE did = $1 ORDER BY updated_at DESC LIMIT 1`, did).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// SupporterDIDs reports which of the given DIDs have an access-granting
// subscription — used to hydrate the supporter badge on user-facing views.
// Absent keys mean "not a supporter".
func (m *PgStore) SupporterDIDs(ctx context.Context, dids []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(dids) == 0 {
		return out, nil
	}
	rows, err := m.pool.Query(ctx, `
		SELECT DISTINCT did FROM polar_subscription
		WHERE did = ANY($1) AND status IN ('active', 'trialing', 'past_due')
	`, dids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var did string
		if err := rows.Scan(&did); err != nil {
			return nil, err
		}
		out[did] = true
	}
	return out, rows.Err()
}

// ColorTrialColors returns the query colors the DID has already spent from
// their color-search trial allowance.
func (m *PgStore) ColorTrialColors(ctx context.Context, did string) ([]string, error) {
	rows, err := m.pool.Query(ctx, `SELECT color_hex FROM color_trial WHERE viewer_did = $1`, did)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	colors := []string{}
	for rows.Next() {
		var hex string
		if err := rows.Scan(&hex); err != nil {
			return nil, err
		}
		colors = append(colors, hex)
	}
	return colors, rows.Err()
}

// RecordColorTrial spends one color from the DID's trial allowance.
func (m *PgStore) RecordColorTrial(ctx context.Context, did, hex string) error {
	_, err := m.pool.Exec(ctx,
		`INSERT INTO color_trial (viewer_did, color_hex) VALUES ($1, $2)
		 ON CONFLICT (viewer_did, color_hex) DO NOTHING`,
		did, hex)
	return err
}

// CountUsers returns the total number of indexed Currents users.
func (m *PgStore) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := m.pool.QueryRow(ctx, `SELECT count(*) FROM "user"`).Scan(&n)
	return n, err
}

// CountSupportersByProduct returns the number of paid access-granting
// subscriptions per Polar product id — the public transparency numbers on the
// support page.
// The client maps product ids to dollar amounts (it knows the configured ids).
func (m *PgStore) CountSupportersByProduct(ctx context.Context) (map[string]int, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT product_id, count(*) FROM polar_subscription
		WHERE status IN ('active', 'trialing', 'past_due') AND NOT complimentary
		GROUP BY product_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var product string
		var n int
		if err := rows.Scan(&product, &n); err != nil {
			return nil, err
		}
		counts[product] = n
	}
	return counts, rows.Err()
}

// CountSupporters returns the number of people with an access-granting paid
// subscription. A person with more than one active plan is counted once.
func (m *PgStore) CountSupporters(ctx context.Context) (int, error) {
	var n int
	err := m.pool.QueryRow(ctx, `
		SELECT count(DISTINCT did) FROM polar_subscription
		WHERE status IN ('active', 'trialing', 'past_due') AND NOT complimentary
	`).Scan(&n)
	return n, err
}

// --- Account deletion ---

type PdsWipeRow struct {
	DID            string
	OAuthSessionID string
}

func (m *PgStore) ListPdsWipes(ctx context.Context) ([]PdsWipeRow, error) {
	rows, err := m.pool.Query(ctx, `SELECT did, oauth_session_id FROM pds_wipe ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PdsWipeRow
	for rows.Next() {
		var r PdsWipeRow
		if err := rows.Scan(&r.DID, &r.OAuthSessionID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (m *PgStore) DeletePdsWipe(ctx context.Context, did string) error {
	_, err := m.pool.Exec(ctx, `DELETE FROM pds_wipe WHERE did = $1`, did)
	return err
}

// DeleteUserData removes every appview row keyed to the DID. Saves go through
// DeleteSave one at a time to reuse canonical re-election; the rest is one
// transaction. Kept on purpose: follows *of* the user and other viewers'
// favourites of their collections (the followers' own records — hidden by
// joins while the user is gone, live again if they return). Moderation data
// is minimized by redactModeration. keepSessionID preserves the session a PDS wipe
// job needs; pass "" to delete all sessions.
func (m *PgStore) DeleteUserData(ctx context.Context, did, keepSessionID string) error {
	return m.removeAccount(ctx, did, keepSessionID, "")
}

func (m *PgStore) removeAccount(ctx context.Context, did, keepSessionID, receipt string) error {
	rows, err := m.pool.Query(ctx, `SELECT uri, pds_blob_cid FROM save WHERE author_did = $1`, did)
	if err != nil {
		return err
	}
	var saveURIs, blobs []string
	for rows.Next() {
		var uri, blob string
		if err := rows.Scan(&uri, &blob); err != nil {
			rows.Close()
			return err
		}
		saveURIs = append(saveURIs, uri)
		if blob != "" {
			blobs = append(blobs, blob)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, uri := range saveURIs {
		if err := m.DeleteSave(ctx, uri); err != nil {
			return fmt.Errorf("deleting save %s: %w", uri, err)
		}
	}

	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	participant := m.participant(did)
	if _, err := tx.Exec(ctx, `DELETE FROM ml_request WHERE participant = $1`, participant); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM ml_exclusion WHERE participant = $1`, participant); err != nil {
		return err
	}
	for _, q := range []string{
		`DELETE FROM collection WHERE author_did = $1`,
		`DELETE FROM collection_delete_job WHERE owner_did = $1`,
		`DELETE FROM orphan_record WHERE owner_did = $1`,
		`DELETE FROM pinned_collection WHERE viewer_did = $1`,
		`DELETE FROM favourite_collection WHERE viewer_did = $1`,
		`DELETE FROM follow WHERE follower_did = $1`,
		`DELETE FROM actor_block WHERE blocker_did = $1`,
		`DELETE FROM seen_feature WHERE viewer_did = $1`,
		`DELETE FROM recent_search WHERE viewer_did = $1`,
		`DELETE FROM moderation_pref WHERE viewer_did = $1`,
		`DELETE FROM user_pref WHERE viewer_did = $1`,
		`DELETE FROM feed_pref WHERE viewer_did = $1`,
		`DELETE FROM hidden_feed_image WHERE viewer_did = $1`,
		`DELETE FROM notification_seen WHERE viewer_did = $1`,
		`DELETE FROM color_trial WHERE viewer_did = $1`,   // a fresh DID gets a fresh allowance anyway
		`DELETE FROM import_session WHERE owner_did = $1`, // CASCADE → import_job → import_item
		`DELETE FROM import_upload_budget WHERE owner_did = $1`,
		`UPDATE jetstream_repo SET billing_deleted_at=now() WHERE did=$1`,
		`DELETE FROM polar_subscription WHERE did = $1`,
		`DELETE FROM admin WHERE did = $1`,
		`DELETE FROM moderator WHERE did = $1`,
	} {
		if _, err := tx.Exec(ctx, q, did); err != nil {
			return err
		}
	}

	if err := redactModeration(ctx, tx, did, blobs); err != nil {
		return err
	}

	// Sweep visual identities no save references anymore (ordinary unsaves
	// leave these behind too). Cluster medoids are skipped — deleting one
	// would trip the deferred FK at commit; the clustering service replaces
	// them on its next run.
	if _, err := tx.Exec(ctx, `
		DELETE FROM visual_identity vi
		WHERE vi.save_count = 0
		  AND NOT EXISTS (SELECT 1 FROM cluster c WHERE c.medoid_visual_identity_id = vi.id)
	`); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx,
		`DELETE FROM oauth_sessions WHERE account_did = $1 AND ($2 = '' OR session_id <> $2)`,
		did, keepSessionID,
	); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM "user" WHERE did = $1`, did); err != nil {
		return err
	}
	// Publish the job only when the local deletion commits.
	if keepSessionID != "" {
		if _, err := tx.Exec(ctx, "INSERT INTO pds_wipe (did, oauth_session_id, receipt) VALUES ($1,$2,$3)", did, keepSessionID, receipt); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// --- Moderation preferences (per-user, server-backed) ---

// GetModerationPrefs returns the user's stored preferences, or the defaults when
// no row exists yet.
func (m *PgStore) GetModerationPrefs(ctx context.Context, viewerDID string) (ModerationPrefs, error) {
	p := defaultModerationPrefs
	err := m.pool.QueryRow(ctx,
		`SELECT porn, sexual, nudity, graphic_media, ai_generated
		 FROM moderation_pref WHERE viewer_did = $1`,
		viewerDID).Scan(&p.Porn, &p.Sexual, &p.Nudity, &p.GraphicMedia, &p.AIGenerated)
	if errors.Is(err, pgx.ErrNoRows) {
		return defaultModerationPrefs, nil
	}
	if err != nil {
		return ModerationPrefs{}, err
	}
	return p, nil
}

func (m *PgStore) SetModerationPrefs(ctx context.Context, viewerDID string, p ModerationPrefs) error {
	_, err := m.pool.Exec(ctx,
		`INSERT INTO moderation_pref (viewer_did, porn, sexual, nudity, graphic_media, ai_generated, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6, now())
		 ON CONFLICT (viewer_did) DO UPDATE SET
		     porn = EXCLUDED.porn, sexual = EXCLUDED.sexual, nudity = EXCLUDED.nudity,
		     graphic_media = EXCLUDED.graphic_media, ai_generated = EXCLUDED.ai_generated,
		     updated_at = now()`,
		viewerDID, p.Porn, p.Sexual, p.Nudity, p.GraphicMedia, p.AIGenerated)
	return err
}

// GetUserPrefs returns the user's general preferences, or the defaults when no
// row exists yet.
func (m *PgStore) GetUserPrefs(ctx context.Context, viewerDID string) (UserPrefs, error) {
	p := defaultUserPrefs
	err := m.pool.QueryRow(ctx,
		`SELECT gif_autoplay, organize_collection_sort, organize_sidebar_auto_close, save_suggestion_mode, last_save_removal_action, post_link_app
		 FROM user_pref WHERE viewer_did = $1`,
		viewerDID).Scan(&p.GifAutoplay, &p.OrganizeCollectionSort, &p.OrganizeSidebarAutoClose, &p.SaveSuggestionMode, &p.LastSaveRemovalAction, &p.PostLinkApp)
	if errors.Is(err, pgx.ErrNoRows) {
		return defaultUserPrefs, nil
	}
	if err != nil {
		return UserPrefs{}, err
	}
	return p, nil
}

func (m *PgStore) SetUserPrefs(ctx context.Context, viewerDID string, p UserPrefs) error {
	if p.OrganizeCollectionSort == "" {
		p.OrganizeCollectionSort = defaultUserPrefs.OrganizeCollectionSort
	}
	if p.SaveSuggestionMode == "" {
		p.SaveSuggestionMode = defaultUserPrefs.SaveSuggestionMode
	}
	if p.LastSaveRemovalAction == "" {
		p.LastSaveRemovalAction = defaultUserPrefs.LastSaveRemovalAction
	}
	_, err := m.pool.Exec(ctx,
		`INSERT INTO user_pref (viewer_did, gif_autoplay, organize_collection_sort, organize_sidebar_auto_close, save_suggestion_mode, last_save_removal_action, post_link_app, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, now())
		 ON CONFLICT (viewer_did) DO UPDATE SET
		     gif_autoplay = EXCLUDED.gif_autoplay,
		     organize_collection_sort = EXCLUDED.organize_collection_sort,
		     organize_sidebar_auto_close = EXCLUDED.organize_sidebar_auto_close,
		     save_suggestion_mode = EXCLUDED.save_suggestion_mode,
		     last_save_removal_action = EXCLUDED.last_save_removal_action,
		     post_link_app = EXCLUDED.post_link_app,
		     updated_at = now()`,
		viewerDID, p.GifAutoplay, p.OrganizeCollectionSort, p.OrganizeSidebarAutoClose, p.SaveSuggestionMode, p.LastSaveRemovalAction, p.PostLinkApp)
	return err
}

// GetFeedPrefs returns the user's feed preferences, or the defaults when no
// row exists yet.
func (m *PgStore) GetFeedPrefs(ctx context.Context, viewerDID string) (FeedPrefs, error) {
	p := FeedPrefs{ExcludedCollections: []string{}, DefaultFeed: defaultFeed}
	err := m.pool.QueryRow(ctx,
		`SELECT excluded_collections, default_feed FROM feed_pref WHERE viewer_did = $1`,
		viewerDID).Scan(&p.ExcludedCollections, &p.DefaultFeed)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return FeedPrefs{}, err
	}
	return p, nil
}

func (m *PgStore) SetFeedPrefs(ctx context.Context, viewerDID string, p FeedPrefs) error {
	if p.DefaultFeed == "" {
		p.DefaultFeed = defaultFeed
	}
	_, err := m.pool.Exec(ctx,
		`INSERT INTO feed_pref (viewer_did, excluded_collections, default_feed, updated_at)
		 VALUES ($1, $2, $3, now())
		 ON CONFLICT (viewer_did) DO UPDATE SET
		     excluded_collections = EXCLUDED.excluded_collections,
		     default_feed = EXCLUDED.default_feed,
		     updated_at = now()`,
		viewerDID, p.ExcludedCollections, p.DefaultFeed)
	return err
}

// GetSubcollectionURIs returns the URIs of authorDID's collections whose parent
// is parentURI.
func (m *PgStore) GetSubcollectionURIs(ctx context.Context, parentURI, authorDID string) ([]string, error) {
	rows, err := m.pool.Query(ctx,
		`SELECT uri FROM collection WHERE parent_uri = $1 AND author_did = $2`,
		parentURI, authorDID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var uris []string
	for rows.Next() {
		var uri string
		if err := rows.Scan(&uri); err != nil {
			return nil, err
		}
		uris = append(uris, uri)
	}
	return uris, rows.Err()
}

func (m *PgStore) GetSaveRkeysInCollection(ctx context.Context, collectionURI, authorDID string) ([]string, error) {
	rows, err := m.pool.Query(ctx,
		`SELECT uri FROM save WHERE collection_uri = $1 AND author_did = $2`,
		collectionURI, authorDID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rkeys []string
	for rows.Next() {
		var uri string
		if err := rows.Scan(&uri); err != nil {
			return nil, err
		}
		if rk := rkeyFromURI(uri); rk != "" {
			rkeys = append(rkeys, rk)
		}
	}
	return rkeys, rows.Err()
}

// GetCollectionByURI returns the collection row for the given URI, or nil if not found.
// viewerDID may be empty for unauthenticated requests.
func (m *PgStore) GetCollectionByURI(ctx context.Context, collectionURI, viewerDID string) (*CollectionRow, error) {
	// The collection-or-sections rollup joins an explicit scope CTE instead of
	// an OR over a subquery: the equi-join reaches save through its
	// collection_uri index rather than seq-scanning per call.
	query := `
		WITH scope AS (
			SELECT $1::text AS curi
			UNION ALL
			SELECT ch.uri FROM collection ch WHERE ch.parent_uri = $1
		)
		SELECT
			c.uri,
			c.cid,
			c.name,
			COALESCE(c.description, ''),
			COALESCE(c.parent_uri, ''),
			c.created_at,
			(SELECT count(*) FROM save s JOIN scope sc ON sc.curi = s.collection_uri)::int AS save_count,
			ARRAY(
				SELECT s2.uri || ',' || s2.pds_blob_cid
				FROM save s2
				JOIN scope sc ON sc.curi = s2.collection_uri
				WHERE s2.content_nsid = 'is.currents.content.image'
				  AND s2.pds_blob_cid <> ''
				  AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s2.pds_blob_cid AND b.harm_state = 'blocked')
				ORDER BY (s2.collection_uri = c.uri) DESC, s2.quality_score DESC NULLS LAST, s2.uri ASC
				LIMIT 4
			) AS preview_blobs, c.cover_saves,
			(SELECT COUNT(*) FROM favourite_collection WHERE collection_uri = c.uri)::int AS favourite_count,
			fc.uri AS favourite_uri
		FROM collection c
		LEFT JOIN favourite_collection fc
			ON fc.collection_uri = c.uri AND fc.viewer_did = NULLIF($2, '')
		WHERE c.uri = $1
		  AND c.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $2)
		  AND c.cid IS NOT NULL
	`
	var row CollectionRow
	err := m.pool.QueryRow(ctx, query, collectionURI, viewerDID).
		Scan(&row.URI, &row.CID, &row.Name, &row.Description, &row.ParentURI, &row.CreatedAt, &row.SaveCount, &row.PreviewBlobs, &row.CoverSaves, &row.FavouriteCount, &row.FavouriteURI)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

type SaveRow struct {
	feedGroup          string // Never exposed in XRPC. Distinct search pools may choose different CIDs in one group.
	feedSource         string // Internal only, assigned by the feed mixer.
	URI                string
	BlobCID            string
	AuthorDID          string
	ContentNSID        string
	Text               string
	OriginURL          string
	OriginAtprotoURI   string
	OriginAtprotoCID   string
	AttributionURL     string
	AttributionLicense string
	AttributionCredit  string
	ResaveOfURI        string
	ResaveOfCID        string // record CID of the referenced save; empty until backfilled
	CreatedAt          *time.Time
	ViewerSaves        json.RawMessage // null when unauthenticated; [{collectionUri,saveUri},...] when authenticated
	ViewerAttribution  json.RawMessage // null when unauthenticated or viewer has no saves of this blob
	Width              *int
	Height             *int
	DominantColors     json.RawMessage // nil when visual identity not yet resolved
	AltText            string
	MimeType           string // blob mime type from the record, e.g. "image/gif"; "" when unknown
}

func (m *PgStore) GetSavesByURIs(ctx context.Context, saveURIs []string, viewerDID string) ([]SaveRow, error) {
	query := `
		SELECT
			s.uri,
			s.pds_blob_cid,
			s.author_did,
			s.content_nsid,
			COALESCE(s.text, ''),
			COALESCE(s.origin_url, ''),
			COALESCE(s.attribution_url, ''),
			COALESCE(s.attribution_license, ''),
			COALESCE(s.attribution_credit, ''),
			COALESCE(s.resave_of_uri, ''),
			COALESCE(s.resave_of_cid, ''),
			COALESCE(s.origin_atproto_uri, ''),
			COALESCE(s.origin_atproto_cid, ''),
			s.created_at,
			CASE WHEN $2 != '' AND s.content_nsid = 'is.currents.content.image' AND s.pds_blob_cid <> '' THEN (
				SELECT json_agg(json_build_object('collectionUri', rv.collection_uri, 'saveUri', rv.uri))
				FROM save rv WHERE rv.author_did = $2 AND rv.pds_blob_cid = s.pds_blob_cid
			) END AS viewer_saves,
			CASE WHEN $2 != '' AND s.content_nsid = 'is.currents.content.image' AND s.pds_blob_cid <> '' THEN (
				SELECT json_build_object(
					'url', COALESCE(rv.attribution_url, ''),
					'license', COALESCE(rv.attribution_license, ''),
					'credit', COALESCE(rv.attribution_credit, '')
				)
				FROM save rv
				WHERE rv.author_did = $2 AND rv.pds_blob_cid = s.pds_blob_cid
				  AND (COALESCE(rv.attribution_url, '') <> ''
				       OR COALESCE(rv.attribution_license, '') <> ''
				       OR COALESCE(rv.attribution_credit, '') <> '')
				ORDER BY rv.created_at DESC NULLS LAST
				LIMIT 1
			) END AS viewer_attribution,
			s.width,
			s.height,
			s.dominant_colors,
			COALESCE(s.alt_text, ''),
			COALESCE(s.mime_type, '')
		FROM save s
		WHERE s.uri = ANY($1)
		  AND s.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $2)
		  AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s.pds_blob_cid AND b.harm_state = 'blocked')
	`
	rows, err := m.pool.Query(ctx, query, saveURIs, viewerDID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []SaveRow
	for rows.Next() {
		var row SaveRow
		if err := rows.Scan(&row.URI, &row.BlobCID, &row.AuthorDID, &row.ContentNSID, &row.Text, &row.OriginURL, &row.AttributionURL, &row.AttributionLicense, &row.AttributionCredit, &row.ResaveOfURI, &row.ResaveOfCID, &row.OriginAtprotoURI, &row.OriginAtprotoCID, &row.CreatedAt, &row.ViewerSaves, &row.ViewerAttribution, &row.Width, &row.Height, &row.DominantColors, &row.AltText, &row.MimeType); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

// GetAltByBlobCID returns the most recent non-empty alt text saved for the exact
// blob CID, or "" if none exists. Powers alt-text suggestions on re-upload.
func (m *PgStore) GetAltByBlobCID(ctx context.Context, blobCID string) (string, error) {
	var alt string
	err := m.pool.QueryRow(ctx, `
		SELECT alt_text FROM save
		WHERE pds_blob_cid = $1 AND COALESCE(alt_text, '') <> ''
		ORDER BY created_at DESC NULLS LAST
		LIMIT 1
	`, blobCID).Scan(&alt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	return alt, nil
}

func (m *PgStore) GetSaveRkeysByAuthorAndBlob(ctx context.Context, authorDID, blobCID string) ([]string, error) {
	rows, err := m.pool.Query(ctx,
		`SELECT uri FROM save WHERE author_did = $1 AND pds_blob_cid = $2`,
		authorDID, blobCID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rkeys []string
	for rows.Next() {
		var uri string
		if err := rows.Scan(&uri); err != nil {
			return nil, err
		}
		if i := strings.LastIndex(uri, "/"); i >= 0 && i < len(uri)-1 {
			rkeys = append(rkeys, uri[i+1:])
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return rkeys, nil
}

func (m *PgStore) GetSavesPage(ctx context.Context, collectionURI, viewerDID string, limit int, cursor string) ([]SaveRow, string, error) {
	var args []any
	args = append(args, collectionURI)
	args = append(args, limit)
	args = append(args, viewerDID)

	cursorClause := ""
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err == nil {
			parts := strings.SplitN(string(raw), "|", 2)
			if len(parts) == 2 {
				ts, err := time.Parse(time.RFC3339Nano, parts[0])
				if err == nil {
					args = append(args, ts.UTC(), parts[1])
					cursorClause = fmt.Sprintf(" AND (s.created_at < $%d OR (s.created_at = $%d AND s.uri > $%d))", len(args)-1, len(args)-1, len(args))
				}
			}
		}
	}

	query := fmt.Sprintf(`
		SELECT
			s.uri,
			s.pds_blob_cid,
			s.author_did,
			s.content_nsid,
			COALESCE(s.text, ''),
			COALESCE(s.origin_url, ''),
			COALESCE(s.attribution_url, ''),
			COALESCE(s.attribution_license, ''),
			COALESCE(s.attribution_credit, ''),
			COALESCE(s.resave_of_uri, ''),
			COALESCE(s.resave_of_cid, ''),
			COALESCE(s.origin_atproto_uri, ''),
			COALESCE(s.origin_atproto_cid, ''),
			s.created_at,
			CASE WHEN $3 != '' AND s.content_nsid = 'is.currents.content.image' AND s.pds_blob_cid <> '' THEN (
				SELECT json_agg(json_build_object('collectionUri', rv.collection_uri, 'saveUri', rv.uri))
				FROM save rv WHERE rv.author_did = $3 AND rv.pds_blob_cid = s.pds_blob_cid
			) END AS viewer_saves,
			CASE WHEN $3 != '' AND s.content_nsid = 'is.currents.content.image' AND s.pds_blob_cid <> '' THEN (
				SELECT json_build_object(
					'url', COALESCE(rv.attribution_url, ''),
					'license', COALESCE(rv.attribution_license, ''),
					'credit', COALESCE(rv.attribution_credit, '')
				)
				FROM save rv
				WHERE rv.author_did = $3 AND rv.pds_blob_cid = s.pds_blob_cid
				  AND (COALESCE(rv.attribution_url, '') <> ''
				       OR COALESCE(rv.attribution_license, '') <> ''
				       OR COALESCE(rv.attribution_credit, '') <> '')
				ORDER BY rv.created_at DESC NULLS LAST
				LIMIT 1
			) END AS viewer_attribution,
			s.width,
			s.height,
			s.dominant_colors,
			COALESCE(s.alt_text, ''),
			COALESCE(s.mime_type, '')
		FROM save s
		WHERE s.collection_uri = $1
		  AND s.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $3)
		  AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s.pds_blob_cid AND b.harm_state = 'blocked')
		  %s
		ORDER BY s.created_at DESC NULLS LAST, s.uri ASC
		LIMIT $2
	`, cursorClause)

	rows, err := m.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	var result []SaveRow
	for rows.Next() {
		var row SaveRow
		if err := rows.Scan(&row.URI, &row.BlobCID, &row.AuthorDID, &row.ContentNSID, &row.Text, &row.OriginURL, &row.AttributionURL, &row.AttributionLicense, &row.AttributionCredit, &row.ResaveOfURI, &row.ResaveOfCID, &row.OriginAtprotoURI, &row.OriginAtprotoCID, &row.CreatedAt, &row.ViewerSaves, &row.ViewerAttribution, &row.Width, &row.Height, &row.DominantColors, &row.AltText, &row.MimeType); err != nil {
			return nil, "", err
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	var nextCursor string
	if len(result) == limit {
		last := result[len(result)-1]
		ts := ""
		if last.CreatedAt != nil {
			ts = last.CreatedAt.UTC().Format(time.RFC3339Nano)
		}
		nextCursor = base64.RawURLEncoding.EncodeToString([]byte(ts + "|" + last.URI))
	}
	return result, nextCursor, nil
}

// GetUnsortedSavesPage returns an actor's saves that belong to no collection
// (collection_uri = ”), newest first. Mirrors GetSavesPage but scopes by author
// instead of collection. Blocked blobs are excluded.
func (m *PgStore) GetUnsortedSavesPage(ctx context.Context, authorDID, viewerDID string, limit int, cursor string) ([]SaveRow, string, error) {
	args := []any{authorDID, limit, viewerDID}

	cursorClause := ""
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err == nil {
			parts := strings.SplitN(string(raw), "|", 2)
			if len(parts) == 2 {
				ts, err := time.Parse(time.RFC3339Nano, parts[0])
				if err == nil {
					args = append(args, ts.UTC(), parts[1])
					cursorClause = fmt.Sprintf(" AND (s.created_at < $%d OR (s.created_at = $%d AND s.uri > $%d))", len(args)-1, len(args)-1, len(args))
				}
			}
		}
	}

	query := fmt.Sprintf(`
		SELECT
			s.uri,
			s.pds_blob_cid,
			s.author_did,
			s.content_nsid,
			COALESCE(s.text, ''),
			COALESCE(s.origin_url, ''),
			COALESCE(s.attribution_url, ''),
			COALESCE(s.attribution_license, ''),
			COALESCE(s.attribution_credit, ''),
			COALESCE(s.resave_of_uri, ''),
			COALESCE(s.resave_of_cid, ''),
			COALESCE(s.origin_atproto_uri, ''),
			COALESCE(s.origin_atproto_cid, ''),
			s.created_at,
			CASE WHEN $3 != '' AND s.content_nsid = 'is.currents.content.image' AND s.pds_blob_cid <> '' THEN (
				SELECT json_agg(json_build_object('collectionUri', rv.collection_uri, 'saveUri', rv.uri))
				FROM save rv WHERE rv.author_did = $3 AND rv.pds_blob_cid = s.pds_blob_cid
			) END AS viewer_saves,
			CASE WHEN $3 != '' AND s.content_nsid = 'is.currents.content.image' AND s.pds_blob_cid <> '' THEN (
				SELECT json_build_object(
					'url', COALESCE(rv.attribution_url, ''),
					'license', COALESCE(rv.attribution_license, ''),
					'credit', COALESCE(rv.attribution_credit, '')
				)
				FROM save rv
				WHERE rv.author_did = $3 AND rv.pds_blob_cid = s.pds_blob_cid
				  AND (COALESCE(rv.attribution_url, '') <> ''
				       OR COALESCE(rv.attribution_license, '') <> ''
				       OR COALESCE(rv.attribution_credit, '') <> '')
				ORDER BY rv.created_at DESC NULLS LAST
				LIMIT 1
			) END AS viewer_attribution,
			s.width,
			s.height,
			s.dominant_colors,
			COALESCE(s.alt_text, ''),
			COALESCE(s.mime_type, '')
		FROM save s
		WHERE s.author_did = $1
		  AND s.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $3)
		  AND s.collection_uri = ''
		  AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s.pds_blob_cid AND b.harm_state = 'blocked')
		  %s
		ORDER BY s.created_at DESC NULLS LAST, s.uri ASC
		LIMIT $2
	`, cursorClause)

	rows, err := m.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	var result []SaveRow
	for rows.Next() {
		var row SaveRow
		if err := rows.Scan(&row.URI, &row.BlobCID, &row.AuthorDID, &row.ContentNSID, &row.Text, &row.OriginURL, &row.AttributionURL, &row.AttributionLicense, &row.AttributionCredit, &row.ResaveOfURI, &row.ResaveOfCID, &row.OriginAtprotoURI, &row.OriginAtprotoCID, &row.CreatedAt, &row.ViewerSaves, &row.ViewerAttribution, &row.Width, &row.Height, &row.DominantColors, &row.AltText, &row.MimeType); err != nil {
			return nil, "", err
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	var nextCursor string
	if len(result) == limit {
		last := result[len(result)-1]
		ts := ""
		if last.CreatedAt != nil {
			ts = last.CreatedAt.UTC().Format(time.RFC3339Nano)
		}
		nextCursor = base64.RawURLEncoding.EncodeToString([]byte(ts + "|" + last.URI))
	}
	return result, nextCursor, nil
}

// GetLibrarySavesPage lists all of the author's saved images across every collection
// (and unsorted), deduplicated by blob CID so an image saved in multiple collections
// appears once (its most recent save). Ordered by created_at desc; keyset pagination.
func (m *PgStore) GetLibrarySavesPage(ctx context.Context, authorDID, viewerDID string, limit int, cursor string) ([]SaveRow, string, error) {
	args := []any{authorDID, limit, viewerDID}

	cursorClause := ""
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err == nil {
			parts := strings.SplitN(string(raw), "|", 2)
			if len(parts) == 2 {
				ts, err := time.Parse(time.RFC3339Nano, parts[0])
				if err == nil {
					args = append(args, ts.UTC(), parts[1])
					cursorClause = fmt.Sprintf(" AND (d.created_at < $%d OR (d.created_at = $%d AND d.uri > $%d))", len(args)-1, len(args)-1, len(args))
				}
			}
		}
	}

	// Dedup + paginate on lean columns first (`page`), then compute the heavy per-row
	// viewer JSON only for that page — otherwise the JSON subqueries run for every
	// distinct image in the library on each request.
	query := fmt.Sprintf(`
		WITH page AS (
			SELECT d.uri, d.created_at
			FROM (
				SELECT DISTINCT ON (s.pds_blob_cid) s.uri, s.created_at
				FROM save s
				WHERE s.author_did = $1
				  AND s.content_nsid = 'is.currents.content.image'
				  AND s.pds_blob_cid <> ''
				  AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s.pds_blob_cid AND b.harm_state = 'blocked')
				ORDER BY s.pds_blob_cid, s.created_at DESC NULLS LAST, s.uri
			) d
			WHERE TRUE %s
			ORDER BY d.created_at DESC NULLS LAST, d.uri ASC
			LIMIT $2
		)
		SELECT
			s.uri,
			s.pds_blob_cid,
			s.author_did,
			s.content_nsid,
			COALESCE(s.text, ''),
			COALESCE(s.origin_url, ''),
			COALESCE(s.attribution_url, ''),
			COALESCE(s.attribution_license, ''),
			COALESCE(s.attribution_credit, ''),
			COALESCE(s.resave_of_uri, ''),
			COALESCE(s.resave_of_cid, ''),
			COALESCE(s.origin_atproto_uri, ''),
			COALESCE(s.origin_atproto_cid, ''),
			s.created_at,
			CASE WHEN $3 != '' AND s.content_nsid = 'is.currents.content.image' AND s.pds_blob_cid <> '' THEN (
				SELECT json_agg(json_build_object('collectionUri', rv.collection_uri, 'saveUri', rv.uri))
				FROM save rv WHERE rv.author_did = $3 AND rv.pds_blob_cid = s.pds_blob_cid
			) END AS viewer_saves,
			CASE WHEN $3 != '' AND s.content_nsid = 'is.currents.content.image' AND s.pds_blob_cid <> '' THEN (
				SELECT json_build_object(
					'url', COALESCE(rv.attribution_url, ''),
					'license', COALESCE(rv.attribution_license, ''),
					'credit', COALESCE(rv.attribution_credit, '')
				)
				FROM save rv
				WHERE rv.author_did = $3 AND rv.pds_blob_cid = s.pds_blob_cid
				  AND (COALESCE(rv.attribution_url, '') <> ''
				       OR COALESCE(rv.attribution_license, '') <> ''
				       OR COALESCE(rv.attribution_credit, '') <> '')
				ORDER BY rv.created_at DESC NULLS LAST
				LIMIT 1
			) END AS viewer_attribution,
			s.width,
			s.height,
			s.dominant_colors,
			COALESCE(s.alt_text, ''),
			COALESCE(s.mime_type, '')
		FROM save s
		JOIN page p ON p.uri = s.uri
		ORDER BY s.created_at DESC NULLS LAST, s.uri ASC
	`, cursorClause)

	rows, err := m.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	var result []SaveRow
	for rows.Next() {
		var row SaveRow
		if err := rows.Scan(&row.URI, &row.BlobCID, &row.AuthorDID, &row.ContentNSID, &row.Text, &row.OriginURL, &row.AttributionURL, &row.AttributionLicense, &row.AttributionCredit, &row.ResaveOfURI, &row.ResaveOfCID, &row.OriginAtprotoURI, &row.OriginAtprotoCID, &row.CreatedAt, &row.ViewerSaves, &row.ViewerAttribution, &row.Width, &row.Height, &row.DominantColors, &row.AltText, &row.MimeType); err != nil {
			return nil, "", err
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	var nextCursor string
	if len(result) == limit {
		last := result[len(result)-1]
		ts := ""
		if last.CreatedAt != nil {
			ts = last.CreatedAt.UTC().Format(time.RFC3339Nano)
		}
		nextCursor = base64.RawURLEncoding.EncodeToString([]byte(ts + "|" + last.URI))
	}
	return result, nextCursor, nil
}

type UpsertSaveParams struct {
	URI                string
	RecordCID          string
	AuthorDID          string
	CollectionURI      string
	PdsBlobCID         string
	ContentNSID        string
	Text               string
	OriginURL          string
	OriginAtprotoURI   string
	OriginAtprotoCID   string
	AttributionURL     string
	AttributionLicense string
	AttributionCredit  string
	ResaveOfURI        string
	ResaveOfCID        string
	CreatedAt          *time.Time
	VisualIdentityID   *string
	QualityScore       *float32
	Width              *int
	Height             *int
	DominantColors     json.RawMessage
	AltText            string
	MimeType           string
}

func (m *PgStore) UpsertSave(ctx context.Context, p UpsertSaveParams) error {
	_, err := m.pool.Exec(ctx, `
		INSERT INTO save (uri, author_did, collection_uri, pds_blob_cid, content_nsid, text, origin_url, attribution_url, attribution_license, attribution_credit, resave_of_uri, resave_of_cid, created_at, visual_identity_id, quality_score, width, height, dominant_colors, alt_text, mime_type, origin_atproto_uri, origin_atproto_cid, record_cid)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23)
		ON CONFLICT (uri) DO UPDATE
			SET collection_uri      = EXCLUDED.collection_uri,
			    record_cid          = EXCLUDED.record_cid,
			    pds_blob_cid        = EXCLUDED.pds_blob_cid,
			    content_nsid       = EXCLUDED.content_nsid,
			    text                = EXCLUDED.text,
			    origin_url          = EXCLUDED.origin_url,
			    origin_atproto_uri  = EXCLUDED.origin_atproto_uri,
			    origin_atproto_cid  = EXCLUDED.origin_atproto_cid,
			    attribution_url     = EXCLUDED.attribution_url,
			    attribution_license = EXCLUDED.attribution_license,
			    attribution_credit  = EXCLUDED.attribution_credit,
			    resave_of_uri       = EXCLUDED.resave_of_uri,
			    resave_of_cid       = EXCLUDED.resave_of_cid,
			    visual_identity_id  = EXCLUDED.visual_identity_id,
			    quality_score       = EXCLUDED.quality_score,
			    width               = EXCLUDED.width,
			    height              = EXCLUDED.height,
			    dominant_colors     = EXCLUDED.dominant_colors,
			    alt_text            = EXCLUDED.alt_text,
			    mime_type           = EXCLUDED.mime_type
	`, p.URI, p.AuthorDID, p.CollectionURI, p.PdsBlobCID, p.ContentNSID, p.Text, p.OriginURL, p.AttributionURL, p.AttributionLicense, p.AttributionCredit, p.ResaveOfURI, p.ResaveOfCID, p.CreatedAt, p.VisualIdentityID, p.QualityScore, p.Width, p.Height, []byte(p.DominantColors), p.AltText, p.MimeType, p.OriginAtprotoURI, p.OriginAtprotoCID, nullableString(p.RecordCID))
	return err
}

// EarliestSaveCreatedAt returns the earliest created_at among an author's own
// saves of a blob, or nil if they have none. A resave of an image the viewer
// already has inherits this original time instead of stamping "now", so copying
// or moving between collections keeps the item's position on time-sorted views
// instead of reordering it to the top.
func (m *PgStore) EarliestSaveCreatedAt(ctx context.Context, authorDID, blobCID string) (*time.Time, error) {
	var t *time.Time
	err := m.pool.QueryRow(ctx,
		`SELECT MIN(created_at) FROM save WHERE author_did = $1 AND pds_blob_cid = $2`,
		authorDID, blobCID,
	).Scan(&t)
	if err != nil {
		return nil, err
	}
	return t, nil
}

// ViewerBlobSaveURI returns the URI of one of the viewer's existing saves that
// holds the given blob CID (empty string if none). Used to resave an image the
// viewer already has without re-uploading the blob: the PDS already stores it
// for this repo, so a new record can reference the same blob ref directly.
func (m *PgStore) ViewerBlobSaveURI(ctx context.Context, authorDID, blobCID string) (string, error) {
	var uri string
	err := m.pool.QueryRow(ctx,
		`SELECT uri FROM save WHERE author_did = $1 AND pds_blob_cid = $2 LIMIT 1`,
		authorDID, blobCID,
	).Scan(&uri)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return uri, nil
}

// DeleteSave deletes a save and re-elects the canonical blob for its visual identity if needed.
func (m *PgStore) DeleteSave(ctx context.Context, uri string) error {
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// Fetch the save's VI link and blob info before deleting.
	var viID *string
	var authorDID, pdsBlobCID string
	err = tx.QueryRow(ctx,
		`SELECT visual_identity_id, author_did, pds_blob_cid FROM save WHERE uri = $1`,
		uri,
	).Scan(&viID, &authorDID, &pdsBlobCID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return tx.Commit(ctx) // already gone
		}
		return err
	}

	// Delete the save (trigger decrements save_count).
	if _, err := tx.Exec(ctx, `DELETE FROM save WHERE uri = $1`, uri); err != nil {
		return err
	}

	if viID != nil {
		// Check if deleted save was the current canonical.
		var canonicalCID *string
		if err := tx.QueryRow(ctx,
			`SELECT canonical_blob_cid FROM visual_identity WHERE id = $1`,
			*viID,
		).Scan(&canonicalCID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		if canonicalCID != nil && *canonicalCID == pdsBlobCID {
			// Re-elect: find the best remaining save.
			var newDID, newCID, newURI *string
			_ = tx.QueryRow(ctx, `
				SELECT author_did, pds_blob_cid, uri FROM save
				WHERE visual_identity_id = $1
				ORDER BY (COALESCE(alt_text, '') <> '') DESC, quality_score DESC NULLS LAST
				LIMIT 1
			`, *viID).Scan(&newDID, &newCID, &newURI)

			if _, err := tx.Exec(ctx, `
				UPDATE visual_identity
				SET canonical_blob_did = $2, canonical_blob_cid = $3, canonical_save_uri = $4
				WHERE id = $1
			`, *viID, newDID, newCID, newURI); err != nil {
				return err
			}
		}
	}

	return tx.Commit(ctx)
}

// ── Visual identity methods ───────────────────────────────────────────────────

// GetSaveViIDAndQuality returns the visual_identity_id, quality_score, and image metadata of a save by URI.
func (m *PgStore) GetSaveViIDAndQuality(ctx context.Context, uri string) (*string, *float32, *int, *int, json.RawMessage, error) {
	var viID *string
	var qs *float32
	var width, height *int
	var colors json.RawMessage
	err := m.pool.QueryRow(ctx,
		`SELECT visual_identity_id, quality_score, width, height, dominant_colors FROM save WHERE uri = $1`,
		uri,
	).Scan(&viID, &qs, &width, &height, &colors)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	return viID, qs, width, height, colors, nil
}

// GetViIDAndQualityByCID returns the visual_identity_id, quality_score, and image metadata of any save
// sharing the given blob CID (same CID = same image = same dimensions/colors).
func (m *PgStore) GetViIDAndQualityByCID(ctx context.Context, pdsBlobCID string) (*string, *float32, *int, *int, json.RawMessage, error) {
	var viID *string
	var qs *float32
	var width, height *int
	var colors json.RawMessage
	err := m.pool.QueryRow(ctx, `
		SELECT visual_identity_id, quality_score, width, height, dominant_colors FROM save
		WHERE pds_blob_cid = $1 AND visual_identity_id IS NOT NULL
		LIMIT 1
	`, pdsBlobCID).Scan(&viID, &qs, &width, &height, &colors)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	return viID, qs, width, height, colors, nil
}

// FindNearestVI finds the nearest visual identity by cosine distance.
// Returns nil if no VI is within the given threshold distance.
func (m *PgStore) FindNearestVI(ctx context.Context, embedding []float32, threshold float32) (*string, error) {
	vec := pgvector.NewVector(embedding)
	var id string
	var dist float32
	err := m.pool.QueryRow(ctx, `
		SELECT id, embedding <=> $1 AS dist
		FROM visual_identity
		WHERE embedding IS NOT NULL
		ORDER BY embedding <=> $1
		LIMIT 1
	`, vec).Scan(&id, &dist)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if dist > threshold {
		return nil, nil
	}
	return &id, nil
}

// CreateVI inserts a new visual_identity row and returns its UUID.
// canonical_save_uri is set separately via SetVICanonicalSave after the save is upserted.
// umapEmbedding may be nil when the inference server has no UMAP model loaded;
// junkScore may be nil when no feed junk head is loaded.
func (m *PgStore) CreateVI(ctx context.Context, blobDID, blobCID string, embedding []float32, umapEmbedding []float32, junkScore *float32) (string, error) {
	return createVI(ctx, m.pool, blobDID, blobCID, embedding, umapEmbedding, junkScore)
}

type viQueryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func createVI(ctx context.Context, db viQueryer, blobDID, blobCID string, embedding, umapEmbedding []float32, junkScore *float32) (string, error) {
	var id string
	var umapVec interface{}
	if len(umapEmbedding) > 0 {
		umapVec = pgvector.NewVector(umapEmbedding)
	}
	err := db.QueryRow(ctx, `
		INSERT INTO visual_identity (canonical_blob_did, canonical_blob_cid, embedding, umap_embedding, junk_score)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id
	`, blobDID, blobCID, pgvector.NewVector(embedding), umapVec, junkScore).Scan(&id)
	return id, err
}

// SetVIJunkScoreIfNull fills junk_score on an existing visual identity when a
// resave's fresh inference pass produced one and the identity predates the
// junk head. Never overwrites an existing score — embeddings of the same
// identity are near-identical, so re-scoring is noise.
func (m *PgStore) SetVIJunkScoreIfNull(ctx context.Context, viID string, score float32) error {
	_, err := m.pool.Exec(ctx,
		`UPDATE visual_identity SET junk_score = $2 WHERE id = $1 AND junk_score IS NULL`,
		viID, score)
	return err
}

// SetVIJunkScore sets junk_score unconditionally — used by the backfill.
func (m *PgStore) SetVIJunkScore(ctx context.Context, viID string, score float32) error {
	_, err := m.pool.Exec(ctx,
		`UPDATE visual_identity SET junk_score = $2 WHERE id = $1`,
		viID, score)
	return err
}

// VIJunkBackfill identifies a visual identity lacking a junk score, paired
// with its stored embedding so the score comes from /classify/junk/embeddings
// — no blob refetch, no backbone pass.
type VIJunkBackfill struct {
	ID        string
	Embedding []float32
}

func (m *PgStore) CountVIsMissingJunkScore(ctx context.Context) (int64, error) {
	var n int64
	err := m.pool.QueryRow(ctx, `
		SELECT count(*) FROM visual_identity
		WHERE embedding IS NOT NULL AND junk_score IS NULL
	`).Scan(&n)
	return n, err
}

// ListVIsMissingJunkScoreBatch pages through visual identities without a junk
// score. The keyset cursor (afterID) keeps a single run terminating even when
// some rows persistently fail to write; scored VIs drop out of the pool, so a
// rerun retries only past failures.
func (m *PgStore) ListVIsMissingJunkScoreBatch(ctx context.Context, afterID string, n int) ([]VIJunkBackfill, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT vi.id, vi.embedding
		FROM visual_identity vi
		WHERE vi.id::text > $1
		  AND vi.embedding IS NOT NULL
		  AND vi.junk_score IS NULL
		ORDER BY vi.id::text
		LIMIT $2
	`, afterID, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var batch []VIJunkBackfill
	for rows.Next() {
		var vi VIJunkBackfill
		var vec pgvector.Vector
		if err := rows.Scan(&vi.ID, &vec); err != nil {
			return nil, err
		}
		vi.Embedding = vec.Slice()
		batch = append(batch, vi)
	}
	return batch, rows.Err()
}

// SetVICanonicalSave sets canonical_save_uri on a visual_identity row.
// Called after UpsertSave for newly created VIs.
func (m *PgStore) SetVICanonicalSave(ctx context.Context, viID, saveURI string) error {
	_, err := m.pool.Exec(ctx, `
		UPDATE visual_identity SET canonical_save_uri = $2 WHERE id = $1
	`, viID, saveURI)
	return err
}

// MaybePromoteCanonical updates the canonical blob (and canonical save) of a VI if the new quality score is strictly better.
func (m *PgStore) MaybePromoteCanonical(ctx context.Context, viID, blobDID, blobCID, saveURI string, score float32) error {
	// Fetch current canonical's quality score.
	var currentScore *float32
	_ = m.pool.QueryRow(ctx, `
		SELECT quality_score FROM save
		WHERE visual_identity_id = $1 AND pds_blob_cid = (
			SELECT canonical_blob_cid FROM visual_identity WHERE id = $1
		)
		ORDER BY quality_score DESC NULLS LAST
		LIMIT 1
	`, viID).Scan(&currentScore)

	if currentScore != nil && *currentScore >= score {
		return nil
	}

	_, err := m.pool.Exec(ctx, `
		UPDATE visual_identity
		SET canonical_blob_did = $2, canonical_blob_cid = $3, canonical_save_uri = $4
		WHERE id = $1
	`, viID, blobDID, blobCID, saveURI)
	return err
}

// MaybePromoteCanonicalForAlt promotes the given save to canonical for its VI when the
// current canonical has no alt text. Callers invoke this only for saves that carry alt
// text, so a no-alt canonical (which would render inaccessible in search/feed/related)
// is replaced by an accessible one. Guarding on an empty current alt keeps it monotonic:
// a canonical that already has alt is never displaced, avoiding churn between savers.
func (m *PgStore) MaybePromoteCanonicalForAlt(ctx context.Context, viID, blobDID, blobCID, saveURI string) error {
	_, err := m.pool.Exec(ctx, `
		UPDATE visual_identity vi
		SET canonical_blob_did = $2, canonical_blob_cid = $3, canonical_save_uri = $4
		WHERE vi.id = $1
		  AND COALESCE((SELECT alt_text FROM save WHERE uri = vi.canonical_save_uri), '') = ''
	`, viID, blobDID, blobCID, saveURI)
	return err
}

func (m *PgStore) ListBlobSourceCandidates(ctx context.Context, pdsBlobCID string) ([]BlobSourceCandidate, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT DISTINCT ON (author_did) uri, author_did
		FROM save
		WHERE pds_blob_cid = $1
		ORDER BY author_did, created_at ASC NULLS LAST, uri ASC
	`, pdsBlobCID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []BlobSourceCandidate
	for rows.Next() {
		var candidate BlobSourceCandidate
		if err := rows.Scan(&candidate.URI, &candidate.AuthorDID); err != nil {
			return nil, err
		}
		result = append(result, candidate)
	}
	return result, rows.Err()
}

func (m *PgStore) ListCollectionsByBlobCID(ctx context.Context, pdsBlobCID string) ([]string, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT DISTINCT collection_uri
		FROM save
		WHERE pds_blob_cid = $1
		ORDER BY collection_uri ASC
	`, pdsBlobCID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var collections []string
	for rows.Next() {
		var collectionURI string
		if err := rows.Scan(&collectionURI); err != nil {
			return nil, err
		}
		collections = append(collections, collectionURI)
	}
	return collections, rows.Err()
}

func (m *PgStore) ApplyBlobVisualIdentity(ctx context.Context, pdsBlobCID, viID string, qualityScore float32, width, height int, dominantColors json.RawMessage) error {
	_, err := m.pool.Exec(ctx, `
		UPDATE save
		SET visual_identity_id = $2,
			quality_score = $3,
			width = $4,
			height = $5,
			dominant_colors = $6
		WHERE pds_blob_cid = $1
	`, pdsBlobCID, viID, qualityScore, width, height, []byte(dominantColors))
	return err
}

// VIColorBackfill identifies a visual identity lacking color-index rows.
type VIColorBackfill struct {
	ID      string
	BlobDID string
	BlobCID string
}

func (m *PgStore) CountVIsMissingColors(ctx context.Context) (int64, error) {
	var n int64
	err := m.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM visual_identity vi
		WHERE vi.canonical_blob_cid IS NOT NULL
		  AND NOT EXISTS (SELECT 1 FROM visual_identity_color c WHERE c.visual_identity_id = vi.id)
	`).Scan(&n)
	return n, err
}

// ListVIsMissingColorsBatch pages through visual identities without color-index
// rows. The keyset cursor (afterID) keeps a single run terminating even when
// some blobs are permanently unreachable; the NOT EXISTS drops done VIs from
// the pool, so a rerun retries only past failures.
func (m *PgStore) ListVIsMissingColorsBatch(ctx context.Context, afterID string, n int) ([]VIColorBackfill, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT vi.id, vi.canonical_blob_did, vi.canonical_blob_cid
		FROM visual_identity vi
		WHERE vi.id::text > $1
		  AND vi.canonical_blob_cid IS NOT NULL
		  AND NOT EXISTS (SELECT 1 FROM visual_identity_color c WHERE c.visual_identity_id = vi.id)
		ORDER BY vi.id::text
		LIMIT $2
	`, afterID, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var batch []VIColorBackfill
	for rows.Next() {
		var vi VIColorBackfill
		if err := rows.Scan(&vi.ID, &vi.BlobDID, &vi.BlobCID); err != nil {
			return nil, err
		}
		batch = append(batch, vi)
	}
	return batch, rows.Err()
}

// SetVIColors replaces the color-index rows for a visual identity with the
// entries of a dominant_colors palette JSON. Delete+insert in one tx, so it
// is idempotent.
func (m *PgStore) SetVIColors(ctx context.Context, viID string, dominantColors json.RawMessage) error {
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if err := setVIColors(ctx, tx, viID, dominantColors); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func setVIColors(ctx context.Context, tx pgx.Tx, viID string, dominantColors json.RawMessage) error {
	var colors []dominantColor
	if err := json.Unmarshal(dominantColors, &colors); err != nil {
		return fmt.Errorf("parsing dominant colors: %w", err)
	}

	if _, err := tx.Exec(ctx, `DELETE FROM visual_identity_color WHERE visual_identity_id = $1`, viID); err != nil {
		return err
	}
	for i, color := range colors {
		lab, err := hexToLab(color.Hex)
		if err != nil {
			return fmt.Errorf("parsing dominant colors: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO visual_identity_color (visual_identity_id, rank, lab, fraction)
			VALUES ($1, $2, $3, $4)
		`, viID, i, pgvector.NewVector(lab[:]), float32(color.Fraction)); err != nil {
			return err
		}
	}
	return nil
}

// UpdateSaveDominantColorsByCID refreshes the stored palette on every save of a
// blob — used by the colors backfill so old saves pick up re-extracted palettes.
func (m *PgStore) UpdateSaveDominantColorsByCID(ctx context.Context, pdsBlobCID string, dominantColors json.RawMessage) error {
	_, err := m.pool.Exec(ctx, `
		UPDATE save SET dominant_colors = $2 WHERE pds_blob_cid = $1
	`, pdsBlobCID, []byte(dominantColors))
	return err
}

// SaveBlobMimeBackfill identifies a distinct image blob whose saves have no
// stored mime type yet.
type SaveBlobMimeBackfill struct {
	BlobDID string
	BlobCID string
}

func (m *PgStore) CountSaveBlobsMissingMimeType(ctx context.Context) (int64, error) {
	var n int64
	err := m.pool.QueryRow(ctx, `
		SELECT count(DISTINCT pds_blob_cid)
		FROM save
		WHERE mime_type IS NULL
		  AND content_nsid = 'is.currents.content.image'
		  AND pds_blob_cid <> ''
	`).Scan(&n)
	return n, err
}

// ListSaveBlobsMissingMimeTypeBatch pages through distinct image blobs whose
// saves have no mime type yet. The keyset cursor (afterCID) keeps a single run
// terminating even when some blobs are unreachable; setting mime_type drops a
// blob from the pool, so a rerun retries only past failures.
func (m *PgStore) ListSaveBlobsMissingMimeTypeBatch(ctx context.Context, afterCID string, n int) ([]SaveBlobMimeBackfill, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT DISTINCT ON (pds_blob_cid) pds_blob_cid, author_did
		FROM save
		WHERE mime_type IS NULL
		  AND content_nsid = 'is.currents.content.image'
		  AND pds_blob_cid <> ''
		  AND pds_blob_cid > $1
		ORDER BY pds_blob_cid, author_did
		LIMIT $2
	`, afterCID, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var batch []SaveBlobMimeBackfill
	for rows.Next() {
		var b SaveBlobMimeBackfill
		if err := rows.Scan(&b.BlobCID, &b.BlobDID); err != nil {
			return nil, err
		}
		batch = append(batch, b)
	}
	return batch, rows.Err()
}

// UpdateSaveMimeTypeByCID stamps the mime type on every save of a blob. Content
// addressing guarantees identical bytes across saves of the same CID, so one
// sniffed value is correct for all of them.
func (m *PgStore) UpdateSaveMimeTypeByCID(ctx context.Context, pdsBlobCID, mimeType string) error {
	_, err := m.pool.Exec(ctx, `
		UPDATE save SET mime_type = $2 WHERE pds_blob_cid = $1 AND mime_type IS NULL
	`, pdsBlobCID, mimeType)
	return err
}

func (m *PgStore) GetBackgroundMetrics(ctx context.Context) (BackgroundMetrics, error) {
	saveMetrics, err := m.getSaveBackfillMetrics(ctx)
	if err != nil {
		return BackgroundMetrics{}, err
	}
	return BackgroundMetrics{
		Saves: saveMetrics,
	}, nil
}

func (m *PgStore) ListMissingVisualIdentityBlobCIDs(ctx context.Context) ([]string, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT pds_blob_cid
		FROM save
		WHERE visual_identity_id IS NULL
		GROUP BY pds_blob_cid
		ORDER BY MIN(created_at) ASC NULLS FIRST, pds_blob_cid ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var blobCIDs []string
	for rows.Next() {
		var blobCID string
		if err := rows.Scan(&blobCID); err != nil {
			return nil, err
		}
		blobCIDs = append(blobCIDs, blobCID)
	}
	return blobCIDs, rows.Err()
}

func (m *PgStore) ListCollectionsMissingEmbedding(ctx context.Context) ([]string, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT DISTINCT c.uri
		FROM collection c
		WHERE c.canonical_embedding IS NULL
		  AND EXISTS (
			SELECT 1
			FROM save s
			JOIN visual_identity vi ON vi.id = s.visual_identity_id
			WHERE s.collection_uri = c.uri
			  AND vi.embedding IS NOT NULL
		  )
		ORDER BY c.uri ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var collectionURIs []string
	for rows.Next() {
		var collectionURI string
		if err := rows.Scan(&collectionURI); err != nil {
			return nil, err
		}
		collectionURIs = append(collectionURIs, collectionURI)
	}
	return collectionURIs, rows.Err()
}

func (m *PgStore) getSaveBackfillMetrics(ctx context.Context) (SaveBackfillMetrics, error) {
	var metrics SaveBackfillMetrics
	err := m.pool.QueryRow(ctx, `
		SELECT
			COUNT(*) AS missing_visual_identity_count,
			COUNT(DISTINCT s.pds_blob_cid) AS distinct_missing_blob_cid_count,
			MIN(s.created_at) AS oldest_missing_created_at,
			(
				SELECT COUNT(*)
				FROM collection c
				WHERE c.canonical_embedding IS NULL
				  AND EXISTS (
					SELECT 1
					FROM save s
					JOIN visual_identity vi ON vi.id = s.visual_identity_id
					WHERE s.collection_uri = c.uri
					  AND vi.embedding IS NOT NULL
				  )
			) AS collections_missing_embedding_count,
			COUNT(*) FILTER (WHERE f.blob_cid IS NULL),
			COUNT(*) FILTER (WHERE f.kind = 'failed'),
			COUNT(*) FILTER (WHERE f.kind = 'unsupported'),
			COUNT(*) FILTER (WHERE f.kind = 'invalid'),
			COUNT(*) FILTER (WHERE f.kind = 'source_unavailable'),
			MIN(s.created_at) FILTER (WHERE f.blob_cid IS NULL)
		FROM save s
		LEFT JOIN blob_enrichment_failure f ON f.blob_cid = s.pds_blob_cid
		WHERE s.visual_identity_id IS NULL
	`).Scan(
		&metrics.MissingVisualIdentityCount,
		&metrics.DistinctMissingBlobCIDCount,
		&metrics.OldestMissingCreatedAt,
		&metrics.CollectionsMissingEmbeddingCount,
		&metrics.PendingEnrichmentCount,
		&metrics.FailedEnrichmentCount,
		&metrics.UnsupportedMediaCount,
		&metrics.InvalidMediaCount,
		&metrics.UnavailableSourceCount,
		&metrics.OldestPendingCreatedAt,
	)
	return metrics, err
}

func searchSavesQueryLimit(limit int, excludeViewerSaves bool) int {
	queryLimit := limit + 1
	if excludeViewerSaves {
		queryLimit = max(queryLimit, limit*2)
	}
	return queryLimit
}

func searchSavesMaxScanTuples(offset, fetchLimit int) int {
	return max(20000, (offset+fetchLimit)*20)
}

func trimANNPage(rows []SaveRow, limit int) annSavePage {
	if len(rows) > limit {
		return annSavePage{Rows: rows[:limit], HasMore: true}
	}
	return annSavePage{Rows: rows}
}

func scanSaveRows(rows pgx.Rows) ([]SaveRow, error) {
	defer rows.Close()

	var result []SaveRow
	for rows.Next() {
		var row SaveRow
		if err := rows.Scan(&row.URI, &row.BlobCID, &row.AuthorDID, &row.ContentNSID, &row.Text, &row.OriginURL, &row.AttributionURL, &row.AttributionLicense, &row.AttributionCredit, &row.ResaveOfURI, &row.ResaveOfCID, &row.OriginAtprotoURI, &row.OriginAtprotoCID, &row.CreatedAt, &row.ViewerSaves, &row.ViewerAttribution, &row.Width, &row.Height, &row.DominantColors, &row.AltText, &row.MimeType, &row.feedGroup); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func (m *PgStore) setANNQueryOptions(ctx context.Context, tx pgx.Tx, offset, fetchLimit int, forceIndexScan bool) error {
	if _, err := tx.Exec(ctx, `SELECT set_config('hnsw.ef_search', $1, true)`, strconv.Itoa(searchSavesEFSearch(offset, fetchLimit))); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('hnsw.iterative_scan', 'strict_order', true)`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('hnsw.max_scan_tuples', $1, true)`, strconv.Itoa(searchSavesMaxScanTuples(offset, fetchLimit))); err != nil {
		return err
	}
	// A selective filter over the ANN scan (hybrid's color EXISTS) tips the
	// planner's cost estimate toward a seq scan + full sort, abandoning the HNSW
	// index. Disabling seq scans for the query forces the index scan back on; all
	// other tables in these queries are reached by their own indexes anyway.
	if forceIndexScan {
		if _, err := tx.Exec(ctx, `SELECT set_config('enable_seqscan', 'off', true)`); err != nil {
			return err
		}
	}
	return nil
}

func (m *PgStore) queryANNSavePage(ctx context.Context, query string, args []any, limit, fetchLimit, offset int, forceIndexScan bool) (annSavePage, error) {
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return annSavePage{}, err
	}
	defer tx.Rollback(ctx)

	if err := m.setANNQueryOptions(ctx, tx, offset, fetchLimit, forceIndexScan); err != nil {
		return annSavePage{}, err
	}

	return querySavePage(ctx, tx, query, args, limit)
}

func querySavePage(ctx context.Context, tx pgx.Tx, query string, args []any, limit int) (annSavePage, error) {
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return annSavePage{}, err
	}
	result, err := scanSaveRows(rows)
	if err != nil {
		return annSavePage{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return annSavePage{}, err
	}
	return trimANNPage(result, limit), nil
}

// annOrder matches the available cosine index. Keep pgx inputs as vector
// and cast in PostgreSQL so the same bindings work with either index.
func (m *PgStore) annOrder(source string) string {
	if m.hasHalfIndex {
		return "vi.embedding::halfvec(768) <=> " + source + "::vector::halfvec(768)"
	}
	return "vi.embedding <=> " + source
}

// SearchSavesByEmbedding returns saves whose visual identity is nearest to the given embedding,
// ordered by cosine distance. Offset-based pagination; pass offset=0 for the first page.
func (m *PgStore) SearchSavesByEmbedding(ctx context.Context, embedding []float32, viewerDID string, excludeViewerSaves bool, limit, offset int) ([]SaveRow, error) {
	page, err := m.searchSavesByEmbeddingPage(ctx, embedding, viewerDID, excludeViewerSaves, true, limit, limit, offset)
	if err != nil {
		return nil, err
	}
	return page.Rows, nil
}

// saveRowProjection is the shared SELECT list (order matches
// scanSaveRows / SaveRow) used by every save-search query. It references $3 as
// the viewer DID for the viewer_saves / viewer_attribution subqueries.
const saveRowProjection = `
	s.uri,
	s.pds_blob_cid,
	s.author_did,
	s.content_nsid,
	COALESCE(s.text, ''),
	COALESCE(s.origin_url, ''),
	COALESCE(s.attribution_url, ''),
	COALESCE(s.attribution_license, ''),
	COALESCE(s.attribution_credit, ''),
	COALESCE(s.resave_of_uri, ''),
	COALESCE(s.resave_of_cid, ''),
	COALESCE(s.origin_atproto_uri, ''),
	COALESCE(s.origin_atproto_cid, ''),
	s.created_at,
	CASE WHEN $3 != '' AND s.content_nsid = 'is.currents.content.image' AND s.pds_blob_cid <> '' THEN (
		SELECT json_agg(json_build_object('collectionUri', rv.collection_uri, 'saveUri', rv.uri))
		FROM save rv WHERE rv.author_did = $3 AND rv.pds_blob_cid = s.pds_blob_cid
	) END AS viewer_saves,
	CASE WHEN $3 != '' AND s.content_nsid = 'is.currents.content.image' AND s.pds_blob_cid <> '' THEN (
		SELECT json_build_object(
			'url', COALESCE(rv.attribution_url, ''),
			'license', COALESCE(rv.attribution_license, ''),
			'credit', COALESCE(rv.attribution_credit, '')
		)
		FROM save rv
		WHERE rv.author_did = $3 AND rv.pds_blob_cid = s.pds_blob_cid
		  AND (COALESCE(rv.attribution_url, '') <> ''
		       OR COALESCE(rv.attribution_license, '') <> ''
		       OR COALESCE(rv.attribution_credit, '') <> '')
		ORDER BY rv.created_at DESC NULLS LAST
		LIMIT 1
	) END AS viewer_attribution,
	s.width,
	s.height,
	s.dominant_colors,
	COALESCE(s.alt_text, ''),
	COALESCE(s.mime_type, ''), COALESCE(s.visual_identity_id::text,s.uri)`

func (m *PgStore) SearchSavesPageByEmbedding(ctx context.Context, embedding []float32, viewerDID string, excludeViewerSaves bool, limit, offset int) (annSavePage, error) {
	// Only plain discovery text opts in. Personalized feeds also query
	// embeddings, but use the indexed path below.
	if snapshot := m.imageCodes.Load(); m.imageSearch && snapshot != nil && len(embedding) == 768 {
		q := imageQuery{embedding: embedding, viewer: viewerDID, excludeSaved: excludeViewerSaves, text: snapshot}
		page, err := m.searchImages(ctx, q, limit, offset)
		if !errors.Is(err, errTextFallback) {
			return page, err
		}
	}
	return m.searchSavesByEmbeddingPage(ctx, embedding, viewerDID, excludeViewerSaves, false, limit, searchSavesQueryLimit(limit, excludeViewerSaves), offset)
}

func (m *PgStore) searchSavesByEmbeddingPage(ctx context.Context, embedding []float32, viewerDID string, excludeViewerSaves, excludeHidden bool, limit, fetchLimit, offset int) (annSavePage, error) {
	if m.imageSearch {
		return m.searchImages(ctx, imageQuery{viewer: viewerDID, embedding: embedding, excludeSaved: excludeViewerSaves, excludeHidden: excludeHidden}, limit, offset)
	}
	vec := pgvector.NewVector(embedding)
	applyExclude := excludeViewerSaves && viewerDID != ""
	excludeClause := ""
	if applyExclude {
		excludeClause = `AND NOT EXISTS (
			SELECT 1 FROM save v
			WHERE v.author_did = $3 AND v.pds_blob_cid = s.pds_blob_cid
		)`
	}
	if excludeHidden && viewerDID != "" {
		excludeClause += `
		AND NOT EXISTS (
			SELECT 1 FROM hidden_feed_image h
			WHERE h.viewer_did = $3 AND h.visual_identity_id = vi.id
		)`
	}
	query := `
		SELECT ` + saveRowProjection + `
		FROM visual_identity vi
		JOIN save s ON s.uri = visible_save_uri(vi.id, vi.canonical_save_uri, vi.canonical_blob_did, ARRAY(SELECT actor FROM blocked_pair WHERE viewer = $3), $5::text[])
		WHERE vi.embedding IS NOT NULL
		  AND s.author_did <> ALL($5)
		  AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s.pds_blob_cid AND b.harm_state = 'blocked')
		  ` + excludeClause + `
		ORDER BY ` + m.annOrder("$1") + `
		LIMIT $2 OFFSET $4
	`
	return m.queryANNSavePage(ctx, query, []any{vec, fetchLimit, viewerDID, offset, m.cfg.HiddenDIDs}, limit, fetchLimit, offset, false)
}

// SearchLibrarySavesPageByEmbedding searches the viewer's own saved images (or, when
// collectionURIs is non-empty, the saves within those specific collections) ranked by
// cosine distance to the query embedding. Offset-based pagination.
func (m *PgStore) SearchLibrarySavesPageByEmbedding(ctx context.Context, embedding []float32, viewerDID string, collectionURIs []string, limit, offset int) (annSavePage, error) {
	if m.imageSearch {
		return m.searchImages(ctx, imageQuery{viewer: viewerDID, embedding: embedding, library: true, collections: collectionURIs}, limit, offset)
	}
	vec := pgvector.NewVector(embedding)
	fetchLimit := limit + 1
	// Scope: specific collections (own or favourited) if given, else the whole library.
	scopeClause := "AND s.author_did = $3"
	args := []any{vec, fetchLimit, viewerDID, offset, m.cfg.HiddenDIDs}
	if len(collectionURIs) > 0 {
		scopeClause = "AND (s.collection_uri <> '' OR s.author_did = $3) AND s.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $3) AND s.collection_uri = ANY($6)"
		args = append(args, collectionURIs)
	}
	query := `
		SELECT ` + saveRowProjection + `
		FROM save s
		JOIN visual_identity vi ON vi.id = s.visual_identity_id
		WHERE vi.embedding IS NOT NULL
		  AND s.content_nsid = 'is.currents.content.image'
		  AND s.author_did <> ALL($5)
		  AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s.pds_blob_cid AND b.harm_state = 'blocked')
		  ` + scopeClause + `
		ORDER BY ` + m.annOrder("$1") + `
		LIMIT $2 OFFSET $4
	`
	return m.queryANNSavePage(ctx, query, args, limit, fetchLimit, offset, false)
}

const (
	colorCandidateLimit = 600  // color rows pulled from the ANN scan before per-image dedup
	colorMaxDeltaE      = 25.0 // ΔE76 beyond which a palette color is not a match
	colorCoverageWeight = 25.0 // ΔE advantage a full-coverage color earns over a tiny accent

	// Hybrid only: the matched color must cover at least this share of the
	// image, and sit this close in ΔE. Pure color search ranks by
	// ΔE − colorCoverageWeight·fraction, so weak matches sink there on their
	// own and a loose gate only defines a tail; hybrid orders by semantics
	// alone, so its gate is the whole color criterion and has to be stricter.
	// It can afford to be — the text query carries recall.
	colorHybridMinFraction = 0.05
	colorHybridMaxDeltaE   = 23.0
)

// SearchSavesByColorPage returns saves whose palette contains a color close to
// the query Lab color, ranked by ΔE discounted by pixel coverage, so a dominant
// near-match outranks an accent-only exact match. Global scope searches
// canonical saves network-wide; library scope the viewer's own saves, optionally
// narrowed to collections. Offset-based pagination.
func (m *PgStore) SearchSavesByColorPage(ctx context.Context, lab [3]float32, viewerDID string, library bool, collectionURIs []string, limit, offset int) (annSavePage, error) {
	if m.imageSearch {
		return m.searchImages(ctx, imageQuery{viewer: viewerDID, lab: &lab, library: library, collections: collectionURIs}, limit, offset)
	}
	joinClause := `JOIN visual_identity vi ON vi.id = b.visual_identity_id
		JOIN save s ON s.uri = visible_save_uri(vi.id, vi.canonical_save_uri, vi.canonical_blob_did, ARRAY(SELECT actor FROM blocked_pair WHERE viewer = $3), $5::text[])`
	scopeClause := ""
	args := []any{pgvector.NewVector(lab[:]), limit + 1, viewerDID, offset, m.cfg.HiddenDIDs, colorCandidateLimit, colorMaxDeltaE, colorCoverageWeight}
	if library || len(collectionURIs) > 0 {
		joinClause = `JOIN save s ON s.visual_identity_id = b.visual_identity_id`
		scopeClause = `AND s.content_nsid = 'is.currents.content.image' AND s.author_did = $3`
		if len(collectionURIs) > 0 {
			scopeClause = `AND s.content_nsid = 'is.currents.content.image' AND (s.collection_uri <> '' OR s.author_did = $3) AND s.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $3) AND s.collection_uri = ANY($9)`
			args = append(args, collectionURIs)
		}
	}
	query := `
		WITH candidate AS (
			SELECT visual_identity_id, lab <-> $1 AS de, fraction
			FROM visual_identity_color
			ORDER BY lab <-> $1
			LIMIT $6
		), best AS (
			SELECT DISTINCT ON (visual_identity_id)
				visual_identity_id, de - $8 * fraction AS score
			FROM candidate
			WHERE de <= $7
			ORDER BY visual_identity_id, de - $8 * fraction
		)
		SELECT ` + saveRowProjection + `
		FROM best b
		` + joinClause + `
		WHERE s.author_did <> ALL($5)
		  AND NOT EXISTS (SELECT 1 FROM blob_moderation_state bm WHERE bm.blob_cid = s.pds_blob_cid AND bm.harm_state = 'blocked')
		  ` + scopeClause + `
		ORDER BY b.score
		LIMIT $2 OFFSET $4
	`
	// The ANN scan depth is the inner candidate LIMIT regardless of page offset
	// (OFFSET applies after dedup/re-rank), so size ef_search from
	// colorCandidateLimit with offset 0.
	return m.queryANNSavePage(ctx, query, args, limit, colorCandidateLimit, 0, false)
}

// hybridScanFloor sizes the embedding index scan (ef_search / max_scan_tuples)
// for hybrid search. The color EXISTS filter is a post-filter on the semantic
// scan, so a rare color forces the scan deeper to collect a full page; this
// floor buys that depth. Raise it if rare colors under-return.
const hybridScanFloor = 500

// For small pools, rank every matching image. For medium pools, reuse the
// complete ID set while walking the semantic index. Never use a partial set.
const hybridPaletteLimit = 4096
const hybridMembershipLimit = 32768

func hybridColorIDs(ctx context.Context, tx pgx.Tx, lab [3]float32, radius, minChroma float64) ([][16]byte, int, error) {
	return hybridIDs[[16]byte](ctx, tx, "visual_identity_id", "visual_identity_color", lab, radius, minChroma, hybridMembershipLimit)
}

func hybridIDs[T any](ctx context.Context, tx pgx.Tx, column, table string, lab [3]float32, radius, minChroma float64, maxRows int) ([]T, int, error) {
	var ids []T
	var count int
	err := tx.QueryRow(ctx, `
		SELECT array_agg(DISTINCT `+column+`), count(*) FROM (
			SELECT `+column+` FROM `+table+`
			WHERE fraction >= $1::double precision
			  AND ((floor((lab::real[])[2]/4)::int * 128 + floor((lab::real[])[3]/4)::int) * 32
			       + floor((lab::real[])[1]/4)::int) = ANY($6::int[])
			  AND lab <-> $2 <= $3
			  AND (lab::real[])[2]^2 + (lab::real[])[3]^2 >= $5
			LIMIT $4
		) matches`, pgx.QueryExecModeDescribeExec, colorHybridMinFraction, pgvector.NewVector(lab[:]),
		radius, maxRows+1, minChroma*minChroma, hybridColorCells(lab, radius)).Scan(&ids, &count)
	return ids, count, err
}

// SearchHybridSavesPage ranks images by semantic distance to the text embedding,
// keeping only those whose palette contains a color within the adaptive color radius
// of the query color covering at least colorHybridMinFraction of the image. Color is a
// strict membership filter (not blended into the score); semantic relevance alone
// orders the results. Global scope searches canonical saves network-wide; library
// scope the viewer's own saves, optionally narrowed to collections. Offset-based
// pagination.
func (m *PgStore) SearchHybridSavesPage(ctx context.Context, embedding []float32, lab [3]float32, viewerDID string, library bool, collectionURIs []string, limit, offset int) (annSavePage, error) {
	if m.imageSearch {
		return m.searchImages(ctx, imageQuery{viewer: viewerDID, lab: &lab, embedding: embedding, library: library, collections: collectionURIs}, limit, offset)
	}
	fetchLimit := limit + 1
	joinClause := `FROM visual_identity vi
		JOIN save s ON s.uri = visible_save_uri(vi.id, vi.canonical_save_uri, vi.canonical_blob_did, ARRAY(SELECT actor FROM blocked_pair WHERE viewer = $3), $5::text[])`
	scopeClause := ""
	color := pgvector.NewVector(lab[:])
	radius, minChroma := hybridColorBounds(lab)
	args := []any{pgvector.NewVector(embedding), fetchLimit, viewerDID, offset, m.cfg.HiddenDIDs, color, radius, colorHybridMinFraction, minChroma * minChroma}
	if library || len(collectionURIs) > 0 {
		joinClause = `FROM save s
			JOIN visual_identity vi ON vi.id = s.visual_identity_id`
		scopeClause = `AND s.content_nsid = 'is.currents.content.image' AND s.author_did = $3`
		if len(collectionURIs) > 0 {
			scopeClause = `AND s.content_nsid = 'is.currents.content.image' AND (s.collection_uri <> '' OR s.author_did = $3) AND s.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $3) AND s.collection_uri = ANY($10)`
			args = append(args, collectionURIs)
		}
	}
	colorClause := `EXISTS (SELECT 1 FROM visual_identity_color c WHERE c.visual_identity_id = vi.id AND c.lab <-> $6 <= $7 AND c.fraction >= $8
		AND (c.lab::real[])[2]^2 + (c.lab::real[])[3]^2 >= $9)`
	order := m.annOrder("$1")
	tx, err := m.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return annSavePage{}, err
	}
	defer tx.Rollback(ctx)
	exact := false
	if m.hasHybridColorIndex && !library && len(collectionURIs) == 0 {
		ids, count, err := hybridColorIDs(ctx, tx, lab, radius, minChroma)
		if err != nil {
			return annSavePage{}, err
		}
		if count == 0 {
			return annSavePage{}, nil
		}
		if count <= hybridMembershipLimit {
			args = append(args[:5], ids)
			// IS TRUE keeps PostgreSQL from turning membership into a join
			// that loses the semantic index order.
			colorClause = `(vi.id IN (SELECT unnest($6::uuid[]))) IS TRUE`
			exact = count <= hybridPaletteLimit
			if exact {
				colorClause = `vi.id = ANY($6::uuid[])`
				order = `(vi.embedding <=> $1) + 0, vi.id`
			}
		}
	}
	query := `
		SELECT ` + saveRowProjection + `
		` + joinClause + `
		WHERE vi.embedding IS NOT NULL
		  AND s.author_did <> ALL($5)
		  AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s.pds_blob_cid AND b.harm_state = 'blocked')
		  AND ` + colorClause + `
		  ` + scopeClause + `
		ORDER BY ` + order + `
		LIMIT $2 OFFSET $4
	`
	if !exact {
		if err := m.setANNQueryOptions(ctx, tx, offset, max(fetchLimit, hybridScanFloor), true); err != nil {
			return annSavePage{}, err
		}
	}
	return querySavePage(ctx, tx, query, args, limit)
}

func searchSavesEFSearch(offset, fetchLimit int) int {
	depth := offset + fetchLimit
	if depth < 100 {
		return 100
	}
	return depth
}

// GetRelatedSavesByURI returns saves whose visual-identity embedding is closest
// to the given save's embedding (cosine distance). Excludes the source save's
// own visual identity so resaves of the same image don't appear as related.
// Returns an empty slice if the source save is unknown or has no embedding.
func (m *PgStore) GetRelatedSavesByURI(ctx context.Context, uri string, viewerDID string, limit, offset int) ([]SaveRow, error) {
	page, err := m.getRelatedSavesPageByURI(ctx, uri, viewerDID, limit, limit, offset)
	if err != nil {
		return nil, err
	}
	return page.Rows, nil
}

func (m *PgStore) GetRelatedSavesPageByURI(ctx context.Context, uri string, viewerDID string, limit, offset int) (annSavePage, error) {
	return m.getRelatedSavesPageByURI(ctx, uri, viewerDID, limit, limit+1, offset)
}

func (m *PgStore) getRelatedSavesPageByURI(ctx context.Context, uri string, viewerDID string, limit, fetchLimit, offset int) (annSavePage, error) {
	if m.imageSearch {
		return m.searchImages(ctx, imageQuery{viewer: viewerDID, sourceURI: uri}, limit, offset)
	}
	query := `
		WITH src AS (
			SELECT vi.id AS vi_id, vi.embedding
			FROM save s
			JOIN visual_identity vi ON vi.id = s.visual_identity_id
			WHERE s.uri = $1 AND vi.embedding IS NOT NULL AND s.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $3)
		)
		SELECT
			s.uri,
			s.pds_blob_cid,
			s.author_did,
			s.content_nsid,
			COALESCE(s.text, ''),
			COALESCE(s.origin_url, ''),
			COALESCE(s.attribution_url, ''),
			COALESCE(s.attribution_license, ''),
			COALESCE(s.attribution_credit, ''),
			COALESCE(s.resave_of_uri, ''),
			COALESCE(s.resave_of_cid, ''),
			COALESCE(s.origin_atproto_uri, ''),
			COALESCE(s.origin_atproto_cid, ''),
			s.created_at,
			CASE WHEN $3 != '' AND s.content_nsid = 'is.currents.content.image' AND s.pds_blob_cid <> '' THEN (
				SELECT json_agg(json_build_object('collectionUri', rv.collection_uri, 'saveUri', rv.uri))
				FROM save rv WHERE rv.author_did = $3 AND rv.pds_blob_cid = s.pds_blob_cid
			) END AS viewer_saves,
			CASE WHEN $3 != '' AND s.content_nsid = 'is.currents.content.image' AND s.pds_blob_cid <> '' THEN (
				SELECT json_build_object(
					'url', COALESCE(rv.attribution_url, ''),
					'license', COALESCE(rv.attribution_license, ''),
					'credit', COALESCE(rv.attribution_credit, '')
				)
				FROM save rv
				WHERE rv.author_did = $3 AND rv.pds_blob_cid = s.pds_blob_cid
				  AND (COALESCE(rv.attribution_url, '') <> ''
				       OR COALESCE(rv.attribution_license, '') <> ''
				       OR COALESCE(rv.attribution_credit, '') <> '')
				ORDER BY rv.created_at DESC NULLS LAST
				LIMIT 1
			) END AS viewer_attribution,
			s.width,
			s.height,
			s.dominant_colors,
			COALESCE(s.alt_text, ''),
			COALESCE(s.mime_type, ''), COALESCE(s.visual_identity_id::text,s.uri)
		FROM visual_identity vi
		JOIN save s ON s.uri = visible_save_uri(vi.id, vi.canonical_save_uri, vi.canonical_blob_did, ARRAY(SELECT actor FROM blocked_pair WHERE viewer = $3), $5::text[])
		WHERE vi.embedding IS NOT NULL
			AND s.author_did <> ALL($5)
			AND vi.id != (SELECT vi_id FROM src)
			AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s.pds_blob_cid AND b.harm_state = 'blocked')
		ORDER BY ` + m.annOrder("(SELECT embedding FROM src)") + `
		LIMIT $2 OFFSET $4
	`
	return m.queryANNSavePage(ctx, query, []any{uri, fetchLimit, viewerDID, offset, m.cfg.HiddenDIDs}, limit, fetchLimit, offset, false)
}

// FindSimilarLibrarySavesPageByURI returns the viewer's own saves (or, when collectionURIs
// is non-empty, saves within those collections) visually closest to the source save's image,
// excluding the source's own visual identity. Offset-based pagination.
func (m *PgStore) FindSimilarLibrarySavesPageByURI(ctx context.Context, uri, viewerDID string, collectionURIs []string, limit, offset int) (annSavePage, error) {
	if m.imageSearch {
		return m.searchImages(ctx, imageQuery{viewer: viewerDID, sourceURI: uri, library: true, collections: collectionURIs}, limit, offset)
	}
	fetchLimit := limit + 1
	scopeClause := "AND s.author_did = $3"
	args := []any{uri, fetchLimit, viewerDID, offset, m.cfg.HiddenDIDs}
	if len(collectionURIs) > 0 {
		scopeClause = "AND (s.collection_uri <> '' OR s.author_did = $3) AND s.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $3) AND s.collection_uri = ANY($6)"
		args = append(args, collectionURIs)
	}
	query := `
		WITH src AS (
			SELECT vi.id AS vi_id, vi.embedding
			FROM save s
			JOIN visual_identity vi ON vi.id = s.visual_identity_id
			WHERE s.uri = $1 AND vi.embedding IS NOT NULL AND s.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $3)
		)
		SELECT
			s.uri,
			s.pds_blob_cid,
			s.author_did,
			s.content_nsid,
			COALESCE(s.text, ''),
			COALESCE(s.origin_url, ''),
			COALESCE(s.attribution_url, ''),
			COALESCE(s.attribution_license, ''),
			COALESCE(s.attribution_credit, ''),
			COALESCE(s.resave_of_uri, ''),
			COALESCE(s.resave_of_cid, ''),
			COALESCE(s.origin_atproto_uri, ''),
			COALESCE(s.origin_atproto_cid, ''),
			s.created_at,
			CASE WHEN $3 != '' AND s.content_nsid = 'is.currents.content.image' AND s.pds_blob_cid <> '' THEN (
				SELECT json_agg(json_build_object('collectionUri', rv.collection_uri, 'saveUri', rv.uri))
				FROM save rv WHERE rv.author_did = $3 AND rv.pds_blob_cid = s.pds_blob_cid
			) END AS viewer_saves,
			CASE WHEN $3 != '' AND s.content_nsid = 'is.currents.content.image' AND s.pds_blob_cid <> '' THEN (
				SELECT json_build_object(
					'url', COALESCE(rv.attribution_url, ''),
					'license', COALESCE(rv.attribution_license, ''),
					'credit', COALESCE(rv.attribution_credit, '')
				)
				FROM save rv
				WHERE rv.author_did = $3 AND rv.pds_blob_cid = s.pds_blob_cid
				  AND (COALESCE(rv.attribution_url, '') <> ''
				       OR COALESCE(rv.attribution_license, '') <> ''
				       OR COALESCE(rv.attribution_credit, '') <> '')
				ORDER BY rv.created_at DESC NULLS LAST
				LIMIT 1
			) END AS viewer_attribution,
			s.width,
			s.height,
			s.dominant_colors,
			COALESCE(s.alt_text, ''),
			COALESCE(s.mime_type, ''), COALESCE(s.visual_identity_id::text,s.uri)
		FROM save s
		JOIN visual_identity vi ON vi.id = s.visual_identity_id
		WHERE vi.embedding IS NOT NULL
		  AND s.content_nsid = 'is.currents.content.image'
		  AND vi.id != (SELECT vi_id FROM src)
		  AND s.author_did <> ALL($5)
		  AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s.pds_blob_cid AND b.harm_state = 'blocked')
		  ` + scopeClause + `
		ORDER BY ` + m.annOrder("(SELECT embedding FROM src)") + `
		LIMIT $2 OFFSET $4
	`
	return m.queryANNSavePage(ctx, query, args, limit, fetchLimit, offset, false)
}

// ── Feed methods ─────────────────────────────────────────────────────────────

func (m *PgStore) saveEmbeddingJoin() string {
	if m.imageSearch {
		return "JOIN image_features vi ON vi.blob_cid=s.pds_blob_cid"
	}
	return "JOIN visual_identity vi ON vi.id=s.visual_identity_id"
}

// GetCollectionEmbeddings returns all visual-identity embeddings for saves in a collection.
// Used to compute the collection's canonical (medoid) embedding.
func (m *PgStore) GetCollectionEmbeddings(ctx context.Context, collectionURI string) ([][]float32, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT vi.embedding
		FROM save s
		`+m.saveEmbeddingJoin()+`
		WHERE s.collection_uri = $1
		  AND vi.embedding IS NOT NULL
	`, collectionURI)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result [][]float32
	for rows.Next() {
		var vec pgvector.Vector
		if err := rows.Scan(&vec); err != nil {
			return nil, err
		}
		result = append(result, vec.Slice())
	}
	return result, rows.Err()
}

// UpdateCollectionEmbedding stores the precomputed canonical embedding for a collection.
func (m *PgStore) UpdateCollectionEmbedding(ctx context.Context, collectionURI string, embedding []float32) error {
	var value any
	if len(embedding) > 0 {
		value = pgvector.NewVector(embedding)
	}
	_, err := m.pool.Exec(ctx, `
		UPDATE collection SET canonical_embedding = $2 WHERE uri = $1
	`, collectionURI, value)
	return err
}

// CollectionImportance pairs a collection URI with its precomputed canonical
// embedding and its time-decayed importance score (used to weight feed sampling).
type CollectionImportance struct {
	URI       string
	Embedding []float32
	Score     float64
}

// GetSuggestedCollections chooses the viewer collection or section whose
// canonical embedding is closest to each requested save's visual identity.
// The per-viewer candidate set is small, so this is an exact scan rather than
// an approximate global-index search with an author filter.
func (m *PgStore) GetSuggestedCollections(ctx context.Context, viewerDID string, saveURIs []string) (map[string]string, error) {
	collections, err := m.pool.Query(ctx, `
		SELECT c.uri, c.canonical_embedding
		FROM collection c
		WHERE c.author_did = $1
		  AND c.canonical_embedding IS NOT NULL
		  AND c.cid IS NOT NULL
		  AND (c.parent_uri IS NULL OR EXISTS (
		      SELECT 1 FROM collection p WHERE p.uri = c.parent_uri AND p.author_did = c.author_did AND p.parent_uri IS NULL AND p.cid IS NOT NULL))
		  AND EXISTS (SELECT 1 FROM save s WHERE s.collection_uri = c.uri)
		  AND NOT EXISTS (SELECT 1 FROM collection_delete_job j WHERE j.collection_uri = c.uri OR j.collection_uri = c.parent_uri)
		ORDER BY c.uri
	`, viewerDID)
	if err != nil {
		return nil, err
	}
	var candidates []CollectionImportance
	for collections.Next() {
		var candidate CollectionImportance
		var vec pgvector.Vector
		if err := collections.Scan(&candidate.URI, &vec); err != nil {
			collections.Close()
			return nil, err
		}
		candidate.Embedding = vec.Slice()
		candidates = append(candidates, candidate)
	}
	if err := collections.Err(); err != nil {
		collections.Close()
		return nil, err
	}
	collections.Close()

	result := make(map[string]string, len(saveURIs))
	if len(candidates) == 0 || len(saveURIs) == 0 {
		return result, nil
	}

	rows, err := m.pool.Query(ctx, `
		SELECT wanted.uri, vi.embedding
		FROM unnest($1::text[]) WITH ORDINALITY AS wanted(uri, ord)
		JOIN save s ON s.uri = wanted.uri
		`+m.saveEmbeddingJoin()+`
		WHERE vi.embedding IS NOT NULL
		  AND s.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $2)
		ORDER BY wanted.ord
	`, saveURIs, viewerDID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var saveURI string
		var vec pgvector.Vector
		if err := rows.Scan(&saveURI, &vec); err != nil {
			return nil, err
		}
		embedding := vec.Slice()
		bestURI := ""
		var bestDistance float32
		for _, candidate := range candidates {
			distance := cosineDistance(embedding, candidate.Embedding)
			if bestURI == "" || distance < bestDistance {
				bestURI = candidate.URI
				bestDistance = distance
			}
		}
		result[saveURI] = bestURI
	}
	return result, rows.Err()
}

type VisualIdentityEmbedding struct {
	ID        string
	Embedding []float32
}

type ClusterMedoid struct {
	ClusterID        string
	VisualIdentityID string
	Embedding        []float32
}

// GetCollectionsByImportance returns the viewer's top-N collections ranked by time-decayed save count,
// filtered to those that have a precomputed canonical embedding.
func (m *PgStore) GetCollectionsByImportance(ctx context.Context, viewerDID string, topN int) ([]CollectionImportance, error) {
	rows, err := m.pool.Query(ctx, `
		WITH scores AS MATERIALIZED (
			SELECT
				collection_uri,
				SUM(EXP(-0.01 * EXTRACT(EPOCH FROM (NOW() - created_at)) / 86400)) AS score
			FROM save
			WHERE author_did = $1 AND created_at IS NOT NULL
			GROUP BY collection_uri
		)
		SELECT c.uri, c.canonical_embedding, scores.score
		FROM scores
		JOIN collection c ON c.uri = scores.collection_uri
		WHERE c.canonical_embedding IS NOT NULL
		  AND NOT EXISTS (
			  SELECT 1 FROM feed_pref fp
			  WHERE fp.viewer_did = $1 AND c.uri = ANY(fp.excluded_collections)
		  )
		ORDER BY scores.score DESC, c.uri ASC
		LIMIT $2
	`, viewerDID, topN)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []CollectionImportance
	for rows.Next() {
		var uri string
		var vec pgvector.Vector
		var score float64
		if err := rows.Scan(&uri, &vec, &score); err != nil {
			return nil, err
		}
		result = append(result, CollectionImportance{URI: uri, Embedding: vec.Slice(), Score: score})
	}
	return result, rows.Err()
}

// A root and each of its sections get one chance in the seeded draw. Recheck
// membership on continuation so a moved section cannot follow its old parent.
func (m *PgStore) GetCollectionFeedSources(ctx context.Context, uri, viewerDID string, seed int64, pinned []string) ([]CollectionImportance, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT c.uri, c.canonical_embedding
		FROM collection chosen
		JOIN collection c ON c.author_did = chosen.author_did
		  AND (c.uri = chosen.uri OR (chosen.parent_uri IS NULL AND c.parent_uri = chosen.uri))
		WHERE chosen.uri = $1 AND chosen.cid IS NOT NULL
		  AND chosen.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $2)
		  AND (chosen.author_did = $2 OR EXISTS (
		    SELECT 1 FROM favourite_collection f WHERE f.viewer_did = $2
		      AND (f.collection_uri = chosen.uri OR EXISTS (
		        SELECT 1 FROM collection p WHERE p.uri = chosen.parent_uri AND p.uri = f.collection_uri
		          AND p.author_did = chosen.author_did AND p.parent_uri IS NULL AND p.cid IS NOT NULL
		      ))
		  ))
		  AND c.cid IS NOT NULL AND c.canonical_embedding IS NOT NULL
		  AND ($4::text[] IS NULL OR c.uri = ANY($4))
		  AND NOT EXISTS (SELECT 1 FROM collection_delete_job j WHERE j.collection_uri IN (c.uri, c.parent_uri))
		ORDER BY hashtextextended(c.uri, $3), c.uri
		LIMIT $5
	`, uri, viewerDID, seed, pinned, feedPersonalizedPoolCount)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sources []CollectionImportance
	for rows.Next() {
		var source CollectionImportance
		var embedding pgvector.Vector
		if err := rows.Scan(&source.URI, &embedding); err != nil {
			return nil, err
		}
		source.Embedding = embedding.Slice()
		sources = append(sources, source)
	}
	return sources, rows.Err()
}

// On continuation, resolve only the sampled identities that are still in the collection.
func (m *PgStore) GetCollectionFeedSamples(ctx context.Context, uri string, canonical []float32, seed int64, ids []string) ([]VisualIdentityEmbedding, error) {
	// Keep one seed per group, using a file actually saved in this collection.
	rows, err := m.pool.Query(ctx, `
    WITH candidates AS (
      SELECT DISTINCT ON(s.visual_identity_id) s.visual_identity_id AS id, vi.embedding
      FROM save s `+m.saveEmbeddingJoin()+`
      WHERE s.collection_uri=$1 AND s.visual_identity_id IS NOT NULL
       AND ($4::text[] IS NULL OR s.visual_identity_id::text=ANY($4))
       AND vi.embedding IS NOT NULL AND vi.embedding<>$2
       AND NOT EXISTS (SELECT FROM blob_moderation_state b WHERE b.blob_cid=s.pds_blob_cid AND b.harm_state='blocked')
      ORDER BY s.visual_identity_id,s.pds_blob_cid
    )
    SELECT id,embedding FROM candidates
    ORDER BY hashtextextended(id::text,$3),id LIMIT 2
  `, uri, pgvector.NewVector(canonical), seed, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var samples []VisualIdentityEmbedding
	for rows.Next() {
		var sample VisualIdentityEmbedding
		var embedding pgvector.Vector
		if err := rows.Scan(&sample.ID, &embedding); err != nil {
			return nil, err
		}
		sample.Embedding = embedding.Slice()
		samples = append(samples, sample)
	}
	return samples, rows.Err()
}

func (m *PgStore) GetCollectionsByURIs(ctx context.Context, uris []string) ([]CollectionImportance, error) {
	if len(uris) == 0 {
		return nil, nil
	}

	rows, err := m.pool.Query(ctx, `
		SELECT uri, canonical_embedding
		FROM collection
		WHERE uri = ANY($1)
		  AND canonical_embedding IS NOT NULL
	`, uris)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byURI := make(map[string][]float32, len(uris))
	for rows.Next() {
		var uri string
		var vec pgvector.Vector
		if err := rows.Scan(&uri, &vec); err != nil {
			return nil, err
		}
		byURI[uri] = vec.Slice()
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	result := make([]CollectionImportance, 0, len(uris))
	for _, uri := range uris {
		embedding, ok := byURI[uri]
		if !ok {
			continue
		}
		result = append(result, CollectionImportance{URI: uri, Embedding: embedding})
	}
	return result, nil
}

func (m *PgStore) GetVisualIdentityEmbeddingsByIDs(ctx context.Context, ids []string) ([]VisualIdentityEmbedding, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	rows, err := m.pool.Query(ctx, `
		SELECT wanted.id, vi.embedding
		FROM unnest($1::text[]) WITH ORDINALITY AS wanted(id, ord)
		JOIN visual_identity vi ON vi.id = wanted.id::uuid
		WHERE vi.embedding IS NOT NULL
		ORDER BY wanted.ord
	`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []VisualIdentityEmbedding
	for rows.Next() {
		var id string
		var vec pgvector.Vector
		if err := rows.Scan(&id, &vec); err != nil {
			return nil, err
		}
		result = append(result, VisualIdentityEmbedding{ID: id, Embedding: vec.Slice()})
	}
	return result, rows.Err()
}

func (m *PgStore) GetViewerClusterIDs(ctx context.Context, viewerDID string) ([]string, error) {
	if viewerDID == "" {
		return nil, nil
	}

	rows, err := m.pool.Query(ctx, `
		WITH latest_run AS (
			SELECT MAX(run_date) AS run_date FROM cluster
		)
		SELECT DISTINCT c.id::text
		FROM latest_run lr
		JOIN cluster c ON c.run_date = lr.run_date
		JOIN visual_identity vi ON vi.cluster_id = c.id
		JOIN save s ON s.visual_identity_id = vi.id
		WHERE s.author_did = $1
		ORDER BY c.id::text
	`, viewerDID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []string
	for rows.Next() {
		var clusterID string
		if err := rows.Scan(&clusterID); err != nil {
			return nil, err
		}
		result = append(result, clusterID)
	}
	return result, rows.Err()
}

func (m *PgStore) GetNearestClusterMedoid(ctx context.Context, embedding []float32, excludedClusterIDs []string) (*ClusterMedoid, error) {
	vec := pgvector.NewVector(embedding)

	var medoid ClusterMedoid
	var medoidVec pgvector.Vector
	err := m.pool.QueryRow(ctx, `
		WITH latest_run AS (
			SELECT MAX(run_date) AS run_date FROM cluster
		)
		SELECT c.id::text, vi.id::text, vi.embedding
		FROM latest_run lr
		JOIN cluster c ON c.run_date = lr.run_date
		JOIN visual_identity vi ON vi.id = c.medoid_visual_identity_id
		WHERE vi.embedding IS NOT NULL
		  AND (COALESCE(array_length($2::text[], 1), 0) = 0 OR NOT (c.id::text = ANY($2::text[])))
		ORDER BY vi.embedding <=> $1, c.id
		LIMIT 1
	`, vec, excludedClusterIDs).Scan(&medoid.ClusterID, &medoid.VisualIdentityID, &medoidVec)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}

	medoid.Embedding = medoidVec.Slice()
	return &medoid, nil
}

// feedJunkScoreMax is the junk-probability ceiling for the global discovery
// feed: images whose visual identity scores at or above it (feed_junk_head,
// 1 = junk — QR codes, UI screenshots, documents) are excluded. Unscored
// images (junk_score IS NULL) pass — the gate only acts on what the head has
// actually seen. Tuning this needs no re-scoring; scores stay in the DB.
const feedJunkScoreMax = 0.5

// HideFeedImage suppresses the visual identity behind saveURI from this
// viewer's discovery feeds. The visual identity key makes the preference hold
// across resaves of the same image.
func (m *PgStore) HideFeedImage(ctx context.Context, viewerDID, saveURI string) (bool, error) {
	var found bool
	err := m.pool.QueryRow(ctx, `
		WITH target AS (
			SELECT visual_identity_id
			FROM save
			WHERE uri = $2 AND visual_identity_id IS NOT NULL
		), hidden AS (
			INSERT INTO hidden_feed_image (viewer_did, visual_identity_id)
			SELECT $1, visual_identity_id FROM target
			ON CONFLICT DO NOTHING
			RETURNING 1
		)
		SELECT EXISTS (SELECT 1 FROM target)
	`, viewerDID, saveURI).Scan(&found)
	return found, err
}

// GetGlobalFeedSaves serves legacy cursors and first-build warmup, ranked by a
// time-decayed popularity score: saver_count * exp(-0.1 * age_in_days) —
// distinct savers, so one user saving an image into many collections doesn't
// inflate it. A ±20% jitter seeded by (uri, current_date) rotates similarly
// scored items daily; the seed must stay fixed within a day so offset-based
// pagination doesn't skip or repeat rows between pages.
// No minimum saver_count threshold — all images with a visual identity appear,
// with popular recent images ranked highest. Junk-scored images at or above
// feedJunkScoreMax are excluded (global feed only — library, search, and
// profiles never hide anything).
func (m *PgStore) GetGlobalFeedSaves(ctx context.Context, viewerDID string, excludeViewerSaves bool, limit, offset int) ([]SaveRow, error) {
	excludeClause := ""
	if excludeViewerSaves && viewerDID != "" {
		excludeClause = `AND NOT EXISTS (
			SELECT 1 FROM save v
			WHERE v.author_did = $1 AND v.pds_blob_cid = s.pds_blob_cid
		)`
	}
	// ln(score) preserves the popularity × decay × daily-jitter ordering while
	// avoiding decimal EXP for every image (and floating-point EXP underflow on
	// old saves). Zero-saver identities keep their zero-score position at the end.
	// Rank only IDs first: carrying image metadata through this join spills to disk.
	query := `
		WITH ranked AS MATERIALIZED (
			SELECT s.uri, (
				COALESCE(LN(NULLIF(vi.saver_count, 0)::double precision), '-Infinity'::double precision)
				- 0.1::double precision * EXTRACT(EPOCH FROM (NOW() - s.created_at))::double precision / 86400
				+ LN(0.8::double precision + 0.4::double precision * (hashtext(s.uri || current_date::text) & 2147483647) / 2147483648.0)
			) AS score
			FROM visual_identity vi
			JOIN save s ON s.uri = visible_save_uri(vi.id, vi.canonical_save_uri, vi.canonical_blob_did, ARRAY(SELECT actor FROM blocked_pair WHERE viewer = $1), $4::text[])
			WHERE s.author_did <> ALL($4)
			  AND (vi.junk_score IS NULL OR vi.junk_score < $5)
			  AND ($1 = '' OR NOT EXISTS (
			      SELECT 1 FROM hidden_feed_image h
			      WHERE h.viewer_did = $1 AND h.visual_identity_id = vi.id
			  ))
			  AND s.created_at IS NOT NULL
			  AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s.pds_blob_cid AND b.harm_state = 'blocked')
			  ` + excludeClause + `
			ORDER BY score DESC
			LIMIT $2 OFFSET $3
		)
		SELECT
			s.uri,
			s.pds_blob_cid,
			s.author_did,
			s.content_nsid,
			COALESCE(s.text, ''),
			COALESCE(s.origin_url, ''),
			COALESCE(s.attribution_url, ''),
			COALESCE(s.attribution_license, ''),
			COALESCE(s.attribution_credit, ''),
			COALESCE(s.resave_of_uri, ''),
			COALESCE(s.resave_of_cid, ''),
			COALESCE(s.origin_atproto_uri, ''),
			COALESCE(s.origin_atproto_cid, ''),
			s.created_at,
			CASE WHEN $1 != '' AND s.content_nsid = 'is.currents.content.image' AND s.pds_blob_cid <> '' THEN (
				SELECT json_agg(json_build_object('collectionUri', rv.collection_uri, 'saveUri', rv.uri))
				FROM save rv WHERE rv.author_did = $1 AND rv.pds_blob_cid = s.pds_blob_cid
			) END AS viewer_saves,
			CASE WHEN $1 != '' AND s.content_nsid = 'is.currents.content.image' AND s.pds_blob_cid <> '' THEN (
				SELECT json_build_object(
					'url', COALESCE(rv.attribution_url, ''),
					'license', COALESCE(rv.attribution_license, ''),
					'credit', COALESCE(rv.attribution_credit, '')
				)
				FROM save rv
				WHERE rv.author_did = $1 AND rv.pds_blob_cid = s.pds_blob_cid
				  AND (COALESCE(rv.attribution_url, '') <> ''
				       OR COALESCE(rv.attribution_license, '') <> ''
				       OR COALESCE(rv.attribution_credit, '') <> '')
				ORDER BY rv.created_at DESC NULLS LAST
				LIMIT 1
			) END AS viewer_attribution,
			s.width,
			s.height,
			s.dominant_colors,
			COALESCE(s.alt_text, ''),
			COALESCE(s.mime_type, ''), COALESCE(s.visual_identity_id::text,s.uri)
		FROM ranked
		JOIN save s ON s.uri = ranked.uri
		ORDER BY ranked.score DESC
	`
	rows, err := m.pool.Query(ctx, query, viewerDID, limit, offset, m.cfg.HiddenDIDs, feedJunkScoreMax)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []SaveRow
	for rows.Next() {
		var row SaveRow
		if err := rows.Scan(&row.URI, &row.BlobCID, &row.AuthorDID, &row.ContentNSID, &row.Text, &row.OriginURL, &row.AttributionURL, &row.AttributionLicense, &row.AttributionCredit, &row.ResaveOfURI, &row.ResaveOfCID, &row.OriginAtprotoURI, &row.OriginAtprotoCID, &row.CreatedAt, &row.ViewerSaves, &row.ViewerAttribution, &row.Width, &row.Height, &row.DominantColors, &row.AltText, &row.MimeType, &row.feedGroup); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

// --- Pinterest bulk import ---

type ImportJobRow struct {
	ID                  string
	SessionID           string
	OwnerDID            string
	OAuthSessionID      string
	Source              string
	SourceBoardID       string
	SourceBoardName     string
	SourceBoardURL      string
	SourceSectionID     string // non-empty when this job imports a board section
	FilterSectionPins   bool   // board job: skip pins that belong to a section
	ExpectedCount       int    // Pinterest's board pin_count; 0 when not comparable
	BoardPinCount       int    // whole parent board, used to validate anonymous sessions
	TargetCollectionURI string
	Status              string
	ListCursor          string
	Error               string
}

type ImportItemRow struct {
	ID                  string
	JobID               string
	OwnerDID            string
	SourcePinID         string
	ImageURL            string
	SourceURL           string
	Rkey                string
	Status              string
	SaveURI             string
	Error               string
	AttemptCount        int
	TargetCollectionURI string
}

type SessionJobStatus struct {
	JobID             string `json:"jobId"`
	BoardName         string `json:"boardName"`
	Status            string `json:"status"`
	Phase             string `json:"phase"`
	Queued            int    `json:"queued"`
	Running           int    `json:"running"`
	Done              int    `json:"done"`
	Failed            int    `json:"failed"`
	Expected          int    `json:"expected"`
	Listed            *int   `json:"listed"`
	Unsupported       int    `json:"unsupported"`
	PreviouslyDone    int    `json:"previouslyDone"`
	ListingError      string `json:"-"`
	ListingIncomplete bool   `json:"listingIncomplete"`
	Outcome           string `json:"outcome"`
	Missing           int    `json:"missing"`
	CanRetry          bool   `json:"canRetry"`
}

func (m *PgStore) UpsertImportSession(ctx context.Context, id, ownerDID, username string) error {
	var ownedID string
	err := m.pool.QueryRow(ctx, `
		INSERT INTO import_session (id, owner_did, username) VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET username = EXCLUDED.username
		WHERE import_session.owner_did=EXCLUDED.owner_did
		RETURNING id
	`, id, ownerDID, username).Scan(&ownedID)
	return err
}

type ActiveImportSession struct {
	SessionID string
	Username  string
	StartedAt time.Time
	Active    bool
}

// GetLatestActiveSession returns the most recently created session for ownerDID
// that still has at least one non-terminal job. Returns nil if none.
func (m *PgStore) GetLatestActiveSession(ctx context.Context, ownerDID string) (*ActiveImportSession, error) {
	var s ActiveImportSession
	err := m.pool.QueryRow(ctx, `
		SELECT s.id, s.username, s.created_at
		FROM import_session s
		WHERE s.owner_did = $1
		  AND EXISTS (
		    SELECT 1 FROM import_job j
		    WHERE j.session_id = s.id
		      AND j.status NOT IN ('done', 'failed')
		  )
		ORDER BY s.created_at DESC
		LIMIT 1
	`, ownerDID).Scan(&s.SessionID, &s.Username, &s.StartedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &s, err
}

func (m *PgStore) CreateImportJob(ctx context.Context, p ImportJobRow) (string, error) {
	var id string
	err := m.pool.QueryRow(ctx, `
		INSERT INTO import_job
			(session_id, owner_did, oauth_session_id, source, source_board_id, source_board_name, source_board_url, source_section_id, filter_section_pins, expected_count, board_pin_count, target_collection_uri, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, 'listing')
		RETURNING id
	`, p.SessionID, p.OwnerDID, p.OAuthSessionID, p.Source, p.SourceBoardID, p.SourceBoardName, p.SourceBoardURL, p.SourceSectionID, p.FilterSectionPins, p.ExpectedCount, p.BoardPinCount, p.TargetCollectionURI).Scan(&id)
	return id, err
}

// BulkInsertImportItems is also used by store tests and queue producers.
func (m *PgStore) BulkInsertImportItems(ctx context.Context, jobID, ownerDID string, pins []PinterestPin) (int, error) {
	n, err := m.storeImportPage(ctx, jobID, ownerDID, PinterestPage{Pins: pins}, false)
	if errors.Is(err, errImportCancelled) {
		return 0, nil
	}
	return n, err
}

func (m *PgStore) UpdateImportJobStatus(ctx context.Context, jobID, status, errMsg string) error {
	_, err := m.pool.Exec(ctx,
		`UPDATE import_job SET status=$2, error=$3, updated_at=now() WHERE id=$1 AND status NOT IN ('done', 'failed')`,
		jobID, status, errMsg,
	)
	return err
}

// FailImportJob marks the job and all its still-pending items as failed in one
// shot. Used for job-wide errors (e.g. the target collection was deleted) where
// retrying individual items is pointless.
func (m *PgStore) FailImportJob(ctx context.Context, jobID, reason string) error {
	if _, err := m.pool.Exec(ctx,
		`UPDATE import_item SET status='failed', error=$2, updated_at=now()
		   WHERE job_id=$1 AND status IN ('queued','running')`,
		jobID, reason,
	); err != nil {
		return err
	}
	_, err := m.pool.Exec(ctx,
		`UPDATE import_job SET status='failed', error=$2, updated_at=now() WHERE id=$1`,
		jobID, reason,
	)
	return err
}

func (m *PgStore) UpdateImportJobCursor(ctx context.Context, jobID, cursor string) error {
	_, err := m.pool.Exec(ctx,
		`UPDATE import_job SET list_cursor=$2, updated_at=now() WHERE id=$1`,
		jobID, cursor,
	)
	return err
}

func (m *PgStore) ListJobsByOwnerStatus(ctx context.Context, ownerDID, status string) ([]ImportJobRow, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT id, session_id, owner_did, oauth_session_id, source,
		       source_board_id, source_board_name, source_board_url, source_section_id, filter_section_pins, expected_count, board_pin_count, target_collection_uri,
		       status, list_cursor, error
		FROM import_job
		WHERE owner_did = $1 AND status = $2
		ORDER BY created_at
	`, ownerDID, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ImportJobRow
	for rows.Next() {
		var j ImportJobRow
		if err := rows.Scan(&j.ID, &j.SessionID, &j.OwnerDID, &j.OAuthSessionID, &j.Source,
			&j.SourceBoardID, &j.SourceBoardName, &j.SourceBoardURL, &j.SourceSectionID, &j.FilterSectionPins, &j.ExpectedCount, &j.BoardPinCount, &j.TargetCollectionURI,
			&j.Status, &j.ListCursor, &j.Error); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// ClaimNextImportItem atomically transitions one queued item for ownerDID to
// 'running' and returns it joined with the job's target_collection_uri. Returns
// (nil, nil) when nothing is queued.
func (m *PgStore) ClaimNextImportItem(ctx context.Context, ownerDID string) (*ImportItemRow, error) {
	var i ImportItemRow
	err := m.pool.QueryRow(ctx, `
		WITH next AS (
			SELECT id FROM import_item
			WHERE owner_did = $1 AND status = 'queued'
			ORDER BY created_at
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		)
		UPDATE import_item AS i
		   SET status = 'running',
		       attempt_count = attempt_count + 1,
		       updated_at = now()
		  FROM next, import_job AS j
		 WHERE i.id = next.id
		   AND j.id = i.job_id
		RETURNING i.id, i.job_id, i.owner_did, i.source_pin_id, i.image_url, i.source_url, i.rkey,
		          i.status, i.save_uri, i.error, i.attempt_count, j.target_collection_uri
	`, ownerDID).Scan(
		&i.ID, &i.JobID, &i.OwnerDID, &i.SourcePinID, &i.ImageURL, &i.SourceURL, &i.Rkey,
		&i.Status, &i.SaveURI, &i.Error, &i.AttemptCount, &i.TargetCollectionURI,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &i, nil
}

// CountRecentImportDone returns how many import items for ownerDID completed
// in the last hour and in the last 24 hours, across all their jobs. Used to
// budget PDS write points so imports never starve the user's own activity.
func (m *PgStore) CountRecentImportDone(ctx context.Context, ownerDID string) (hourly, daily int, err error) {
	err = m.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE updated_at > now() - interval '1 hour'), count(*)
		  FROM import_item
		 WHERE owner_did = $1 AND status = 'done' AND updated_at > now() - interval '24 hours'`,
		ownerDID,
	).Scan(&hourly, &daily)
	return hourly, daily, err
}

func (m *PgStore) MarkImportItemDone(ctx context.Context, itemID, saveURI string) error {
	_, err := m.pool.Exec(ctx,
		`UPDATE import_item SET status='done', save_uri=$2, error='', updated_at=now() WHERE id=$1`,
		itemID, saveURI,
	)
	return err
}

func (m *PgStore) MarkImportItemFailed(ctx context.Context, itemID, errMsg string) error {
	_, err := m.pool.Exec(ctx,
		`UPDATE import_item SET status='failed', error=$2, updated_at=now() WHERE id=$1`,
		itemID, errMsg,
	)
	return err
}

func (m *PgStore) RequeueImportItem(ctx context.Context, itemID, lastError string) error {
	_, err := m.pool.Exec(ctx,
		`UPDATE import_item SET status='queued', error=$2, updated_at=now() WHERE id=$1 AND status = 'running'`,
		itemID, lastError,
	)
	return err
}

// PauseImportItem returns a claimed item to the queue without consuming a retry
// attempt. Used when the user's OAuth session is temporarily unavailable, so the
// import resumes cleanly once they have a valid session again.
func (m *PgStore) PauseImportItem(ctx context.Context, itemID string) error {
	_, err := m.pool.Exec(ctx,
		`UPDATE import_item SET status='queued', attempt_count = GREATEST(attempt_count - 1, 0), updated_at=now() WHERE id=$1 AND status = 'running'`,
		itemID,
	)
	return err
}

// MaybeFinalizeJob flips a 'running' job to 'done' once no items remain in
// queued or running state. No-op when items remain, or when the job isn't
// in the 'running' state.
func (m *PgStore) MaybeFinalizeJob(ctx context.Context, jobID string) error {
	_, err := m.pool.Exec(ctx, `
		UPDATE import_job
		   SET status = 'done', updated_at = now()
		 WHERE id = $1
		   AND status = 'running'
		   AND NOT EXISTS (
		       SELECT 1 FROM import_item
		        WHERE job_id = $1 AND status IN ('queued','running')
		   )
	`, jobID)
	return err
}

// ResetRunningItemsForUser flips 'running' items back to 'queued' so a
// restarted worker can re-claim them. Runs once per user at worker startup.
func (m *PgStore) ResetRunningItemsForUser(ctx context.Context, ownerDID string) error {
	_, err := m.pool.Exec(ctx,
		`UPDATE import_item SET status='queued', updated_at=now()
		   WHERE owner_did=$1 AND status='running'`,
		ownerDID,
	)
	return err
}

// ListInflightUsers returns DIDs that have a queued/running item OR a job
// in the 'listing' state.
func (m *PgStore) ListInflightUsers(ctx context.Context) ([]string, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT DISTINCT j.owner_did
		FROM import_job j
		WHERE j.status = 'listing'
		   OR EXISTS (
		       SELECT 1 FROM import_item i
		        WHERE i.job_id = j.id AND i.status IN ('queued','running')
		   )
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var did string
		if err := rows.Scan(&did); err != nil {
			return nil, err
		}
		out = append(out, did)
	}
	return out, rows.Err()
}

func (m *PgStore) GetSessionStatus(ctx context.Context, sessionID, ownerDID string) ([]SessionJobStatus, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT j.id, j.source_board_name, j.status, j.expected_count, j.listed_count,
		       j.unsupported_count, j.phase, j.listing_error, j.previously_done,
		       SUM(CASE WHEN i.status='queued'  THEN 1 ELSE 0 END)::int AS queued,
		       SUM(CASE WHEN i.status='running' THEN 1 ELSE 0 END)::int AS running,
		       SUM(CASE WHEN i.status='done'    THEN 1 ELSE 0 END)::int AS done,
		       SUM(CASE WHEN i.status='failed'  THEN 1 ELSE 0 END)::int AS failed
		FROM import_job j
		LEFT JOIN import_item i ON i.job_id = j.id
		WHERE j.session_id::text = $1 AND j.owner_did = $2
		GROUP BY j.id
		ORDER BY j.created_at
	`, sessionID, ownerDID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionJobStatus
	for rows.Next() {
		var s SessionJobStatus
		if err := rows.Scan(&s.JobID, &s.BoardName, &s.Status, &s.Expected, &s.Listed, &s.Unsupported, &s.Phase, &s.ListingError, &s.PreviouslyDone, &s.Queued, &s.Running, &s.Done, &s.Failed); err != nil {
			return nil, err
		}
		s.summarize()
		out = append(out, s)
	}
	return out, rows.Err()
}

// GetUserPDSEndpoint returns the PDS endpoint for a known user from the local DB.
func (m *PgStore) GetUserPDSEndpoint(ctx context.Context, did string) (string, error) {
	var endpoint string
	err := m.pool.QueryRow(ctx,
		`SELECT COALESCE(pds_endpoint, '') FROM "user" WHERE did = $1`,
		did,
	).Scan(&endpoint)
	return endpoint, err
}

// UpdateUserPDSEndpoint updates the cached PDS endpoint for a known user.
func (m *PgStore) UpdateUserPDSEndpoint(ctx context.Context, did, endpoint string) error {
	_, err := m.pool.Exec(ctx,
		`UPDATE "user" SET pds_endpoint = $2 WHERE did = $1`,
		did, endpoint,
	)
	return err
}

// ── Moderation methods ───────────────────────────────────────────────────────

// SafetyScores are the three classification-head outputs persisted on a blob.
type SafetyScores struct {
	NSFW        float32 `json:"nsfw"`
	Violence    float32 `json:"violence"`
	AIGenerated float32 `json:"ai_generated"`
}

const (
	HarmStateClean     = "clean"
	HarmStateSuspected = "suspected"
	HarmStateBlocked   = "blocked"
)

// BlobModerationStateRow mirrors a row in blob_moderation_state.
type BlobModerationStateRow struct {
	BlobCID      string
	HarmState    string
	AIGenerated  bool
	DecidedBy    string
	DecidedAt    *time.Time
	SafetyScores *SafetyScores
	Notes        string
	UpdatedAt    time.Time
}

// LabelRow mirrors a row in label.
type LabelRow struct {
	ID        int64
	Src       string
	URI       string
	CID       string
	Val       string
	Neg       bool
	CTS       time.Time
	Exp       *time.Time
	Sig       []byte
	Ver       int
	BlobCID   string
	CreatedAt time.Time
}

// ReviewItemRow mirrors a row in review_item.
type ReviewItemRow struct {
	ID         int64
	Source     string
	SourceRef  *int64
	SubjectURI string
	PreviewDID string // Alternate image host after the original author's account was removed.
	SubjectCID string
	BlobCID    string
	Category   string
	// LabelVal is the specific atproto label val applied for label_applied items
	// (e.g. "porn", "nudity", "sexual", "graphic-media", "currents-ai-generated").
	// Empty for source='ai' items where no label has been applied yet.
	LabelVal  string
	Score     *float32
	Status    string
	Priority  int
	CreatedAt time.Time

	// Populated by list/detail queries via a LEFT JOIN on report when source='report'.
	// Empty strings on non-report items. Surfaces the original report context
	// (raw reasonType, free text, reporter DID) so moderators see what was
	// actually reported, not just the coarse `category` bucket.
	ReportReasonType  string
	ReportReasonText  string
	ReportReporterDID string

	// Author self-attestation state. Disputed = true means the save's author
	// pushed back on the auto-flag; the suspected label still stands but a
	// moderator should weigh the dispute when deciding.
	Disputed   bool
	DisputedAt *time.Time
}

// UpsertBlobModerationState records the latest safety scores for a blob.
// Preserves any existing human decision (harm_state, ai_generated, notes) — only
// safety_scores and updated_at are refreshed on conflict.
func (m *PgStore) UpsertBlobModerationState(ctx context.Context, blobCID string, scores SafetyScores) error {
	scoresJSON, err := json.Marshal(scores)
	if err != nil {
		return err
	}
	_, err = m.pool.Exec(ctx, `
		INSERT INTO blob_moderation_state (blob_cid, safety_scores, decided_by, decided_at)
		VALUES ($1, $2, 'auto', now())
		ON CONFLICT (blob_cid) DO UPDATE
			SET safety_scores = EXCLUDED.safety_scores, updated_at = now()
	`, blobCID, scoresJSON)
	return err
}

// GetBlobModerationState returns the moderation state for a blob, if any.
func (m *PgStore) GetBlobModerationState(ctx context.Context, blobCID string) (*BlobModerationStateRow, error) {
	var row BlobModerationStateRow
	var decidedBy, notes *string
	var scoresJSON []byte
	err := m.pool.QueryRow(ctx, `
		SELECT blob_cid, harm_state, ai_generated, decided_by, decided_at, safety_scores, notes, updated_at
		FROM blob_moderation_state WHERE blob_cid = $1
	`, blobCID).Scan(&row.BlobCID, &row.HarmState, &row.AIGenerated, &decidedBy, &row.DecidedAt, &scoresJSON, &notes, &row.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if decidedBy != nil {
		row.DecidedBy = *decidedBy
	}
	if notes != nil {
		row.Notes = *notes
	}
	if len(scoresJSON) > 0 {
		var s SafetyScores
		if err := json.Unmarshal(scoresJSON, &s); err == nil {
			row.SafetyScores = &s
		}
	}
	return &row, nil
}

// UpsertReviewItem enqueues a moderation review item. Idempotent per (blob_cid, category)
// when blob_cid is set, or per (subject_uri, category) otherwise. Re-enqueueing the
// same blob+axis while a pending entry exists is a no-op.
// Returns true if a new row was created.
func (m *PgStore) UpsertReviewItem(ctx context.Context, item ReviewItemRow) (bool, error) {
	cmd, err := m.pool.Exec(ctx, `
		INSERT INTO review_item (source, source_ref, subject_uri, subject_cid, blob_cid, category, label_val, score, priority)
		SELECT $1, $2, $3, $4, $5, $6, $7, $8, $9
		WHERE NOT EXISTS (
			SELECT 1 FROM review_item
			WHERE (
				($5 <> '' AND blob_cid = $5) OR
				($5 = ''  AND subject_uri = $3)
			)
			AND COALESCE(category, '') = COALESCE($6, '')
			AND status = 'pending'
		)
	`, item.Source, item.SourceRef, item.SubjectURI, nullableString(item.SubjectCID), nullableString(item.BlobCID), nullableString(item.Category), nullableString(item.LabelVal), item.Score, item.Priority)
	if err != nil {
		return false, err
	}
	return cmd.RowsAffected() > 0, nil
}

// InsertLabel writes a signed label row and returns the new id.
func (m *PgStore) InsertLabel(ctx context.Context, l LabelRow) (int64, error) {
	var id int64
	err := m.pool.QueryRow(ctx, `
		INSERT INTO label (src, uri, cid, val, neg, cts, exp, sig, ver, blob_cid)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING id
	`, l.Src, l.URI, nullableString(l.CID), l.Val, l.Neg, l.CTS, l.Exp, l.Sig, l.Ver, nullableString(l.BlobCID)).Scan(&id)
	return id, err
}

// GetLabelsByURIs returns the currently active labels for each requested save URI.
// Active = not negated by a later row with the same (src, uri, val). Returns a map keyed by URI.
func (m *PgStore) GetLabelsByURIs(ctx context.Context, uris []string) (map[string][]LabelRow, error) {
	out := make(map[string][]LabelRow, len(uris))
	if len(uris) == 0 {
		return out, nil
	}
	rows, err := m.pool.Query(ctx, `
		SELECT DISTINCT ON (src, uri, val)
			id, src, uri, COALESCE(cid, ''), val, neg, cts, exp, sig, ver, COALESCE(blob_cid, ''), created_at
		FROM label
		WHERE uri = ANY($1)
		ORDER BY src, uri, val, id DESC
	`, uris)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r LabelRow
		if err := rows.Scan(&r.ID, &r.Src, &r.URI, &r.CID, &r.Val, &r.Neg, &r.CTS, &r.Exp, &r.Sig, &r.Ver, &r.BlobCID, &r.CreatedAt); err != nil {
			return nil, err
		}
		if r.Neg {
			continue // the latest row negates this (src, uri, val) — skip
		}
		out[r.URI] = append(out[r.URI], r)
	}
	return out, rows.Err()
}

// ModerationEventRow mirrors a row in moderation_event.
type ModerationEventRow struct {
	ID         int64
	ActorDID   string
	Action     string
	SubjectURI string
	SubjectCID string
	BlobCID    string
	Payload    json.RawMessage
	CreatedAt  time.Time
}

// QueryLabels returns labels matching uri patterns + optional source DID filter,
// paginated by id. Cursor of 0 means start from the beginning. Returns the rows
// and the next cursor (0 when no more pages).
//
// uriPatterns syntax: per the atproto spec, '*' is the only wildcard and may
// only appear at the end of a pattern. We translate to SQL LIKE by mapping
// '*' → '%'.
func (m *PgStore) QueryLabels(ctx context.Context, uriPatterns, sources []string, cursor int64, limit int) ([]LabelRow, int64, error) {
	if len(uriPatterns) == 0 {
		return nil, 0, nil
	}
	likePatterns := make([]string, len(uriPatterns))
	for i, p := range uriPatterns {
		likePatterns[i] = strings.ReplaceAll(p, "*", "%")
	}
	rows, err := m.pool.Query(ctx, `
		SELECT id, src, uri, COALESCE(cid, ''), val, neg, cts, exp, sig, ver, COALESCE(blob_cid, ''), created_at
		FROM label
		WHERE uri LIKE ANY($1)
		  AND (CARDINALITY($2::text[]) = 0 OR src = ANY($2))
		  AND id > $3
		ORDER BY id ASC
		LIMIT $4
	`, likePatterns, sources, cursor, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []LabelRow
	var nextCursor int64
	for rows.Next() {
		var r LabelRow
		if err := rows.Scan(&r.ID, &r.Src, &r.URI, &r.CID, &r.Val, &r.Neg, &r.CTS, &r.Exp, &r.Sig, &r.Ver, &r.BlobCID, &r.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, r)
		nextCursor = r.ID
	}
	if int64(len(out)) < int64(limit) {
		nextCursor = 0 // no more pages
	}
	return out, nextCursor, rows.Err()
}

// ListLabelsSince returns labels with id > cursor, ordered by id ASC, capped at
// limit. Used by subscribeLabels to deliver backlog on connect before live tailing.
func (m *PgStore) ListLabelsSince(ctx context.Context, cursor int64, limit int) ([]LabelRow, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT id, src, uri, COALESCE(cid, ''), val, neg, cts, exp, sig, ver, COALESCE(blob_cid, ''), created_at
		FROM label
		WHERE id > $1
		ORDER BY id ASC
		LIMIT $2
	`, cursor, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LabelRow
	for rows.Next() {
		var r LabelRow
		if err := rows.Scan(&r.ID, &r.Src, &r.URI, &r.CID, &r.Val, &r.Neg, &r.CTS, &r.Exp, &r.Sig, &r.Ver, &r.BlobCID, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListPendingReviewItems returns the head of the review queue, filtered by
// source and category. Empty string fields match all values, except that an
// empty source omits undisputed 'label_applied' items — those are owner-facing
// dispute notifications (served via ListPendingAttestationsByAuthor), not
// moderator tasks. Once an owner disputes one it surfaces here for review.
// Pass source='label_applied' explicitly to see them all.
// order controls sort: "priority" (default) = priority DESC + created_at ASC,
// "oldest" = created_at ASC, "newest" = created_at DESC.
func (m *PgStore) ListPendingReviewItems(ctx context.Context, source, category, order string, limit, offset int) ([]ReviewItemRow, error) {
	orderClause := "ri.priority DESC, ri.created_at ASC"
	if order == "oldest" {
		orderClause = "ri.created_at ASC"
	} else if order == "newest" {
		orderClause = "ri.created_at DESC"
	}
	rows, err := m.pool.Query(ctx, `
		SELECT ri.id, ri.source, ri.source_ref, ri.subject_uri,
		       COALESCE(ri.subject_cid, ''), COALESCE(ri.blob_cid, ''),
		       COALESCE(ri.category, ''), ri.score, ri.status, ri.priority, ri.created_at,
		       COALESCE(r.reason_type, ''), COALESCE(r.reason_text, ''), COALESCE(r.reporter_did, ''),
		       ri.disputed, ri.disputed_at,
		       COALESCE(CASE WHEN ri.subject_uri='' AND ri.blob_cid IS NOT NULL THEN
		          (SELECT author_did FROM save WHERE pds_blob_cid=ri.blob_cid LIMIT 1) END, '')
		FROM review_item ri
		LEFT JOIN report r ON ri.source = 'report' AND ri.source_ref = r.id
		WHERE ri.status = 'pending'
          AND (ri.subject_deleted_at IS NULL OR ri.subject_deleted_at > now() - interval '30 days')
		  AND ($1 = '' OR ri.source = $1)
		  AND ($1 <> '' OR ri.source <> 'label_applied' OR ri.disputed)
		  AND ($2 = '' OR ri.category = $2)
		ORDER BY `+orderClause+`
		LIMIT $3 OFFSET $4
	`, source, category, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReviewItemRow
	for rows.Next() {
		var r ReviewItemRow
		if err := rows.Scan(
			&r.ID, &r.Source, &r.SourceRef, &r.SubjectURI, &r.SubjectCID, &r.BlobCID,
			&r.Category, &r.Score, &r.Status, &r.Priority, &r.CreatedAt,
			&r.ReportReasonType, &r.ReportReasonText, &r.ReportReporterDID,
			&r.Disputed, &r.DisputedAt, &r.PreviewDID,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetReviewItem returns a single review_item by id, or nil if missing.
func (m *PgStore) GetReviewItem(ctx context.Context, id int64) (*ReviewItemRow, error) {
	var r ReviewItemRow
	err := m.pool.QueryRow(ctx, `
		SELECT ri.id, ri.source, ri.source_ref, ri.subject_uri,
		       COALESCE(ri.subject_cid, ''), COALESCE(ri.blob_cid, ''),
		       COALESCE(ri.category, ''), COALESCE(ri.label_val, ''), ri.score, ri.status, ri.priority, ri.created_at,
		       COALESCE(rep.reason_type, ''), COALESCE(rep.reason_text, ''), COALESCE(rep.reporter_did, ''),
		       ri.disputed, ri.disputed_at,
		       COALESCE(CASE WHEN ri.subject_uri='' AND ri.blob_cid IS NOT NULL THEN
		          (SELECT author_did FROM save WHERE pds_blob_cid=ri.blob_cid LIMIT 1) END, '')
		FROM review_item ri
		LEFT JOIN report rep ON ri.source = 'report' AND ri.source_ref = rep.id
		WHERE ri.id = $1 AND (ri.subject_deleted_at IS NULL OR ri.subject_deleted_at > now() - interval '30 days')
	`, id).Scan(
		&r.ID, &r.Source, &r.SourceRef, &r.SubjectURI, &r.SubjectCID, &r.BlobCID,
		&r.Category, &r.LabelVal, &r.Score, &r.Status, &r.Priority, &r.CreatedAt,
		&r.ReportReasonType, &r.ReportReasonText, &r.ReportReporterDID,
		&r.Disputed, &r.DisputedAt, &r.PreviewDID,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &r, nil
}

// ListPendingAttestationsByAuthor returns pending review_items for blobs that
// the given DID has saved. Joins through blob_cid so all co-owners of a blob
// (original saver + resavers) see the same review_item.
func (m *PgStore) ListPendingAttestationsByAuthor(ctx context.Context, authorDID string, limit int) ([]ReviewItemRow, error) {
	if authorDID == "" {
		return nil, nil
	}
	rows, err := m.pool.Query(ctx, `
		SELECT id, source, source_ref, subject_uri, subject_cid, blob_cid,
		       category, label_val, score, status, priority, created_at,
		       reason_type, reason_text, reporter_did, disputed, disputed_at
		FROM (
			SELECT DISTINCT ON (ri.id)
			       ri.id, ri.source, ri.source_ref, COALESCE(NULLIF(ri.subject_uri,''), s.uri) AS subject_uri,
			       COALESCE(ri.subject_cid, '')  AS subject_cid,
			       COALESCE(ri.blob_cid, '')     AS blob_cid,
			       COALESCE(ri.category, '')     AS category,
			       COALESCE(ri.label_val, '')    AS label_val,
			       ri.score, ri.status, ri.priority, ri.created_at,
			       COALESCE(r.reason_type, '')   AS reason_type,
			       COALESCE(r.reason_text, '')   AS reason_text,
			       COALESCE(r.reporter_did, '')  AS reporter_did,
			       ri.disputed, ri.disputed_at
			FROM review_item ri
			JOIN save s ON s.pds_blob_cid = ri.blob_cid
			LEFT JOIN report r ON ri.source = 'report' AND ri.source_ref = r.id
			WHERE s.author_did = $1
			  AND ri.status = 'pending'
			  AND ri.source IN ('ai', 'label_applied')
			ORDER BY ri.id
		) deduped
		ORDER BY priority DESC, created_at ASC
		LIMIT $2
	`, authorDID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReviewItemRow
	for rows.Next() {
		var r ReviewItemRow
		if err := rows.Scan(
			&r.ID, &r.Source, &r.SourceRef, &r.SubjectURI, &r.SubjectCID, &r.BlobCID,
			&r.Category, &r.LabelVal, &r.Score, &r.Status, &r.Priority, &r.CreatedAt,
			&r.ReportReasonType, &r.ReportReasonText, &r.ReportReporterDID,
			&r.Disputed, &r.DisputedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MarkReviewItemDisputed records an author's dispute of an auto-flag on their
// own content: sets disputed=true and bumps priority by priorityBump. Does NOT
// change status — the suspected label stays up and a moderator still owns the
// decision.
func (m *PgStore) MarkReviewItemDisputed(ctx context.Context, id int64, priorityBump int) error {
	_, err := m.pool.Exec(ctx, `
		UPDATE review_item
		   SET disputed = TRUE,
		       disputed_at = now(),
		       priority = priority + $2
		 WHERE id = $1
		   AND disputed = FALSE
	`, id, priorityBump)
	return err
}

// ResolveLabelAppliedItems resolves any pending 'label_applied' review_items for
// a blob+val. Called when a label is negated: the dispute notification is moot
// once the label it pointed at is gone, so it shouldn't linger on the owner's
// notifications or (if disputed) in the moderator queue.
func (m *PgStore) ResolveLabelAppliedItems(ctx context.Context, blobCID, val string) error {
	if blobCID == "" || val == "" {
		return nil
	}
	_, err := m.pool.Exec(ctx, `
		UPDATE review_item
		   SET status = 'resolved'
		 WHERE source = 'label_applied'
		   AND status = 'pending'
		   AND blob_cid = $1
		   AND label_val = $2
	`, blobCID, val)
	return err
}

// GetSaveAuthor returns the author DID for a save URI, or "" if unknown.
// Used by self-attestation endpoints to enforce ownership.
func (m *PgStore) GetSaveAuthor(ctx context.Context, uri string) (string, error) {
	var did string
	err := m.pool.QueryRow(ctx, `SELECT author_did FROM save WHERE uri = $1`, uri).Scan(&did)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	return did, nil
}

// ResolveReviewItem marks an item resolved or dismissed. resolverDID is required
// (no nil — auto-resolution isn't a thing yet).
func (m *PgStore) ResolveReviewItem(ctx context.Context, id int64, status, resolverDID string) error {
	_, err := m.pool.Exec(ctx, `
		WITH closed AS (
			UPDATE review_item SET status=$2,
				subject_uri=CASE WHEN subject_deleted_at IS NULL THEN subject_uri ELSE '' END,
				subject_cid=CASE WHEN subject_deleted_at IS NULL THEN subject_cid END,
				subject_deleted_at=NULL
			WHERE id=$1 AND status='pending'
			RETURNING source,source_ref,subject_uri,category
		) DELETE FROM report WHERE id IN (
			SELECT source_ref FROM closed WHERE source='report' AND category='account' AND subject_uri=''
		)
	`, id, status)
	return err
}

// CountPendingReviewItemsByBlobCID returns the number of pending review_items
// for a blob. Used by the ignore endpoint to clear harm_state once all items
// are resolved.
func (m *PgStore) CountPendingReviewItemsByBlobCID(ctx context.Context, blobCID string) (int64, error) {
	var count int64
	err := m.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM review_item
		WHERE blob_cid = $1 AND status = 'pending'
	`, blobCID).Scan(&count)
	return count, err
}

// ListSaveURIsByBlobCID returns every save URI sharing the given blob CID, in
// creation order. Used by the admin actions that need to apply a label or
// negation to every save of a moderated image.
func (m *PgStore) ListSaveURIsByBlobCID(ctx context.Context, blobCID string) ([]string, error) {
	if blobCID == "" {
		return nil, nil
	}
	rows, err := m.pool.Query(ctx, `
		SELECT uri FROM save WHERE pds_blob_cid = $1 ORDER BY created_at ASC NULLS LAST, uri ASC
	`, blobCID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// SetHarmState updates blob_moderation_state.harm_state (clean | suspected | blocked).
// Used by TAP enrichment (suspected), the takedown action (blocked), and dismiss/ignore (clean).
func (m *PgStore) SetHarmState(ctx context.Context, blobCID, state, decidedBy, notes string) error {
	_, err := m.pool.Exec(ctx, `
		INSERT INTO blob_moderation_state (blob_cid, harm_state, decided_by, decided_at, notes)
		VALUES ($1, $2, $3, now(), $4)
		ON CONFLICT (blob_cid) DO UPDATE
			SET harm_state = EXCLUDED.harm_state,
			    decided_by = EXCLUDED.decided_by,
			    decided_at = EXCLUDED.decided_at,
			    notes      = EXCLUDED.notes,
			    updated_at = now()
	`, blobCID, state, decidedBy, nullableString(notes))
	return err
}

// ListModerationEventsByBlobCID returns the audit-log entries for a blob, newest first.
func (m *PgStore) ListModerationEventsByBlobCID(ctx context.Context, blobCID string, limit int) ([]ModerationEventRow, error) {
	if blobCID == "" {
		return nil, nil
	}
	rows, err := m.pool.Query(ctx, `
		SELECT id, actor_did, action, COALESCE(subject_uri, ''), COALESCE(subject_cid, ''), COALESCE(blob_cid, ''),
		       payload, created_at
		FROM moderation_event
		WHERE blob_cid = $1
		ORDER BY created_at DESC
		LIMIT $2
	`, blobCID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ModerationEventRow
	for rows.Next() {
		var e ModerationEventRow
		if err := rows.Scan(&e.ID, &e.ActorDID, &e.Action, &e.SubjectURI, &e.SubjectCID, &e.BlobCID, &e.Payload, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ModeratedBlobRow is one card in the moderation history list: a blob with
// activity, its most-recent event, and a deterministic sample save for preview.
type ModeratedBlobRow struct {
	BlobCID       string
	LatestAction  string
	LatestActor   string
	LatestEventAt time.Time
	SampleURI     string // deterministic sample save sharing the blob
	SampleAuthor  string // author_did of SampleURI, for the preview URL
}

// ListModeratedBlobs returns distinct blobs that have moderation_event activity,
// newest activity first, paginated. q (optional) matches a blob_cid prefix OR a
// save uri substring. Each row carries a deterministic sample save (earliest by
// created_at, then uri — same tiebreak as ListSaveURIsByBlobCID) for the preview
// thumbnail; the sample is empty when no save row survives for the blob.
func (m *PgStore) ListModeratedBlobs(ctx context.Context, q string, limit, offset int) ([]ModeratedBlobRow, error) {
	rows, err := m.pool.Query(ctx, `
		WITH latest AS (
			SELECT DISTINCT ON (blob_cid)
			       blob_cid, action, actor_did, created_at
			FROM moderation_event
			WHERE blob_cid IS NOT NULL AND blob_cid <> ''
			ORDER BY blob_cid, created_at DESC, id DESC
		),
		sample AS (
			SELECT DISTINCT ON (pds_blob_cid)
			       pds_blob_cid, uri, author_did
			FROM save
			WHERE pds_blob_cid <> ''
			ORDER BY pds_blob_cid, created_at ASC NULLS LAST, uri ASC
		)
		SELECT l.blob_cid, l.action, l.actor_did, l.created_at,
		       COALESCE(s.uri, ''), COALESCE(s.author_did, '')
		FROM latest l
		LEFT JOIN sample s ON s.pds_blob_cid = l.blob_cid
		WHERE ($1 = ''
		       OR l.blob_cid ILIKE $1 || '%'
		       OR EXISTS (
		           SELECT 1 FROM save sv
		           WHERE sv.pds_blob_cid = l.blob_cid
		             AND sv.uri ILIKE '%' || $1 || '%'
		       ))
		ORDER BY l.created_at DESC
		LIMIT $2 OFFSET $3
	`, q, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ModeratedBlobRow
	for rows.Next() {
		var b ModeratedBlobRow
		if err := rows.Scan(&b.BlobCID, &b.LatestAction, &b.LatestActor, &b.LatestEventAt, &b.SampleURI, &b.SampleAuthor); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// UnclassifiedBlob carries one row from ListUnclassifiedBlobsBatch: a blob CID
// that lacks a blob_moderation_state row, paired with a sample save URI for
// review-item attribution and the existing 768-d embedding for classification.
type UnclassifiedBlob struct {
	BlobCID   string
	SampleURI string
	Embedding []float32
}

// ListUnclassifiedBlobsBatch returns up to limit blobs that have an embedding
// but no blob_moderation_state row yet. Naturally resumable: each successful
// classification adds a blob_moderation_state row, removing it from this set,
// so re-calling with the same limit walks toward exhaustion.
func (m *PgStore) ListUnclassifiedBlobsBatch(ctx context.Context, limit int) ([]UnclassifiedBlob, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT DISTINCT ON (s.pds_blob_cid)
			s.pds_blob_cid, s.uri, vi.embedding
		FROM save s
		JOIN visual_identity vi ON vi.id = s.visual_identity_id
		WHERE vi.embedding IS NOT NULL
		  AND s.pds_blob_cid <> ''
		  AND NOT EXISTS (
		    SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s.pds_blob_cid
		  )
		ORDER BY s.pds_blob_cid, s.created_at ASC NULLS LAST, s.uri ASC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UnclassifiedBlob
	for rows.Next() {
		var b UnclassifiedBlob
		var vec pgvector.Vector
		if err := rows.Scan(&b.BlobCID, &b.SampleURI, &vec); err != nil {
			return nil, err
		}
		b.Embedding = vec.Slice()
		out = append(out, b)
	}
	return out, rows.Err()
}

// Keep provisional classifier decisions separate from published AT Protocol labels.
func (m *PgStore) suspectedCategories(ctx context.Context, blobCIDs []string) (map[string][]string, error) {
	out := make(map[string][]string)
	if len(blobCIDs) == 0 {
		return out, nil
	}
	rows, err := m.pool.Query(ctx, `
        SELECT b.blob_cid, COALESCE(r.category, 'unknown')
        FROM blob_moderation_state b
        LEFT JOIN review_item r ON r.blob_cid=b.blob_cid AND r.status='pending' AND r.source='ai'
        WHERE b.blob_cid = ANY($1) AND b.harm_state='suspected'`, blobCIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid, category string
		if err := rows.Scan(&cid, &category); err != nil {
			return nil, err
		}
		out[cid] = append(out[cid], category)
	}
	return out, rows.Err()
}

// CountUnclassifiedBlobs is a one-shot count of blobs that need backfill.
// Used for progress logging in the backfill CLI.
func (m *PgStore) CountUnclassifiedBlobs(ctx context.Context) (int64, error) {
	var n int64
	err := m.pool.QueryRow(ctx, `
		SELECT COUNT(DISTINCT s.pds_blob_cid)
		FROM save s
		JOIN visual_identity vi ON vi.id = s.visual_identity_id
		WHERE vi.embedding IS NOT NULL
		  AND s.pds_blob_cid <> ''
		  AND NOT EXISTS (
		    SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s.pds_blob_cid
		  )
	`).Scan(&n)
	return n, err
}

// GetActiveLabelsByBlobCID returns the currently-active label values for a blob.
// Used by handleSaveUpsert to materialize labels onto new save URIs sharing the blob.
// Active = latest row per (src, val) is not negated.
func (m *PgStore) GetActiveLabelsByBlobCID(ctx context.Context, blobCID string) ([]string, error) {
	if blobCID == "" {
		return nil, nil
	}
	rows, err := m.pool.Query(ctx, `
		SELECT DISTINCT ON (src, val) val, neg
		FROM label
		WHERE blob_cid = $1
		ORDER BY src, val, id DESC
	`, blobCID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var val string
		var neg bool
		if err := rows.Scan(&val, &neg); err != nil {
			return nil, err
		}
		if !neg {
			out = append(out, val)
		}
	}
	return out, rows.Err()
}

// GetActiveLabelsByBlobCIDs is the batched form of GetActiveLabelsByBlobCID:
// it returns active label values keyed by blob CID for all requested CIDs in a
// single query. Used to hydrate collection-preview labels for a page of cards.
func (m *PgStore) GetActiveLabelsByBlobCIDs(ctx context.Context, blobCIDs []string) (map[string][]string, error) {
	out := make(map[string][]string)
	if len(blobCIDs) == 0 {
		return out, nil
	}
	rows, err := m.pool.Query(ctx, `
		SELECT DISTINCT ON (blob_cid, src, val) blob_cid, val, neg
		FROM label
		WHERE blob_cid = ANY($1)
		ORDER BY blob_cid, src, val, id DESC
	`, blobCIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid, val string
		var neg bool
		if err := rows.Scan(&cid, &val, &neg); err != nil {
			return nil, err
		}
		if !neg {
			out[cid] = append(out[cid], val)
		}
	}
	return out, rows.Err()
}

// SelfLabelBackfillRow is a historical URI-scoped self-label paired with the
// blob CID of its save. Used by the self-label backfill to make the label
// blob-keyed so it propagates like a newly-declared one.
type SelfLabelBackfillRow struct {
	URI     string
	Val     string
	BlobCID string
}

// ListURIScopedSelfLabels returns active self-labels that predate blob-keyed
// propagation: label rows with NULL blob_cid whose val is a content-warning
// value, joined to their save's blob CID. Moderator/auto labels always carry a
// blob_cid, so the NULL filter isolates self-labels.
func (m *PgStore) ListURIScopedSelfLabels(ctx context.Context) ([]SelfLabelBackfillRow, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT l.uri, l.val, s.pds_blob_cid
		FROM label l
		JOIN save s ON s.uri = l.uri
		WHERE l.blob_cid IS NULL
		  AND l.neg = FALSE
		  AND l.val = ANY($1)
		  AND s.pds_blob_cid <> ''
	`, selfLabelValsList())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SelfLabelBackfillRow
	for rows.Next() {
		var r SelfLabelBackfillRow
		if err := rows.Scan(&r.URI, &r.Val, &r.BlobCID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetSelfLabelBlobCID backfills blob_cid onto a historical URI-scoped self-label
// so it joins the blob's active-label set and propagates to future resaves.
func (m *PgStore) SetSelfLabelBlobCID(ctx context.Context, uri, val, blobCID string) error {
	_, err := m.pool.Exec(ctx, `
		UPDATE label SET blob_cid = $3
		WHERE uri = $1 AND val = $2 AND blob_cid IS NULL AND neg = FALSE
	`, uri, val, blobCID)
	return err
}

// InsertReport persists a user-submitted report and returns the new id.
func (m *PgStore) InsertReport(ctx context.Context, reporterDID, subjectURI, subjectCID, reasonType, reasonText string) (int64, error) {
	var id int64
	err := m.pool.QueryRow(ctx, `
		INSERT INTO report (reporter_did, subject_uri, subject_cid, reason_type, reason_text)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id
	`, reporterDID, subjectURI, nullableString(subjectCID), reasonType, nullableString(reasonText)).Scan(&id)
	return id, err
}

// InsertModerationEvent appends an audit-log entry.
func (m *PgStore) InsertModerationEvent(ctx context.Context, actorDID, action, subjectURI, subjectCID, blobCID string, payload []byte) error {
	_, err := m.pool.Exec(ctx, `
		INSERT INTO moderation_event (actor_did, action, subject_uri, subject_cid, blob_cid, payload)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, actorDID, action, nullableString(subjectURI), nullableString(subjectCID), nullableString(blobCID), nullableJSON(payload))
	return err
}

// IsModerator returns the moderator's role if the DID is active, or empty string.
func (m *PgStore) IsModerator(ctx context.Context, did string) (string, error) {
	var role string
	err := m.pool.QueryRow(ctx, `
		SELECT role FROM moderator WHERE did = $1 AND disabled_at IS NULL
	`, did).Scan(&role)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	return role, nil
}

// RegistrationBucket is one UTC-day bucket of new user registrations.
type RegistrationBucket struct {
	Date  time.Time
	Count int
}

// RegistrationsByDay returns the count of users first indexed on each UTC day,
// ordered oldest-first. Only days with at least one registration appear; the
// caller (or the client) fills gaps and re-buckets to coarser granularities.
func (m *PgStore) RegistrationsByDay(ctx context.Context) ([]RegistrationBucket, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT date_trunc('day', created_at AT TIME ZONE 'UTC') AS day, count(*)
		FROM "user"
		GROUP BY day
		ORDER BY day
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var buckets []RegistrationBucket
	for rows.Next() {
		var b RegistrationBucket
		if err := rows.Scan(&b.Date, &b.Count); err != nil {
			return nil, err
		}
		buckets = append(buckets, b)
	}
	return buckets, rows.Err()
}

func (m *PgStore) UpsertFollow(ctx context.Context, uri, followerDID, subjectDID string) error {
	_, err := m.pool.Exec(ctx, `
		INSERT INTO follow (uri, follower_did, subject_did)
		VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING
	`, uri, followerDID, subjectDID)
	return err
}

func (m *PgStore) DeleteFollow(ctx context.Context, uri string) error {
	_, err := m.pool.Exec(ctx, `DELETE FROM follow WHERE uri = $1`, uri)
	return err
}

func (m *PgStore) UpsertFavourite(ctx context.Context, uri, viewerDID, collectionURI string) error {
	_, err := m.pool.Exec(ctx, `
		INSERT INTO favourite_collection (uri, viewer_did, collection_uri)
		VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING
	`, uri, viewerDID, collectionURI)
	return err
}

func (m *PgStore) DeleteFavourite(ctx context.Context, uri string) error {
	_, err := m.pool.Exec(ctx, `DELETE FROM favourite_collection WHERE uri = $1`, uri)
	return err
}

// GetFollowURI returns the AT-URI of the follow record from followerDID to subjectDID, or "" if none.
func (m *PgStore) GetFollowURI(ctx context.Context, followerDID, subjectDID string) (string, error) {
	var uri string
	err := m.pool.QueryRow(ctx, `
		SELECT uri FROM follow WHERE follower_did = $1 AND subject_did = $2
	`, followerDID, subjectDID).Scan(&uri)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	return uri, nil
}

// FollowURIs returns the viewer's follow records for the requested actors.
func (m *PgStore) FollowURIs(ctx context.Context, viewerDID string, actorDIDs []string) (map[string]string, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT subject_did, uri FROM follow
		WHERE follower_did = $1 AND subject_did = ANY($2)
	`, viewerDID, actorDIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	follows := make(map[string]string)
	for rows.Next() {
		var did, uri string
		if err := rows.Scan(&did, &uri); err != nil {
			return nil, err
		}
		follows[did] = uri
	}
	return follows, rows.Err()
}

// CountFollows returns how many actors follow did (followers) and how many did follows (follows).
func (m *PgStore) CountFollows(ctx context.Context, did string) (followers, follows int, err error) {
	err = m.pool.QueryRow(ctx, `
		SELECT
			(SELECT COUNT(*) FROM follow WHERE subject_did = $1 AND follower_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $1)),
			(SELECT COUNT(*) FROM follow WHERE follower_did = $1 AND subject_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $1))
	`, did).Scan(&followers, &follows)
	return
}

// GetFollowers returns the actors that follow subjectDID, newest follow first.
func (m *PgStore) GetFollowers(ctx context.Context, subjectDID string, limit, offset int, viewer string) ([]ActorRow, error) {
	return m.queryFollowActors(ctx, `
		SELECT u.did, COALESCE(u.handle, ''), COALESCE(u.display_name, ''), COALESCE(u.description, ''),
		       COALESCE(u.pronouns, ''), COALESCE(u.website, ''), COALESCE(u.avatar, ''), COALESCE(u.banner, ''), u.created_at
		FROM follow f
		JOIN "user" u ON u.did = f.follower_did
		WHERE f.subject_did = $1
		  AND u.did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $1) AND u.did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $4)
		ORDER BY f.created_at DESC
		LIMIT $2 OFFSET $3
	`, subjectDID, limit, offset, viewer)
}

// GetFollows returns the actors that followerDID follows, newest follow first.
func (m *PgStore) GetFollows(ctx context.Context, followerDID string, limit, offset int, viewer string) ([]ActorRow, error) {
	return m.queryFollowActors(ctx, `
		SELECT u.did, COALESCE(u.handle, ''), COALESCE(u.display_name, ''), COALESCE(u.description, ''),
		       COALESCE(u.pronouns, ''), COALESCE(u.website, ''), COALESCE(u.avatar, ''), COALESCE(u.banner, ''), u.created_at
		FROM follow f
		JOIN "user" u ON u.did = f.subject_did
		WHERE f.follower_did = $1
		  AND u.did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $1) AND u.did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $4)
		ORDER BY f.created_at DESC
		LIMIT $2 OFFSET $3
	`, followerDID, limit, offset, viewer)
}

func (m *PgStore) queryFollowActors(ctx context.Context, query, did string, limit, offset int, viewer string) ([]ActorRow, error) {
	rows, err := m.pool.Query(ctx, query, did, limit, offset, viewer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []ActorRow
	for rows.Next() {
		var row ActorRow
		if err := rows.Scan(&row.DID, &row.Handle, &row.DisplayName, &row.Description, &row.Pronouns, &row.Website, &row.Avatar, &row.Banner, &row.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

// FindFollowableCurrentsUsers returns the Currents users among candidateDIDs that
// viewerDID does not already follow (excluding the viewer themselves) — the
// candidates for the "import Bluesky follows" dialog. Reuses the ActorRow shape.
func (m *PgStore) FindFollowableCurrentsUsers(ctx context.Context, viewerDID string, candidateDIDs []string) ([]ActorRow, error) {
	if len(candidateDIDs) == 0 {
		return nil, nil
	}
	rows, err := m.pool.Query(ctx, `
		SELECT u.did, COALESCE(u.handle, ''), COALESCE(u.display_name, ''), COALESCE(u.description, ''),
		       COALESCE(u.pronouns, ''), COALESCE(u.website, ''), COALESCE(u.avatar, ''), COALESCE(u.banner, ''), u.created_at
		FROM "user" u
		WHERE u.did = ANY($2)
		  AND u.did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $1)
		  AND u.did <> $1
		  AND NOT EXISTS (SELECT 1 FROM follow f WHERE f.follower_did = $1 AND f.subject_did = u.did)
		ORDER BY u.display_name NULLS LAST, u.handle
	`, viewerDID, candidateDIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []ActorRow
	for rows.Next() {
		var row ActorRow
		if err := rows.Scan(&row.DID, &row.Handle, &row.DisplayName, &row.Description, &row.Pronouns, &row.Website, &row.Avatar, &row.Banner, &row.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

// FollowerNotificationRow is one entry in a user's Activity feed: someone who
// followed them, plus whether the viewer follows that person back.
type FollowerNotificationRow struct {
	DID           string
	Handle        string
	DisplayName   string
	Avatar        string
	FollowedAt    time.Time
	FollowBackURI string // AT-URI of the viewer's follow-back record, "" if not following back
}

// ListFollowerNotifications returns the actors that follow did (newest first),
// joined with each one's follow-back record from did (for the "Following" state).
func (m *PgStore) ListFollowerNotifications(ctx context.Context, did string, limit, offset int) ([]FollowerNotificationRow, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT u.did, COALESCE(u.handle, ''), COALESCE(u.display_name, ''), COALESCE(u.avatar, ''),
		       f.created_at, COALESCE(fb.uri, '')
		FROM follow f
		JOIN "user" u ON u.did = f.follower_did
		LEFT JOIN follow fb ON fb.follower_did = $1 AND fb.subject_did = f.follower_did
		WHERE f.subject_did = $1
		  AND u.did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $1)
		ORDER BY f.created_at DESC
		LIMIT $2 OFFSET $3
	`, did, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []FollowerNotificationRow
	for rows.Next() {
		var row FollowerNotificationRow
		if err := rows.Scan(&row.DID, &row.Handle, &row.DisplayName, &row.Avatar, &row.FollowedAt, &row.FollowBackURI); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

// CountFollowersSince counts how many actors followed did after the given time.
func (m *PgStore) CountFollowersSince(ctx context.Context, did string, since time.Time) (int, error) {
	var n int
	err := m.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM follow WHERE subject_did = $1
		  AND follower_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $1) AND created_at > $2
	`, did, since).Scan(&n)
	return n, err
}

// GetSocialSeenAt returns when the user last marked their Activity tab seen, or
// the zero time if they never have (so every follower counts as unseen).
func (m *PgStore) GetSocialSeenAt(ctx context.Context, did string) (time.Time, error) {
	var t time.Time
	err := m.pool.QueryRow(ctx, `
		SELECT social_seen_at FROM notification_seen WHERE viewer_did = $1
	`, did).Scan(&t)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, nil
	}
	return t, err
}

// MarkSocialSeen records that the user has seen their Activity tab as of now.
func (m *PgStore) MarkSocialSeen(ctx context.Context, did string) error {
	_, err := m.pool.Exec(ctx, `
		INSERT INTO notification_seen (viewer_did, social_seen_at)
		VALUES ($1, NOW())
		ON CONFLICT (viewer_did) DO UPDATE SET social_seen_at = NOW()
	`, did)
	return err
}

func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullableJSON(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}
