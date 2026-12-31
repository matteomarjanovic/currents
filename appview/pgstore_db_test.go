package main

// DB-backed regression tests for PgStore queries. They run only when
// TEST_DATABASE_URL is set (e.g. against the dev compose Postgres:
//
//	TEST_DATABASE_URL=postgres://appview:appview@localhost:5432/appview_test go test ./...
//
// The database name must end in _test: the suite creates it if missing, drops
// and recreates its public schema, and runs every embedded migration — so each
// run also verifies the migrations apply cleanly from scratch.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/sessions"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	testStoreOnce sync.Once
	testStore     *PgStore
	testStoreErr  error
)

func newTestStore(t *testing.T) *PgStore {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping DB-backed regression tests")
	}
	testStoreOnce.Do(func() {
		testStore, testStoreErr = openTestStore(dsn)
	})
	if testStoreErr != nil {
		t.Fatalf("opening test store: %v", testStoreErr)
	}
	truncateAll(t, testStore)
	return testStore
}

func openTestStore(dsn string) (*PgStore, error) {
	ctx := context.Background()
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(cfg.Database, "_test") {
		return nil, fmt.Errorf("TEST_DATABASE_URL database %q must end in _test (the suite wipes its schema)", cfg.Database)
	}

	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "3D000" { // invalid_catalog_name
			return nil, err
		}
		admin := cfg.Copy()
		admin.Database = "postgres"
		adminConn, err := pgx.ConnectConfig(ctx, admin)
		if err != nil {
			return nil, err
		}
		_, err = adminConn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{cfg.Database}.Sanitize())
		adminConn.Close(ctx)
		if err != nil {
			return nil, err
		}
		if conn, err = pgx.ConnectConfig(ctx, cfg); err != nil {
			return nil, err
		}
	}
	_, err = conn.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`)
	conn.Close(ctx)
	if err != nil {
		return nil, err
	}

	return NewPgStore(ctx, &PgStoreConfig{
		DSN:                       dsn,
		SessionExpiryDuration:     time.Hour,
		SessionInactivityDuration: time.Hour,
		AuthRequestExpiryDuration: time.Hour,
		HiddenDIDs:                []string{}, // nil would encode as SQL NULL in `<> ALL($n)` filters
	})
}

func truncateAll(t *testing.T, s *PgStore) {
	t.Helper()
	_, err := s.pool.Exec(context.Background(), `
		DELETE FROM ml_control WHERE revision > 0;
		TRUNCATE ml_request, ml_exclusion, save, collection, "user", follow, actor_block, favourite_collection, pinned_collection,
			global_feed_snapshot,
			visual_identity, visual_identity_color, cluster, color_trial, polar_subscription, seen_feature, recent_search, feed_pref, hidden_feed_image,
			label, external_label, external_label_cursor, blob_moderation_state, review_item, report, moderation_event,
			import_session, import_upload_budget, admin, operations_job_run, operations_host_snapshot, blob_enrichment_failure,
			collection_delete_job, orphan_record, jetstream_backfill, jetstream_repo, jetstream_cursor, tap_deleted_repo
		RESTART IDENTITY CASCADE
	`)
	if err != nil {
		t.Fatalf("truncating tables: %v", err)
	}
	if _, err := s.pool.Exec(context.Background(), `INSERT INTO jetstream_cursor (singleton, seq) VALUES (TRUE, 0)`); err != nil {
		t.Fatalf("resetting Jetstream cursor: %v", err)
	}
}

var testBase = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func TestFollowListViewerState(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const viewer = "did:plc:viewer"
	const subject = "did:plc:subject"
	const alice = "did:plc:alice"
	const bob = "did:plc:bob"
	for _, did := range []string{viewer, subject, alice, bob} {
		if err := s.CreateUser(ctx, UserRecord{DID: did, Handle: did[8:] + ".test", CreatedAt: testBase}); err != nil {
			t.Fatal(err)
		}
	}
	for i, pair := range [][2]string{
		{subject, alice}, {subject, bob}, {alice, subject}, {bob, subject},
		{viewer, alice}, {viewer, "did:plc:outside"}, {"did:plc:other", bob},
	} {
		uri := fmt.Sprintf("at://%s/is.currents.graph.follow/%d", pair[0], i)
		if err := s.UpsertFollow(ctx, uri, pair[0], pair[1]); err != nil {
			t.Fatal(err)
		}
	}
	wantURI := "at://" + viewer + "/is.currents.graph.follow/4"
	follows, err := s.FollowURIs(ctx, viewer, []string{alice, bob})
	if err != nil || len(follows) != 1 || follows[alice] != wantURI {
		t.Fatalf("viewer follows = %v, %v", follows, err)
	}
	empty, err := s.FollowURIs(ctx, viewer, []string{})
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty follows = %v, %v", empty, err)
	}
	srv := &Server{Store: s, CookieStore: sessions.NewCookieStore([]byte("follow-list-test"))}
	token, err := srv.encodeSessionToken(viewer, "session", "viewer.test")
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"followers", "follows"} {
		for _, authenticated := range []bool{false, true} {
			req := httptest.NewRequest("GET", "/?actor="+subject, nil)
			if authenticated {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			res := httptest.NewRecorder()
			srv.xrpcFollowList(res, req, kind)
			var body map[string][]struct {
				DID    string `json:"did"`
				Viewer *struct {
					Following string `json:"following"`
				} `json:"viewer"`
			}
			if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &body) != nil || len(body[kind]) != 2 {
				t.Fatalf("%s authenticated=%v: %d %s", kind, authenticated, res.Code, res.Body.String())
			}
			for _, actor := range body[kind] {
				if authenticated && actor.DID == alice {
					if actor.Viewer == nil || actor.Viewer.Following != wantURI {
						t.Fatalf("%s Alice viewer state = %+v", kind, actor.Viewer)
					}
				} else if actor.Viewer != nil {
					t.Fatalf("%s unexpected viewer state for %s: %+v", kind, actor.DID, actor.Viewer)
				}
			}
		}
	}
}

func TestAdminOperationsAccess(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const did = "did:plc:operator"

	emptyRuns, err := s.LatestOperationsJobRuns(ctx)
	if err != nil || emptyRuns == nil || len(emptyRuns) != 0 {
		t.Fatalf("empty operations runs = %#v, %v; want non-nil empty slice", emptyRuns, err)
	}
	emptyHosts, err := s.LatestOperationsHostSnapshots(ctx)
	if err != nil || emptyHosts == nil || len(emptyHosts) != 0 {
		t.Fatalf("empty host snapshots = %#v, %v; want non-nil empty slice", emptyHosts, err)
	}

	allowed, err := s.IsAdmin(ctx, did)
	if err != nil || allowed {
		t.Fatalf("ungranted admin = %v, %v; want false, nil", allowed, err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO admin (did) VALUES ($1)`, did); err != nil {
		t.Fatal(err)
	}
	allowed, err = s.IsAdmin(ctx, did)
	if err != nil || !allowed {
		t.Fatalf("granted admin = %v, %v; want true, nil", allowed, err)
	}

	payload := json.RawMessage(`{"host":"main","memory":{"totalBytes":8}}`)
	if err := s.UpsertOperationsHostSnapshot(ctx, "main", payload); err != nil {
		t.Fatal(err)
	}
	hosts, err := s.LatestOperationsHostSnapshots(ctx)
	if err != nil || len(hosts) != 1 || hosts[0].Host != "main" {
		t.Fatalf("host snapshots = %#v, %v", hosts, err)
	}
	var savedPayload map[string]any
	if err := json.Unmarshal(hosts[0].Payload, &savedPayload); err != nil || savedPayload["host"] != "main" {
		t.Fatalf("saved host payload = %s, %v", hosts[0].Payload, err)
	}

	if _, err := s.pool.Exec(ctx, `
		INSERT INTO operations_job_run (job, status, started_at, finished_at, details)
		VALUES
			('postgres_backup', 'success', now() - interval '2 hours', now() - interval '2 hours', '{}'),
			('postgres_backup', 'failed', now() - interval '1 hour', now() - interval '1 hour', '{}'),
			('clustering', 'success', now() - interval '1 hour', now() - interval '1 hour', '{"points": 123}')
	`); err != nil {
		t.Fatal(err)
	}
	runs, err := s.LatestOperationsJobRuns(ctx)
	if err != nil || len(runs) != 2 {
		t.Fatalf("latest operations runs = %#v, %v", runs, err)
	}
	for _, run := range runs {
		if run.Job == "postgres_backup" && run.Status != "failed" {
			t.Fatalf("backup run = %q; want latest failed run", run.Status)
		}
	}
}

func seedCollection(t *testing.T, s *PgStore, uri, author, name, parentURI string, createdAt time.Time) {
	t.Helper()
	if err := s.UpsertCollection(context.Background(), uri, "cid-"+name, author, name, "", parentURI, &createdAt); err != nil {
		t.Fatalf("seeding collection %s: %v", uri, err)
	}
}

func seedImageSave(t *testing.T, s *PgStore, uri, author, collectionURI, blobCID string, quality float32, createdAt time.Time) {
	t.Helper()
	err := s.UpsertSave(context.Background(), UpsertSaveParams{
		URI:           uri,
		AuthorDID:     author,
		CollectionURI: collectionURI,
		PdsBlobCID:    blobCID,
		ContentNSID:   "is.currents.content.image",
		CreatedAt:     &createdAt,
		QualityScore:  &quality,
	})
	if err != nil {
		t.Fatalf("seeding save %s: %v", uri, err)
	}
}

func previewsOf(row CollectionRow) []string {
	return row.PreviewBlobs
}

