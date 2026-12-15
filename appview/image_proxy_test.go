package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

func TestImageProxyThrottle(t *testing.T) {
	store := newTestStore(t)
	const did = "did:plc:throttle"
	if _, err := store.pool.Exec(t.Context(), `INSERT INTO "user" (did,created_at,pds_endpoint) VALUES ($1,now(),'https://limited.example')`, did); err != nil {
		t.Fatal(err)
	}
	defer blobCooldowns.Delete("limited.example")
	var calls atomic.Int32
	stubBlobTransport(t, blobRoundTripper(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"120"}}, Body: http.NoBody}, nil
	}))
	// No directory: falling back to DID resolution would panic.
	s := &Server{Store: store}
	for _, cid := range []string{"one", "two"} {
		req := httptest.NewRequest("GET", "/", nil)
		req.SetPathValue("did", did)
		req.SetPathValue("cid", cid)
		w := httptest.NewRecorder()
		s.ImageProxy(w, req)
		if w.Code != 503 || w.Header().Get("Retry-After") != "120" || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%d %v", w.Code, w.Header())
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("got %d upstream calls", calls.Load())
	}
}

func TestBlobBackoff(t *testing.T) {
	const host = "backoff.example"
	defer blobCooldowns.Delete(host)
	until := time.Now().UTC().Truncate(time.Second).Add(time.Minute)
	blobBackoff(host, until.Format(http.TimeFormat))
	if !blobBackoff(host, "1").Equal(until) {
		t.Fatal("shortened existing cooldown")
	}
	if allowBlob(t.Context(), "other.example") != nil {
		t.Fatal("unrelated host blocked")
	}
}

func TestImageCache(t *testing.T) {
	var c imageCache
	key := imageKey{"did", "cid"}
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	load := func(ctx context.Context) ([]byte, string, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return testBlobPNG, "image/png", ctx.Err()
	}
	ctx, cancel := context.WithCancel(t.Context())
	go func() { <-started; cancel() }()
	if _, err := c.get(ctx, key, load); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(release)
	for range 2 {
		if img, err := c.get(t.Context(), key, load); err != nil || img.mime != "image/png" {
			t.Fatal(err)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("duplicate download")
	}
	key.did = "other"
	_, err := c.get(t.Context(), key, func(context.Context) ([]byte, string, error) { return nil, "", errInvalidImage })
	if err == nil {
		t.Fatal("shared across owners")
	}
	if _, err := c.get(t.Context(), key, load); err != nil {
		t.Fatal("cached error")
	}
}

func TestImageCacheEviction(t *testing.T) {
	var c imageCache
	load := func(context.Context) ([]byte, string, error) { return testBlobPNG, "image/png", nil }
	for i := range 2049 {
		if _, err := c.get(t.Context(), imageKey{"did", strconv.Itoa(i)}, load); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.items) != 2048 || c.items[imageKey{"did", "0"}] != nil || c.bytes != 2048*cap(testBlobPNG) {
		t.Fatal("cache exceeded entry bound or retained oldest image")
	}
}

func TestEuroskyBlobBudget(t *testing.T) {
	original := euroskyBlobs
	defer func() { euroskyBlobs = original }()
	euroskyBlobs = rate.NewLimiter(0, 1)
	if err := allowBlob(t.Context(), "eurosky.social"); err != nil {
		t.Fatal(err)
	}
	if err := allowBlob(t.Context(), "eurosky.social"); err == nil {
		t.Fatal("exhausted budget allowed a second request")
	}
	if err := allowBlob(t.Context(), "other.example"); err != nil {
		t.Fatal(err)
	}
}
