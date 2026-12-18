package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	polargo "github.com/polarsource/polar-go"
)

func TestAccountBilling(t *testing.T) {
	ctx := context.Background()
	m := newTestStore(t)
	const did = "did:plc:billingtest"
	var calls int
	canceled := map[string]bool{}
	plans := []map[string]any{}
	for id, status := range map[string]string{"monthly": "active", "ending": "active", "trial": "trialing", "late": "past_due", "other": "active", "ended": "canceled"} {
		product := "supporter"
		if id == "other" {
			product = "another"
		}
		plans = append(plans, map[string]any{"id": id, "product_id": product, "status": status, "cancel_at_period_end": id == "ending", "customer": map[string]string{"external_id": did}})
	}
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "GET" && strings.TrimRight(r.URL.Path, "/") == "/v1/subscriptions" {
			if r.URL.Query().Get("external_customer_id") == "" {
				t.Errorf("wrong customer %s", r.URL)
			}
			json.NewEncoder(w).Encode(map[string]any{"items": plans, "pagination": map[string]int{"max_page": 1, "total_count": len(plans)}})
			return
		}
		if r.Method != "DELETE" || !strings.HasPrefix(r.URL.Path, "/v1/subscriptions/") {
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(400)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/v1/subscriptions/")
		calls++
		if calls == 2 {
			w.WriteHeader(503)
			w.Write([]byte(`{"error":"unavailable"}`))
			return
		}
		if canceled[id] || id == "ended" || id == "other" {
			t.Errorf("unexpected revoke %s", id)
		}
		for _, plan := range plans {
			if plan["id"] == id {
				plan["status"] = "canceled"
				canceled[id] = true
				json.NewEncoder(w).Encode(plan)
				return
			}
		}
		w.WriteHeader(404)
	}))
	defer mock.Close()
	s := &Server{Store: m, Polar: polargo.New(polargo.WithServerURL(mock.URL), polargo.WithSecurity("test"), polargo.WithClient(mock.Client())), SupporterProducts: []string{"supporter"}, AllowPolarRevocation: true}
	if err := s.endSupporterForDeletion(ctx, did, false); !errors.Is(err, errConfirmCancellation) || calls != 0 {
		t.Fatal(err, calls)
	}
	if err := s.endSupporterForDeletion(ctx, "did:plc:different", true); err == nil || calls != 0 {
		t.Fatal("customer mismatch must fail before cancellation")
	}
	if err := s.endSupporterForDeletion(ctx, did, true); err != nil || len(canceled) != 4 || calls != 5 {
		t.Fatal(err, canceled, calls)
	}
	if err := s.endSupporterForDeletion(ctx, did, true); err != nil || calls != 5 {
		t.Fatal("repeat request", err, calls)
	}
}
func TestDeletedBillingCannotResurface(t *testing.T) {
	m := newTestStore(t)
	ctx := context.Background()
	const did = "did:plc:billingremoved"
	sub := PolarSubscription{SubscriptionID: "test-old", DID: did, ProductID: "supporter", Status: "active", CreatedAt: time.Now().Add(-time.Hour)}
	upsert := func(want bool) {
		t.Helper()
		if err := m.UpsertPolarSubscription(ctx, sub); err != nil {
			t.Fatal(err)
		}
		if got, err := m.HasSupporterSubscription(ctx, did); err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	upsert(true)
	s := &Server{Store: m}
	if err := s.endSupporterForDeletion(ctx, did, true); err == nil {
		t.Fatal("deletion allowed with no billing configuration")
	}
	if err := m.OptOutJetstreamRepo(ctx, did); err != nil {
		t.Fatal(err)
	}
	upsert(true) // Deactivation retains billing.
	if err := m.DeleteUserData(ctx, did, ""); err != nil {
		t.Fatal(err)
	}
	upsert(false)
	if err := m.EnableJetstreamRepo(ctx, did); err != nil {
		t.Fatal(err)
	}
	upsert(false)
	sub.CreatedAt = time.Now().Add(time.Hour)
	sub.SubscriptionID = "new-plan"
	upsert(true)
}
