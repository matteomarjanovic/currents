package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"
)

type pdqImage struct {
	Source string `json:"source"`
	URI    string `json:"uri"`
	DID    string `json:"did"`
	CID    string `json:"cid"`
}

// Start with the displayed save and include up to two other distinct files
// grouped under it. The preview never writes visual identities or save records.
func (s *Server) pdqPreview(w http.ResponseWriter, r *http.Request) {
	var uris []string
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&uris); err != nil || len(uris) == 0 || len(uris) > 12 {
		http.Error(w, "expected 1–12 save URIs", http.StatusBadRequest)
		return
	}
	did, _, _ := s.currentSessionDID(r)
	rows, err := s.Store.pool.Query(r.Context(), `
		SELECT base.uri, candidate.uri, candidate.author_did, candidate.pds_blob_cid
		FROM save base
		CROSS JOIN LATERAL (
			SELECT DISTINCT ON (s.pds_blob_cid = base.pds_blob_cid, s.pds_blob_cid)
			       s.uri, s.author_did, s.pds_blob_cid
			FROM save s
			WHERE s.visual_identity_id = base.visual_identity_id
			  AND (s.uri = base.uri OR ($4 AND s.pds_blob_cid <> base.pds_blob_cid))
			  AND s.content_nsid='is.currents.content.image' AND s.pds_blob_cid <> ''
			  AND s.author_did <> ALL($2)
			  AND NOT EXISTS (SELECT FROM blob_moderation_state b WHERE b.blob_cid=s.pds_blob_cid AND b.harm_state <> 'clean')
			  AND NOT EXISTS (SELECT FROM label l WHERE l.blob_cid=s.pds_blob_cid AND NOT l.neg)
			  AND NOT EXISTS (SELECT FROM external_label l WHERE l.uri=s.uri AND NOT l.neg)
			  AND NOT EXISTS (SELECT FROM hidden_feed_image h WHERE h.viewer_did=$3 AND h.visual_identity_id=s.visual_identity_id)
			ORDER BY (s.pds_blob_cid = base.pds_blob_cid) DESC, s.pds_blob_cid, s.uri
			LIMIT 3
		) candidate
		WHERE base.uri = ANY($1)`, uris, s.Store.cfg.HiddenDIDs, did.String(), r.URL.Query().Get("ranked") != "1")
	if err != nil {
		slog.Error("PDQ candidates", "err", err)
		http.Error(w, "cannot load candidates", 500)
		return
	}
	defer rows.Close()
	images := []pdqImage{}
	for rows.Next() {
		var image pdqImage
		if err := rows.Scan(&image.Source, &image.URI, &image.DID, &image.CID); err != nil {
			http.Error(w, "cannot read candidate", 500)
			return
		}
		images = append(images, image)
	}
	if rows.Err() != nil {
		http.Error(w, "cannot read candidates", 500)
		return
	}

	payload, err := json.Marshal(images)
	if err != nil {
		http.Error(w, "invalid candidates", 500)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://pdq:8011/hash", bytes.NewReader(payload))
	if err != nil {
		http.Error(w, "invalid worker request", 500)
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		http.Error(w, "PDQ unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	var hashes map[string]json.RawMessage
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&hashes) != nil {
		http.Error(w, "PDQ failed", http.StatusBadGateway)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"images": images, "hashes": hashes})
}
