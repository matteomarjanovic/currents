package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"sync"
	"testing"
)

func TestPerFileSearch(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	if _, err := s.pool.Exec(ctx, pdqSchema+imageSchema+`CREATE EXTENSION IF NOT EXISTS cube; TRUNCATE image_color,image_features;`); err != nil {
		t.Fatal(err)
	}
	s.imageSearch, s.imageWrite = true, true
	t.Cleanup(func() { s.imageSearch, s.imageWrite = false, false })
	const did = "did:plc:image"
	seedCollection(t, s, "board", did, "Board", "", testBase)
	const base = "at://did:plc:image/is.currents.feed.save/"
	add := func(cid string, bits, axis int, color string) []float32 {
		src := BlobSourceCandidate{URI: base + cid, AuthorDID: did}
		seedImageSave(t, s, src.URI, did, "board", cid, 1, testBase)
		image := ImageEmbedding{Embedding: make([]float32, 768), Width: 1000, Height: 800,
			DominantColors: json.RawMessage(fmt.Sprintf(`[{"hex":"%s","fraction":1}]`, color))}
		image.Embedding[axis] = 1
		if err := s.assignPDQ(ctx, src, cid, &image, testPDQ(t, bits)); err != nil {
			t.Fatal(err)
		}
		return image.Embedding
	}
	red := add("red", 0, 0, "#ff0000")
	blue := add("blue", 64, 1, "#0000ff")
	add("green", 130, 2, "#00ff00")
	lab, _ := hexToLab("#0000ff")
	check := func(name string, page annSavePage, err error, n int, first string) {
		t.Helper()
		if err != nil || len(page.Rows) != n || n > 0 && page.Rows[0].BlobCID != first {
			t.Fatalf("%s: %v %v", name, page.Rows, err)
		}
	}
	p, e := s.SearchSavesPageByEmbedding(ctx, blue, "", false, 1, 0)
	check("blue wins", p, e, 1, "blue")
	if !p.HasMore {
		t.Fatal("missing continuation")
	}
	p, e = s.SearchSavesPageByEmbedding(ctx, blue, "", false, 1, 1)
	check("no repeated groups", p, e, 1, "green")
	p, e = s.SearchSavesPageByEmbedding(ctx, red, "", false, 5, 0)
	check("red wins", p, e, 2, "red")
	p, e = s.SearchLibrarySavesPageByEmbedding(ctx, blue, did, nil, 5, 0)
	check("library", p, e, 3, "blue")
	for _, lib := range []bool{false, true} {
		p, e = s.SearchSavesByColorPage(ctx, lab, did, lib, nil, 5, 0)
		check("color", p, e, 1, "blue")
		p, e = s.SearchHybridSavesPage(ctx, red, lab, did, lib, nil, 5, 0)
		check("color is a hard filter", p, e, 1, "blue")
	}
	p, e = s.FindSimilarLibrarySavesPageByURI(ctx, base+"red", did, []string{"board"}, 5, 0)
	check("similar in library", p, e, 2, "blue")
	p, e = s.GetRelatedSavesPageByURI(ctx, base+"blue", "", 5, 0)
	check("no source group", p, e, 1, "green")
	p, e = s.SearchSavesPageByEmbedding(ctx, blue, did, true, 5, 0)
	check("exclude saved", p, e, 0, "")
	if _, err := s.pool.Exec(ctx, `INSERT INTO actor_block VALUES ('block','other',$1)`, did); err != nil {
		t.Fatal(err)
	}
	p, e = s.SearchSavesPageByEmbedding(ctx, blue, "other", false, 5, 0)
	check("blocked", p, e, 0, "")
	if err := s.DeleteSave(ctx, base+"blue"); err != nil {
		t.Fatal(err)
	}
	p, e = s.SearchSavesByColorPage(ctx, lab, did, false, nil, 5, 0)
	check("deleted file", p, e, 0, "")

	// The group representative is red, but the collection contains more blue files.
	add("blue-2", 32, 1, "#0000ff")
	add("blue-3", 33, 1, "#0000ff")
	if err := recomputeCollectionEmbedding(ctx, s, "board"); err != nil {
		t.Fatal(err)
	}
	var matches bool
	if err := s.pool.QueryRow(ctx, `SELECT canonical_embedding=(SELECT embedding FROM image_features WHERE blob_cid='blue-2')
 FROM collection WHERE uri='board'`).Scan(&matches); err != nil || !matches {
		t.Fatalf("wrong collection medoid %v %v", matches, err)
	}
	for i := range 130 {
		add(fmt.Sprintf("another-blue-%03d", i), 16, 1, "#0000ff")
	}
	p, e = s.SearchSavesPageByEmbedding(ctx, blue, "", false, 2, 0)
	if e != nil || len(p.Rows) != 2 || p.Rows[1].BlobCID != "green" {
		t.Fatalf("failed to fill duplicate-heavy page: %v %v", p.Rows, e)
	}
}

