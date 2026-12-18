package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/securecookie"

	"github.com/bluesky-social/indigo/atproto/atclient"
	"github.com/bluesky-social/indigo/atproto/auth/oauth"
	"github.com/bluesky-social/indigo/atproto/syntax"
)

// iOS requests permanent removal. The legacy web endpoint also supports
// removing only the local data. PDS writes are rate-limited per account,
// so permanent deletion continues in the background.

var tapAdminHTTP = &http.Client{Timeout: 30 * time.Second}

// tapRepos starts or stops repository tracking for the configured ingester.
// Jetstream stores the opt-out locally; TAP also needs its admin API call.
func (s *Server) tapRepos(ctx context.Context, action, did string) error {
	if s.IngestSource == "jetstream" {
		if action == "add" {
			return s.Store.EnableJetstreamRepo(ctx, did)
		}
		return s.Store.OptOutJetstreamRepo(ctx, did)
	}
	body, err := json.Marshal(map[string][]string{"dids": {did}})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.TapAdminURL+"/repos/"+action, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if s.TapAdminPassword != "" {
		req.SetBasicAuth("admin", s.TapAdminPassword)
	}
	resp, err := tapAdminHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
		return fmt.Errorf("tap /repos/%s: status %d: %.200s", action, resp.StatusCode, msg)
	}
	if action == "add" {
		return s.Store.EnableJetstreamRepo(ctx, did)
	}
	return s.Store.OptOutJetstreamRepo(ctx, did)
}

// Caller holds the repository lock so TAP cannot apply backfill events before
// the opt-out is cleared, or re-enable tracking during an account deletion.
func (s *Server) restoreRepositoryTracking(ctx context.Context, did string) error {
	state, _, err := s.Store.JetstreamRepoState(ctx, did)
	if err != nil {
		return err
	}
	if state == "opted_out" {
		if s.IngestSource != "jetstream" {
			// A profile signal may have enrolled the repo while we were ignoring
			// its events. Remove it again so /repos/add starts a fresh backfill.
			if err := s.tapRepos(ctx, "remove", did); err != nil {
				return err
			}
		}
		return s.tapRepos(ctx, "add", did)
	}
	// New accounts and deletions from before opt-outs were stored.
	if actor, err := s.Store.GetActorByDID(ctx, did); err == nil && actor == nil {
		if err := s.tapRepos(ctx, "add", did); err != nil {
			slog.Warn("repo tracking on login", "did", did, "err", err)
		}
	}
	return nil
}

// Called under the repository lock before login can start a backfill.
// A fresh authorization can repair an expired grant but never cancel a wipe.
func (m *PgStore) resumePendingDeletion(ctx context.Context, did, sid string) (bool, error) {
	var pending bool
	err := m.pool.QueryRow(ctx, `WITH renewed AS (
		UPDATE pds_wipe SET oauth_session_id=$2,needs_auth=false WHERE did=$1 RETURNING did
	), replaced AS (
		DELETE FROM oauth_sessions WHERE account_did IN (SELECT did FROM renewed) AND session_id<>$2
	) SELECT EXISTS(SELECT 1 FROM renewed)`, did, sid).Scan(&pending)
	return pending, err
}

// Deactivation only changes the Currents index. Retain private preferences
// and all repository records so a later sign-in can restore the account.
func (s *Server) APIAccountDeactivate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, did, err := s.apiClientFromSession(r)
	if err != nil {
		http.Error(w, "not authenticated", 401)
		return
	}
	id := did.String()
	unlock, ok := s.lockRepositoryRequest(w, r, id)
	if !ok {
		return
	}
	defer unlock()
	busy, err := s.Store.repositoryBusy(ctx, id)
	if err != nil {
		http.Error(w, "could not check repository", 500)
		return
	}
	if busy {
		http.Error(w, "repository busy", 409)
		return
	}
	if err = s.tapRepos(ctx, "remove", id); err == nil {
		err = s.Store.ClearIndexedRepo(ctx, id)
	}
	if err == nil {
		_, err = s.Store.pool.Exec(ctx, "DELETE FROM oauth_sessions WHERE account_did=$1", id)
	}
	if err != nil {
		slog.Error("deactivate account", "err", err)
		http.Error(w, "could not deactivate account", 500)
		return
	}
	_ = s.clearSessionCookie(w, r)
	w.WriteHeader(204)
}