// TestSearchCollections pins the rollup semantics of the aggregate-once
// rewrite: save_count and last_saved_at include section saves (and count
// blocked blobs — only previews exclude them), previews prefer direct saves
// over section saves ordered by quality, ordering is by rollup save count,
// and viewer favourites hydrate FavouriteURI.
func TestSearchCollections(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	author := "did:plc:author"
	viewer := "did:plc:viewer"

	alpha := "at://" + author + "/is.currents.feed.collection/alpha"
	alphaSec := "at://" + author + "/is.currents.feed.collection/alphasec"
	beta := "at://" + author + "/is.currents.feed.collection/beta"
	zeta := "at://" + author + "/is.currents.feed.collection/zeta"
	seedCollection(t, s, alpha, author, "Alpha Art", "", testBase.Add(3*time.Hour))
	seedCollection(t, s, alphaSec, author, "Alpha Detail", alpha, testBase.Add(3*time.Hour))
	seedCollection(t, s, beta, author, "Beta Art", "", testBase.Add(2*time.Hour))
	seedCollection(t, s, zeta, author, "Zeta", "", testBase.Add(1*time.Hour))

	saveURI := func(rkey string) string { return "at://" + author + "/is.currents.feed.save/" + rkey }
	seedImageSave(t, s, saveURI("a1"), author, alpha, "blob-a1", 0.9, testBase.Add(10*time.Minute))
	seedImageSave(t, s, saveURI("a2"), author, alpha, "blob-a2", 0.5, testBase.Add(20*time.Minute))
	seedImageSave(t, s, saveURI("a3"), author, alpha, "blob-blocked", 0.99, testBase.Add(30*time.Minute))
	seedImageSave(t, s, saveURI("s1"), author, alphaSec, "blob-s1", 0.7, testBase.Add(40*time.Minute))
	seedImageSave(t, s, saveURI("s2"), author, alphaSec, "blob-s2", 0.1, testBase.Add(50*time.Minute))
	seedImageSave(t, s, saveURI("b1"), author, beta, "blob-b1", 0.8, testBase.Add(5*time.Minute))
	seedImageSave(t, s, saveURI("z1"), author, zeta, "blob-z1", 0.8, testBase.Add(5*time.Minute))

	if err := s.SetHarmState(ctx, "blob-blocked", HarmStateBlocked, "auto", ""); err != nil {
		t.Fatalf("SetHarmState: %v", err)
	}
	favURI := "at://" + viewer + "/is.currents.feed.favourite/f1"
	if err := s.UpsertFavourite(ctx, favURI, viewer, beta); err != nil {
		t.Fatalf("UpsertFavourite: %v", err)
	}

	rows, err := s.SearchCollections(ctx, "art", viewer, 10, 0)
	if err != nil {
		t.Fatalf("SearchCollections: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("len(rows) = %d, want 2 (%#v)", len(rows), rows)
	}

	a := rows[0]
	if a.URI != alpha {
		t.Fatalf("rows[0].URI = %s, want alpha (higher rollup save count first)", a.URI)
	}
	if a.SaveCount != 5 {
		t.Fatalf("alpha SaveCount = %d, want 5 (2 direct + 1 blocked + 2 section)", a.SaveCount)
	}
	if a.LastSavedAt == nil || !a.LastSavedAt.Equal(testBase.Add(50*time.Minute)) {
		t.Fatalf("alpha LastSavedAt = %v, want section save time", a.LastSavedAt)
	}
	if a.AuthorDID != author {
		t.Fatalf("alpha AuthorDID = %q, want %q", a.AuthorDID, author)
	}
	wantPreviews := []string{
		saveURI("a1") + ",blob-a1", // direct saves first, by quality desc
		saveURI("a2") + ",blob-a2",
		saveURI("s1") + ",blob-s1", // then section saves; blocked blob excluded
		saveURI("s2") + ",blob-s2",
	}
	if got := previewsOf(a); !equalStrings(got, wantPreviews) {
		t.Fatalf("alpha previews = %v, want %v", got, wantPreviews)
	}

	b := rows[1]
	if b.URI != beta || b.SaveCount != 1 {
		t.Fatalf("rows[1] = %s (count %d), want beta with 1 save", b.URI, b.SaveCount)
	}
	if b.FavouriteCount != 1 {
		t.Fatalf("beta FavouriteCount = %d, want 1", b.FavouriteCount)
	}
	if b.FavouriteURI == nil || *b.FavouriteURI != favURI {
		t.Fatalf("beta FavouriteURI = %v, want %s", b.FavouriteURI, favURI)
	}

	// Offset pagination continues the save-count ordering.
	page, err := s.SearchCollections(ctx, "art", "", 1, 1)
	if err != nil {
		t.Fatalf("SearchCollections offset: %v", err)
	}
	if len(page) != 1 || page[0].URI != beta {
		t.Fatalf("offset page = %#v, want [beta]", page)
	}
	if page[0].FavouriteURI != nil {
		t.Fatal("unauthenticated FavouriteURI should be nil")
	}

	// The count subquery keeps empty matches. A separately matching section
	// contributes to its own row and its parent exactly once.
	seedCollection(t, s, zeta+"empty", author, "Empty Art", "", testBase)
	seedCollection(t, s, alphaSec, author, "Art Detail", alpha, testBase)
	matches, err := s.SearchCollections(ctx, "art", viewer, 3, 0)
	if err != nil || len(matches) != 3 || matches[0].SaveCount != 5 ||
		matches[1].URI != alphaSec || matches[1].SaveCount != 2 || matches[2].URI != beta {
		t.Fatalf("section ranking: %+v, %v", matches, err)
	}
	empty, err := s.SearchCollections(ctx, "art", viewer, 3, 3)
	if err != nil || len(empty) != 1 || empty[0].SaveCount != 0 || empty[0].LastSavedAt != nil {
		t.Fatalf("empty collection: %+v, %v", empty, err)
	}

	none, err := s.SearchCollections(ctx, "nomatch", "", 10, 0)
	if err != nil {
		t.Fatalf("SearchCollections nomatch: %v", err)
	}
	if len(none) != 0 {
		t.Fatalf("nomatch returned %d rows", len(none))
	}
}

// TestGetImageCollectionsPage pins: collections are matched by shared blob CID
// across the network, unsorted saves (collection_uri = ”) never surface,
// ordering is favourite count then recency, and blocked target blobs return
// nothing.
func TestGetImageCollectionsPage(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	author := "did:plc:author"
	other := "did:plc:other"
	viewer := "did:plc:viewer"

	alpha := "at://" + author + "/is.currents.feed.collection/alpha"
	beta := "at://" + author + "/is.currents.feed.collection/beta"
	gamma := "at://" + other + "/is.currents.feed.collection/gamma"
	seedCollection(t, s, alpha, author, "Alpha", "", testBase.Add(1*time.Hour))
	seedCollection(t, s, beta, author, "Beta", "", testBase.Add(2*time.Hour))
	seedCollection(t, s, gamma, other, "Gamma", "", testBase.Add(3*time.Hour))

	target := "at://" + author + "/is.currents.feed.save/x1"
	seedImageSave(t, s, target, author, alpha, "blob-x", 0.9, testBase)
	seedImageSave(t, s, "at://"+author+"/is.currents.feed.save/x2", author, beta, "blob-x", 0.9, testBase)
	seedImageSave(t, s, "at://"+author+"/is.currents.feed.save/x3", author, "", "blob-x", 0.9, testBase) // unsorted
	seedImageSave(t, s, "at://"+other+"/is.currents.feed.save/x4", other, gamma, "blob-x", 0.9, testBase)

	for i, fav := range []string{"did:plc:fan1", "did:plc:fan2"} {
		uri := fmt.Sprintf("at://%s/is.currents.feed.favourite/g%d", fav, i)
		if err := s.UpsertFavourite(ctx, uri, fav, gamma); err != nil {
			t.Fatalf("UpsertFavourite: %v", err)
		}
	}
	favURI := "at://" + viewer + "/is.currents.feed.favourite/b1"
	if err := s.UpsertFavourite(ctx, favURI, viewer, beta); err != nil {
		t.Fatalf("UpsertFavourite: %v", err)
	}

	rows, err := s.GetImageCollectionsPage(ctx, target, viewer, 10, 0)
	if err != nil {
		t.Fatalf("GetImageCollectionsPage: %v", err)
	}
	var uris []string
	for _, r := range rows {
		uris = append(uris, r.URI)
	}
	if !equalStrings(uris, []string{gamma, beta, alpha}) {
		t.Fatalf("collection order = %v, want [gamma beta alpha] (favourite count, then recency)", uris)
	}
	if rows[0].FavouriteCount != 2 || rows[0].AuthorDID != other {
		t.Fatalf("gamma row = %+v, want 2 favourites by %s", rows[0], other)
	}
	if rows[1].FavouriteURI == nil || *rows[1].FavouriteURI != favURI {
		t.Fatalf("beta FavouriteURI = %v, want %s", rows[1].FavouriteURI, favURI)
	}
	if rows[2].SaveCount != 1 || !equalStrings(previewsOf(rows[2]), []string{"at://" + author + "/is.currents.feed.save/x1,blob-x"}) {
		t.Fatalf("alpha row = %+v, want 1 save and its preview", rows[2])
	}

	// A blocked target blob surfaces no collections at all.
	blocked := "at://" + author + "/is.currents.feed.save/y1"
	seedImageSave(t, s, blocked, author, alpha, "blob-y", 0.9, testBase)
	if err := s.SetHarmState(ctx, "blob-y", HarmStateBlocked, "auto", ""); err != nil {
		t.Fatalf("SetHarmState: %v", err)
	}
	rows, err = s.GetImageCollectionsPage(ctx, blocked, "", 10, 0)
	if err != nil {
		t.Fatalf("GetImageCollectionsPage blocked: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("blocked blob returned %d collections, want 0", len(rows))
	}
}

// TestGetCollectionByURI pins the scope-join rewrite: save_count rolls up
// section saves, previews prefer direct saves, and unknown URIs return nil.
func TestGetCollectionByURI(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	author := "did:plc:author"
	viewer := "did:plc:viewer"

	alpha := "at://" + author + "/is.currents.feed.collection/alpha"
	alphaSec := "at://" + author + "/is.currents.feed.collection/alphasec"
	seedCollection(t, s, alpha, author, "Alpha", "", testBase)
	seedCollection(t, s, alphaSec, author, "Alpha Detail", alpha, testBase)

	seedImageSave(t, s, "at://"+author+"/is.currents.feed.save/a1", author, alpha, "blob-a1", 0.5, testBase)
	seedImageSave(t, s, "at://"+author+"/is.currents.feed.save/s1", author, alphaSec, "blob-s1", 0.9, testBase)

	favURI := "at://" + viewer + "/is.currents.feed.favourite/f1"
	if err := s.UpsertFavourite(ctx, favURI, viewer, alpha); err != nil {
		t.Fatalf("UpsertFavourite: %v", err)
	}

	row, err := s.GetCollectionByURI(ctx, alpha, viewer)
	if err != nil {
		t.Fatalf("GetCollectionByURI: %v", err)
	}
	if row == nil {
		t.Fatal("GetCollectionByURI returned nil for existing collection")
	}
	if row.SaveCount != 2 {
		t.Fatalf("SaveCount = %d, want 2 (direct + section)", row.SaveCount)
	}
	// Direct save first despite the section save's higher quality.
	want := []string{"at://" + author + "/is.currents.feed.save/a1,blob-a1", "at://" + author + "/is.currents.feed.save/s1,blob-s1"}
	if !equalStrings(previewsOf(*row), want) {
		t.Fatalf("previews = %v, want %v", row.PreviewBlobs, want)
	}
	if row.FavouriteCount != 1 || row.FavouriteURI == nil || *row.FavouriteURI != favURI {
		t.Fatalf("favourite hydration = (%d, %v), want (1, %s)", row.FavouriteCount, row.FavouriteURI, favURI)
	}

	section, err := s.GetCollectionByURI(ctx, alphaSec, "")
	if err != nil {
		t.Fatalf("GetCollectionByURI section: %v", err)
	}
	if section == nil || section.ParentURI != alpha || section.SaveCount != 1 {
		t.Fatalf("section row = %+v, want parent alpha with 1 save", section)
	}

	missing, err := s.GetCollectionByURI(ctx, "at://nope", "")
	if err != nil {
		t.Fatalf("GetCollectionByURI missing: %v", err)
	}
	if missing != nil {
		t.Fatalf("missing collection = %+v, want nil", missing)
	}
}

// TestGetActorCollectionsPage pins the profile listing: parent="root" returns
// only root collections (sections never surface as their own cards), each
// root's SectionCount reflects its children, and saveCount rolls in section
// saves. Without the parent filter, sections would consume the page budget and
// hide roots on section-heavy accounts.
func TestGetActorCollectionsPage(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	author := "did:plc:author"

	alpha := "at://" + author + "/is.currents.feed.collection/alpha"
	alphaSec1 := "at://" + author + "/is.currents.feed.collection/alphasec1"
	alphaSec2 := "at://" + author + "/is.currents.feed.collection/alphasec2"
	beta := "at://" + author + "/is.currents.feed.collection/beta"
	seedCollection(t, s, alpha, author, "Alpha", "", testBase.Add(3*time.Hour))
	seedCollection(t, s, alphaSec1, author, "Alpha Detail 1", alpha, testBase.Add(2*time.Hour))
	seedCollection(t, s, alphaSec2, author, "Alpha Detail 2", alpha, testBase.Add(1*time.Hour))
	seedCollection(t, s, beta, author, "Beta", "", testBase)

	saveURI := func(rkey string) string { return "at://" + author + "/is.currents.feed.save/" + rkey }
	seedImageSave(t, s, saveURI("a1"), author, alpha, "blob-a1", 0.9, testBase)
	seedImageSave(t, s, saveURI("s1"), author, alphaSec1, "blob-s1", 0.8, testBase)
	if found, err := s.SetCollectionPinned(ctx, author, beta, true); err != nil || !found {
		t.Fatalf("SetCollectionPinned(root) = (%v, %v), want (true, nil)", found, err)
	}
	if found, err := s.SetCollectionPinned(ctx, author, alphaSec1, true); err != nil || !found {
		t.Fatalf("SetCollectionPinned(section) = (%v, %v), want (true, nil)", found, err)
	}
	if found, err := s.SetCollectionPinned(ctx, "did:plc:other", alpha, true); err != nil || found {
		t.Fatalf("SetCollectionPinned(other's collection) = (%v, %v), want (false, nil)", found, err)
	}

	// parent="root": only roots, with section counts and rolled-up save counts.
	roots, _, err := s.GetActorCollectionsPage(ctx, author, "", "root", 50, "")
	if err != nil {
		t.Fatalf("GetActorCollectionsPage root: %v", err)
	}
	byURI := map[string]CollectionRow{}
	for _, r := range roots {
		byURI[r.URI] = r
	}
	if len(roots) != 2 {
		t.Fatalf("root page returned %d collections, want 2 (roots only)", len(roots))
	}
	if a := byURI[alpha]; a.SectionCount != 2 || a.SaveCount != 2 {
		t.Fatalf("Alpha = {sections:%d, saves:%d}, want {2, 2}", a.SectionCount, a.SaveCount)
	}
	if b := byURI[beta]; b.SectionCount != 0 || b.SaveCount != 0 {
		t.Fatalf("Beta = {sections:%d, saves:%d}, want {0, 0}", b.SectionCount, b.SaveCount)
	}
	if byURI[beta].Pinned {
		t.Fatal("unauthenticated page exposed viewer pin state")
	}

	// The authenticated owner gets pin state for both roots and sections.
	owned, _, err := s.GetActorCollectionsPage(ctx, author, author, "", 50, "")
	if err != nil {
		t.Fatalf("GetActorCollectionsPage owned: %v", err)
	}
	ownedByURI := map[string]CollectionRow{}
	for _, r := range owned {
		ownedByURI[r.URI] = r
	}
	if !ownedByURI[beta].Pinned || !ownedByURI[alphaSec1].Pinned || ownedByURI[alpha].Pinned {
		t.Fatalf("pin hydration = beta:%v section:%v alpha:%v, want true true false",
			ownedByURI[beta].Pinned, ownedByURI[alphaSec1].Pinned, ownedByURI[alpha].Pinned)
	}

	// No parent filter: roots and sections both appear.
	all, _, err := s.GetActorCollectionsPage(ctx, author, "", "", 50, "")
	if err != nil {
		t.Fatalf("GetActorCollectionsPage all: %v", err)
	}
	if len(all) != 4 {
		t.Fatalf("unfiltered page returned %d collections, want 4 (roots + sections)", len(all))
	}
}

// TestGetLibrarySavesPage pins the profile All tab: collection and unsorted
// images share one newest-first stream, duplicate image bytes appear once using
// their newest save, and pagination does not repeat them.
func TestGetLibrarySavesPage(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	author := "did:plc:author"
	collection := "at://" + author + "/is.currents.feed.collection/alpha"
	seedCollection(t, s, collection, author, "Alpha", "", testBase)

	saveURI := func(rkey string) string { return "at://" + author + "/is.currents.feed.save/" + rkey }
	seedImageSave(t, s, saveURI("duplicate-old"), author, collection, "blob-duplicate", 0.9, testBase.Add(1*time.Hour))
	seedImageSave(t, s, saveURI("collection-only"), author, collection, "blob-collection", 0.9, testBase.Add(2*time.Hour))
	seedImageSave(t, s, saveURI("unsorted-only"), author, "", "blob-unsorted", 0.9, testBase.Add(3*time.Hour))
	seedImageSave(t, s, saveURI("duplicate-new"), author, "", "blob-duplicate", 0.9, testBase.Add(4*time.Hour))

	first, cursor, err := s.GetLibrarySavesPage(ctx, author, "", 2, "")
	if err != nil {
		t.Fatalf("GetLibrarySavesPage first: %v", err)
	}
	if len(first) != 2 || first[0].URI != saveURI("duplicate-new") || first[1].URI != saveURI("unsorted-only") {
		t.Fatalf("first page = %#v, want newest duplicate then unsorted-only", first)
	}
	if cursor == "" {
		t.Fatal("first page cursor is empty")
	}

	second, nextCursor, err := s.GetLibrarySavesPage(ctx, author, "", 2, cursor)
	if err != nil {
		t.Fatalf("GetLibrarySavesPage second: %v", err)
	}
	if len(second) != 1 || second[0].URI != saveURI("collection-only") {
		t.Fatalf("second page = %#v, want collection-only", second)
	}
	if nextCursor != "" {
		t.Fatalf("second page cursor = %q, want empty", nextCursor)
	}
}

// TestActiveLabelSemantics pins what the label indexes serve: the latest row
// per (src, uri/blob, val) decides activeness, so a negation hides a label and
// a re-application after negation revives it.
func TestActiveLabelSemantics(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	src := "did:web:labeler.test"
	u1 := "at://did:plc:author/is.currents.feed.save/l1"
	u2 := "at://did:plc:author/is.currents.feed.save/l2"

	insert := func(uri, val string, neg bool, blobCID string) {
		t.Helper()
		if _, err := s.InsertLabel(ctx, LabelRow{Src: src, URI: uri, Val: val, Neg: neg, CTS: testBase, Sig: []byte{1}, Ver: 1, BlobCID: blobCID}); err != nil {
			t.Fatalf("InsertLabel(%s, %s, neg=%t): %v", uri, val, neg, err)
		}
	}
	insert(u1, "porn", false, "blob-1")
	insert(u1, "porn", true, "blob-1") // negated
	insert(u1, "nudity", false, "blob-1")
	insert(u2, "porn", false, "blob-2")
	insert(u2, "porn", true, "blob-2")
	insert(u2, "porn", false, "blob-2") // re-applied after negation

	byURI, err := s.GetLabelsByURIs(ctx, []string{u1, u2})
	if err != nil {
		t.Fatalf("GetLabelsByURIs: %v", err)
	}
	if len(byURI[u1]) != 1 || byURI[u1][0].Val != "nudity" {
		t.Fatalf("u1 labels = %+v, want [nudity] (porn negated)", byURI[u1])
	}
	if len(byURI[u2]) != 1 || byURI[u2][0].Val != "porn" {
		t.Fatalf("u2 labels = %+v, want [porn] (re-applied)", byURI[u2])
	}

	byBlob, err := s.GetActiveLabelsByBlobCIDs(ctx, []string{"blob-1", "blob-2"})
	if err != nil {
		t.Fatalf("GetActiveLabelsByBlobCIDs: %v", err)
	}
	if !equalStrings(byBlob["blob-1"], []string{"nudity"}) || !equalStrings(byBlob["blob-2"], []string{"porn"}) {
		t.Fatalf("labels by blob = %+v, want blob-1:[nudity] blob-2:[porn]", byBlob)
	}
}

// TestDeleteSaveReelection pins DeleteSave's canonical re-election: deleting
// the canonical save promotes the best remaining save of the visual identity,
// and deleting the last save leaves the identity with no canonical.
func TestDeleteSaveReelection(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	author := "did:plc:author"

	emb := make([]float32, 768)
	emb[0] = 1
	viID, err := s.CreateVI(ctx, author, "blob-hi", emb, nil, nil)
	if err != nil {
		t.Fatalf("CreateVI: %v", err)
	}

	hiURI := "at://" + author + "/is.currents.feed.save/hi"
	loURI := "at://" + author + "/is.currents.feed.save/lo"
	seedVISave := func(uri, blobCID string, quality float32) {
		t.Helper()
		err := s.UpsertSave(ctx, UpsertSaveParams{
			URI: uri, AuthorDID: author, CollectionURI: "", PdsBlobCID: blobCID,
			ContentNSID: "is.currents.content.image", CreatedAt: &testBase,
			VisualIdentityID: &viID, QualityScore: &quality,
		})
		if err != nil {
			t.Fatalf("seeding save %s: %v", uri, err)
		}
	}
	seedVISave(hiURI, "blob-hi", 0.9)
	seedVISave(loURI, "blob-lo", 0.4)
	if err := s.SetVICanonicalSave(ctx, viID, hiURI); err != nil {
		t.Fatalf("SetVICanonicalSave: %v", err)
	}

	viState := func() (saveCount int, canonicalURI, canonicalCID *string) {
		t.Helper()
		err := s.pool.QueryRow(ctx,
			`SELECT save_count, canonical_save_uri, canonical_blob_cid FROM visual_identity WHERE id = $1`,
			viID).Scan(&saveCount, &canonicalURI, &canonicalCID)
		if err != nil {
			t.Fatalf("reading visual identity: %v", err)
		}
		return
	}

	if count, _, _ := viState(); count != 2 {
		t.Fatalf("save_count = %d, want 2 (trigger-maintained)", count)
	}

	if err := s.DeleteSave(ctx, hiURI); err != nil {
		t.Fatalf("DeleteSave canonical: %v", err)
	}
	count, canonicalURI, canonicalCID := viState()
	if count != 1 || canonicalURI == nil || *canonicalURI != loURI || canonicalCID == nil || *canonicalCID != "blob-lo" {
		t.Fatalf("after deleting canonical: count=%d canonical=%v/%v, want re-election to lo", count, canonicalURI, canonicalCID)
	}

	if err := s.DeleteSave(ctx, loURI); err != nil {
		t.Fatalf("DeleteSave last: %v", err)
	}
	count, canonicalURI, _ = viState()
	if count != 0 || canonicalURI != nil {
		t.Fatalf("after deleting last save: count=%d canonical=%v, want 0/nil", count, canonicalURI)
	}
}

// TestGlobalFeedJunkFilter pins the feed junk gate: identities scoring at or
// above feedJunkScoreMax are excluded from the global feed, while unscored
// (NULL) and low-scored identities pass; SetVIJunkScoreIfNull fills gaps but
// never overwrites an existing score.
func TestGlobalFeedJunkFilter(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	author := "did:plc:author"

	emb := make([]float32, 768)
	emb[0] = 1
	f32 := func(v float32) *float32 { return &v }

	mkImage := func(rkey string, junk *float32) (saveURI, viID string) {
		t.Helper()
		saveURI = "at://" + author + "/is.currents.feed.save/" + rkey
		viID, err := s.CreateVI(ctx, author, "blob-"+rkey, emb, nil, junk)
		if err != nil {
			t.Fatalf("CreateVI(%s): %v", rkey, err)
		}
		quality := float32(0.5)
		err = s.UpsertSave(ctx, UpsertSaveParams{
			URI: saveURI, AuthorDID: author, CollectionURI: "", PdsBlobCID: "blob-" + rkey,
			ContentNSID: "is.currents.content.image", CreatedAt: &testBase,
			VisualIdentityID: &viID, QualityScore: &quality,
		})
		if err != nil {
			t.Fatalf("seeding save %s: %v", rkey, err)
		}
		if err := s.SetVICanonicalSave(ctx, viID, saveURI); err != nil {
			t.Fatalf("SetVICanonicalSave(%s): %v", rkey, err)
		}
		return saveURI, viID
	}

	cleanURI, _ := mkImage("clean", f32(0.1))
	unscoredURI, unscoredVI := mkImage("unscored", nil)
	junkURI, junkVI := mkImage("junk", f32(0.9))

	feedURIs := func() map[string]bool {
		t.Helper()
		rows, err := s.GetGlobalFeedSaves(ctx, "", false, 10, 0)
		if err != nil {
			t.Fatalf("GetGlobalFeedSaves: %v", err)
		}
		out := map[string]bool{}
		for _, r := range rows {
			out[r.URI] = true
		}
		return out
	}

	got := feedURIs()
	if !got[cleanURI] || !got[unscoredURI] {
		t.Fatalf("feed %v must contain clean and unscored images", got)
	}
	if got[junkURI] {
		t.Fatalf("feed %v must exclude the junk-scored image", got)
	}

	// IfNull never overwrites: the junk image stays hidden.
	if err := s.SetVIJunkScoreIfNull(ctx, junkVI, 0.05); err != nil {
		t.Fatalf("SetVIJunkScoreIfNull(junk): %v", err)
	}
	if got := feedURIs(); got[junkURI] {
		t.Fatal("SetVIJunkScoreIfNull overwrote an existing score")
	}

	// IfNull fills gaps: scoring the unscored image as junk hides it.
	if err := s.SetVIJunkScoreIfNull(ctx, unscoredVI, 0.95); err != nil {
		t.Fatalf("SetVIJunkScoreIfNull(unscored): %v", err)
	}
	if got := feedURIs(); got[unscoredURI] {
		t.Fatal("junk-scored image still in the feed after SetVIJunkScoreIfNull")
	}

	// The unconditional setter (backfill path) can bring it back.
	if err := s.SetVIJunkScore(ctx, unscoredVI, 0.1); err != nil {
		t.Fatalf("SetVIJunkScore: %v", err)
	}
	if got := feedURIs(); !got[unscoredURI] {
		t.Fatal("re-scored image missing from the feed after SetVIJunkScore")
	}
}

func TestHiddenFeedImageFiltersAllFeedModes(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const (
		author = "did:plc:author"
		viewer = "did:plc:viewer"
	)
	emb := make([]float32, 768)
	emb[0] = 1
	quality := float32(0.5)

	seed := func(rkey, blob string, vector []float32) (string, string) {
		t.Helper()
		uri := "at://" + author + "/is.currents.feed.save/" + rkey
		viID, err := s.CreateVI(ctx, author, blob, vector, nil, nil)
		if err != nil {
			t.Fatalf("CreateVI(%s): %v", rkey, err)
		}
		if err := s.UpsertSave(ctx, UpsertSaveParams{
			URI: uri, AuthorDID: author, CollectionURI: "", PdsBlobCID: blob,
			ContentNSID: "is.currents.content.image", CreatedAt: &testBase,
			VisualIdentityID: &viID, QualityScore: &quality,
		}); err != nil {
			t.Fatalf("UpsertSave(%s): %v", rkey, err)
		}
		if err := s.SetVICanonicalSave(ctx, viID, uri); err != nil {
			t.Fatalf("SetVICanonicalSave(%s): %v", rkey, err)
		}
		return uri, viID
	}

	hiddenURI, hiddenVI := seed("hidden", "blob-hidden", emb)
	visibleEmbedding := make([]float32, 768)
	visibleEmbedding[1] = 1
	visibleURI, _ := seed("visible", "blob-visible", visibleEmbedding)

	found, err := s.HideFeedImage(ctx, viewer, hiddenURI)
	if err != nil || !found {
		t.Fatalf("HideFeedImage = %v, %v; want true, nil", found, err)
	}
	if found, err := s.HideFeedImage(ctx, viewer, hiddenURI); err != nil || !found {
		t.Fatalf("idempotent HideFeedImage = %v, %v; want true, nil", found, err)
	}

	global, err := s.GetGlobalFeedSaves(ctx, viewer, false, 10, 0)
	if err != nil {
		t.Fatalf("GetGlobalFeedSaves: %v", err)
	}
	if len(global) != 1 || global[0].URI != visibleURI {
		t.Fatalf("global feed = %#v; want only %s", global, visibleURI)
	}

	personalized, err := s.SearchSavesByEmbedding(ctx, emb, viewer, false, 10, 0)
	if err != nil {
		t.Fatalf("SearchSavesByEmbedding: %v", err)
	}
	if len(personalized) != 1 || personalized[0].URI != visibleURI {
		t.Fatalf("personalized feed = %#v; want only %s", personalized, visibleURI)
	}

	search, err := s.SearchSavesPageByEmbedding(ctx, emb, viewer, false, 10, 0)
	if err != nil {
		t.Fatalf("SearchSavesPageByEmbedding: %v", err)
	}
	seenHidden := false
	for _, row := range search.Rows {
		if row.URI == hiddenURI {
			seenHidden = true
		}
	}
	if !seenHidden {
		t.Fatalf("ordinary search unexpectedly filtered visual identity %s", hiddenVI)
	}
}

// TestCollectionsByImportance pins what drives personalized-feed sampling: only
// collections with a canonical embedding are eligible, each carries a positive
// time-decayed Score (SUM of exp decay over its saves), and rows come back
// ordered by that score — a bigger/more-recent collection outranking a smaller one.
func TestCollectionsByImportance(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	viewer := "did:plc:viewer"
	saveURI := func(rkey string) string { return "at://" + viewer + "/is.currents.feed.save/" + rkey }
	colURI := func(rkey string) string { return "at://" + viewer + "/is.currents.feed.collection/" + rkey }

	emb := make([]float32, 768)
	emb[0] = 1

	mkCollection := func(rkey string, withEmbedding bool) string {
		t.Helper()
		uri := colURI(rkey)
		if err := s.UpsertCollection(ctx, uri, "cid-"+rkey, viewer, rkey, "", "", &testBase); err != nil {
			t.Fatalf("UpsertCollection(%s): %v", rkey, err)
		}
		if withEmbedding {
			if err := s.UpdateCollectionEmbedding(ctx, uri, emb); err != nil {
				t.Fatalf("UpdateCollectionEmbedding(%s): %v", rkey, err)
			}
		}
		return uri
	}

	big := mkCollection("big", true)      // 3 saves → higher summed score
	small := mkCollection("small", true)  // 1 save → lower score
	noEmb := mkCollection("noemb", false) // saves but no canonical embedding → excluded

	// A section competes on its own saves even when its parent has none.
	parent := mkCollection("empty-parent", false)
	seedCollection(t, s, big, viewer, "big", parent, testBase)

	seedImageSave(t, s, saveURI("b1"), viewer, big, "blob-b1", 0.5, testBase)
	seedImageSave(t, s, saveURI("b2"), viewer, big, "blob-b2", 0.5, testBase)
	seedImageSave(t, s, saveURI("b3"), viewer, big, "blob-b3", 0.5, testBase)
	seedImageSave(t, s, saveURI("s1"), viewer, small, "blob-s1", 0.5, testBase)
	seedImageSave(t, s, saveURI("n1"), viewer, noEmb, "blob-n1", 0.5, testBase)

	got, err := s.GetCollectionsByImportance(ctx, viewer, 10)
	if err != nil {
		t.Fatalf("GetCollectionsByImportance: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d collections, want 2 (embedding-less collection must be excluded)", len(got))
	}
	if got[0].URI != big || got[1].URI != small {
		t.Fatalf("order = [%s, %s], want [big, small]", got[0].URI, got[1].URI)
	}
	if !(got[0].Score > got[1].Score) {
		t.Fatalf("scores not descending: big=%v small=%v", got[0].Score, got[1].Score)
	}
	if got[1].Score <= 0 {
		t.Fatalf("score must be positive, got %v", got[1].Score)
	}
	for _, c := range got {
		if c.URI == noEmb {
			t.Fatal("collection without a canonical embedding must be excluded")
		}
		if len(c.Embedding) != 768 {
			t.Fatalf("embedding length = %d, want 768", len(c.Embedding))
		}
	}

	// This one source query feeds both Personal and New worlds. An excluded
	// collection must be removed before either mode samples its seeds.
	if err := s.SetFeedPrefs(ctx, viewer, FeedPrefs{ExcludedCollections: []string{small}}); err != nil {
		t.Fatalf("SetFeedPrefs: %v", err)
	}
	got, err = s.GetCollectionsByImportance(ctx, viewer, 10)
	if err != nil {
		t.Fatalf("GetCollectionsByImportance after exclusion: %v", err)
	}
	if len(got) != 1 || got[0].URI != big {
		t.Fatalf("collections after excluding small = %v, want only %s", uris(got), big)
	}
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// TestEarliestSaveCreatedAt pins the timestamp a resave inherits: the earliest
// created_at among the *viewer's own* saves of that blob. Scoped by author so a
// resave of someone else's image doesn't backdate to their save time, and nil
// when the viewer has no copy (a genuinely new save stamps "now").
func TestEarliestSaveCreatedAt(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	viewer := "did:plc:viewer"
	other := "did:plc:other"
	saveURI := func(did, rkey string) string { return "at://" + did + "/is.currents.feed.save/" + rkey }
	colA := "at://" + viewer + "/is.currents.feed.collection/a"
	colB := "at://" + viewer + "/is.currents.feed.collection/b"

	// Viewer has the same image in two collections, saved at different times.
	first := testBase.Add(1 * time.Hour)
	second := testBase.Add(5 * time.Hour)
	seedImageSave(t, s, saveURI(viewer, "v1"), viewer, colA, "blob-shared", 0.5, second)
	seedImageSave(t, s, saveURI(viewer, "v2"), viewer, colB, "blob-shared", 0.5, first)
	// Another user saved the same blob even earlier — must not affect the viewer's result.
	seedImageSave(t, s, saveURI(other, "o1"), other, colA, "blob-shared", 0.5, testBase)

	got, err := s.EarliestSaveCreatedAt(ctx, viewer, "blob-shared")
	if err != nil {
		t.Fatalf("EarliestSaveCreatedAt: %v", err)
	}
	if got == nil || !got.Equal(first) {
		t.Fatalf("got %v, want %v (viewer's earliest, ignoring the other user's)", got, first)
	}

	// A blob the viewer has never saved → nil, so the resave stamps a fresh time.
	none, err := s.EarliestSaveCreatedAt(ctx, viewer, "blob-unknown")
	if err != nil {
		t.Fatalf("EarliestSaveCreatedAt(unknown): %v", err)
	}
	if none != nil {
		t.Fatalf("got %v, want nil for a blob the viewer doesn't have", none)
	}
}

func TestViewerBlobSaveURI(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	viewer := "did:plc:viewer"
	other := "did:plc:other"
	saveURI := func(did, rkey string) string { return "at://" + did + "/is.currents.feed.save/" + rkey }
	colA := "at://" + viewer + "/is.currents.feed.collection/a"

	// Viewer holds "blob-shared"; another user holds "blob-other" (must not leak).
	seedImageSave(t, s, saveURI(viewer, "v1"), viewer, colA, "blob-shared", 0.5, testBase.Add(time.Hour))
	seedImageSave(t, s, saveURI(other, "o1"), other, colA, "blob-other", 0.5, testBase)

	got, err := s.ViewerBlobSaveURI(ctx, viewer, "blob-shared")
	if err != nil {
		t.Fatalf("ViewerBlobSaveURI: %v", err)
	}
	if got != saveURI(viewer, "v1") {
		t.Fatalf("got %q, want the viewer's own save uri", got)
	}

	// A blob only another user holds → empty, so the resave falls through to upload.
	none, err := s.ViewerBlobSaveURI(ctx, viewer, "blob-other")
	if err != nil {
		t.Fatalf("ViewerBlobSaveURI(other's blob): %v", err)
	}
	if none != "" {
		t.Fatalf("got %q, want empty for a blob the viewer doesn't hold", none)
	}
}

// Provenance belongs to each save and survives both store queries and ingestion.
func TestSaveOriginAtprotoRefRoundTrip(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const author = "did:plc:originowner"
	const uri = "at://" + author + "/is.currents.feed.save/one"
	const otherURI = "at://" + author + "/is.currents.feed.save/two"
	const collectionURI = "at://" + author + "/is.currents.feed.collection/one"
	seedCollection(t, s, collectionURI, author, "Sources", "", testBase)
	p := UpsertSaveParams{
		URI: uri, AuthorDID: author, CollectionURI: collectionURI,
		PdsBlobCID: "same-blob", ContentNSID: saveContentImageNSID, CreatedAt: &testBase,
		OriginAtprotoURI: originTestURI, OriginAtprotoCID: originTestCID,
	}
	if err := s.UpsertSave(ctx, p); err != nil {
		t.Fatal(err)
	}
	// The same image can be saved from a different post. Provenance is per save.
	p.URI = otherURI
	p.CollectionURI = ""
	p.OriginAtprotoURI = originTestURI + "other"
	if err := s.UpsertSave(ctx, p); err != nil {
		t.Fatal(err)
	}
	rows, err := s.GetSavesByURIs(ctx, []string{uri, otherURI}, author)
	if err != nil || len(rows) != 2 {
		t.Fatalf("GetSavesByURIs = %#v, %v", rows, err)
	}
	for _, row := range rows {
		want := originTestURI
		if row.URI == otherURI {
			want += "other"
		}
		if row.OriginAtprotoURI != want || row.OriginAtprotoCID != originTestCID {
			t.Fatalf("unexpected provenance: %#v", row)
		}
	}
	collectionRows, _, err := s.GetSavesPage(ctx, collectionURI, author, 10, "")
	if err != nil || len(collectionRows) != 1 || collectionRows[0].OriginAtprotoURI != originTestURI {
		t.Fatalf("collection provenance = %#v, %v", collectionRows, err)
	}
	unsortedRows, _, err := s.GetUnsortedSavesPage(ctx, author, author, 10, "")
	if err != nil || len(unsortedRows) != 1 || unsortedRows[0].OriginAtprotoURI != originTestURI+"other" {
		t.Fatalf("unsorted provenance = %#v, %v", unsortedRows, err)
	}
	libraryRows, _, err := s.GetLibrarySavesPage(ctx, author, author, 10, "")
	if err != nil || len(libraryRows) != 1 || libraryRows[0].OriginAtprotoCID != originTestCID {
		t.Fatalf("library provenance = %#v, %v", libraryRows, err)
	}
	// Index an updated PDS record without the optional field: the old ref must clear.
	// An open-union content type keeps this test independent of inference.
	handler := &TapHandler{Store: s}
	if err := handleTapRecord(ctx, handler, &TapRecordEvent{
		DID: author, Collection: saveNSID, Rkey: "two", Action: "update",
		Record: json.RawMessage(`{"content":{"$type":"is.example.content.item"},"createdAt":"2026-01-01T12:00:00Z"}`),
	}); err != nil {
		t.Fatal(err)
	}
	rows, err = s.GetSavesByURIs(ctx, []string{otherURI}, author)
	if err != nil || len(rows) != 1 || rows[0].OriginAtprotoURI != "" || rows[0].OriginAtprotoCID != "" {
		t.Fatalf("cleared provenance = %#v, %v", rows, err)
	}
	// A later event sets it again through the same ingestion path used by TAP/backfill.
	record, _ := json.Marshal(map[string]any{
		"content":          map[string]any{"$type": "is.example.content.item"},
		"originAtprotoRef": strongRef{URI: originTestURI, CID: originTestCID},
	})
	if err := handleTapRecord(ctx, handler, &TapRecordEvent{
		DID: author, Collection: saveNSID, Rkey: "two", Action: "update", Record: record,
	}); err != nil {
		t.Fatal(err)
	}
	rows, err = s.GetSavesByURIs(ctx, []string{otherURI}, author)
	if err != nil || len(rows) != 1 || rows[0].OriginAtprotoURI != originTestURI || rows[0].OriginAtprotoCID != originTestCID {
		t.Fatalf("indexed provenance = %#v, %v", rows, err)
	}
}

// TestSaveMimeTypeRoundTrip pins that a save's blob mime type survives the
// upsert → GetSavesByURIs path (the field the web client reads to freeze GIFs),
// and that a save whose record omits it reads back as "".
func TestSaveMimeTypeRoundTrip(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	author := "did:plc:author"
	createdAt := testBase.Add(time.Hour)

	if err := s.UpsertSave(ctx, UpsertSaveParams{
		URI:         "at://" + author + "/is.currents.feed.save/gif",
		AuthorDID:   author,
		PdsBlobCID:  "blob-gif",
		ContentNSID: "is.currents.content.image",
		CreatedAt:   &createdAt,
		MimeType:    "image/gif",
	}); err != nil {
		t.Fatalf("upserting gif save: %v", err)
	}
	if err := s.UpsertSave(ctx, UpsertSaveParams{
		URI:         "at://" + author + "/is.currents.feed.save/jpg",
		AuthorDID:   author,
		PdsBlobCID:  "blob-jpg",
		ContentNSID: "is.currents.content.image",
		CreatedAt:   &createdAt,
	}); err != nil {
		t.Fatalf("upserting jpg save: %v", err)
	}

	rows, err := s.GetSavesByURIs(ctx,
		[]string{"at://" + author + "/is.currents.feed.save/gif", "at://" + author + "/is.currents.feed.save/jpg"}, "")
	if err != nil {
		t.Fatalf("GetSavesByURIs: %v", err)
	}
	got := map[string]string{}
	for _, r := range rows {
		got[r.BlobCID] = r.MimeType
	}
	if got["blob-gif"] != "image/gif" {
		t.Fatalf("gif mime = %q, want image/gif", got["blob-gif"])
	}
	if got["blob-jpg"] != "" {
		t.Fatalf("jpg mime = %q, want empty (record omitted it)", got["blob-jpg"])
	}
}

// TestUserPrefs pins the general-preferences get/set semantics: a user with no
// row is on the defaults, and stored values round-trip.
func TestUserPrefs(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	did := "did:plc:prefsuser"

	got, err := s.GetUserPrefs(ctx, did)
	if err != nil {
		t.Fatalf("GetUserPrefs(default): %v", err)
	}
	if !got.GifAutoplay {
		t.Fatalf("default gifAutoplay = %v, want true", got.GifAutoplay)
	}
	if got.OrganizeCollectionSort != "name" {
		t.Fatalf("default organizeCollectionSort = %q, want name", got.OrganizeCollectionSort)
	}
	if got.OrganizeSidebarAutoClose {
		t.Fatal("default organizeSidebarAutoClose = true, want false")
	}
	if got.SaveSuggestionMode != "recommended-then-last-used" {
		t.Fatalf("default saveSuggestionMode = %q, want recommended-then-last-used", got.SaveSuggestionMode)
	}
	if got.LastSaveRemovalAction != "ask" {
		t.Fatalf("default lastSaveRemovalAction = %q, want ask", got.LastSaveRemovalAction)
	}

	if err := s.SetUserPrefs(ctx, did, UserPrefs{
		GifAutoplay: false, OrganizeCollectionSort: "recent", OrganizeSidebarAutoClose: true, SaveSuggestionMode: "recommended",
		LastSaveRemovalAction: "move-to-profile",
	}); err != nil {
		t.Fatalf("SetUserPrefs: %v", err)
	}
	got, err = s.GetUserPrefs(ctx, did)
	if err != nil {
		t.Fatalf("GetUserPrefs(stored): %v", err)
	}
	if got.GifAutoplay {
		t.Fatalf("stored gifAutoplay = %v, want false", got.GifAutoplay)
	}
	if got.OrganizeCollectionSort != "recent" {
		t.Fatalf("stored organizeCollectionSort = %q, want recent", got.OrganizeCollectionSort)
	}
	if !got.OrganizeSidebarAutoClose {
		t.Fatal("stored organizeSidebarAutoClose = false, want true")
	}
	if got.SaveSuggestionMode != "recommended" {
		t.Fatalf("stored saveSuggestionMode = %q, want recommended", got.SaveSuggestionMode)
	}
	if got.LastSaveRemovalAction != "move-to-profile" {
		t.Fatalf("stored lastSaveRemovalAction = %q, want move-to-profile", got.LastSaveRemovalAction)
	}

	// Upsert path: flipping back updates the existing row rather than erroring.
	if err := s.SetUserPrefs(ctx, did, UserPrefs{GifAutoplay: true, OrganizeCollectionSort: "name"}); err != nil {
		t.Fatalf("SetUserPrefs(update): %v", err)
	}
	got, _ = s.GetUserPrefs(ctx, did)
	if !got.GifAutoplay {
		t.Fatalf("updated gifAutoplay = %v, want true", got.GifAutoplay)
	}
	if got.OrganizeSidebarAutoClose {
		t.Fatal("updated organizeSidebarAutoClose = true, want false")
	}
	if got.LastSaveRemovalAction != "ask" {
		t.Fatalf("updated lastSaveRemovalAction = %q, want ask", got.LastSaveRemovalAction)
	}
}

func TestSuggestedCollections(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	viewer := "did:plc:suggestionviewer"
	source := "did:plc:suggestionsource"
	collectionURI := func(rkey string) string {
		return "at://" + viewer + "/is.currents.feed.collection/" + rkey
	}

	flowers := collectionURI("flowers")
	carsRoot := collectionURI("cars")
	carsSection := collectionURI("sports-cars")
	empty := collectionURI("empty")
	seedCollection(t, s, flowers, viewer, "Flowers", "", testBase)
	seedCollection(t, s, carsRoot, viewer, "Cars", "", testBase)
	seedCollection(t, s, carsSection, viewer, "Sports cars", carsRoot, testBase)
	seedCollection(t, s, empty, viewer, "Empty", "", testBase)

	flowerEmbedding := make([]float32, 768)
	flowerEmbedding[0] = 1
	carEmbedding := make([]float32, 768)
	carEmbedding[1] = 1
	if err := s.UpdateCollectionEmbedding(ctx, flowers, flowerEmbedding); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateCollectionEmbedding(ctx, carsSection, carEmbedding); err != nil {
		t.Fatal(err)
	}
	// Another account's exact match must never be eligible.
	other := "at://did:plc:other/is.currents.feed.collection/exact"
	seedCollection(t, s, other, "did:plc:other", "Other", "", testBase)
	if err := s.UpdateCollectionEmbedding(ctx, other, flowerEmbedding); err != nil {
		t.Fatal(err)
	}

	seed := func(rkey, blob string, embedding []float32) string {
		t.Helper()
		uri := "at://" + source + "/is.currents.feed.save/" + rkey
		viID, err := s.CreateVI(ctx, source, blob, embedding, nil, nil)
		if err != nil {
			t.Fatalf("CreateVI(%s): %v", rkey, err)
		}
		quality := float32(0.5)
		if err := s.UpsertSave(ctx, UpsertSaveParams{
			URI: uri, AuthorDID: source, CollectionURI: "", PdsBlobCID: blob,
			ContentNSID: "is.currents.content.image", CreatedAt: &testBase,
			VisualIdentityID: &viID, QualityScore: &quality,
		}); err != nil {
			t.Fatalf("UpsertSave(%s): %v", rkey, err)
		}
		return uri
	}

	flowerImage := make([]float32, 768)
	flowerImage[0], flowerImage[1] = 0.9, 0.1
	carImage := make([]float32, 768)
	carImage[0], carImage[1] = 0.1, 0.9
	flowerSave := seed("flower", "blob-flower", flowerImage)
	carSave := seed("car", "blob-car", carImage)
	seedImageSave(t, s, collectionURI("owned-flower-save"), viewer, flowers, "owned-flower", 1, testBase)
	seedImageSave(t, s, collectionURI("owned-car-save"), viewer, carsSection, "owned-car", 1, testBase)

	got, err := s.GetSuggestedCollections(ctx, viewer, []string{flowerSave, carSave, "at://missing"})
	if err != nil {
		t.Fatalf("GetSuggestedCollections: %v", err)
	}
	if got[flowerSave] != flowers {
		t.Fatalf("flower suggestion = %q, want %q", got[flowerSave], flowers)
	}
	if got[carSave] != carsSection {
		t.Fatalf("car suggestion = %q, want section %q", got[carSave], carsSection)
	}
	if _, ok := got["at://missing"]; ok {
		t.Fatal("missing save unexpectedly received a suggestion")
	}
}

func TestFeedPrefs(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	did := "did:plc:feedprefsuser"

	got, err := s.GetFeedPrefs(ctx, did)
	if err != nil {
		t.Fatalf("GetFeedPrefs(default): %v", err)
	}
	if len(got.ExcludedCollections) != 0 {
		t.Fatalf("default exclusions = %v, want empty", got.ExcludedCollections)
	}
	if got.DefaultFeed != "personal" {
		t.Fatalf("default feed = %q, want personal", got.DefaultFeed)
	}

	want := []string{
		"at://did:plc:feedprefsuser/is.currents.feed.collection/one",
		"at://did:plc:feedprefsuser/is.currents.feed.collection/two",
	}
	if err := s.SetFeedPrefs(ctx, did, FeedPrefs{ExcludedCollections: want, DefaultFeed: "new-worlds"}); err != nil {
		t.Fatalf("SetFeedPrefs: %v", err)
	}
	got, err = s.GetFeedPrefs(ctx, did)
	if err != nil {
		t.Fatalf("GetFeedPrefs(stored): %v", err)
	}
	if !equalStrings(got.ExcludedCollections, want) {
		t.Fatalf("stored exclusions = %v, want %v", got.ExcludedCollections, want)
	}
	if got.DefaultFeed != "new-worlds" {
		t.Fatalf("stored default feed = %q, want new-worlds", got.DefaultFeed)
	}

	if err := s.SetFeedPrefs(ctx, did, FeedPrefs{ExcludedCollections: []string{}}); err != nil {
		t.Fatalf("SetFeedPrefs(clear): %v", err)
	}
	got, _ = s.GetFeedPrefs(ctx, did)
	if len(got.ExcludedCollections) != 0 {
		t.Fatalf("cleared exclusions = %v, want empty", got.ExcludedCollections)
	}
	if got.DefaultFeed != "personal" {
		t.Fatalf("empty default feed should normalize to personal, got %q", got.DefaultFeed)
	}
}

// The color-search trial ledger: one row per color spent, scoped per viewer,
// and idempotent so a repeat of the same color can't drain the allowance.
func TestColorTrialLedger(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const did, other = "did:plc:trial", "did:plc:othertrial"

	colors, err := s.ColorTrialColors(ctx, did)
	if err != nil {
		t.Fatalf("ColorTrialColors(empty): %v", err)
	}
	if len(colors) != 0 {
		t.Fatalf("ColorTrialColors(empty) = %v, want none", colors)
	}

	for _, hex := range []string{"#e63946", "#2a9d8f", "#e63946"} {
		if err := s.RecordColorTrial(ctx, did, hex); err != nil {
			t.Fatalf("RecordColorTrial(%s): %v", hex, err)
		}
	}
	if err := s.RecordColorTrial(ctx, other, "#457b9d"); err != nil {
		t.Fatalf("RecordColorTrial(other): %v", err)
	}

	colors, err = s.ColorTrialColors(ctx, did)
	if err != nil {
		t.Fatalf("ColorTrialColors: %v", err)
	}
	// The repeat conflicts away, and the other viewer's color stays theirs.
	want := map[string]bool{"#e63946": true, "#2a9d8f": true}
	if len(colors) != len(want) {
		t.Fatalf("ColorTrialColors = %v, want %v", colors, want)
	}
	for _, hex := range colors {
		if !want[hex] {
			t.Errorf("ColorTrialColors returned unexpected %q", hex)
		}
	}
}

// TestHybridColorGate pins the deliberate asymmetry between the two color
// paths. Hybrid orders by semantics alone, so its gate is its only color
// signal and runs stricter on both axes: a tiny accent of the query color is
// excluded even when it's the closest semantic match, and so is a
// well-covered but visibly different hue. Pure color search ranks by
// ΔE − colorCoverageWeight·fraction, which demotes both cases without dropping
// them, so it keeps all three and orders them best-match first.
func TestHybridColorGate(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	author := "did:plc:author"
	const queryHex = "#e03131"

	// The accent image is the nearer semantic match, so without the coverage
	// floor it would take the top hybrid slot.
	queryEmb := make([]float32, 768)
	queryEmb[0] = 1
	accentEmb := make([]float32, 768)
	accentEmb[0] = 1
	dominantEmb := make([]float32, 768)
	dominantEmb[0], dominantEmb[1] = 1, 1

	collURI := "at://" + author + "/is.currents.feed.collection/palette"
	seedCollection(t, s, collURI, author, "palette", "", testBase)

	mkImage := func(rkey string, emb []float32, palette string) string {
		t.Helper()
		saveURI := "at://" + author + "/is.currents.feed.save/" + rkey
		viID, err := s.CreateVI(ctx, author, "blob-"+rkey, emb, nil, nil)
		if err != nil {
			t.Fatalf("CreateVI(%s): %v", rkey, err)
		}
		quality := float32(0.5)
		err = s.UpsertSave(ctx, UpsertSaveParams{
			URI: saveURI, AuthorDID: author, CollectionURI: collURI, PdsBlobCID: "blob-" + rkey,
			ContentNSID: "is.currents.content.image", CreatedAt: &testBase,
			VisualIdentityID: &viID, QualityScore: &quality,
		})
		if err != nil {
			t.Fatalf("seeding save %s: %v", rkey, err)
		}
		if err := s.SetVICanonicalSave(ctx, viID, saveURI); err != nil {
			t.Fatalf("SetVICanonicalSave(%s): %v", rkey, err)
		}
		if err := s.SetVIColors(ctx, viID, json.RawMessage(palette)); err != nil {
			t.Fatalf("SetVIColors(%s): %v", rkey, err)
		}
		return saveURI
	}

	// Same query color in both palettes at the same ΔE (0) — only coverage differs.
	accentURI := mkImage("accent", accentEmb,
		`[{"hex":"#101010","fraction":0.94},{"hex":"`+queryHex+`","fraction":0.02}]`)
	dominantURI := mkImage("dominant", dominantEmb,
		`[{"hex":"`+queryHex+`","fraction":0.5},{"hex":"#101010","fraction":0.4}]`)
	// Plenty of coverage, but a visibly different hue: burnt orange sits in the
	// band that pure color search still admits and hybrid no longer does.
	farURI := mkImage("far", dominantEmb,
		`[{"hex":"#be4c14","fraction":0.6},{"hex":"#101010","fraction":0.3}]`)

	lab, err := hexToLab(queryHex)
	if err != nil {
		t.Fatalf("hexToLab: %v", err)
	}
	// State the premise rather than trusting the fixture: #be4c14 has to land
	// between the two thresholds for this test to mean anything.
	farLab, err := hexToLab("#be4c14")
	if err != nil {
		t.Fatalf("hexToLab(far): %v", err)
	}
	farDE := math.Sqrt(float64((farLab[0]-lab[0])*(farLab[0]-lab[0]) +
		(farLab[1]-lab[1])*(farLab[1]-lab[1]) + (farLab[2]-lab[2])*(farLab[2]-lab[2])))
	if farDE <= colorHybridMaxDeltaE || farDE > colorMaxDeltaE {
		t.Fatalf("fixture ΔE = %.1f, need it in (%.0f, %.0f] to separate the two gates",
			farDE, colorHybridMaxDeltaE, colorMaxDeltaE)
	}

	uris := func(page annSavePage) []string {
		out := make([]string, len(page.Rows))
		for i, r := range page.Rows {
			out[i] = r.URI
		}
		return out
	}

	hybrid, err := s.SearchHybridSavesPage(ctx, queryEmb, lab, "", false, nil, 10, 0)
	if err != nil {
		t.Fatalf("SearchHybridSavesPage: %v", err)
	}
	if got := uris(hybrid); !equalStrings(got, []string{dominantURI}) {
		t.Fatalf("hybrid = %v, want only %v (the accent match is below the coverage floor)", got, dominantURI)
	}

	// Exercise both optional query paths even on a fresh database, where
	// the production indexes are installed separately from migrations.
	indexed := &PgStore{
		pool:                s.pool,
		cfg:                 s.cfg,
		hasHalfIndex:        true,
		hasHybridColorIndex: true,
	}
	exact, err := indexed.SearchHybridSavesPage(ctx, queryEmb, lab, "", false, nil, 10, 0)
	if err != nil || !equalStrings(uris(exact), uris(hybrid)) {
		t.Fatalf("indexed hybrid = %v, want %v, err = %v", uris(exact), uris(hybrid), err)
	}
	related, err := indexed.GetRelatedSavesPageByURI(ctx, accentURI, "", 10, 0)
	if err != nil || len(related.Rows) != 2 {
		t.Fatalf("half precision related = %v, err = %v", uris(related), err)
	}

	// The scoped variants rebind the collection placeholder, so exercise both.
	lib, err := s.SearchHybridSavesPage(ctx, queryEmb, lab, author, true, nil, 10, 0)
	if err != nil {
		t.Fatalf("SearchHybridSavesPage(library): %v", err)
	}
	if got := uris(lib); !equalStrings(got, []string{dominantURI}) {
		t.Fatalf("hybrid library = %v, want only %v", got, dominantURI)
	}

	scoped, err := s.SearchHybridSavesPage(ctx, queryEmb, lab, author, true, []string{collURI}, 10, 0)
	if err != nil {
		t.Fatalf("SearchHybridSavesPage(collections): %v", err)
	}
	if got := uris(scoped); !equalStrings(got, []string{dominantURI}) {
		t.Fatalf("hybrid collections = %v, want only %v", got, dominantURI)
	}

	color, err := s.SearchSavesByColorPage(ctx, lab, "", false, nil, 10, 0)
	if err != nil {
		t.Fatalf("SearchSavesByColorPage: %v", err)
	}
	if got := uris(color); !equalStrings(got, []string{dominantURI, accentURI, farURI}) {
		t.Fatalf("color search = %v, want %v (both gates are hybrid-only; the ranking demotes rather than excludes)",
			got, []string{dominantURI, accentURI, farURI})
	}
}

// Sign-up pre-dismisses the announcements outside the onboarding set, so a
// fresh account isn't greeted by a wall of red dots.
func TestSeedSeenFeatures(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const did, other = "did:plc:newuser", "did:plc:veteran"

	// A veteran already dismissed one thing by hand; seeding another account
	// must not touch them.
	if err := s.MarkFeatureSeen(ctx, other, "organize-mode"); err != nil {
		t.Fatalf("MarkFeatureSeen: %v", err)
	}

	if err := s.SeedSeenFeatures(ctx, did, onboardingSeenFeatures); err != nil {
		t.Fatalf("SeedSeenFeatures: %v", err)
	}
	// Re-running (a re-login after a PDS profile wipe) is a no-op, not an error.
	if err := s.SeedSeenFeatures(ctx, did, onboardingSeenFeatures); err != nil {
		t.Fatalf("SeedSeenFeatures(repeat): %v", err)
	}

	seen, err := s.GetSeenFeatures(ctx, did)
	if err != nil {
		t.Fatalf("GetSeenFeatures: %v", err)
	}
	if len(seen) != len(onboardingSeenFeatures) {
		t.Fatalf("seeded %v, want %v", seen, onboardingSeenFeatures)
	}
	got := map[string]bool{}
	for _, k := range seen {
		got[k] = true
	}
	for _, k := range onboardingSeenFeatures {
		if !got[k] {
			t.Errorf("key %q not seeded", k)
		}
	}
	// The onboarding set is what stays lit: these must NOT be pre-dismissed.
	for _, k := range []string{"pinterest-import", "organize-mode"} {
		if got[k] {
			t.Errorf("key %q was pre-dismissed, want it kept as onboarding", k)
		}
	}

	if veteran, err := s.GetSeenFeatures(ctx, other); err != nil {
		t.Fatalf("GetSeenFeatures(other): %v", err)
	} else if len(veteran) != 1 || veteran[0] != "organize-mode" {
		t.Errorf("veteran flags = %v, want only organize-mode", veteran)
	}
}

// Pinterest's logged-out board feed omits pins that the board genuinely holds,
// so a job's listed item count can fall short of the board's pin_count. The
// job carries that count through to GetSessionStatus as Expected so the UI can
// report the shortfall instead of presenting a partial import as complete.
// Section jobs and section-filtered board jobs cover a subset of the board by
// design, so they record 0 ("unknown") rather than a count to compare against.
func TestImportJobExpectedCount(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const did = "did:plc:importer"
	sessionID := "11111111-1111-1111-1111-111111111111"

	if err := s.UpsertImportSession(ctx, sessionID, did, "becksburg04"); err != nil {
		t.Fatalf("UpsertImportSession: %v", err)
	}

	newJob := func(name string, expected int) string {
		t.Helper()
		id, err := s.CreateImportJob(ctx, ImportJobRow{
			SessionID: sessionID, OwnerDID: did, OAuthSessionID: "sess", Source: "pinterest",
			SourceBoardID: "b1", SourceBoardName: name, SourceBoardURL: "/u/b/",
			ExpectedCount: expected, TargetCollectionURI: "at://" + did + "/is.currents.feed.collection/c1",
		})
		if err != nil {
			t.Fatalf("CreateImportJob(%s): %v", name, err)
		}
		return id
	}

	// A whole-board job: the board reports 40 pins, the feed yielded only 37.
	boardJob := newJob("Beach/Swimsuit", 40)
	pins := make([]PinterestPin, 0, 37)
	for i := 0; i < 37; i++ {
		pins = append(pins, PinterestPin{ID: fmt.Sprintf("pin%d", i), ImageURL: fmt.Sprintf("https://i.pinimg.com/%d.jpg", i)})
	}
	if n, err := s.BulkInsertImportItems(ctx, boardJob, did, pins); err != nil || n != 37 {
		t.Fatalf("BulkInsertImportItems = %d, %v; want 37, nil", n, err)
	}
	// A section job covers part of the board, so it records no expectation.
	sectionJob := newJob("Beach/Swimsuit › Bikinis", 0)

	rows, err := s.GetSessionStatus(ctx, sessionID, did)
	if err != nil {
		t.Fatalf("GetSessionStatus: %v", err)
	}
	byID := map[string]SessionJobStatus{}
	for _, r := range rows {
		byID[r.JobID] = r
	}
	if len(byID) != 2 {
		t.Fatalf("got %d jobs, want 2", len(byID))
	}
	if got := byID[boardJob]; got.Expected != 40 || got.Queued != 37 {
		t.Errorf("board job: expected=%d queued=%d, want 40 and 37", got.Expected, got.Queued)
	}
	if got := byID[sectionJob]; got.Expected != 0 {
		t.Errorf("section job: expected=%d, want 0 (not comparable)", got.Expected)
	}
}

func TestRecentSearches(t *testing.T) {
	srv := &Server{Store: newTestStore(t), CookieStore: sessions.NewCookieStore([]byte("recent-test"))}
	var entries []recentSearch
	call := func(user, method, body string, status int) []string {
		t.Helper()
		path := "/api/recent-searches"
		if method == "remove" {
			method, path = "POST", path+"/remove"
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if user != "" {
			token, err := srv.encodeSessionToken("did:plc:"+user, "session", user+".test")
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res := httptest.NewRecorder()
		srv.APIRecentSearches(res, req)
		if res.Code != status {
			t.Fatalf("%s: %d %s", method, res.Code, res.Body.String())
		}
		var data struct {
			Queries []string
			Entries []recentSearch
		}
		if status == 200 {
			if err := json.Unmarshal(res.Body.Bytes(), &data); err != nil || data.Queries == nil {
				t.Fatalf("invalid response %s", res.Body)
			}
		}
		entries = data.Entries
		return data.Queries
	}
	for _, method := range []string{"GET", "POST", "DELETE"} {
		call("", method, "", 401)
	}
	call("alice", "POST", `{"q":" "}`, 400)
	for _, q := range []string{"clothes", "trees", " clothes "} {
		call("alice", "POST", fmt.Sprintf(`{"q":%q}`, q), 204)
	}
	if got := call("alice", "GET", "", 200); strings.Join(got, ",") != "clothes,trees" {
		t.Fatal(got)
	}
	call("alice", "POST", `{"q":"trees","color":"red"}`, 400)
	call("alice", "POST", `{"q":"trees","color":"#11AA22"}`, 204)
	call("alice", "POST", `{"q":"trees","color":"#000000"}`, 204)
	call("alice", "POST", `{"color":"#ffffff"}`, 204)
	call("alice", "POST", `{"q":" trees ","color":"11aa22"}`, 204)
	if got := call("alice", "GET", "", 200); strings.Join(got, ",") != "clothes,trees" || !slices.Equal(entries, []recentSearch{
		{Q: "trees", Color: "#11aa22"}, {Color: "#ffffff"}, {Q: "trees", Color: "#000000"}, {Q: "clothes"}, {Q: "trees"},
	}) {
		t.Fatalf("mixed history: %v, %v", got, entries)
	}
	call("alice", "remove", `{"q":"trees","color":"11AA22"}`, 204)
	call("alice", "GET", "", 200)
	if len(entries) != 4 || entries[0].Color != "#ffffff" || entries[1].Color != "#000000" {
		t.Fatal(entries)
	}
	call("alice", "remove", `{"color":"#ffffff"}`, 204)
	call("bob", "GET", "", 200)
	if len(entries) != 0 {
		t.Fatal(entries)
	}
	for i := 0; i < 21; i++ {
		call("bob", "POST", fmt.Sprintf(`{"q":"%d"}`, i), 204)
	}
	call("", "remove", `{"q":"trees"}`, 401)
	call("alice", "remove", `{"q":""}`, 400)
	call("alice", "remove", `{"q":"trees"}`, 204)
	call("alice", "remove", `{"q":"trees"}`, 204)
	if got := call("alice", "GET", "", 200); strings.Join(got, ",") != "clothes" {
		t.Fatal(got)
	}
	call("alice", "DELETE", "", 204)
	call("alice", "DELETE", "", 204)
	if got := call("alice", "GET", "", 200); len(got) != 0 || len(entries) != 0 {
		t.Fatal(got)
	}
	if got := call("bob", "GET", "", 200); len(got) != 20 || got[0] != "20" || got[19] != "1" {
		t.Fatal(got)
	}
}

func TestFavouriteHierarchyAndFeedScope(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const author = "did:plc:author"
	const viewer = "did:plc:viewer"
	const root = "at://did:plc:author/is.currents.feed.collection/travel"
	const kyoto = root + "-kyoto"
	const osaka = root + "-osaka"
	seedCollection(t, s, root, author, "Travel", "", testBase)
	seedCollection(t, s, kyoto, author, "Kyoto", root, testBase)
	seedCollection(t, s, osaka, author, "Osaka", root, testBase)
	seedCollection(t, s, root+"-other", "did:plc:other", "Wrong author", root, testBase)
	_, _, emb := seedFeedImage(t, s, 1, testBase)
	for _, uri := range []string{kyoto, osaka} {
		if err := s.UpdateCollectionEmbedding(ctx, uri, emb); err != nil {
			t.Fatal(err)
		}
	}
	related, err := s.GetFavouriteHierarchy(ctx, []CollectionRow{{URI: kyoto}})
	if err != nil || len(related) != 1 || related[0].URI != root {
		t.Fatalf("section context: %+v, %v", related, err)
	}
	related, err = s.GetFavouriteHierarchy(ctx, []CollectionRow{{URI: root}, {URI: kyoto}})
	if err != nil || len(related) != 1 || related[0].URI != osaka || related[0].ParentURI != root {
		t.Fatalf("root context: %+v, %v", related, err)
	}
	fav := func(uri, key string) {
		t.Helper()
		if err := s.UpsertFavourite(ctx, "at://did:plc:viewer/is.currents.graph.favourite/"+key, viewer, uri); err != nil {
			t.Fatal(err)
		}
	}
	check := func(uri string, want int) {
		t.Helper()
		got, err := s.GetCollectionFeedSources(ctx, uri, viewer, 1, nil)
		if err != nil || len(got) != want {
			t.Fatalf("feed for %s: got %v, want %d sources, err=%v", uri, uris(got), want, err)
		}
	}
	fav(kyoto, "section")
	check(kyoto, 1)
	check(root, 0)
	check(osaka, 0)
	fav(root, "parent")
	check(root, 2)
	check(osaka, 1)
}

func TestCollectionAutocomplete(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	const author = "did:plc:artist"
	const viewer = "did:plc:viewer"
	const base = "at://did:plc:artist/is.currents.feed.collection/"
	const exact, prefix, other, partial, section = base + "exact", base + "prefix", base + "other", base + "partial", base + "section"
	seedCollection(t, s, exact, author, "ART", "", testBase)
	seedCollection(t, s, prefix, author, "Art prints", "", testBase)
	seedCollection(t, s, other, author, "Art deco", "", testBase.Add(time.Hour))
	seedCollection(t, s, partial, author, "Modern art", "", testBase)
	seedCollection(t, s, section, author, "100% cotton", prefix, testBase)
	for i, uri := range []string{section, section, other, partial, partial, partial} {
		key := fmt.Sprint(i)
		seedImageSave(t, s, "at://did:plc:artist/is.currents.feed.save/"+key, author, uri, "image"+key, 0.5, testBase)
	}
	if err := s.refreshCollectionCounts(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHarmState(ctx, "image0", HarmStateBlocked, "auto", ""); err != nil {
		t.Fatal(err)
	}
	got, err := s.SuggestCollections(ctx, "art", viewer, 25)
	if err != nil || len(got) != 3 || got[0].URI != exact || got[1].URI != prefix || got[2].URI != other {
		t.Fatalf("ranking: %+v, %v", got, err)
	}
	if got[1].SaveCount != 2 || len(got[1].PreviewBlobs) != 1 || !strings.HasSuffix(got[1].PreviewBlobs[0], ",image1") {
		t.Fatalf("section rollup and moderation: %+v", got[1])
	}
	if got, err := s.SuggestCollections(ctx, "%", viewer, 3); err != nil || len(got) != 1 || got[0].URI != section {
		t.Fatalf("literal substring: %+v, %v", got, err)
	}
	if got, err := s.SuggestCollections(ctx, "art", viewer, 1); err != nil || len(got) != 1 || got[0].URI != exact {
		t.Fatalf("limit: %+v, %v", got, err)
	}
	if _, err := s.pool.Exec(ctx, "INSERT INTO actor_block (uri,blocker_did,subject_did) VALUES ('block', $1,$2)", author, viewer); err != nil {
		t.Fatal(err)
	}
	if got, err := s.SuggestCollections(ctx, "art", viewer, 3); err != nil || len(got) != 0 {
		t.Fatalf("live block: %+v, %v", got, err)
	}
}

func TestExperimentAccountRemoval(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	for _, did := range []string{"did:plc:a", "did:plc:b"} {
		if _, err := s.pool.Exec(ctx, `
			INSERT INTO ml_request (id, experiment, variant, participant, run_id, first_page, images, sources, latency_ms)
			VALUES (gen_random_uuid(),'for-you-aa-v1','a',$1,1,true,'{}','{}',12)`, s.participant(did)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO ml_exclusion (participant) SELECT participant FROM ml_request`); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUserData(ctx, "did:plc:a", ""); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM ml_request WHERE participant=$1`, s.participant("did:plc:b")).Scan(&count); err != nil || count != 1 {
		t.Fatalf("remaining viewer pages=%d err=%v", count, err)
	}
	var onlyOther bool
	if err := s.pool.QueryRow(ctx, `SELECT count(*)=1 AND bool_and(participant=$1) FROM ml_exclusion`, s.participant("did:plc:b")).Scan(&onlyOther); err != nil || !onlyOther {
		t.Fatalf("unexpected exclusions after deletion: %v", err)
	}
}

func TestTextCacheAcrossSearchModes(t *testing.T) {
	store := newTestStore(t)
	if _, err := store.pool.Exec(t.Context(), imageSchema+`TRUNCATE image_color,image_features`); err != nil {
		t.Fatal(err)
	}
	store.imageSearch = true
	t.Cleanup(func() { store.imageSearch = false })
	client := testTextClient(t, func(w http.ResponseWriter, r *http.Request) {
		sendTestVector(w, 1)
	})
	srv := Server{Store: store, Inference: client, CookieStore: sessions.NewCookieStore(make([]byte, 32))}
	check := func(handler http.HandlerFunc, did, params string, status int, calls uint64) {
		t.Helper()
		req := httptest.NewRequest("GET", "/?"+params, nil)
		if did != "" {
			token, err := srv.encodeSessionToken(did, "session", "test.example")
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler(w, req)
		if w.Code != status || client.textCalls.Load() != calls {
			t.Fatalf("status %d, calls %d, want %d and %d", w.Code, client.textCalls.Load(), status, calls)
		}
	}
	const viewer = "did:plc:alice"
	check(srv.XRPCSearchSaves, viewer, "q=alberi", 200, 1)
	check(srv.XRPCSearchSaves, viewer, "q=alberi&cursor=NTA", 200, 1)
	check(srv.XRPCSearchLibrarySaves, viewer, "q=alberi", 200, 1)
	check(srv.XRPCSearchSavesByColor, viewer, "q=alberi&color=%2339e665", 200, 1)
	check(srv.XRPCSearchSavesByColor, viewer, "q=alberi&color=%238a9a82", 200, 1)
	check(srv.XRPCSearchSaves, "did:plc:bob", "q=alberi", 200, 2)
	check(srv.XRPCSearchSaves, "", "q=alberi", 200, 3)
	srv.PolarWebhookSecret = "gate-enabled"
	check(srv.XRPCSearchLibrarySaves, viewer, "q=alberi", 403, 3)
}

func TestTextScanLiveResults(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := s.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(imageSchema + `
		TRUNCATE image_color,image_features RESTART IDENTITY;
		INSERT INTO image_features(blob_cid, embedding, source)
		SELECT 'text-'||i, (ARRAY[(1500-i)::real/1500,1::real]||array_fill(0::real,ARRAY[766]))::vector,
			CASE WHEN i=1200 THEN 'pending' ELSE 'inferred' END
		FROM generate_series(1,1200) i;
		INSERT INTO visual_identity (id,canonical_blob_cid)
		SELECT md5(blob_cid)::uuid,blob_cid FROM image_features WHERE id=1 OR id>1100;
		INSERT INTO save(uri,pds_blob_cid,author_did,collection_uri,visual_identity_id,content_nsid)
		SELECT 'at://test/'||blob_cid,blob_cid,'did:plc:a','',
			md5(CASE WHEN id<=1100 THEN 'text-1' ELSE blob_cid END)::uuid,'is.currents.content.image'
		FROM image_features;`)
	s.imageSearch = true
	t.Cleanup(func() { s.imageSearch = false; s.imageCodes.Store(nil) })
	if err := s.loadImageCodes(ctx); err != nil {
		t.Fatal(err)
	}
	snapshot := s.imageCodes.Load()
	if !slices.Equal(snapshot.pending, []int64{1200}) {
		t.Fatalf("unexpected uncached IDs: %v", snapshot.pending)
	}
	q := make([]float32, 768)
	q[0] = 1
	check := func(viewer string, offset int, first string) {
		t.Helper()
		p, err := s.SearchSavesPageByEmbedding(ctx, q, viewer, false, 50, offset)
		if err != nil || len(p.Rows) != 50 || !p.HasMore {
			t.Fatalf("offset %d: %v, %d rows, more=%t", offset, err, len(p.Rows), p.HasMore)
		}
		if p.Rows[0].BlobCID != first {
			t.Fatalf("offset %d: got %s, want %s", offset, p.Rows[0].BlobCID, first)
		}
	}
	// The first 1,100 files collapse to one group. Filling the page
	// requires widening beyond the cached prefix.
	check("", 0, "text-1")
	check("", 50, "text-1150")
	if snapshot.cache.Len() != 1 {
		t.Fatal("expected a cached text search")
	}
	exec(`UPDATE image_features SET embedding=array_prepend(1::real,array_fill(0::real,ARRAY[767]))::vector,
		source='inferred' WHERE blob_cid='text-1200'`)
	check("", 0, "text-1200")
	exec(`INSERT INTO image_features(blob_cid,embedding,source)
		SELECT 'new',embedding,'inferred' FROM image_features WHERE blob_cid='text-1200';
		INSERT INTO visual_identity (id,canonical_blob_cid) VALUES(md5('new')::uuid,'new');
		INSERT INTO save(uri,pds_blob_cid,author_did,collection_uri,visual_identity_id,content_nsid)
		VALUES('at://first/new','new','did:plc:b','',md5('new')::uuid,'is.currents.content.image');
		INSERT INTO actor_block VALUES ('text-block','viewer','did:plc:b');`)
	check("", 0, "new")
	check("viewer", 0, "text-1200")
	exec(`INSERT INTO blob_moderation_state(blob_cid,harm_state) VALUES ('new','blocked');
		DELETE FROM save WHERE pds_blob_cid='text-1200'`)
	check("", 0, "text-1")

	// A stale snapshot must yield to the index and stay out of the way.
	exec(`INSERT INTO image_features(blob_cid,embedding,source)
		SELECT 'tail-'||i,array_fill(1::real,ARRAY[768])::vector,'inferred'
		FROM generate_series(1,4096) i`)
	check("", 0, "text-1")
	if !snapshot.stale.Load() {
		t.Fatal("expected PostgreSQL fallback for a large uncached tail")
	}
	q[1] = 0.01
	check("", 0, "text-1")
	if snapshot.cache.Len() != 1 {
		t.Fatal("stale snapshot still scanning")
	}
	if err := s.loadImageCodes(ctx); err != nil {
		t.Fatal(err)
	}
	next := s.imageCodes.Load()
	if next == snapshot || next.stale.Load() || len(next.pending) != 0 || next.count != 5297 || next.cache.Len() != 0 {
		t.Fatal("refresh did not recover from fallback")
	}
	if next.lookup(1) != snapshot.lookup(1) || snapshot.lookup(1200) != nil || next.lookup(1200) == nil || next.lookup(1201) == nil {
		t.Fatal("expected to share immutable blocks and pick up the pending and new files")
	}
	check("", 0, "text-1")
	if next.cache.Len() != 1 {
		t.Fatal("text did not resume scanning after refresh")
	}
	if err := s.loadImageCodes(ctx); err != nil || s.imageCodes.Load() != next {
		t.Fatalf("idle refresh must preserve cached queries: %v", err)
	}
}

func TestImageRefreshConcurrentUpload(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	t.Cleanup(func() { s.imageCodes.Store(nil) })
	if _, err := s.pool.Exec(ctx, imageSchema+`TRUNCATE image_color,image_features RESTART IDENTITY`); err != nil {
		t.Fatal(err)
	}
	if err := s.loadImageCodes(ctx); err != nil {
		t.Fatal(err)
	}
	old := s.imageCodes.Load()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	const insert = `INSERT INTO image_features(blob_cid,embedding,source)
		VALUES($1,array_fill(1::real,ARRAY[768])::vector,'inferred')`
	if _, err := tx.Exec(ctx, insert, "slow"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, insert, "fast"); err != nil {
		t.Fatal(err)
	}
	if err := s.loadImageCodes(ctx); !errors.Is(err, errImageWriteBusy) || s.imageCodes.Load() != old {
		t.Fatalf("advanced past an uncommitted upload: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `ALTER TABLE image_features ALTER COLUMN id RESTART WITH 2000000`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, insert, "gap"); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.loadImageCodes(cancelled); err == nil || s.imageCodes.Load() != old {
		t.Fatal("cancelled refresh replaced a working snapshot")
	}
	if err := s.loadImageCodes(ctx); err != nil {
		t.Fatal(err)
	}
	cur := s.imageCodes.Load()
	if cur.count != 3 || cur.lastID != 2000000 || cur.lookup(3) != nil {
		t.Fatal("sparse IDs were not packed correctly")
	}
	q := make([]float32, 768)
	q[0] = 1
	want := []int64{1, 2, 2000000}
	if ids, err := cur.textIDs(ctx, q, 63); err != nil || !slices.Equal(ids, want) {
		t.Fatalf("missing upload: %v %v", ids, err)
	}
	if _, missing := cur.rank(want, q); missing != 0 {
		t.Fatalf("hybrid ranking missed %d uploads", missing)
	}
}
