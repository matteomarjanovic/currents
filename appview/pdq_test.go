package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func testPDQ(t *testing.T, differing int) pdqFingerprint {
	t.Helper()
	raw := make([]byte, 32)
	for i := 0; i < differing; i++ {
		raw[i/8] |= 1 << (i % 8)
	}
	return pdqFingerprint{bits: pgtype.Bits{Bytes: raw, Len: 256, Valid: true}, quality: 100}
}

func TestPDQWorkerValidation(t *testing.T) {
	for _, test := range []struct {
		code  int
		body  string
		valid bool
	}{
		{200, fmt.Sprintf(`{"hash":"%s","quality":0}`, strings.Repeat("cd", 32)), true},
		{200, `{"hash":"00","quality":90}`, false},
		{200, fmt.Sprintf(`{"hash":"%s"}`, strings.Repeat("ab", 32)), false},
		{503, "unavailable", false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/fingerprint" || r.Method != "POST" {
				t.Error("wrong worker endpoint")
			}
			w.WriteHeader(test.code)
			fmt.Fprint(w, test.body)
		}))
		got, err := fetchPDQ(context.Background(), server.URL, []byte("image"))
		server.Close()
		if (err == nil) != test.valid || test.valid && (got.bits.Len != 256 || got.bits.Bytes[0] != 0xcd) {
			t.Fatalf("invalid result: %v, %v", got, err)
		}
	}
}

func TestPDQIdentity(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.pool.Exec(ctx, pdqSchema); err != nil {
		t.Fatal(err)
	}
	const did = "did:plc:pdq"
	seed := func(cid string) BlobSourceCandidate {
		source := BlobSourceCandidate{URI: "at://" + did + "/is.currents.feed.save/" + cid, AuthorDID: did}
		seedImageSave(t, s, source.URI, did, "", cid, 1, testBase)
		return source
	}
	image := ImageEmbedding{Embedding: make([]float32, 768), Width: 300, Height: 300, DominantColors: json.RawMessage(`[{"hex":"#112233","fraction":0.6}]`)}
	image.Embedding[0] = 1
	lookup := func(cid string) string {
		id, _, _, _, _, err := s.GetViIDAndQualityByCID(ctx, cid)
		if err != nil || id == nil {
			t.Fatalf("identity for %s: %v", cid, err)
		}
		return *id
	}
	assign := func(cid string, hash pdqFingerprint) string {
		source := seed(cid)
		if err := s.assignPDQ(ctx, source, cid, &image, hash); err != nil {
			t.Fatal(err)
		}
		return lookup(cid)
	}
	first := assign("original", testPDQ(t, 0))
	image.Width, image.Height = 1600, 1600
	if assign("copy", testPDQ(t, 64)) != first {
		t.Fatal("64 bits must match")
	}
	var canonical string
	if err := s.pool.QueryRow(ctx, "SELECT canonical_blob_cid FROM visual_identity WHERE id=$1", first).Scan(&canonical); err != nil || canonical != "copy" {
		t.Fatalf("canonical %s: %v", canonical, err)
	}
	other := assign("other", testPDQ(t, 65))
	if other == first {
		t.Fatal("65 bits chained through the promoted copy")
	}
	if assign("nearer", testPDQ(t, 63)) != other {
		t.Fatal("did not choose closest active anchor")
	}
	if _, err := s.pool.Exec(ctx, "UPDATE visual_identity SET canonical_save_uri=NULL WHERE id=$1", other); err != nil {
		t.Fatal(err)
	}
	if assign("fallback", testPDQ(t, 63)) != first {
		t.Fatal("retired anchor hid a live match")
	}
	if err := s.DeleteSave(ctx, "at://"+did+"/is.currents.feed.save/copy"); err != nil {
		t.Fatal(err)
	}
	if assign("retry", testPDQ(t, 1)) != first {
		t.Fatal("reference changed on deletion")
	}
	flat := testPDQ(t, 0)
	flat.quality = 0
	if assign("flat1", flat) == assign("flat2", flat) {
		t.Fatal("featureless files collapsed")
	}

	bad := image
	bad.DominantColors = json.RawMessage(`[{"hex":"invalid"}]`)
	late := seed("late")
	if err := s.assignPDQ(ctx, late, "late", &bad, testPDQ(t, 256)); err == nil {
		t.Fatal("bad palette accepted")
	}
	var count int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM visual_identity WHERE canonical_blob_cid='late'").Scan(&count); err != nil || count != 0 {
		t.Fatal("partial identity persisted", err)
	}
	if err := s.DeleteSave(ctx, late.URI); err != nil {
		t.Fatal(err)
	}
	if err := s.assignPDQ(ctx, late, "late", &image, testPDQ(t, 256)); err != nil {
		t.Fatal(err)
	}

	errs := make(chan error, 3)
	hash := testPDQ(t, 250)
	for _, cid := range []string{"parallel1", "parallel2", "parallel3"} {
		source := seed(cid)
		go func() { errs <- s.assignPDQ(ctx, source, cid, &image, hash) }()
	}
	for range 3 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	id := lookup("parallel1")
	if id == first || id != lookup("parallel2") || id != lookup("parallel3") {
		t.Fatal("concurrent copies split")
	}
	if err := s.assignPDQ(ctx, BlobSourceCandidate{}, "parallel1", &image, hash); err != nil {
		t.Fatal(err)
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM visual_identity_pdq WHERE visual_identity_id=$1`, id).Scan(&count); err != nil || count != 3 {
		t.Fatal("retry changed fingerprints", err, count)
	}
}

func TestPDQCaptureBeforeCutover(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.pool.Exec(ctx, pdqSchema+imageSchema+`TRUNCATE image_color,image_features`); err != nil {
		t.Fatal(err)
	}
	s.imageWrite = true
	t.Cleanup(func() { s.imageWrite = false })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"hash":"%s","quality":100}`, strings.Repeat("cd", 32))
	}))
	defer server.Close()
	h := &TapHandler{Store: s, PDQURL: server.URL, PDQCaptureOnly: true}
	const did = "did:plc:capture"
	add := func(blob string, axis int) string {
		src := BlobSourceCandidate{URI: "at://" + did + "/is.currents.feed.save/" + blob, AuthorDID: did}
		seedImageSave(t, s, src.URI, did, "", blob, 1, testBase)
		image := ImageEmbedding{Embedding: make([]float32, 768), Width: 100, Height: 100, DominantColors: json.RawMessage(`[{"hex":"#113355","fraction":1}]`)}
		image.Embedding[axis] = 1
		if err := indexImage(ctx, h, src, blob, []byte("test"), &image); err != nil {
			t.Fatal(err)
		}
		var id string
		if err := s.pool.QueryRow(ctx, "SELECT visual_identity_id FROM save WHERE uri=$1", src.URI).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	a := add("a", 0)
	b := add("b", 1)
	if a == b {
		t.Fatal("shadow hashes affected legacy groups")
	}
	var files, anchors int
	if err := s.pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE p.anchor)
 FROM image_features f JOIN image_color c ON c.image_id=f.id JOIN visual_identity_pdq p USING(blob_cid)`).Scan(&files, &anchors); err != nil || files != 2 || anchors != 0 {
		t.Fatal(files, anchors, err)
	}
	h.PDQURL = server.URL + "/missing"
	server.Close()
	if add("c", 1) != b {
		t.Fatal("capture failure changed assignment")
	}
}
