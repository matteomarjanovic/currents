package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	comatproto "github.com/bluesky-social/indigo/api/agnostic"
	"github.com/bluesky-social/indigo/atproto/syntax"
)

const blockNSID = "is.currents.graph.block"

func (m *PgStore) indexBlock(ctx context.Context, uri, actor, subject string) error {
	_, err := m.pool.Exec(ctx, `INSERT INTO actor_block(uri,blocker_did,subject_did) VALUES($1,$2,$3)
 ON CONFLICT(uri) DO UPDATE SET subject_did=excluded.subject_did`, uri, actor, subject)
	return err
}

func (m *PgStore) deleteBlock(ctx context.Context, uri string) error {
	_, err := m.pool.Exec(ctx, `DELETE FROM actor_block WHERE uri=$1`, uri)
	return err
}

func (m *PgStore) blockState(ctx context.Context, viewer, actor string) (string, bool, error) {
	var uri string
	var blockedBy bool
	err := m.pool.QueryRow(ctx, `SELECT COALESCE((SELECT min(uri) FROM actor_block WHERE blocker_did=$1 AND subject_did=$2),''),
 EXISTS(SELECT FROM actor_block WHERE blocker_did=$2 AND subject_did=$1)`, viewer, actor).Scan(&uri, &blockedBy)
	return uri, blockedBy, err
}

func (s *Server) denyBlocked(w http.ResponseWriter, r *http.Request, viewer, actor string) bool {
	if viewer == "" || viewer == actor {
		return false
	}
	uri, by, err := s.Store.blockState(r.Context(), viewer, actor)
	if err != nil {
		http.Error(w, "could not check blocks", 500)
		return true
	}
	if uri != "" || by {
		http.Error(w, `{"error":"Blocked","message":"Account unavailable"}`, 403)
		return true
	}
	return false
}

func (s *Server) blockError(w http.ResponseWriter, r *http.Request, err error) {
	if s.handleSessionError(err, w, r) {
		return
	}
	if strings.Contains(err.Error(), "ScopeMissing") || strings.Contains(err.Error(), "InsufficientScope") {
		http.Error(w, `{"error":"ScopeMissing"}`, 403)
		return
	}
	http.Error(w, "Unable to update block. Please retry.", 502)
}

func (s *Server) CreateBlock(w http.ResponseWriter, r *http.Request) {
	c, did, err := s.apiClientFromSession(r)
	if err != nil {
		http.Error(w, "not authenticated", 401)
		return
	}
	var input struct {
		Subject string `json:"subject"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&input) != nil {
		http.Error(w, "invalid request", 400)
		return
	}
	if _, err := syntax.ParseDID(input.Subject); err != nil || input.Subject == did.String() {
		http.Error(w, "invalid subject", 400)
		return
	}
	unlock, ok := s.lockRepositoryRequest(w, r, did.String())
	if !ok {
		return
	}
	defer unlock()
	uri, _, err := s.Store.blockState(r.Context(), did.String(), input.Subject)
	if err != nil {
		http.Error(w, "could not check blocks", 500)
		return
	}
	if uri == "" {
		out, err := comatproto.RepoCreateRecord(r.Context(), c, &comatproto.RepoCreateRecord_Input{
			Repo:       did.String(),
			Collection: blockNSID,
			Record: map[string]any{
				"$type":     blockNSID,
				"subject":   input.Subject,
				"createdAt": syntax.DatetimeNow().String(),
			},
		})
		if err != nil {
			s.blockError(w, r, err)
			return
		}
		uri = out.Uri
		parsed, err := syntax.ParseATURI(uri)
		if err != nil || parsed.Authority().String() != did.String() || parsed.Collection().String() != blockNSID || parsed.RecordKey().String() == "" {
			http.Error(w, "Unexpected block record from account provider", http.StatusBadGateway)
			return
		}
		// Enforce confirmed PDS writes immediately. The stream replays the same operation.
		if err = s.Store.indexBlock(context.WithoutCancel(r.Context()), uri, did.String(), input.Subject); err != nil {
			http.Error(w, "Block saved, awaiting indexing", 503)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"uri": uri})
}

func (s *Server) DeleteBlock(w http.ResponseWriter, r *http.Request) {
	c, did, err := s.apiClientFromSession(r)
	if err != nil {
		http.Error(w, "not authenticated", 401)
		return
	}
	key := r.PathValue("rkey")
	if _, err := syntax.ParseRecordKey(key); err != nil {
		http.Error(w, "invalid key", 400)
		return
	}
	unlock, ok := s.lockRepositoryRequest(w, r, did.String())
	if !ok {
		return
	}
	defer unlock()
	if err = c.Post(r.Context(), "com.atproto.repo.deleteRecord", map[string]any{"repo": did.String(), "collection": blockNSID, "rkey": key}, nil); err != nil {
		s.blockError(w, r, err)
		return
	}
	if err = s.Store.deleteBlock(context.WithoutCancel(r.Context()), "at://"+did.String()+"/"+blockNSID+"/"+key); err != nil {
		http.Error(w, "Unblock awaiting indexing", 503)
		return
	}
	w.WriteHeader(204)
}

func (s *Server) GetBlocks(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	did, err := s.optionalAuth(r)
	if err != nil || did == nil {
		http.Error(w, "not authenticated", 401)
		return
	}
	rows, err := s.Store.pool.Query(r.Context(), `SELECT b.uri,b.subject_did,coalesce(u.handle,b.subject_did),coalesce(u.display_name,''),coalesce(u.avatar,'')
 FROM actor_block b LEFT JOIN "user" u ON u.did=b.subject_did WHERE b.blocker_did=$1 ORDER BY b.uri DESC`, did.String())
	if err != nil {
		http.Error(w, "could not load blocks", 500)
		return
	}
	defer rows.Close()
	blocks := []map[string]string{}
	for rows.Next() {
		var uri, actor, handle, name, avatar string
		if err := rows.Scan(&uri, &actor, &handle, &name, &avatar); err != nil {
			http.Error(w, "could not read blocks", 500)
			return
		}
		blocks = append(blocks, map[string]string{"uri": uri, "did": actor, "handle": handle, "displayName": name, "avatar": avatar})
	}
	if rows.Err() != nil {
		http.Error(w, "could not load blocks", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"blocks": blocks})
}