func TestFeedDeduplicatesAcrossImageMatches(t *testing.T) {
	pools := []*feedCandidatePool{
		{Items: []SaveRow{{URI: "red", feedGroup: "chair"}}},
		{Items: []SaveRow{{URI: "blue", feedGroup: "chair"}, {URI: "table", feedGroup: "table"}}},
	}
	if rows := buildFeedPage(nil, pools, 3); len(rows) != 2 || rows[1].URI != "table" {
		t.Fatalf("feed rows %v", rows)
	}
}

func TestImagePageBoundaries(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	if _, err := s.pool.Exec(ctx, imageSchema+`
		TRUNCATE image_color, image_features;
		INSERT INTO image_features(blob_cid,embedding,source)
		SELECT 'tied-'||i,array_fill(1.0::real,ARRAY[768])::vector,'inferred'
		FROM generate_series(1,270) i;
		INSERT INTO image_color SELECT id,0,'[50,0,0]'::vector,1 FROM image_features;
		INSERT INTO visual_identity (id,canonical_blob_cid)
		SELECT md5(blob_cid)::uuid,blob_cid FROM image_features;
		INSERT INTO save(uri,pds_blob_cid,author_did,collection_uri,visual_identity_id,content_nsid)
		SELECT 'at://test/'||blob_cid,blob_cid,'did:plc:a','',md5(blob_cid)::uuid,'is.currents.content.image'
		FROM image_features;
	`); err != nil {
		t.Fatal(err)
	}
	s.imageSearch = true
	t.Cleanup(func() { s.imageSearch = false; s.imageCodes.Store(nil) })
	vector := make([]float32, 768)
	vector[0] = 1
	for _, mode := range []string{"text", "hybrid", "shortlist", "text-shortlist"} {
		t.Run(mode, func(t *testing.T) {
			if (mode == "shortlist" || mode == "text-shortlist") && s.imageCodes.Load() == nil {
				if err := s.loadImageCodes(ctx); err != nil {
					t.Fatal(err)
				}
			}
			seen := make(map[string]bool)
			for offset := 0; offset < 270; offset += 50 {
				var p annSavePage
				var err error
				if mode == "text" || mode == "text-shortlist" {
					p, err = s.SearchSavesPageByEmbedding(ctx, vector, "", false, 50, offset)
				} else {
					p, err = s.SearchHybridSavesPage(ctx, vector, [3]float32{50, 0, 0}, "", false, nil, 50, offset)
				}
				if err != nil || len(p.Rows) != min(50, 270-offset) || p.HasMore != (offset+50 < 270) {
					t.Fatalf("offset %d: %v count=%d more=%t", offset, err, len(p.Rows), p.HasMore)
				}
				for _, row := range p.Rows {
					if seen[row.URI] {
						t.Fatalf("repeated tie at offset %d: %s", offset, row.URI)
					}
					seen[row.URI] = true
				}
			}
		})
	}
}

