package main

import (
	"context"
	"encoding/json"
	"fmt"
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
