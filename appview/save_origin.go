package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	comatproto "github.com/bluesky-social/indigo/api/agnostic"
	"github.com/bluesky-social/indigo/atproto/atclient"
	"github.com/bluesky-social/indigo/atproto/syntax"
	"github.com/ipfs/go-cid"
)

// Accept a complete strong ref rather than resolving the latest record version:
// the CID identifies the version from which the image was actually saved.
func parseOriginAtprotoRef(raw []byte) (*strongRef, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, nil
	}
	var ref strongRef
	if err := json.Unmarshal(raw, &ref); err != nil {
		return nil, fmt.Errorf("originAtprotoRef must be an object containing uri and cid")
	}
	ref.URI = strings.TrimSpace(ref.URI)
	ref.CID = strings.TrimSpace(ref.CID)
	uri, err := syntax.ParseATURI(ref.URI)
	if err != nil || uri.Collection() == "" || uri.RecordKey() == "" {
		return nil, fmt.Errorf("originAtprotoRef.uri must be a complete AT record URI")
	}
	if _, err := syntax.ParseDID(uri.Authority().String()); err != nil {
		return nil, fmt.Errorf("originAtprotoRef.uri must use a DID, not a handle")
	}
	if parsed, err := cid.Decode(ref.CID); err != nil || parsed.Version() != 1 {
		return nil, fmt.Errorf("originAtprotoRef.cid must be a valid record CID")
	}
	return &ref, nil
}

func (s *Server) UpdateSaveOriginURL(w http.ResponseWriter, r *http.Request) {
	s.updateSaveOrigin(w, r, "originUrl")
}

func (s *Server) UpdateSaveOriginAtprotoRef(w http.ResponseWriter, r *http.Request) {
	s.updateSaveOrigin(w, r, "originAtprotoRef")
}

// Only the route's field is editable. Explicit null clears it on a single
// record in the viewer's repository, including resaves.
func (s *Server) updateSaveOrigin(w http.ResponseWriter, r *http.Request, field string) {
	c, did, err := s.apiClientFromSession(r)
	if err != nil {
		http.Error(w, "not authenticated", http.StatusUnauthorized)
		return
	}
	var body map[string]json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body[field]) == 0 {
		http.Error(w, field+" is required (use null to clear it)", http.StatusBadRequest)
		return
	}
	raw := body[field]
	var value any
	if !bytes.Equal(raw, []byte("null")) {
		if field == "originUrl" {
			var url string
			if err := json.Unmarshal(raw, &url); err != nil {
				http.Error(w, "Source URL must be a string.", http.StatusBadRequest)
				return
			}
			url = strings.TrimSpace(url)
			parsed, err := validateFetchURL(url)
			if err != nil || parsed.Hostname() == "" || strings.Contains(url, " ") || len(url) > 2000 {
				http.Error(w, "Enter a valid HTTP or HTTPS URL (maximum 2000 bytes).", http.StatusBadRequest)
				return
			}
			value = url
		} else {
			ref, err := parseOriginAtprotoRef(raw)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			value = ref
		}
	}
	unlock, ok := s.lockRepositoryRequest(w, r, did.String())
	if !ok {
		return
	}
	defer unlock()
	rkey := r.PathValue("id")
	if err := putSaveOriginForRkey(r.Context(), c, did, rkey, field, value); err != nil {
		if s.handleSessionError(err, w, r) {
			return
		}
		http.Error(w, fmt.Sprintf("updating save source: %s", err), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"uri": "at://" + did.String() + "/" + saveNSID + "/" + rkey,
		field: value,
	})
}

func putSaveOriginForRkey(ctx context.Context, c *atclient.APIClient, did *syntax.DID, rkey, field string, value any) error {
	existing, err := comatproto.RepoGetRecord(ctx, c, "", saveNSID, did.String(), rkey)
	if err != nil {
		return fmt.Errorf("get existing: %w", err)
	}
	if existing.Value == nil {
		return fmt.Errorf("save record has no value")
	}
	var record map[string]any
	if err := json.Unmarshal(*existing.Value, &record); err != nil {
		return fmt.Errorf("unmarshal existing: %w", err)
	}
	if value == nil {
		delete(record, field)
	} else {
		record[field] = value
	}
	_, err = comatproto.RepoPutRecord(ctx, c, &comatproto.RepoPutRecord_Input{
		Collection: saveNSID,
		Repo:       did.String(),
		Rkey:       rkey,
		Record:     record,
		SwapRecord: existing.Cid,
	})
	return err
}