func TestImageDot(t *testing.T) {
	r := rand.New(rand.NewSource(42))
	for i := range 200 {
		var a, b [768]int8
		for j := range a {
			a[j], b[j] = int8(r.Intn(255)-127), int8(r.Intn(255)-127)
			if i == 0 {
				a[j], b[j] = -127, 127
			}
		}
		if got, want := imageDot(&a, &b), scalarImageDot(&a, &b); got != want {
			t.Fatalf("dot product %d: got %d, want %d", i, got, want)
		}
	}
}

func testSnapshot(last int) *imageSnapshot {
	s := newImageSnapshot()
	block := make(imageCodes, last+1)
	for i := range block {
		block[i].id = int64(i)
	}
	s.blocks = []imageCodes{block}
	return s
}

func TestTextScan(t *testing.T) {
	s := testSnapshot(2700)
	r := rand.New(rand.NewSource(4))
	query := make([]float32, 768)
	for i := range query {
		query[i] = r.Float32() - 0.5
	}
	var q imageCode
	q.encode(query)
	var all []imageHit
	for i := 1; i < len(s.blocks[0]); i++ {
		if i%10 == 0 {
			continue // Unpopulated ID.
		}
		c := &s.blocks[0][i]
		for j := range c.values {
			c.values[j] = int8(r.Intn(255) - 127)
		}
		c.invNorm = 0.001 + r.Float32()
		all = append(all, imageHit{int64(i), float32(scalarImageDot(&c.values, &q.values)) * c.invNorm})
	}
	slices.SortFunc(all, compareImageHits)
	var wg sync.WaitGroup
	for _, depth := range []int{63, 128, 128, 700} {
		wg.Go(func() {
			got, err := s.textIDs(t.Context(), query, depth)
			if err != nil || !slices.Equal(got, shortlistIDs(all, 0, depth)) {
				t.Errorf("incorrect top candidates at depth %d: %v", depth, err)
			}
		})
	}
	wg.Wait()
	if s.cache.Len() != 1 {
		t.Fatal("expected one cache entry for all pages")
	}
	// A tied boundary may extend beyond the entire cached prefix.
	ties := testSnapshot(1200)
	for i := 1; i < len(ties.blocks[0]); i++ {
		ties.blocks[0][i] = q
		ties.blocks[0][i].id = int64(i)
	}
	ids, err := ties.textIDs(t.Context(), query, 63)
	if err != nil || len(ids) != 1200 || ids[1199] != 1200 {
		t.Fatalf("split a tie: %d IDs, %v", len(ids), err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.textIDs(ctx, query, 900); !errors.Is(err, context.Canceled) {
		t.Fatalf("scan ignored cancellation: %v", err)
	}
}

func TestImageShortlist(t *testing.T) {
	snap := testSnapshot(303)
	codes := snap.blocks[0]
	vec := make([]float32, 768)
	ids := []int64{999, 303} // One arrived after loading. One was still pending.
	for i := 1; i <= 302; i++ {
		ids = append(ids, int64(i))
		vec[0], vec[1] = float32(i), 300
		codes[i].encode(vec)
	}
	vec[0], vec[1] = -1, 0
	hits, missing := snap.rank(ids, vec)
	first := shortlistIDs(hits, missing, 63)
	if missing != 2 || first[0] != 303 || first[1] != 999 || first[2] != 1 || len(first) < 258 || len(first) >= len(ids) {
		t.Fatal("missing files must reach full scoring without displacing the best known candidates")
	}
	if len(shortlistIDs(hits, missing, 256)) != len(ids) {
		t.Fatal("deeper search must be able to recover the rest of the pool")
	}
}

func TestImagePageDepth(t *testing.T) {
	for _, tt := range []struct{ limit, offset, window, want int }{
		{50, 0, 128, 63}, {50, 50, 128, 128}, {50, 100, 128, 151},
		{20, 0, 100, 29}, {50, 20, 100, 100}, {50, 70, 100, 121},
	} {
		if got := imagePageDepth(tt.limit, tt.offset, tt.window); got != tt.want {
			t.Errorf("limit=%d offset=%d depth=%d, want %d", tt.limit, tt.offset, got, tt.want)
		}
	}
}
