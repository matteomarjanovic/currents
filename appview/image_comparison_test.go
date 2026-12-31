package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	pgvector "github.com/pgvector/pgvector-go"
	pgxvector "github.com/pgvector/pgvector-go/pgx"
)

// Opt-in only. Exercise the store methods without starting the app, running
// migrations or returning IDs, vectors or user content to the operator.
func TestImageQueryComparison(t *testing.T) {
	if os.Getenv("COMPARE_IMAGE_QUERIES") != "read-only" {
		t.Skip("explicit benchmark only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal("database configuration unavailable")
	}
	cfg.MaxConns = 1
	params := cfg.ConnConfig.RuntimeParams
	params["application_name"] = "currents-image-comparison"
	params["default_transaction_read_only"] = "on"
	params["statement_timeout"] = "15s"
	checkRecall := os.Getenv("CHECK_HYBRID_RECALL") == "1"
	if checkRecall {
		if os.Getenv("SERVICE_HOSTNAME") != "dev.currents.is" || os.Getenv("BENCH_SHORTLIST") != "1" {
			t.Fatal("exhaustive recall check requires staging with BENCH_SHORTLIST=1")
		}
		params["statement_timeout"] = "100s"
	}
	params["lock_timeout"] = "750ms"
	params["idle_in_transaction_session_timeout"] = "10s"
	cfg.AfterConnect = pgxvector.RegisterTypes
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal("pool unavailable")
	}
	defer pool.Close()
	s := &PgStore{pool: pool, cfg: &PgStoreConfig{HiddenDIDs: splitCSV(os.Getenv("HIDDEN_DIDS"))}}
	var ready bool
	err = pool.QueryRow(ctx, `SELECT current_setting('transaction_read_only')='on' AND
  (SELECT count(*) FROM pg_index WHERE indisvalid AND indisready AND indislive AND indexrelid IN
   ('idx_image_embedding_half'::regclass,'idx_image_color_cells'::regclass,'idx_image_color_cube'::regclass))=3,
  EXISTS(SELECT FROM pg_index WHERE indexrelid=to_regclass('idx_vi_embedding_half') AND indisvalid),
  EXISTS(SELECT FROM pg_index WHERE indexrelid=to_regclass('idx_vic_hybrid_cells') AND indisvalid)`).Scan(&ready, &s.hasHalfIndex, &s.hasHybridColorIndex)
	if err != nil || !ready || !s.hasHalfIndex || !s.hasHybridColorIndex {
		t.Fatal("read-only or index preflight failed")
	}
	if os.Getenv("BENCH_SHORTLIST") == "1" {
		start := time.Now()
		if err := s.loadImageCodes(ctx); err != nil {
			t.Fatalf("building hybrid cache failed: %T", err)
		}
		fmt.Println("shortlist ready", time.Since(start), s.imageCodes.Load().count)
	}
	type probe struct {
		mode, text, color string
		sample            int
	}
	var cases []probe
	for _, text := range []string{"alberi", "blue chair", "book cover", "architecture", "black and white portrait", "flowers"} {
		cases = append(cases, probe{mode: "text", text: text})
	}
	for _, c := range []string{"#39e665", "#988f85", "#8a9a82", "#2760d6", "#dc2626", "#202020"} {
		cases = append(cases, probe{mode: "color", color: c})
	}
	for _, p := range []probe{
		{"hybrid", "alberi", "#39e665", 0}, {"hybrid", "blue chair", "#2760d6", 0},
		{"hybrid", "bedroom", "#8a9a82", 0}, {"hybrid", "architecture", "#988f85", 0},
		{"hybrid", "flowers", "#dc2626", 0}, {"hybrid", "black and white portrait", "#202020", 0},
	} {
		cases = append(cases, p)
	}
	for i := range 4 {
		cases = append(cases, probe{mode: "related", sample: i})
	}
	for i := range 2 {
		cases = append(cases, probe{"library", "alberi", "", i}, probe{"library-color", "", "#988f85", i}, probe{"library-hybrid", "architecture", "#988f85", i}, probe{mode: "library-similar", sample: i})
	}
	client := NewInferenceClient(os.Getenv("INFERENCE_URL"))
	vectors := map[string][]float32{}
	var sources [4]string
	var viewers [2]string
	type sample struct {
		page annSavePage
		ms   float64
	}
	key := func(row SaveRow, lib bool) string {
		if lib {
			return row.URI
		}
		return row.feedGroup
	}
	overlap := func(a, b []SaveRow, lib bool, cap int) int {
		ids := map[string]bool{}
		for _, row := range a[:min(len(a), cap)] {
			ids[key(row, lib)] = true
		}
		count := 0
		for _, row := range b[:min(len(b), cap)] {
			if ids[key(row, lib)] {
				count++
				delete(ids, key(row, lib))
			}
		}
		return count
	}
	if !checkRecall {
		fmt.Println("case,mode,text,color,sample,round,offset,first,old_ms,new_ms,old_n,new_n,old_more,new_more,shared,shared10,old_duplicates,new_duplicates,old_repeat,new_repeat")
	}
	for i, p := range cases {
		if checkRecall && p.mode != "hybrid" {
			continue
		}
		if mode := os.Getenv("COMPARE_MODE"); mode != "" && mode != p.mode {
			continue
		}
		if p.text != "" && vectors[p.text] == nil {
			vec, e := client.EmbedText(ctx, p.text, "")
			if e != nil || len(vec) != 768 {
				t.Fatal("text inference unavailable")
			}
			vectors[p.text] = vec
		}
		lib := strings.HasPrefix(p.mode, "library")
		if lib && viewers[p.sample] == "" {
			// Choose public save scopes by size. Never report account identifiers.
			lo, hi := 250, 1000
			if p.sample == 1 {
				lo, hi = 3000, 12000
			}
			err = pool.QueryRow(ctx, `
				SELECT u.did FROM "user" u WHERE u.did<>ALL($3::text[]) AND
				(SELECT count(*) FROM (SELECT 1 FROM save WHERE author_did=u.did LIMIT $2::int+1) x)
				BETWEEN $1 AND $2 ORDER BY u.did LIMIT 1`, lo, hi, s.cfg.HiddenDIDs).Scan(&viewers[p.sample])
			if err != nil {
				t.Fatal("no sample in library size band", p.sample)
			}
		}
		if (p.mode == "related" || p.mode == "library-similar") && sources[p.sample] == "" {
			err = pool.QueryRow(ctx, `
				SELECT s.uri FROM save s TABLESAMPLE SYSTEM(0.15) REPEATABLE(77)
				JOIN visual_identity v ON v.id=s.visual_identity_id JOIN image_features f ON f.blob_cid=s.pds_blob_cid
				WHERE v.embedding IS NOT NULL AND f.embedding IS NOT NULL AND s.author_did<>ALL($2::text[])
				AND (s.pds_blob_cid<>v.canonical_blob_cid)=$1 AND NOT EXISTS (
				  SELECT FROM blob_moderation_state b WHERE b.blob_cid=s.pds_blob_cid AND b.harm_state='blocked')
				OFFSET $3 LIMIT 1`, p.sample >= 2, s.cfg.HiddenDIDs, p.sample%2).Scan(&sources[p.sample])
			if err != nil {
				t.Fatal("missing related source", p.sample)
			}
		}
		lab, _ := hexToLab(p.color)
		if checkRecall {
			checkHybridRecall(t, ctx, s, p.text, vectors[p.text], lab)
			continue
		}
		limit := 50
		if p.mode == "related" {
			limit = 20
		}
		query := func(ctx context.Context, n, offset int) (annSavePage, error) {
			switch p.mode {
			case "text":
				return s.SearchSavesPageByEmbedding(ctx, vectors[p.text], "", false, n, offset)
			case "color":
				return s.SearchSavesByColorPage(ctx, lab, "", false, nil, n, offset)
			case "hybrid":
				return s.SearchHybridSavesPage(ctx, vectors[p.text], lab, "", false, nil, n, offset)
			case "related":
				return s.GetRelatedSavesPageByURI(ctx, sources[p.sample], "", n, offset)
			case "library":
				return s.SearchLibrarySavesPageByEmbedding(ctx, vectors[p.text], viewers[p.sample], nil, n, offset)
			case "library-color":
				return s.SearchSavesByColorPage(ctx, lab, viewers[p.sample], true, nil, n, offset)
			case "library-hybrid":
				return s.SearchHybridSavesPage(ctx, vectors[p.text], lab, viewers[p.sample], true, nil, n, offset)
			default:
				return s.FindSimilarLibrarySavesPageByURI(ctx, sources[p.sample], viewers[p.sample], nil, n, offset)
			}
		}
		var prev [2][]SaveRow
		// Alternate who runs first. First touch, four repeats, then a continuation.
		for round := 0; round <= 5; round++ {
			if round == 5 && len(prev[0]) < limit && len(prev[1]) < limit {
				break
			}
			var pair [2]sample
			offset, n := 0, limit
			if round == 5 {
				offset, n = limit, 50
			}
			first := (round + i) % 2
			for j := 0; j < 2; j++ {
				if ctx.Err() != nil {
					t.Fatal("benchmark time limit")
				}
				side := (first + j) % 2
				s.imageSearch = side == 1
				start := time.Now()
				page, err := query(ctx, n, offset)
				elapsed := time.Since(start)
				var pgerr *pgconn.PgError
				if errors.As(err, &pgerr) && pgerr.Code == "57014" {
					fmt.Printf("timeout,case=%d,mode=%s,round=%d,new=%t,ms=%d\n", i, p.mode, round, s.imageSearch, elapsed.Milliseconds())
					pair[side].ms = -1
					time.Sleep(5 * time.Second)
					continue
				}
				if err != nil {
					t.Fatalf("query failed case=%d mode=%s round=%d new=%t elapsed=%v type=%T", i, p.mode, round, s.imageSearch, elapsed, err)
				}
				pair[side] = sample{page, float64(elapsed.Microseconds()) / 1000}
				time.Sleep(max(350*time.Millisecond, min(elapsed, 3*time.Second)))
			}
			a, b := pair[0], pair[1]
			if a.ms < 0 || b.ms < 0 {
				fmt.Printf("incomplete,case=%d,round=%d,old_ms=%.3f,new_ms=%.3f\n", i, round, a.ms, b.ms)
				if round >= 1 {
					break
				}
				continue
			}
			x, y := a.page.Rows, b.page.Rows
			fmt.Printf("%d,%s,%s,%s,%d,%d,%d,%d,%.3f,%.3f,%d,%d,%t,%t,%d,%d,%d,%d,%d,%d\n",
				i, p.mode, p.text, p.color, p.sample, round, offset, first, a.ms, b.ms, len(x), len(y), a.page.HasMore, b.page.HasMore,
				overlap(x, y, lib, n), overlap(x, y, lib, 10), len(x)-overlap(x, x, lib, n), len(y)-overlap(y, y, lib, n),
				overlap(x, prev[0], lib, n), overlap(y, prev[1], lib, n))
			if round == 4 {
				prev = [2][]SaveRow{x, y}
			}
		}
	}
}

