package main

import (
	"bytes"
	"io"
	"testing"

	"github.com/bluesky-social/indigo/atproto/atclient"
)

func TestBlobUploadRetryHasIndependentReader(t *testing.T) {
	data := []byte("image bytes")
	api := atclient.NewAPIRequest("POST", "com.atproto.repo.uploadBlob", blobUploadBody(data))
	req, err := api.HTTPRequest(t.Context(), "https://pds.example", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer req.Body.Close()
	if req.GetBody == nil {
		t.Fatal("upload cannot be retried")
	}
	retry, err := req.GetBody()
	if err != nil {
		t.Fatal(err)
	}
	defer retry.Close()

	// Simulate a late HTTP/2 read from the first attempt after the retry starts.
	if _, err := io.CopyN(io.Discard, req.Body, 1); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(retry)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("retry read %q, want %q (err %v)", got, data, err)
	}
}
