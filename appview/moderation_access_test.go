package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/sessions"
)

func TestWebsiteModerationPreferences(t *testing.T) {
	store := newTestStore(t)
	const origin = "https://dev.currents.is"
	const did = "did:plc:moderationtest"
	srv := &Server{Store: store, FrontendURL: origin, CookieStore: sessions.NewCookieStore([]byte("test-secret"))}
	token, err := srv.encodeSessionToken(did, "test", "test.example")
	if err != nil {
		t.Fatal(err)
	}
	request := func(body, source string, status int) ModerationPrefs {
		t.Helper()
		method := "PUT"
		if body == "" {
			method = "GET"
		}
		req := httptest.NewRequest(method, "/", strings.NewReader(body))
		if source == "mobile" {
			req.Header.Set("Authorization", "Bearer "+token)
		} else {
			req.AddCookie(&http.Cookie{Name: "currents-session", Value: token})
			req.Header.Set("Origin", source)
		}
		res := httptest.NewRecorder()
		if method == "GET" {
			srv.APIGetModerationPrefs(res, req)
		} else {
			srv.APIPutModerationPrefs(res, req)
		}
		if res.Code != status {
			t.Fatalf("expected %d, received %d: %s", status, res.Code, res.Body.String())
		}
		var prefs ModerationPrefs
		if status == 200 {
			if err := json.Unmarshal(res.Body.Bytes(), &prefs); err != nil {
				t.Fatal(err)
			}
		}
		return prefs
	}
	check := func(porn, graphic, ai string) {
		t.Helper()
		p := request("", "mobile", 200)
		if p.Porn != porn || p.GraphicMedia != graphic || p.Sexual != "hide" || p.Nudity != "hide" || p.AIGenerated != ai {
			t.Fatalf("unexpected mobile prefs: %+v", p)
		}
	}
	check("hide", "hide", "show")
	request(`{"aiGenerated":"hide"}`, "mobile", 204)
	check("hide", "hide", "hide")
	const choices = `{"porn":"show","sexual":"hide","nudity":"hide","graphicMedia":"blur","aiGenerated":"show"}`
	request(choices, "mobile", 403)
	request(choices, "https://other.example", 403)
	check("hide", "hide", "hide")
	request(choices, origin, 204)
	check("show", "blur", "show")
	request(`{"aiGenerated":"hide"}`, "mobile", 204)
	check("show", "blur", "hide")
}

func TestSuspectedCategories(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	cids := []string{"nsfw", "violence", "ai-generated", "unknown"}
	for _, cid := range cids {
		if err := store.SetHarmState(ctx, cid, "suspected", "auto", ""); err != nil {
			t.Fatal(err)
		}
		if cid != "unknown" {
			if _, err := store.UpsertReviewItem(ctx, ReviewItemRow{BlobCID: cid, SubjectURI: "at://did:plc:test/is.currents.feed.save/" + cid, Source: "ai", Category: cid}); err != nil {
				t.Fatal(err)
			}
		}
	}
	got, err := store.suspectedCategories(ctx, cids)
	if err != nil {
		t.Fatal(err)
	}
	for _, cid := range cids {
		if len(got[cid]) != 1 || got[cid][0] != cid {
			t.Errorf("%s: got %v", cid, got[cid])
		}
	}
}
