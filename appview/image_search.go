package main

import (
	"context"
	"errors"
	"log/slog"
	"strconv"

	"github.com/jackc/pgx/v5"
	pgvector "github.com/pgvector/pgvector-go"
)

type imageQuery struct {
	embedding                            []float32
	text                                 *imageSnapshot
	sourceURI                            string
	lab                                  *[3]float32
	viewer                               string
	collections                          []string
	library, excludeSaved, excludeHidden bool
}

// Keep the first two normal pages inside one HNSW search. On first load
// only look up enough saves for the requested page, with room for copies.
func imagePageDepth(limit, offset, window int) int {
	need := offset + limit + 1
	if offset == 0 && need <= window {
		return min(window, need+max(8, need/4))
	}
	return max(window, need)
}

// Rank files, then select the best visible file in each group before applying
// the offset. A library instead ranks actual saves in the requested scope.
func (m *PgStore) searchImages(ctx context.Context, q imageQuery, limit, offset int) (annSavePage, error) {
	window := 128
	if q.sourceURI != "" {
		window = 100
	}
	depth := imagePageDepth(limit, offset, window)
	var textIDs, uncached []int64
	var err error
	if q.text != nil {
		textIDs, err = q.text.textIDs(ctx, q.embedding, depth)
		if err != nil {
			return annSavePage{}, err
		}
	}
	tx, err := m.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return annSavePage{}, err
	}
	defer tx.Rollback(ctx)
	library := q.library || len(q.collections) > 0
	var srcID, srcCID string
	if q.sourceURI != "" {
		var v pgvector.Vector
		err = tx.QueryRow(ctx, `SELECT f.embedding,s.visual_identity_id::text,s.pds_blob_cid
   FROM save s JOIN image_features f ON f.blob_cid=s.pds_blob_cid
   WHERE s.uri=$1 AND f.embedding IS NOT NULL AND s.visual_identity_id IS NOT NULL
    AND s.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer=$2)
    AND NOT EXISTS (SELECT FROM blob_moderation_state b WHERE b.blob_cid=f.blob_cid AND b.harm_state='blocked')`, q.sourceURI, q.viewer).Scan(&v, &srcID, &srcCID)
		if errors.Is(err, pgx.ErrNoRows) {
			return annSavePage{}, nil
		}
		if err != nil {
			return annSavePage{}, err
		}
		q.embedding = v.Slice()
	}
	args := []any{pgvector.NewVector(q.embedding), limit + 1, q.viewer, offset, m.cfg.HiddenDIDs}
	bind := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	visible := `s.content_nsid='is.currents.content.image' AND s.author_did<>ALL($5)
 AND s.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer=$3)
 AND NOT EXISTS(SELECT FROM blob_moderation_state b WHERE b.blob_cid=s.pds_blob_cid AND b.harm_state='blocked')`
	if srcID != "" {
		if library {
			visible += " AND s.pds_blob_cid<>" + bind(srcCID)
		} else {
			visible += " AND s.visual_identity_id<>" + bind(srcID)
		}
	}
	if q.excludeSaved && q.viewer != "" {
		visible += ` AND NOT EXISTS(SELECT FROM save v WHERE v.author_did=$3 AND v.pds_blob_cid=s.pds_blob_cid)`
	}
	if q.excludeHidden && q.viewer != "" {
		visible += ` AND NOT EXISTS(SELECT FROM hidden_feed_image h WHERE h.viewer_did=$3 AND h.visual_identity_id=s.visual_identity_id)`
	}
	pure := q.lab != nil && len(q.embedding) == 0
	exact := library
	var shortlist []imageHit
	var missing, shortlistArg int
	filter := "f.embedding IS NOT NULL"
	score := "f.embedding::halfvec(768) <=> $1::vector::halfvec(768)"
	if q.text != nil {
		// Read the tail in the same snapshot used for ranking. Sequence gaps
		// should not count against the limit on uncached files.
		err = tx.QueryRow(ctx, `SELECT ARRAY(SELECT id FROM image_features
			WHERE id > $1 AND embedding IS NOT NULL ORDER BY id LIMIT $2)`,
			q.text.lastID, hybridPaletteLimit-len(q.text.pending)+1).Scan(&uncached)
		if err != nil {
			return annSavePage{}, err
		}
		uncached = append(uncached, q.text.pending...)
		if len(uncached) > hybridPaletteLimit {
			// Don't pay for a full scan on every subsequent fallback.
			if !q.text.stale.Swap(true) {
				slog.Warn("text shortlist behind ingestion, using PostgreSQL until refresh", "lastID", q.text.lastID)
			}
			return annSavePage{}, errTextFallback
		}
		exact = true
		shortlistArg = len(args)
		filter += " AND f.id=ANY(" + bind(append(textIDs, uncached...)) + "::bigint[])"
	} else if pure {
		args[0] = pgvector.NewVector(q.lab[:])
		args = append(args, colorMaxDeltaE, colorCoverageWeight)
		score = `(SELECT min((c.lab <-> $1)-$7*c.fraction) FROM image_color c WHERE c.image_id=f.id AND c.lab <-> $1 <= $6)`
		filter = "true"
	} else if q.lab != nil {
		radius, chroma := hybridColorBounds(*q.lab)
		var ids []int64
		maxRows := hybridMembershipLimit
		codes := m.imageCodes.Load()
		useCodes := codes != nil && len(q.embedding) == len(imageCode{}.values)
		if useCodes {
			maxRows = hybridShortlistLimit
		}
		count := maxRows + 1
		if !library {
			ids, count, err = hybridIDs[int64](ctx, tx, "image_id", "image_color", *q.lab, radius, chroma, maxRows)
			if err != nil || count == 0 {
				return annSavePage{}, err
			}
		}
		if useCodes && count <= maxRows && count > imageShortlistMin {
			shortlist, missing = codes.rank(ids, q.embedding)
			// A snapshot can fall behind ingestion. Avoid rescoring an
			// unbounded tail of new files on every request.
			if missing > hybridPaletteLimit {
				shortlist = nil
			}
		}
		switch {
		case shortlist != nil || count <= hybridPaletteLimit:
			exact = true
			shortlistArg = len(args)
			filter += " AND f.id=ANY(" + bind(ids) + "::bigint[])"
		case count <= hybridMembershipLimit:
			filter += " AND (f.id IN (SELECT unnest(" + bind(ids) + "::bigint[]))) IS TRUE"
		default:
			filter += ` AND EXISTS (SELECT FROM image_color c WHERE c.image_id=f.id
    AND c.lab <-> $6 <= $7 AND c.fraction >= $8 AND (c.lab::real[])[2]^2+(c.lab::real[])[3]^2 >= $9)`
			args = append(args, pgvector.NewVector(q.lab[:]), radius, colorHybridMinFraction, chroma*chroma)
		}
	}
	if exact && !pure {
		score = "(f.embedding <=> $1)+0"
	}
	if library {
		if len(q.collections) == 0 {
			visible += " AND s.author_did=$3"
		} else {
			visible += " AND (s.collection_uri<>'' OR s.author_did=$3) AND s.collection_uri=ANY(" + bind(q.collections) + "::text[])"
		}
		// Choose the page before joining the full save and viewer metadata.
		return querySavePage(ctx, tx, `
			WITH ranked AS MATERIALIZED (
				SELECT s.uri, `+score+` AS score
				FROM save s JOIN image_features f ON f.blob_cid=s.pds_blob_cid
				WHERE `+visible+" AND "+filter+`
			), page AS (
				SELECT uri, score FROM ranked WHERE score IS NOT NULL
				ORDER BY score, uri LIMIT $2 OFFSET $4
			)
			SELECT `+saveRowProjection+` FROM page p JOIN save s USING(uri)
			ORDER BY p.score,p.uri`, args, limit)
	}

	// Re-read the same ordered prefix for continuation pages. Grow the prefix
	// when duplicates or visibility filters would otherwise leave a short page.
	// WITH TIES reads one more row at the boundary. Stay inside the
	// same graph search for the first two pages, including that lookahead.
	depthParam := bind(depth)
	candidates := `SELECT f.blob_cid,` + score + ` AS score
  FROM image_features f WHERE ` + filter + `
  ORDER BY score FETCH FIRST ` + depthParam + ` ROWS WITH TIES`
	if pure {
		candidates = `SELECT f.blob_cid,min(pool.de-$7*pool.fraction) AS score
   FROM (SELECT image_id,fraction,lab <-> $1 AS de FROM image_color
    ORDER BY cube(lab::real[]::double precision[]) <-> cube($1::vector::real[]::double precision[])
    LIMIT ` + depthParam + `) pool JOIN image_features f ON f.id=pool.image_id
   WHERE pool.de<=$6 GROUP BY f.blob_cid`
		args[len(args)-1] = colorCandidateLimit
	} else if !exact {
		ef := window + 1
		if q.lab != nil {
			ef = hybridScanFloor
		}
		if err := m.setANNQueryOptions(ctx, tx, 0, ef, true); err != nil {
			return annSavePage{}, err
		}
	}
	query := `WITH candidates AS MATERIALIZED (` + candidates + `), winners AS (
  SELECT DISTINCT ON (v.visual_identity_id) v.uri,c.score
  FROM candidates c CROSS JOIN LATERAL (
    SELECT s.uri,s.visual_identity_id FROM save s
    WHERE s.pds_blob_cid=c.blob_cid AND s.visual_identity_id IS NOT NULL AND ` + visible + `
    ORDER BY s.quality_score DESC NULLS LAST,s.created_at,s.uri LIMIT 1
  ) v ORDER BY v.visual_identity_id,c.score,v.uri
 )
 SELECT ARRAY(SELECT uri FROM winners ORDER BY score,uri LIMIT $2 OFFSET $4),
        (SELECT count(*) FROM candidates)`
	var uris []string
	for {
		if shortlist != nil {
			args[shortlistArg] = shortlistIDs(shortlist, missing, depth)
		}
		var scanned int
		if err := tx.QueryRow(ctx, query, args...).Scan(&uris, &scanned); err != nil {
			return annSavePage{}, err
		}
		if pure || len(uris) > limit || scanned < depth {
			break
		}
		depth = max(depth*2, scanned+1)
		args[len(args)-1] = depth
		if q.text != nil {
			textIDs, err = q.text.textIDs(ctx, q.embedding, depth)
			if err != nil {
				return annSavePage{}, err
			}
			args[shortlistArg] = append(textIDs, uncached...)
		}
	}
	return querySavePage(ctx, tx, `SELECT `+saveRowProjection+` FROM unnest($1::text[]) WITH ORDINALITY AS r(uri,ord)
  JOIN save s USING(uri) ORDER BY r.ord LIMIT $2`, []any{uris, limit + 1, q.viewer}, limit)
}