// Compare the shortlist to all matching files before visibility and grouping.
// The exhaustive scan is intentionally excluded from latency measurements.
func checkHybridRecall(t *testing.T, ctx context.Context, s *PgStore, text string, query []float32, lab [3]float32) {
	t.Helper()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	radius, chroma := hybridColorBounds(lab)
	ids, count, err := hybridIDs[int64](ctx, tx, "image_id", "image_color", lab, radius, chroma, hybridShortlistLimit)
	if err != nil {
		t.Fatal(err)
	}
	if count > hybridShortlistLimit {
		t.Log(text, "uses HNSW fallback")
		return
	}
	ranked, missing := s.imageCodes.Load().rank(ids, query)
	var exact []int64
	err = tx.QueryRow(ctx, `SELECT ARRAY(
		SELECT id FROM image_features WHERE embedding IS NOT NULL AND id=ANY($1::bigint[])
		ORDER BY (embedding <=> $2)+0,id LIMIT 150
	)`, ids, pgvector.NewVector(query)).Scan(&exact)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []int{50, 100, 150} {
		short := shortlistIDs(ranked, missing, imagePageDepth(50, k-50, 128))
		n := 0
		for _, id := range exact[:min(len(exact), k)] {
			if slices.Contains(short, id) {
				n++
			}
		}
		t.Logf("%s pool=%d shortlist=%d retained=%d/%d", text, len(ids), len(short), n, min(len(exact), k))
	}
}
