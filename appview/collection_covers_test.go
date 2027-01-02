package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/gorilla/sessions"
)

func TestCoverURIs(t *testing.T) {
	valid := strongRef{URI: saveTestURI("one"), CID: originTestCID}
	refs := []strongRef{valid, {URI: collectionTestURI("one"), CID: originTestCID}, {URI: "at://did:plc:other/" + saveNSID + "/one", CID: originTestCID}, {URI: saveTestURI("two")}}
	if got := coverURIs(repairTestDID, refs); !slices.Equal(got, []string{valid.URI}) {
		t.Fatalf("cover saves = %v", got)
	}
	if got := coverURIs(repairTestDID, append(refs, valid)); len(got) != 0 {
		t.Fatalf("oversized cover = %v", got)
	}
}

func TestCollectionCovers(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	server := Server{Store: s, CookieStore: sessions.NewCookieStore([]byte("test"))}
	root, section := collectionTestURI("root"), collectionTestURI("section")
	a, b := saveTestURI("a"), saveTestURI("b")
	ingest := func(refs ...strongRef) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"name": "Root", "coverSaves": refs})
		if err := handleTapRecord(ctx, &TapHandler{Store: s}, &TapRecordEvent{DID: repairTestDID, Collection: collectionNSID, Rkey: "root", CID: "root-cid", Record: raw}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(custom, single bool, blobs ...string) {
		t.Helper()
		row, err := s.GetCollectionByURI(ctx, root, "")
		if err != nil || row == nil {
			t.Fatalf("read collection: %v", err)
		}
		view := server.collectionPreviews(ctx, []CollectionRow{*row}, single)[root]
		if view.CustomCover != custom || len(view.Previews) != len(blobs) {
			t.Fatalf("cover = %+v, want custom %t, %v", view, custom, blobs)
		}
		missing := len(row.CoverSaves)
		if custom {
			missing -= len(blobs)
		}
		if !single && view.UnavailableCoverCount != missing {
			t.Fatalf("unavailable cover count: %+v", view)
		}
		for i, blob := range blobs {
			if custom && (view.Previews[i].BlobCID != blob || view.Previews[i].SaveURI == "") {
				t.Fatalf("missing cover metadata: %+v", view)
			}
			if !custom && (view.Previews[i].SaveURI != "" || view.Previews[i].BlobCID != "") {
				t.Fatalf("automatic image marked as a pick: %+v", view)
			}
			if view.Previews[i].URL != "/img/"+repairTestDID+"/"+blob {
				t.Fatalf("wrong preview order: %+v", view)
			}
		}
	}
	ingest(strongRef{URI: b, CID: originTestCID}, strongRef{URI: a, CID: originTestCID})
	seedCollection(t, s, section, repairTestDID, "Section", root, testBase)
	seedImageSave(t, s, saveTestURI("auto"), repairTestDID, root, "auto", 1, testBase)
	check(false, false, "auto")
	seedImageSave(t, s, a, repairTestDID, root, "first", .6, testBase)
	seedImageSave(t, s, b, repairTestDID, section, "second", .3, testBase)
	check(true, false, "second", "first")
	check(true, true, "second")
	for autocomplete, count := range map[bool]int{true: 1, false: 2} {
		req := httptest.NewRequest("GET", fmt.Sprintf("/?q=Root&autocomplete=%t", autocomplete), nil)
		w := httptest.NewRecorder()
		server.XRPCSearchCollections(w, req)
		var body struct {
			Collections []collectionPreview `json:"collections"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body.Collections) != 1 || !body.Collections[0].CustomCover || len(body.Collections[0].Previews) != count || body.Collections[0].Previews[0].URL != "/img/"+repairTestDID+"/second" {
			t.Fatalf("search autocomplete=%t: %s", autocomplete, w.Body.String())
		}
	}
	if err := s.DeleteSave(ctx, b); err != nil {
		t.Fatal(err)
	}
	check(true, false, "first")
	seedImageSave(t, s, b, repairTestDID, section, "second", .3, testBase)
	ingest()
	check(false, false, "auto", "first", "second")
	ingest(strongRef{URI: b, CID: originTestCID}, strongRef{URI: a, CID: originTestCID})
	seedImageSave(t, s, a, repairTestDID, section, "first", .6, testBase)
	check(true, false, "second", "first")
	if err := s.SetHarmState(ctx, "second", HarmStateBlocked, "auto", ""); err != nil {
		t.Fatal(err)
	}
	check(true, false, "first")
	seedImageSave(t, s, a, repairTestDID, "", "first", .6, testBase)
	check(false, false, "auto")
}

func TestCoverRefs(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	root, section := collectionTestURI("root"), collectionTestURI("section")
	a, b := saveTestURI("a"), saveTestURI("b")
	seedCollection(t, s, root, repairTestDID, "Root", "", testBase)
	seedCollection(t, s, section, repairTestDID, "Section", root, testBase)
	seedImageSave(t, s, a, repairTestDID, root, "first", .6, testBase)
	seedImageSave(t, s, b, repairTestDID, section, "second", .3, testBase)
	image := func(uri, source, blob string) repositoryRecord {
		return testRepositoryRecord(uri, fmt.Sprintf(`{"collection":{"uri":%q},"content":{"$type":"is.currents.content.image","image":{"ref":{"$link":%q}}}}`, source, blob))
	}
	pds, client := newMaintenancePDS(t, image(a, root, "first"), image(b, section, "second"), testRepositoryRecord(section, fmt.Sprintf(`{"parent":{"uri":%q}}`, root)))
	refs, err := s.coverRefs(ctx, client, repairTestDID, root, []string{b, a})
	if err != nil || !slices.Equal(refs, []strongRef{{URI: b, CID: "cid-b"}, {URI: a, CID: "cid-a"}}) {
		t.Fatalf("strong refs = %+v, %v", refs, err)
	}
	duplicate := saveTestURI("copy")
	seedImageSave(t, s, duplicate, repairTestDID, section, "first", .6, testBase)
	for _, picks := range [][]string{{a, duplicate}, {a, a}, {a, b, a, b, a}, {saveTestURI("missing")}, {"at://did:plc:other/" + saveNSID + "/one"}} {
		if _, err := s.coverRefs(ctx, client, repairTestDID, root, picks); !errors.Is(err, errCoverUnavailable) {
			t.Fatalf("accepted %v: %v", picks, err)
		}
	}
	if _, err := s.coverRefs(ctx, client, repairTestDID, section, []string{a}); !errors.Is(err, errCoverUnavailable) {
		t.Fatalf("section accepted parent save: %v", err)
	}
	pds.records[section] = testRepositoryRecord(section, "{}")
	if _, err := s.coverRefs(ctx, client, repairTestDID, root, []string{b}); !errors.Is(err, errCoverUnavailable) {
		t.Fatalf("accepted moved section: %v", err)
	}
}
