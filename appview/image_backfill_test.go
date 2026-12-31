package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestWaitForInference(t *testing.T) {
	for _, tt := range []struct {
		name         string
		text, images int
	}{
		{"idle", 0, 0},
		{"search pending", 1, 0},
		{"upload pending", 0, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			checked := make(chan struct{}, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"status":"ok","queues":{"text":{"pending":%d},"image":{"pending":%d}}}`, tt.text, tt.images)
				checked <- struct{}{}
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			client := NewInferenceClient(server.URL)
			if tt.text+tt.images == 0 {
				if err := waitForInference(ctx, client, time.Time{}); err != nil {
					t.Fatal(err)
				}
				return
			}
			done := make(chan error, 1)
			go func() { done <- waitForInference(ctx, client, time.Time{}) }()
			select {
			case <-checked:
			case <-ctx.Done():
				t.Fatal("missing health probe")
			}
			select {
			case err := <-done:
				t.Fatalf("did not yield to pending work: %v", err)
			case <-time.After(100 * time.Millisecond):
			}
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatalf("expected cancellation: %v", err)
			}
		})
	}
}
