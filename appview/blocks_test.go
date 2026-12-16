package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bluesky-social/indigo/atproto/atcrypto"
	"github.com/bluesky-social/indigo/atproto/auth/oauth"
	"github.com/bluesky-social/indigo/atproto/syntax"
	"github.com/gorilla/sessions"
)

func TestAccountBlocks(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	const a, b, c = "did:plc:alice", "did:plc:bob", "did:plc:casey"
	for _, did := range []string{a, b, c} {
		if err := store.CreateUser(ctx, UserRecord{DID: did, Handle: did[8:] + ".test", CreatedAt: testBase}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.UpsertFollow(ctx, "at://"+b+"/"+followNSID+"/1", b, a); err != nil {
		t.Fatal(err)
	}
	seedCollection(t, store, "at://"+b+"/"+collectionNSID+"/one", b, "Garden", "", testBase)
	emb := make([]float32, 768)
	emb[0] = 1
	vi, err := store.CreateVI(ctx, b, "shared", emb, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, did := range []string{b, c} {
		uri := "at://" + did + "/" + saveNSID + "/one"
		if err := store.UpsertSave(ctx, UpsertSaveParams{URI: uri, AuthorDID: did, PdsBlobCID: "shared", ContentNSID: "is.currents.content.image", CreatedAt: &testBase, VisualIdentityID: &vi}); err != nil {
			t.Fatal(err)
		}
		if did == b {
			if err := store.SetVICanonicalSave(ctx, vi, uri); err != nil {
				t.Fatal(err)
			}
		}
	}
	const key = "3m5gfkqcg6422"
	const uri = "at://" + a + "/" + blockNSID + "/" + key
	writes := 0
	pds := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Repo, Collection, Rkey string
			Record                 struct{ Subject string }
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Repo != a || body.Collection != blockNSID {
			t.Error("wrong repo write")
			w.WriteHeader(400)
			return
		}
		if r.URL.Path == "/xrpc/com.atproto.repo.createRecord" && body.Record.Subject == b {
			writes++
			json.NewEncoder(w).Encode(map[string]string{"uri": uri, "cid": "test"})
			return
		}
		if r.URL.Path == "/xrpc/com.atproto.repo.deleteRecord" && body.Rkey == key {
			w.Write([]byte("{}"))
			return
		}
		t.Error(r.URL.Path)
		w.WriteHeader(400)
	}))
	defer pds.Close()
	stubBlobTransport(t, http.DefaultTransport)
	k, err := atcrypto.GeneratePrivateKeyP256()
	if err != nil {
		t.Fatal(err)
	}
	mem := oauth.NewMemStore()
	for _, did := range []string{a, b} {
		if err := mem.SaveSession(ctx, oauth.ClientSessionData{AccountDID: syntax.DID(did), SessionID: "test", HostURL: pds.URL, AccessToken: "fixture", DPoPPrivateKeyMultibase: k.Multibase()}); err != nil {
			t.Fatal(err)
		}
	}
	config := oauth.NewPublicConfig("https://currents.test/oauth-client-metadata.json", "https://currents.test/oauth/callback", []string{"atproto"})
	srv := &Server{Store: store, CookieStore: sessions.NewCookieStore([]byte("test-secret")), OAuth: oauth.NewClientApp(&config, mem)}
	call := func(did string, handler http.HandlerFunc, path, body string, status int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		if path == "/api/block/"+key {
			method = "DELETE"
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.SetPathValue("rkey", key)
		if did != "" {
			token, err := srv.encodeSessionToken(did, "test", "test.example")
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res := httptest.NewRecorder()
		handler(res, req)
		if res.Code != status {
			t.Fatalf("%s %d: %s", path, res.Code, res.Body.String())
		}
		return res.Body.String()
	}
	call("", srv.GetBlocks, "/", "", 401)
	call(a, srv.CreateBlock, "/api/block", `{"subject":"did:plc:alice"}`, 400)
	for range 2 {
		call(a, srv.CreateBlock, "/api/block", `{"subject":"did:plc:bob"}`, 200)
	}
	if writes != 1 {
		t.Fatal(writes)
	}
	if !strings.Contains(call(a, srv.GetBlocks, "/", "", 200), uri) {
		t.Fatal("missing block")
	}
	if !strings.Contains(call(b, srv.XRPCGetActorProfile, "/?actor="+a, "", 200), "blockedBy") {
		t.Fatal("missing reverse block")
	}
	call(b, srv.CreateFollow, "/", `{"subject":"did:plc:alice"}`, 403)
	call(a, srv.CreateResave, "/", `{"saveUri":"at://did:plc:bob/is.currents.feed.save/one"}`, 403)
	call(a, srv.CreateFavourite, "/", `{"subjectUri":"at://did:plc:bob/is.currents.feed.collection/one","subjectCid":"test"}`, 403)
	if rows, err := store.ListFollowerNotifications(ctx, a, 10, 0); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if rows, err := store.SearchActors(ctx, "alice", 10, 0, b); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if rows, err := store.SearchCollections(ctx, "Garden", a, 10, 0); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if rows, err := store.GetGlobalFeedSaves(ctx, a, false, 10, 0); err != nil || len(rows) != 1 || rows[0].AuthorDID != c {
		t.Fatal(rows, err)
	}
	if rows, err := store.GetSavesByURIs(ctx, []string{"at://" + b + "/" + saveNSID + "/one"}, a); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if rows, err := store.SearchSavesByEmbedding(ctx, emb, a, false, 10, 0); err != nil || len(rows) != 1 || rows[0].AuthorDID != c {
		t.Fatal(rows, err)
	}
	snapshot, _, err := store.RefreshGlobalFeed(ctx, testBase)
	if err != nil {
		t.Fatal(err)
	}
	if page, err := store.GetGlobalFeedPage(ctx, a, false, snapshot, 0, 10); err != nil || len(page.Rows) != 1 || page.Rows[0].AuthorDID != c {
		t.Fatal(page, err)
	}
	if rows, err := store.GetFollowers(ctx, a, 10, 0, a); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if n, err := store.CountFollowersSince(ctx, a, testBase); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	call(a, srv.XRPCCreateReport, "/", `{"subject":{"$type":"com.atproto.admin.defs#repoRef","did":"did:plc:bob"},"reasonType":"com.atproto.moderation.defs#reasonOther","reason":"abuse"}`, 200)
	if rows, err := store.ListPendingReviewItems(ctx, "report", "account", "", 10, 0); err != nil || len(rows) != 1 || rows[0].SubjectURI != b {
		t.Fatal(rows, err)
	}
	handler := &TapHandler{Store: store}
	event := &TapRecordEvent{DID: b, Collection: blockNSID, Action: "create", Rkey: key, Record: json.RawMessage(`{"subject":"did:plc:alice"}`)}
	if err := handleTapRecord(ctx, handler, event); err != nil {
		t.Fatal(err)
	}
	call(a, srv.DeleteBlock, "/api/block/"+key, "", 204)
	if uri, by, err := store.blockState(ctx, a, b); err != nil || uri != "" || !by {
		t.Fatal(uri, by, err)
	}
	event.Action = "delete"
	if err := handleTapRecord(ctx, handler, event); err != nil {
		t.Fatal(err)
	}
	if rows, err := store.ListFollowerNotifications(ctx, a, 10, 0); err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
}
