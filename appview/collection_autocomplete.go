package main

import (
	"context"
	"log/slog"
	"sort"
	"time"
)

// Popularity can lag a few minutes. Never cache names, blocks, or media.
func (m *PgStore) RunCollectionCounts(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		if err := m.refreshCollectionCounts(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("refresh collection autocomplete counts", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *PgStore) refreshCollectionCounts(ctx context.Context) error {
	rows, err := m.pool.Query(ctx, `
		SELECT c.uri, COALESCE(c.parent_uri, ''),
		       (SELECT count(*) FROM save s WHERE s.collection_uri = c.uri)
		FROM collection c WHERE c.cid IS NOT NULL`)
	if err != nil {
		return err
	}
	defer rows.Close()
	counts := make(map[string]int)
	for rows.Next() {
		var uri, parent string
		var n int
		if err := rows.Scan(&uri, &parent, &n); err != nil {
			return err
		}
		counts[uri] += n
		if parent != "" {
			counts[parent] += n
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	m.collectionCounts.Store(&counts)
	return nil
}

// Match literally, including % and _. Only hydrate the three winning rows.
func (m *PgStore) SuggestCollections(ctx context.Context, q, viewer string, limit int) ([]CollectionRow, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT c.uri, CASE WHEN lower(c.name) = lower($1) THEN 0
		                   WHEN starts_with(lower(c.name), lower($1)) THEN 1 ELSE 2 END
		FROM collection c
		WHERE c.cid IS NOT NULL AND strpos(lower(c.name), lower($1)) > 0
		  AND c.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $2)
		  AND NOT EXISTS (SELECT 1 FROM collection_delete_job j WHERE j.collection_uri IN (c.uri, c.parent_uri))
		ORDER BY c.created_at DESC NULLS LAST, c.uri`, q, viewer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var counts map[string]int
	if current := m.collectionCounts.Load(); current != nil {
		counts = *current
	}
	type match struct {
		uri         string
		tier, count int
	}
	var matches []match
	for rows.Next() {
		var c match
		if err := rows.Scan(&c.uri, &c.tier); err != nil {
			return nil, err
		}
		c.count = counts[c.uri]
		matches = append(matches, c)
	}
	if err := rows.Err(); err != nil || len(matches) == 0 {
		return nil, err
	}
	sort.SliceStable(matches, func(i, j int) bool {
		a, b := matches[i], matches[j]
		if a.tier != b.tier {
			return a.tier < b.tier
		}
		return a.count > b.count
	})
	var uris []string
	for _, c := range matches[:min(limit, 3, len(matches))] {
		uris = append(uris, c.uri)
	}
	rows, err = m.pool.Query(ctx, `
		SELECT c.uri, c.cid, c.author_did, c.name, COALESCE(c.parent_uri,''), c.created_at, c.cover_saves,
		  ARRAY(
		    SELECT s.uri || ',' || s.pds_blob_cid
		    FROM (
		      SELECT c.uri AS uri
		      UNION ALL
		      SELECT ch.uri FROM collection ch
		      WHERE ch.parent_uri = c.uri AND ch.author_did = c.author_did AND ch.cid IS NOT NULL
		    ) scope
		    CROSS JOIN LATERAL (
		      SELECT uri, pds_blob_cid FROM save
		      WHERE collection_uri = scope.uri AND author_did = c.author_did
		        AND content_nsid = 'is.currents.content.image' AND pds_blob_cid <> ''
		        AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = pds_blob_cid AND b.harm_state = 'blocked')
		      LIMIT 1
		    ) s LIMIT 1
		  )
		FROM unnest($1::text[]) WITH ORDINALITY AS picked(uri, pos)
		JOIN collection c ON c.uri = picked.uri
		WHERE c.cid IS NOT NULL AND c.author_did NOT IN (SELECT actor FROM blocked_pair WHERE viewer = $2)
		ORDER BY picked.pos`, uris, viewer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CollectionRow
	for rows.Next() {
		var c CollectionRow
		if err := rows.Scan(&c.URI, &c.CID, &c.AuthorDID, &c.Name, &c.ParentURI, &c.CreatedAt, &c.CoverSaves, &c.PreviewBlobs); err != nil {
			return nil, err
		}
		c.SaveCount = counts[c.URI]
		out = append(out, c)
	}
	return out, rows.Err()
}
