package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bluesky-social/indigo/atproto/atclient"
	"github.com/bluesky-social/indigo/atproto/atcrypto"
	"github.com/bluesky-social/indigo/atproto/auth/oauth"
	"github.com/gorilla/sessions"
)

func TestAccountRemovalLifecycle(t *testing.T) {
	ctx := context.Background()
	const did = deletedAccountDID
	for _, permanent := range []bool{false, true} {
		t.Run(fmt.Sprint(permanent), func(t *testing.T) {
			m := newTestStore(t)
			pds := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"records":[]}`)
			}))
			defer pds.Close()
			if err := m.CreateUser(ctx, UserRecord{DID: did, Handle: "tester.example", CreatedAt: testBase}); err != nil {
				t.Fatal(err)
			}
			prefs := defaultModerationPrefs
			prefs.Nudity = "show"
			if err := m.SetModerationPrefs(ctx, did, prefs); err != nil {
				t.Fatal(err)
			}
			key, err := atcrypto.GeneratePrivateKeyP256()
			if err != nil {
				t.Fatal(err)
			}
			login := func(sid string) {
				if err := m.SaveSession(ctx, oauth.ClientSessionData{AccountDID: did, SessionID: sid, HostURL: pds.URL, AccessToken: "fixture", DPoPPrivateKeyMultibase: key.Multibase()}); err != nil {
					t.Fatal(err)
				}
			}
			login("test")
			client := &oauth.ClientApp{Client: pds.Client(), Store: m, Config: &oauth.ClientConfig{}}
			srv := &Server{Store: m, OAuth: client, IngestSource: "jetstream", CookieStore: sessions.NewCookieStore([]byte("test-secret")), WipeWorker: &PdsWipeWorker{Store: m, Context: ctx, OAuth: client, wake: make(chan struct{}, 1)}}
			token, err := srv.encodeSessionToken(did, "test", "tester.example")
			if err != nil {
				t.Fatal(err)
			}
			if err := m.UpsertPolarSubscription(ctx, PolarSubscription{DID: did, SubscriptionID: "test", ProductID: "supporter", Status: "active"}); err != nil {
				t.Fatal(err)
			}
			if permanent {
				for _, confirmed := range []bool{false, true} {
					r := httptest.NewRequest("POST", "/", strings.NewReader(fmt.Sprintf(`{"deletePdsData":true,"cancelSupporter":%t}`, confirmed)))
					r.Header.Set("Authorization", "Bearer "+token)
					out := httptest.NewRecorder()
					srv.APIAccountDelete(out, r)
					if (!confirmed && out.Code != 409) || (confirmed && out.Code != 503) {
						t.Fatal(out.Code, out.Body)
					}
					if actor, err := m.GetActorByDID(ctx, did); err != nil || actor == nil {
						t.Fatal("failed billing check removed account", err)
					}
				}
				if err := m.UpsertPolarSubscription(ctx, PolarSubscription{DID: did, SubscriptionID: "test", ProductID: "supporter", Status: "canceled"}); err != nil {
					t.Fatal(err)
				}
			}
			req := httptest.NewRequest("POST", "/", strings.NewReader(`{"deletePdsData":true}`))
			req.Header.Set("Authorization", "Bearer "+token)
			res := httptest.NewRecorder()
			if permanent {
				srv.APIAccountDelete(res, req)
			} else {
				srv.APIAccountDeactivate(res, req)
			}
			if res.Code != 202 && res.Code != 204 {
				t.Fatalf("%d: %s", res.Code, res.Body)
			}
			if actor, err := m.GetActorByDID(ctx, did); err != nil || actor != nil {
				t.Fatal(actor, err)
			}
			if viewer, _, _ := srv.currentSessionDID(req); viewer != nil {
				t.Fatal("old session still usable")
			}
			got, err := m.GetModerationPrefs(ctx, did)
			if err != nil || (got == prefs) == permanent {
				t.Fatal(got, err)
			}
			if !permanent {
				if active, err := m.HasSupporterSubscription(ctx, did); err != nil || !active {
					t.Fatal("deactivation changed billing", err)
				}
				if err := srv.restoreRepositoryTracking(ctx, did); err != nil {
					t.Fatal(err)
				}
				if jobs, err := m.ListPdsWipes(ctx); err != nil || len(jobs) != 0 {
					t.Fatal(jobs, err)
				}
				return
			}
			var result struct{ Receipt string }
			if err := json.Unmarshal(res.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			status := func(want string) {
				t.Helper()
				r := httptest.NewRequest("POST", "/", strings.NewReader(fmt.Sprintf(`{"receipt":%q}`, result.Receipt)))
				w := httptest.NewRecorder()
				srv.APIDeletionStatus(w, r)
				if !strings.Contains(w.Body.String(), want) {
					t.Fatalf("expected %s, got %s", want, w.Body)
				}
			}
			status("pending")
			jobs, err := m.ListPdsWipes(ctx)
			if err != nil || len(jobs) != 1 {
				t.Fatal(jobs, err)
			}
			if err := m.DeleteSession(ctx, did, "test"); err != nil {
				t.Fatal(err)
			}
			srv.WipeWorker.process(jobs[0])
			status("authorization")
			login("new")
			if pending, err := m.resumePendingDeletion(ctx, did, "new"); err != nil || !pending {
				t.Fatal(pending, err)
			}
			srv.WipeWorker.process(jobs[0]) // stale worker cannot complete a renewed job
			status("pending")
			jobs, err = m.ListPdsWipes(ctx)
			if err != nil || len(jobs) != 1 {
				t.Fatal(jobs, err)
			}
			srv.WipeWorker.process(jobs[0])
			status("complete")
			result.Receipt += "invalid"
			status("invalid receipt")
		})
	}
}

func TestWipeCurrentsOnly(t *testing.T) {
	const did = deletedAccountDID
	var attempts int
	deleted := map[string]bool{}
	pds := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/xrpc/com.atproto.repo.listRecords":
			ns := r.URL.Query().Get("collection")
			if !strings.HasPrefix(ns, "is.currents.") || r.URL.Query().Get("repo") != did {
				t.Errorf("unexpected list %s", r.URL)
			}
			if deleted[ns] {
				fmt.Fprint(w, `{"records":[]}`)
				return
			}
			fmt.Fprintf(w, `{"records":[{"uri":"at://%s/%s/item"}]}`, did, ns)
		case "/xrpc/com.atproto.repo.applyWrites":
			var body struct {
				Repo   string
				Writes []struct {
					Type             string `json:"$type"`
					Collection, Rkey string
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Repo != did || len(body.Writes) != 1 {
				t.Error(body, err)
				return
			}
			v := body.Writes[0]
			if v.Type != "com.atproto.repo.applyWrites#delete" || !strings.HasPrefix(v.Collection, "is.currents.") || v.Rkey != "item" {
				t.Error(v)
			}
			attempts++
			if attempts == 2 {
				w.WriteHeader(429)
				fmt.Fprint(w, `{"error":"RateLimitExceeded"}`)
				return
			}
			deleted[v.Collection] = true
			fmt.Fprint(w, "{}")
		default:
			t.Error(r.URL)
		}
	}))
	defer pds.Close()
	c := atclient.NewAPIClient(pds.URL)
	if err := deleteCurrentsRecords(context.Background(), c, did); !isRateLimited(err) {
		t.Fatal(err)
	}
	if err := deleteCurrentsRecords(context.Background(), c, did); err != nil || len(deleted) != 6 {
		t.Fatal(deleted, err)
	}
}
