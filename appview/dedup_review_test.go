package main

import (
	"context"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gorilla/sessions"
)

func TestDedupReview(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	schema, err := os.ReadFile("../experiments/dedup-review.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, string(schema)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `
		INSERT INTO admin(did) VALUES ('did:plc:judge'), ('did:plc:other');
		INSERT INTO dedup_review_pair VALUES (DEFAULT,'did:plc:left','a','did:plc:right','b',true,1,2,3,4,99,true,false,true,DEFAULT,DEFAULT)
	`); err != nil {
		t.Fatal(err)
	}
	seedImageSave(t, store, "at://did:plc:left/is.currents.feed.save/a", "did:plc:left", "", "a", 1, testBase)
	seedImageSave(t, store, "at://did:plc:right/is.currents.feed.save/b", "did:plc:right", "", "b", 1, testBase)
	srv := Server{Store: store, CookieStore: sessions.NewCookieStore([]byte("test-only"))}
	request := func(user, verdict string, want int) string {
		t.Helper()
		handler := srv.dedupReviewPairs
		method := "GET"
		if verdict != "" {
			method, handler = "PUT", srv.dedupReviewVote
		}
		req := httptest.NewRequest(method, "/", strings.NewReader(`{"verdict":"`+verdict+`"}`))
		req.SetPathValue("id", "1")
		if user != "" {
			token, err := srv.encodeSessionToken("did:plc:"+user, "test", "example.test")
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		srv.requireAdmin(handler)(w, req)
		if w.Code != want {
			t.Fatalf("%s: got %d, want %d: %s", method, w.Code, want, w.Body)
		}
		return w.Body.String()
	}
	request("", "", 401)
	request("unauthorized", "same", 403)
	request("judge", "invalid", 400)
	request("judge", "same", 204)
	request("judge", "different", 204)
	if got := request("judge", "", 200); !strings.Contains(got, `"verdict":"different"`) || !strings.Contains(got, `"batch":1`) || strings.Contains(got, "linked") || strings.Contains(got, "sample_group") {
		t.Fatal(got)
	}
	if got := request("other", "", 200); !strings.Contains(got, `"verdict":""`) {
		t.Fatal(got)
	}
}
