package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	pgxvector "github.com/pgvector/pgvector-go/pgx"
)

// Opt-in, read-only smoke test of the actual staging indexes, including
// supporter-only SQL paths without creating a viewer account or charging trials.
func TestImageSearchStaging(t *testing.T) {
	if os.Getenv("CHECK_IMAGE_SEARCH") != "1" || os.Getenv("SERVICE_HOSTNAME") != "dev.currents.is" {
		t.Skip("requires staging")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	cfg.AfterConnect = pgxvector.RegisterTypes
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := &PgStore{pool: pool, cfg: &PgStoreConfig{HiddenDIDs: []string{}}, imageSearch: true}
	if os.Getenv("BENCH_SHORTLIST") == "1" {
		if err := store.loadImageCodes(ctx); err != nil {
			t.Fatal(err)
		}
	}
	text, err := NewInferenceClient(os.Getenv("INFERENCE_URL")).EmbedText(ctx, "alberi", "")
	if err != nil {
		t.Fatal(err)
	}
	var uri, viewer string
	if err := pool.QueryRow(ctx, `SELECT s.uri,s.author_did FROM save s JOIN image_features f ON f.blob_cid=s.pds_blob_cid
 WHERE s.visual_identity_id IS NOT NULL AND f.embedding IS NOT NULL AND NOT EXISTS(SELECT FROM blob_moderation_state b WHERE b.blob_cid=f.blob_cid AND b.harm_state='blocked') LIMIT 1`).Scan(&uri, &viewer); err != nil {
		t.Fatal(err)
	}
	green, _ := hexToLab("#39e665")
	gray, _ := hexToLab("#988f85")
	for _, test := range []struct {
		name string
		q    imageQuery
	}{
		{"text", imageQuery{embedding: text}},
		{"related", imageQuery{sourceURI: uri}},
		{"green", imageQuery{lab: &green}},
		{"hybrid", imageQuery{embedding: text, lab: &green}},
		{"muted", imageQuery{embedding: text, lab: &gray}},
		{"library", imageQuery{embedding: text, viewer: viewer, library: true}},
		{"library-color", imageQuery{lab: &gray, viewer: viewer, library: true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var uris []string
			for page := 0; page < 2; page++ {
				start := time.Now()
				var result annSavePage
				var err error
				if test.name == "text" {
					result, err = store.SearchSavesPageByEmbedding(ctx, text, "", false, 50, page*50)
				} else {
					result, err = store.searchImages(ctx, test.q, 50, page*50)
				}
				if err != nil {
					t.Fatal(err)
				}
				t.Log("page", page+1, "results", len(result.Rows), "duration", time.Since(start))
				if !test.q.library && len(result.Rows) == 0 {
					t.Fatal("empty discovery page")
				}
				for _, s := range result.Rows {
					uris = append(uris, s.URI)
				}
				if !result.HasMore {
					break
				}
			}
			if !test.q.library {
				var groups int
				if err := pool.QueryRow(ctx, "SELECT count(DISTINCT visual_identity_id) FROM save WHERE uri=ANY($1)", uris).Scan(&groups); err != nil {
					t.Fatal(err)
				}
				if groups != len(uris) {
					t.Errorf("%d groups in %d results", groups, len(uris))
				}
			}
		})
	}
}
