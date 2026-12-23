package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

type recentSearch struct {
	Q     string `json:"q"`
	Color string `json:"color,omitempty"`
}

// Clients record submitted queries explicitly so previews and pagination never change history.
func (s *Server) APIRecentSearches(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	did, _, _ := s.currentSessionDID(r)
	if did == nil {
		http.Error(w, "not authenticated", http.StatusUnauthorized)
		return
	}
	ctx, viewer := r.Context(), did.String()
	var err error
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		queries := []string{}
		err = s.Store.pool.QueryRow(ctx, `SELECT queries FROM recent_search WHERE viewer_did = $1`, viewer).Scan(&queries)
		if err == nil || errors.Is(err, pgx.ErrNoRows) {
			w.Header().Set("Content-Type", "application/json")
			entries := make([]recentSearch, 0, len(queries))
			text := []string{} // Older clients can only replay plain text.
			for _, key := range queries {
				entry := recentSearch{Q: key}
				if rest, ok := strings.CutPrefix(key, " "); ok {
					entry.Color, entry.Q, _ = strings.Cut(rest, " ")
				} else {
					text = append(text, key)
				}
				entries = append(entries, entry)
			}
			json.NewEncoder(w).Encode(map[string]any{"queries": text, "entries": entries})
			return
		}
	case http.MethodPost:
		var body recentSearch
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&body) != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		q := strings.TrimSpace(body.Q)
		if (q == "" && body.Color == "") || len(q) > 1024 || strings.ContainsRune(q, 0) {
			http.Error(w, "invalid query", 400)
			return
		}
		if body.Color != "" {
			if _, err := hexToLab(body.Color); err != nil {
				http.Error(w, "invalid color", 400)
				return
			}
			// Plain queries are always trimmed. A leading space reserves a
			// disjoint key for color + optional text in the same 20-item array.
			q = " " + normalizeHex(body.Color) + " " + q
		}
		if r.URL.Path == "/api/recent-searches/remove" {
			_, err = s.Store.pool.Exec(ctx, `UPDATE recent_search SET queries = array_remove(queries, $2::text) WHERE viewer_did = $1`, viewer, q)
			break
		}
		_, err = s.Store.pool.Exec(ctx, `
   INSERT INTO recent_search (viewer_did, queries) VALUES ($1, ARRAY[$2::text])
   ON CONFLICT (viewer_did) DO UPDATE SET queries =
    (array_prepend($2, array_remove(recent_search.queries, $2)))[1:20]`, viewer, q)
	case http.MethodDelete:
		_, err = s.Store.pool.Exec(ctx, `DELETE FROM recent_search WHERE viewer_did = $1`, viewer)
	}
	if err != nil {
		http.Error(w, "recent searches unavailable", 500)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