// A signed random receipt lets the signed-out app check this request only.
// Never put it in a URL or retain a completed user's identity for polling.
func (s *Server) APIDeletionStatus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Receipt string `json:"receipt"`
	}
	var id string
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil || securecookie.DecodeMulti("deletion", req.Receipt, &id, s.CookieStore.Codecs...) != nil {
		http.Error(w, "invalid receipt", 400)
		return
	}
	var status string
	err := s.Store.pool.QueryRow(r.Context(), `SELECT COALESCE((SELECT CASE WHEN needs_auth THEN 'authorization' ELSE 'pending' END FROM pds_wipe WHERE receipt=$1),'complete')`, id).Scan(&status)
	if err != nil {
		http.Error(w, "status unavailable", 503)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": status})
}

// APIAccountDelete deletes the viewer's account: cancels Supporter renewal, stops TAP sync, wipes the appview DB, and — when
// requested — queues the background PDS wipe. Every step is idempotent, so a
// failed request is simply retried.
func (s *Server) APIAccountDelete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	// Resumes the session now — a dead session must fail here, not after the
	// TAP remove or inside the wipe job.
	_, did, err := s.apiClientFromSession(r)
	if err != nil {
		http.Error(w, "not authenticated", http.StatusUnauthorized)
		return
	}
	_, sessionID, _ := s.currentSessionDID(r)
	if sessionID == "" {
		http.Error(w, "session expired", 401)
		return
	}
	unlock, ok := s.lockRepositoryRequest(w, r, did.String())
	if !ok {
		return
	}
	defer unlock()

	var body struct {
		DeletePdsData   *bool `json:"deletePdsData"`
		CancelSupporter bool  `json:"cancelSupporter"`
	}
	if json.NewDecoder(r.Body).Decode(&body) != nil || body.DeletePdsData == nil {
		http.Error(w, "choose whether to delete records", 400)
		return
	}
	permanent := *body.DeletePdsData

	if _, sid, _ := s.currentSessionDID(r); sid != sessionID {
		http.Error(w, "session expired", 401)
		return
	}
	if err := s.endSupporterForDeletion(ctx, did.String(), body.CancelSupporter); err != nil {
		w.Header().Set("Content-Type", "application/json")
		if errors.Is(err, errConfirmCancellation) {
			w.WriteHeader(http.StatusConflict)
			json.NewEncoder(w).Encode(map[string]string{"error": "ActiveSubscription"})
		} else {
			slog.Warn("account deletion: billing confirmation unavailable", "errorType", fmt.Sprintf("%T", err))
			w.WriteHeader(http.StatusServiceUnavailable)
			json.NewEncoder(w).Encode(map[string]string{"error": "BillingUnavailable"})
		}
		return
	}
	if err := s.tapRepos(ctx, "remove", did.String()); err != nil {
		slog.Error("account delete: tap repos/remove", "did", did.String(), "err", err)
		http.Error(w, "could not stop repo sync — please try again", http.StatusBadGateway)
		return
	}

	keepSessionID, receipt, token := "", "", ""
	if permanent {
		receipt = uuid.NewString()
		token, err = securecookie.EncodeMulti("deletion", receipt, s.CookieStore.Codecs...)
		if err != nil {
			http.Error(w, "could not create receipt", 500)
			return
		}
		keepSessionID = sessionID
	} else {
		// Best-effort upstream token revocation; also deletes the session row.
		if err := s.OAuth.Logout(ctx, *did, sessionID); err != nil {
			slog.Warn("account delete: oauth logout", "did", did.String(), "err", err)
		}
	}

	if err := s.Store.removeAccount(ctx, did.String(), keepSessionID, receipt); err != nil {
		slog.Error("account delete: db wipe", "did", did.String(), "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	slog.Info("account deleted", "did", did.String(), "pds_wipe", permanent)

	sess, _ := s.CookieStore.Get(r, "currents-session")
	sess.Values = make(map[any]any)
	sess.Save(r, w)

	if permanent {
		s.WipeWorker.Kick()
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if permanent {
		w.WriteHeader(http.StatusAccepted)
	}
	json.NewEncoder(w).Encode(map[string]any{"ok": true, "receipt": token})
}

// wipeNSIDs are every record collection Currents writes to a user's repo.
var wipeNSIDs = []string{currentsProfileNSID, collectionNSID, saveNSID, followNSID, blockNSID, favouriteNSID}

// PdsWipeWorker processes pds_wipe jobs: it deletes every Currents record
// from a deleted user's PDS under the OAuth session kept for the job. Jobs
// are advanced as far as the PDS rate limit allows and re-enumerated from
// scratch on the next pass, so no progress state exists and restarts are
// free. Deletions are rare — one job at a time is plenty.
type PdsWipeWorker struct {
	Context context.Context
	Store   *PgStore
	OAuth   *oauth.ClientApp
	wake    chan struct{}
}

// Kick pokes the worker to look for new jobs. Safe from any goroutine.
func (w *PdsWipeWorker) Kick() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *PdsWipeWorker) Run() {
	for {
		jobs, err := w.Store.ListPdsWipes(w.Context)
		if err != nil {
			slog.Warn("pds wipe: listing jobs", "err", err)
		}
		for _, job := range jobs {
			w.process(job)
		}
		// The timer doubles as the rate-limit backoff: a 429'd job returns
		// from process and resumes on the next pass.
		select {
		case <-w.Context.Done():
			return
		case <-w.wake:
		case <-time.After(importRateLimitWait):
		}
	}
}

// process advances one job as far as the PDS allows. It returns early on any
// error or rate limit, leaving the job row in place for the next pass; an
// uninterrupted pass has deleted every record and drops the job.
func (w *PdsWipeWorker) process(job PdsWipeRow) {
	ctx := w.Context
	did := syntax.DID(job.DID)

	unlock, err := w.Store.lockRepository(ctx, job.DID)
	if err != nil {
		slog.Warn("wipe lock", "err", err)
		return
	}
	defer unlock()
	// Recheck after waiting for the lock. Never touch a returned user's repo.
	var current bool
	err = w.Store.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pds_wipe WHERE did=$1 AND oauth_session_id=$2)
	 AND NOT EXISTS(SELECT 1 FROM "user" WHERE did=$1)`, job.DID, job.OAuthSessionID).Scan(&current)
	if err != nil || !current {
		return
	}
	sess, err := w.OAuth.ResumeSession(ctx, did, job.OAuthSessionID)
	if err != nil {
		slog.Warn("pds wipe awaiting authorization", "did", job.DID, "err", err)
		_, _ = w.Store.pool.Exec(ctx, "UPDATE pds_wipe SET needs_auth=true WHERE did=$1", job.DID)
		return
	}
	if err := deleteCurrentsRecords(ctx, sess.APIClient(), job.DID); err != nil {
		var apiErr *atclient.APIError
		if (errors.As(err, &apiErr) && (apiErr.StatusCode == 401 || apiErr.StatusCode == 403)) || strings.Contains(err.Error(), "invalid_grant") || strings.Contains(err.Error(), "failed to refresh OAuth tokens") {
			_, _ = w.Store.pool.Exec(ctx, "UPDATE pds_wipe SET needs_auth=true WHERE did=$1", job.DID)
		}
		slog.Warn("pds wipe deferred", "did", job.DID, "err", err)
		return
	}
	// Do not revoke the only credential until the job completion commits.
	if err := w.Store.DeletePdsWipe(ctx, job.DID); err != nil {
		slog.Warn("wipe completion", "err", err)
		return
	}
	if err := w.OAuth.Logout(ctx, did, job.OAuthSessionID); err != nil {
		slog.Warn("pds wipe: final logout", "did", job.DID, "err", err)
		_ = w.Store.DeleteSession(ctx, did, job.OAuthSessionID)
	}
	slog.Info("pds wipe complete", "did", job.DID)
}

func deleteCurrentsRecords(ctx context.Context, c *atclient.APIClient, did string) error {
	for _, nsid := range wipeNSIDs {
		keys, err := listAllRecordKeys(ctx, c, did, nsid)
		if err != nil {
			return err
		}
		for chunk := range slices.Chunk(keys, 200) {
			writes := make([]map[string]any, len(chunk))
			for i, rk := range chunk {
				writes[i] = map[string]any{"$type": "com.atproto.repo.applyWrites#delete", "collection": nsid, "rkey": rk}
			}
			if err := c.Post(ctx, "com.atproto.repo.applyWrites", map[string]any{"repo": did, "writes": writes}, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// listAllRecordKeys enumerates every rkey in one of the repo's collections —
// fully, before any deletion, because deleting while paginating shifts
// cursors.
func listAllRecordKeys(ctx context.Context, c *atclient.APIClient, did, nsid string) ([]string, error) {
	var rkeys []string
	cursor := ""
	for {
		params := map[string]any{"repo": did, "collection": nsid, "limit": 100}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var out struct {
			Cursor  *string `json:"cursor"`
			Records []struct {
				URI string `json:"uri"`
			} `json:"records"`
		}
		if err := c.Get(ctx, "com.atproto.repo.listRecords", params, &out); err != nil {
			return nil, err
		}
		for _, rec := range out.Records {
			if rk := rkeyFromURI(rec.URI); rk != "" {
				rkeys = append(rkeys, rk)
			}
		}
		if out.Cursor == nil || *out.Cursor == "" || len(out.Records) == 0 {
			return rkeys, nil
		}
		cursor = *out.Cursor
	}
}
