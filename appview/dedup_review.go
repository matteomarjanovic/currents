package main

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"

	"github.com/jackc/pgx/v5"
)

// Only expose the images and this admin's own decision. Keep the existing
// grouping and algorithm scores blind until the experiment is evaluated.
func (s *Server) dedupReviewPairs(w http.ResponseWriter, r *http.Request) {
	did, _, _ := s.currentSessionDID(r)
	rows, err := s.Store.pool.Query(r.Context(), `
		SELECT p.id, p.batch, p.left_did, p.left_cid, p.right_did, p.right_cid, COALESCE(v.verdict, ''), p.pdq, p.linked
		FROM dedup_review_pair p
		LEFT JOIN dedup_review_vote v ON v.pair_id = p.id AND v.reviewer = $1
		WHERE NOT (p.left_did = ANY($2) OR p.right_did = ANY($2))
		  AND NOT EXISTS (SELECT FROM blob_moderation_state b
			WHERE b.blob_cid IN (p.left_cid, p.right_cid) AND b.harm_state <> 'clean')
		  AND NOT EXISTS (SELECT FROM label l WHERE l.blob_cid IN (p.left_cid, p.right_cid) AND NOT l.neg)
		  AND EXISTS (SELECT FROM save s WHERE s.author_did=p.left_did AND s.pds_blob_cid=p.left_cid
			AND s.content_nsid='is.currents.content.image' AND s.pds_blob_cid <> ''
			AND NOT EXISTS (SELECT FROM external_label l WHERE l.uri=s.uri AND NOT l.neg))
		  AND EXISTS (SELECT FROM save s WHERE s.author_did=p.right_did AND s.pds_blob_cid=p.right_cid
			AND s.content_nsid='is.currents.content.image' AND s.pds_blob_cid <> ''
			AND NOT EXISTS (SELECT FROM external_label l WHERE l.uri=s.uri AND NOT l.neg))
		ORDER BY p.batch DESC, p.priority DESC, md5(p.left_cid || p.right_cid), p.id`, did.String(), s.Store.cfg.HiddenDIDs)
	if err != nil {
		slog.Error("list dedup review pairs", "err", err)
		http.Error(w, "could not load pairs", http.StatusInternalServerError)
		return
	}
	type pair struct {
		ID      int64  `json:"id"`
		Batch   int    `json:"batch"`
		Left    string `json:"left"`
		Right   string `json:"right"`
		Verdict string `json:"verdict"`
		PDQ     *int   `json:"pdq,omitempty"`
		Linked  *bool  `json:"linked,omitempty"`
	}
	pairs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (pair, error) {
		var p pair
		var leftDID, leftCID, rightDID, rightCID string
		var distance int
		var linked bool
		err := row.Scan(&p.ID, &p.Batch, &leftDID, &leftCID, &rightDID, &rightCID, &p.Verdict, &distance, &linked)
		if p.Verdict != "" && r.URL.Query().Get("comparison") == "pdq" {
			p.PDQ, p.Linked = &distance, &linked
		}
		p.Left = "/img/" + url.PathEscape(leftDID) + "/" + url.PathEscape(leftCID)
		p.Right = "/img/" + url.PathEscape(rightDID) + "/" + url.PathEscape(rightCID)
		return p, err
	})
	if err != nil {
		http.Error(w, "could not read pairs", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(pairs)
}

func (s *Server) dedupReviewVote(w http.ResponseWriter, r *http.Request) {
	did, _, _ := s.currentSessionDID(r)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var body struct {
		Verdict string `json:"verdict"`
	}
	if err != nil || id < 1 || json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&body) != nil ||
		(body.Verdict != "same" && body.Verdict != "different" && body.Verdict != "unsure") {
		http.Error(w, "invalid pair or verdict", http.StatusBadRequest)
		return
	}
	tag, err := s.Store.pool.Exec(r.Context(), `
		INSERT INTO dedup_review_vote (pair_id, reviewer, verdict)
		SELECT id, $2, $3 FROM dedup_review_pair WHERE id = $1
		ON CONFLICT (pair_id, reviewer) DO UPDATE SET verdict = EXCLUDED.verdict, reviewed_at = now()`,
		id, did.String(), body.Verdict)
	if err != nil {
		slog.Error("save dedup review vote", "err", err)
		http.Error(w, "could not save verdict", http.StatusInternalServerError)
		return
	}
	if tag.RowsAffected() == 0 {
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
