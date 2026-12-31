package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func testTextClient(t *testing.T, handler http.HandlerFunc) *InferenceClient {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return NewInferenceClient(server.URL)
}

func sendTestVector(w http.ResponseWriter, n float32) {
	var v [768]float32
	v[0] = n
	json.NewEncoder(w).Encode(map[string]any{"embedding": v})
}

func TestTextCacheScopeAndLifetime(t *testing.T) {
	var requests atomic.Int64
	c := testTextClient(t, func(w http.ResponseWriter, r *http.Request) {
		sendTestVector(w, float32(requests.Add(1)))
	})
	check := func(text, viewer string, want float32) {
		t.Helper()
		v, err := c.EmbedText(t.Context(), text, viewer)
		if err != nil || len(v) != 768 || v[0] != want {
			t.Fatalf("want vector %v, got %v, calls %d", want, err, requests.Load())
		}
		v[0] = -1 // A caller cannot mutate the shared value.
	}
	check("alberi", "alice", 1)
	check("alberi", "alice", 1)
	check("alberi", "bob", 2)
	check("alberi", "", 3)
	check("Alberi", "", 4)
	check("alberi", "", 3)
	cache := c.texts.Load().entries
	key, entry, _ := cache.GetOldest()
	entry.expires = time.Now().Add(-time.Second)
	cache.Add(key, entry)
	check("alberi", "alice", 5)
	if c.textRequests.Load() != 7 || c.textHits.Load() != 2 || c.textCalls.Load() != 5 {
		t.Fatal("incorrect cache counters")
	}
	for i := range textEmbeddingLimit {
		var k [32]byte
		k[0], k[1] = byte(i), byte(i>>8)
		cache.Add(k, entry)
	}
	if cache.Len() != textEmbeddingLimit || cache.Contains(key) {
		t.Fatal("cache should evict the oldest entries")
	}
}

func TestTextCacheRetriesAfterFailure(t *testing.T) {
	var n atomic.Int64
	c := testTextClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch n.Add(1) {
		case 1:
			http.Error(w, "busy", http.StatusServiceUnavailable)
		case 2:
			fmt.Fprint(w, "invalid JSON")
		case 3:
			fmt.Fprint(w, `{"embedding":[1]}`)
		case 4:
			sendTestVector(w, 0)
		default:
			sendTestVector(w, 1)
		}
	})
	for i := range 6 {
		_, err := c.EmbedText(t.Context(), "alberi", "")
		if (i < 4) != (err != nil) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if n.Load() != 5 {
		t.Fatalf("expected 5 inference calls, got %d", n.Load())
	}
}

func TestTextCacheSharedFlight(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var n atomic.Int64
	c := testTextClient(t, func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 1 {
			close(started)
		}
		<-release
		sendTestVector(w, 1)
	})
	ctx, cancel := context.WithCancel(t.Context())
	exited := make(chan error, 1)
	go func() { _, err := c.EmbedText(ctx, "alberi", ""); exited <- err }()
	<-started
	done := make(chan bool, 12)
	for range 12 {
		go func() {
			v, err := c.EmbedText(t.Context(), "alberi", "")
			done <- err == nil && len(v) == 768 && v[0] == 1
		}()
	}
	cancel()
	if !errors.Is(<-exited, context.Canceled) {
		t.Error("expected cancellation")
	}
	close(release)
	for range 12 {
		if !<-done {
			t.Fatal("failed waiter")
		}
	}
	if n.Load() != 1 {
		t.Fatalf("calls=%d", n.Load())
	}
}

func TestTextCacheModelChange(t *testing.T) {
	var version atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	c := testTextClient(t, func(w http.ResponseWriter, r *http.Request) {
		v := version.Load()
		if r.URL.Path == "/health" {
			fmt.Fprintf(w, `{"model":"test-%d"}`, v)
			return
		}
		if v == 1 {
			close(started)
			<-release
		}
		sendTestVector(w, float32(v))
	})
	version.Store(1)
	c.checkTextModel(t.Context())
	old := make(chan error, 1)
	go func() { _, err := c.EmbedText(t.Context(), "alberi", ""); old <- err }()
	<-started
	version.Store(2)
	c.checkTextModel(t.Context())
	fresh, err := c.EmbedText(t.Context(), "alberi", "")
	close(release)
	if <-old != nil || err != nil || fresh[0] != 2 {
		t.Fatal("new model reused a pending old request")
	}
	c.checkTextModel(t.Context())
	v, err := c.EmbedText(t.Context(), "alberi", "")
	if err != nil || v[0] != 2 || c.textCalls.Load() != 2 {
		t.Fatal("old result replaced new model cache")
	}
}
