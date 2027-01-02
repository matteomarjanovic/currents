package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bluesky-social/indigo/atproto/syntax"
	"github.com/gorilla/sessions"
)

func TestSourceVersionAndLabels(t *testing.T) {
	uri, _ := syntax.ParseATURI(originTestURI)
	server := Server{}
	for _, tt := range []struct{ cid, labels, status string }{
		{originTestCID, "[]", "ok"},
		{"updated", "[]", "changed"},
		{originTestCID, `[{"val":"!hide"}]`, "restricted"},
	} {
		t.Run(tt.status, func(t *testing.T) {
			stubURLFetchTransport(t, blobRoundTripper(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host != "public.api.bsky.app" || req.URL.Query().Get("uris") != originTestURI || req.Header.Get("Authorization") != "" {
					t.Fatal(req.URL)
				}
				body := fmt.Sprintf(`{"posts":[{"uri":%q,"cid":%q,"labels":%s,"author":{"did":%q,"handle":"author.test","avatar":"https://untrusted.test/tracker"},"record":{"text":"The old pier"}}]}`, originTestURI, tt.cid, tt.labels, uri.Authority().String())
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			}))
			got := server.resolveSource(t.Context(), uri, originTestCID, "https://untrusted.test/page")
			if got.Status != tt.status || got.Avatar != "" || (got.Text == "The old pier") != (tt.status == "ok") {
				t.Fatalf("unexpected preview: %+v", got)
			}
		})
	}
}

func TestSourceAccessAndPreference(t *testing.T) {
	store := newTestStore(t)
	ctx := t.Context()
	s := Server{Store: store, CookieStore: sessions.NewCookieStore([]byte("test-secret"))}
	const viewer = "did:plc:reader"
	const author = "did:plc:writer"
	const uri = "at://did:plc:writer/com.example.photo/1"
	const save = "at://did:plc:saver/is.currents.feed.save/one"
	if err := store.UpsertSave(ctx, UpsertSaveParams{URI: save, AuthorDID: "did:plc:saver", PdsBlobCID: "photo", ContentNSID: saveContentImageNSID, OriginAtprotoURI: uri, OriginAtprotoCID: originTestCID}); err != nil {
		t.Fatal(err)
	}
	token, err := s.encodeSessionToken(viewer, "test", "reader.test")
	if err != nil {
		t.Fatal(err)
	}
	get := func(want int) {
		req := httptest.NewRequest("GET", "/api/save-source?uri="+save, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		s.APISaveSource(w, req)
		if w.Code != want {
			t.Fatalf("got %d %s, want %d", w.Code, w.Body, want)
		}
	}
	get(200)
	if err := store.indexBlock(ctx, "block", viewer, author); err != nil {
		t.Fatal(err)
	}
	get(403)
	if err := store.SetHarmState(ctx, "photo", HarmStateBlocked, "auto", ""); err != nil {
		t.Fatal(err)
	}
	get(404)
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"postLinkApp":"witchsky.app"}`, 204}, {`{"gifAutoplay":false}`, 204}, {`{"postLinkApp":"arbitrary.test"}`, 400},
	} {
		req := httptest.NewRequest("PUT", "/api/preferences", strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		s.APIPutPreferences(w, req)
		if w.Code != tc.status {
			t.Fatalf("preferences %d %s", w.Code, w.Body)
		}
	}
	prefs, err := store.GetUserPrefs(ctx, viewer)
	if err != nil || prefs.PostLinkApp != "witchsky.app" || prefs.GifAutoplay {
		t.Fatalf("prefs %+v: %v", prefs, err)
	}
}
