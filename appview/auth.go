package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/bluesky-social/indigo/atproto/atclient"
	"github.com/bluesky-social/indigo/atproto/syntax"
	"github.com/gorilla/securecookie"
)

func (s *Server) currentSessionDID(r *http.Request) (*syntax.DID, string, string) {
	did, sid, h := s.sessionDIDFromCookie(r)
	if did == nil {
		did, sid, h = s.sessionDIDFromAuthHeader(r)
	}
	// Never expose a deletion worker's retained OAuth session to an old client.
	if did != nil && s.Store != nil {
		state, _, err := s.Store.JetstreamRepoState(r.Context(), did.String())
		if err != nil || state == "opted_out" {
			return nil, "", ""
		}
	}
	return did, sid, h
}

func (s *Server) sessionDIDFromCookie(r *http.Request) (*syntax.DID, string, string) {
	sess, _ := s.CookieStore.Get(r, "currents-session")
	return parseSessionValues(sess.Values)
}

// sessionDIDFromAuthHeader decodes a Bearer token using the same securecookie codecs as the
// session cookie. Native clients use this path; atproto-proxy JWTs fail to decode here and
// fall through to the XRPC service-auth validator.
func (s *Server) sessionDIDFromAuthHeader(r *http.Request) (*syntax.DID, string, string) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || scheme != "Bearer" {
		return nil, "", ""
	}
	values := map[any]any{}
	if err := securecookie.DecodeMulti("currents-session", token, &values, s.CookieStore.Codecs...); err != nil {
		return nil, "", ""
	}
	return parseSessionValues(values)
}

func parseSessionValues(values map[any]any) (*syntax.DID, string, string) {
	accountDID, ok := values["account_did"].(string)
	if !ok || accountDID == "" {
		return nil, "", ""
	}
	did, err := syntax.ParseDID(accountDID)
	if err != nil {
		return nil, "", ""
	}
	sessionID, ok := values["session_id"].(string)
	if !ok || sessionID == "" {
		return nil, "", ""
	}
	handle, ok := values["handle"].(string)
	if !ok || handle == "" {
		return nil, "", ""
	}
	return &did, sessionID, handle
}

// encodeSessionToken mints an opaque bearer token (the securecookie-encoded session payload)
// handed to native clients via the deep-link callback. It carries the same data as the cookie.
func (s *Server) encodeSessionToken(accountDID, sessionID, handle string) (string, error) {
	values := map[any]any{
		"account_did": accountDID,
		"session_id":  sessionID,
		"handle":      handle,
	}
	return securecookie.EncodeMulti("currents-session", values, s.CookieStore.Codecs...)
}

func (s *Server) APIMe(w http.ResponseWriter, r *http.Request) {
	did, _, handle := s.currentSessionDID(r)
	w.Header().Set("Content-Type", "application/json")
	if did == nil {
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "not authenticated"})
		return
	}
	resp := map[string]string{
		"did":    did.String(),
		"handle": handle,
	}
	var displayName, avatar string
	err := s.Store.pool.QueryRow(r.Context(),
		`SELECT COALESCE(display_name, ''), COALESCE(avatar, '') FROM "user" WHERE did = $1`, did.String(),
	).Scan(&displayName, &avatar)
	if err == nil {
		if displayName != "" {
			resp["displayName"] = displayName
		}
		if avatar != "" {
			resp["avatar"] = avatar
		}
	}
	json.NewEncoder(w).Encode(resp)
}

func (s *Server) ClientMetadata(w http.ResponseWriter, r *http.Request) {
	slog.Info("client metadata request", "url", r.URL, "host", r.Host)

	meta := s.OAuth.Config.ClientMetadata()
	meta.Scope = strings.Join(withBlueskyInboxReadScopes(s.OAuth.Config.Scopes), " ")
	oauthBaseURL := strings.TrimSuffix(s.OAuth.Config.ClientID, "/oauth-client-metadata.json")
	if s.OAuth.Config.IsConfidential() {
		meta.JWKSURI = strPtr(oauthBaseURL + "/oauth/jwks.json")
	}
	meta.ClientName = strPtr("Currents")
	meta.ClientURI = strPtr(oauthBaseURL)

	if err := meta.Validate(s.OAuth.Config.ClientID); err != nil {
		slog.Error("validating client metadata", "err", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(meta); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
}

func (s *Server) JWKS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	body := s.OAuth.Config.PublicJWKS()
	if err := json.NewEncoder(w).Encode(body); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
}

func (s *Server) OAuthLogin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	// Native clients call the API hostname, but OAuth may live on the web hostname.
	// Start there before setting the host-only return_to cookie so the callback can
	// read it. Keep POST bodies and GET query parameters through the redirect.
	callbackURL, err := url.Parse(s.OAuth.Config.CallbackURL)
	if err != nil {
		http.Error(w, "invalid OAuth callback URL", http.StatusInternalServerError)
		return
	}
	if !strings.EqualFold(r.Host, callbackURL.Host) {
		callbackURL.Path = "/oauth/login"
		callbackURL.RawQuery = r.URL.RawQuery
		http.Redirect(w, r, callbackURL.String(), http.StatusTemporaryRedirect)
		return
	}

	// POST is the web form path. GET-with-username lets native clients run the whole
	// flow inside @capacitor/browser, with return_to a custom scheme (e.g. currents://).
	var username, returnTo string
	if r.Method == http.MethodGet {
		username = r.URL.Query().Get("username")
		returnTo = r.URL.Query().Get("return_to")
	} else {
		if err := r.ParseForm(); err != nil {
			http.Error(w, fmt.Errorf("parsing form data: %w", err).Error(), http.StatusBadRequest)
			return
		}
		username = r.PostFormValue("username")
		returnTo = r.PostFormValue("return_to")
	}

	username, _ = strings.CutPrefix(username, "@")

	if returnTo != "" {
		sess, _ := s.CookieStore.Get(r, "currents-session")
		sess.Values["return_to"] = returnTo
		sess.Save(r, w)
	}

	slog.Info("OAuthLogin", "client_id", s.OAuth.Config.ClientID, "callback_url", s.OAuth.Config.CallbackURL)

	// A PDS migration can happen while the account is inactive and we miss
	// the identity event. Refresh the login identifier before OAuth discovery.
	if id, err := syntax.ParseAtIdentifier(username); err == nil {
		if err := s.OAuth.Dir.Purge(ctx, id); err != nil {
			http.Error(w, "could not refresh account identity", http.StatusServiceUnavailable)
			return
		}
	}

	redirectURL, err := s.OAuth.StartAuthFlow(ctx, username)
	if err != nil {
		oauthErr := fmt.Errorf("OAuth login failed: %w", err).Error()
		slog.Error(oauthErr)
		http.Error(w, oauthErr, http.StatusBadRequest)
		return
	}

	http.Redirect(w, r, redirectURL, http.StatusFound)
}

func (s *Server) OAuthCallback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	params := r.URL.Query()
	if state := params.Get("state"); state != "" {
		if request, err := s.OAuth.Store.GetAuthRequestInfo(ctx, state); err == nil && slices.Contains(request.Scopes, blueskyListScope) {
			s.completeBlueskyModerationConsent(w, r, request.AccountDID)
			return
		}
	}

	sessData, err := s.OAuth.ProcessCallback(ctx, r.URL.Query())
	if err != nil {
		callbackErr := fmt.Errorf("failed processing oauth callback: %w", err).Error()
		slog.Error(callbackErr)
		http.Error(w, callbackErr, http.StatusBadRequest)
		return
	}

	oauthSess, err := s.OAuth.ResumeSession(ctx, sessData.AccountDID, sessData.SessionID)
	if err != nil {
		http.Error(w, "not authenticated", http.StatusUnauthorized)
		return
	}
	c := oauthSess.APIClient()
	var resp struct {
		Handle string `json:"handle"`
	}
	if err := c.Get(ctx, "com.atproto.server.getSession", nil, &resp); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	did := sessData.AccountDID.String()
	// A wipe may finish while this callback waits for the repository lock.
	var wasDeleting bool
	if err := s.Store.pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pds_wipe WHERE did=$1)", did).Scan(&wasDeleting); err != nil {
		http.Error(w, "Could not check account status. Please try again.", 503)
		return
	}
	unlock, ok := s.lockRepositoryRequest(w, r, did)
	if !ok {
		return
	}
	defer unlock()
	if pending, err := s.Store.resumePendingDeletion(ctx, did, sessData.SessionID); err != nil {
		http.Error(w, "Could not check account status. Please try again.", 503)
		return
	} else if pending {
		s.WipeWorker.Kick()
		http.Error(w, "Your Currents account is being deleted. You can close this window. Signing in again after deletion will create a new Currents profile.", 409)
		return
	}
	if wasDeleting {
		_ = s.Store.DeleteSession(ctx, sessData.AccountDID, sessData.SessionID)
		http.Error(w, "Deletion completed. Sign in again only if you want to create a new Currents profile.", 409)
		return
	}
	if err := s.restoreRepositoryTracking(ctx, did); err != nil {
		slog.Error("restoring repo tracking on login", "did", did, "err", err)
		http.Error(w, "could not restore your repository; please retry", http.StatusServiceUnavailable)
		return
	}
	ensureUserProfile(ctx, c, s.Store, did, resp.Handle, oauthSess.Data.HostURL, s.CDNBaseURL)

	sess, _ := s.CookieStore.Get(r, "currents-session")
	sess.Values["account_did"] = sessData.AccountDID.String()
	sess.Values["session_id"] = sessData.SessionID
	sess.Values["handle"] = resp.Handle
	if err := sess.Save(r, w); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	slog.Info("login successful", "did", sessData.AccountDID.String())
	redirectTarget := "/"
	if s.FrontendURL != "" {
		redirectTarget = s.FrontendURL
	}
	if returnTo, ok := sess.Values["return_to"].(string); ok && returnTo != "" {
		if s.FrontendURL != "" && strings.HasPrefix(returnTo, s.FrontendURL) {
			redirectTarget = returnTo
		} else if s.isMobileReturnTo(returnTo) {
			// Native clients have no shared cookie jar: hand the session back as an opaque
			// token appended to the deep-link URL (currents://oauth-callback?token=...).
			token, err := s.encodeSessionToken(sessData.AccountDID.String(), sessData.SessionID, resp.Handle)
			if err != nil {
				slog.Error("encoding mobile session token", "err", err)
				http.Error(w, "could not finalize login", http.StatusInternalServerError)
				return
			}
			redirectTarget = appendTokenParams(returnTo, token, resp.Handle)
		}
		delete(sess.Values, "return_to")
		if err := sess.Save(r, w); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if s.ServiceURL != "" && redirectTarget == strings.TrimRight(s.FrontendURL, "/")+"/login/success" {
			// The released extension reads its cookie from the API host. Complete
			// its login there while keeping the web cookie host-only.
			token, err := s.encodeSessionToken(sessData.AccountDID.String(), sessData.SessionID, resp.Handle)
			if err != nil {
				http.Error(w, "could not finalize login", http.StatusInternalServerError)
				return
			}
			s.serveExtensionSessionBridge(w, token)
			return
		}
	}
	http.Redirect(w, r, redirectTarget, http.StatusFound)
}

var extensionSessionBridgePage = template.Must(template.New("extension-session-bridge").Parse(`<!doctype html>
<form method="post" action="{{.Action}}">
<input type="hidden" name="token" value="{{.Token}}">
<button type="submit">Continue to Currents</button>
</form>
<script>document.forms[0].submit()</script>`))

func (s *Server) serveExtensionSessionBridge(w http.ResponseWriter, token string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "origin")
	// Chrome checks form-action against the API's redirect back to the frontend too.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; form-action "+strings.TrimRight(s.ServiceURL, "/")+" "+strings.TrimRight(s.FrontendURL, "/"))
	extensionSessionBridgePage.Execute(w, struct{ Action, Token string }{
		Action: strings.TrimRight(s.ServiceURL, "/") + "/oauth/extension-session",
		Token:  token,
	})
}

func (s *Server) OAuthExtensionSession(w http.ResponseWriter, r *http.Request) {
	serviceURL, err := url.Parse(s.ServiceURL)
	if err != nil || r.Host != serviceURL.Host || r.Header.Get("Origin") != strings.TrimRight(s.FrontendURL, "/") {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	values := map[any]any{}
	if err := securecookie.DecodeMulti("currents-session", r.PostFormValue("token"), &values, s.CookieStore.Codecs...); err != nil {
		http.Error(w, "invalid session", http.StatusUnauthorized)
		return
	}
	did, sessionID, handle := parseSessionValues(values)
	if did == nil {
		http.Error(w, "invalid session", http.StatusUnauthorized)
		return
	}
	sess, _ := s.CookieStore.Get(r, "currents-session")
	sess.Values = map[any]any{"account_did": did.String(), "session_id": sessionID, "handle": handle}
	if err := sess.Save(r, w); err != nil {
		http.Error(w, "could not finalize login", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, strings.TrimRight(s.FrontendURL, "/")+"/login/success", http.StatusSeeOther)
}

func (s *Server) isMobileReturnTo(returnTo string) bool {
	for _, scheme := range s.MobileRedirectSchemes {
		if scheme != "" && strings.HasPrefix(returnTo, scheme) {
			return true
		}
	}
	return false
}

func appendTokenParams(returnTo, token, handle string) string {
	u, err := url.Parse(returnTo)
	if err != nil {
		return returnTo
	}
	q := u.Query()
	q.Set("token", token)
	if handle != "" {
		q.Set("handle", handle)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func (s *Server) OAuthLogout(w http.ResponseWriter, r *http.Request) {
	did, sessionID, _ := s.currentSessionDID(r)
	if did != nil {
		if err := s.OAuth.Logout(r.Context(), *did, sessionID); err != nil {
			slog.Error("failed to delete session", "did", did, "err", err)
		}
	}

	if err := s.clearSessionCookie(w, r); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	slog.Info("logged out")
	redirectTarget := "/"
	if s.FrontendURL != "" {
		redirectTarget = s.FrontendURL
	}
	http.Redirect(w, r, redirectTarget, http.StatusFound)
}

// OAuthLegacyLogout clears the old api.currents.is host-only cookie before
// returning to the root-domain logout during the OAuth-host migration.
func (s *Server) OAuthLegacyLogout(w http.ResponseWriter, r *http.Request) {
	if err := s.clearSessionCookie(w, r); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	redirectTarget := "/oauth/logout"
	if s.FrontendURL != "" {
		redirectTarget = strings.TrimRight(s.FrontendURL, "/") + redirectTarget
	}
	http.Redirect(w, r, redirectTarget, http.StatusFound)
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) error {
	sess, _ := s.CookieStore.Get(r, "currents-session")
	sess.Values = make(map[any]any)
	sess.Options.MaxAge = -1
	return sess.Save(r, w)
}

func ensureUserProfile(ctx context.Context, c *atclient.APIClient, store *PgStore, did, handle, pdsEndpoint, cdnBaseURL string) {
	// Fetch the user's Bluesky profile to copy fields from
	var getBskyRecordResp struct {
		Value json.RawMessage `json:"value"`
	}
	err := c.Get(ctx, "com.atproto.repo.getRecord", map[string]any{
		"repo":       did,
		"collection": "app.bsky.actor.profile",
		"rkey":       "self",
	}, &getBskyRecordResp)
	if err != nil {
		slog.Warn("fetching app.bsky.actor.profile", "did", did, "err", err)
	}
	var bskyProfile bskyActorProfile
	if getBskyRecordResp.Value != nil {
		if err := json.Unmarshal(getBskyRecordResp.Value, &bskyProfile); err != nil {
			slog.Warn("parsing app.bsky.actor.profile", "did", did, "err", err)
		}
	}

	// Check if a Currents profile record already exists.
	// Some PDSes return 404, others return 400 with error name "RecordNotFound".
	var getCurrentsRecordResp struct {
		Value json.RawMessage `json:"value"`
	}
	profileExists := true
	err = c.Get(ctx, "com.atproto.repo.getRecord", map[string]any{
		"repo":       did,
		"collection": currentsProfileNSID,
		"rkey":       "self",
	}, &getCurrentsRecordResp)
	if err != nil {
		var apiErr *atclient.APIError
		if errors.As(err, &apiErr) && (apiErr.StatusCode == 404 || (apiErr.StatusCode == 400 && apiErr.Name == "RecordNotFound")) {
			profileExists = false
		} else {
			slog.Warn("checking is.currents.actor.profile", "did", did, "err", err)
		}
	}

	var currentsProfile currentsProfileRecord
	currentsProfileLoaded := false
	if profileExists && getCurrentsRecordResp.Value != nil {
		if err := json.Unmarshal(getCurrentsRecordResp.Value, &currentsProfile); err != nil {
			slog.Warn("parsing is.currents.actor.profile", "did", did, "err", err)
		} else {
			currentsProfileLoaded = true
		}
	}

	if !profileExists {
		currentsProfile = currentsProfileFromBskyProfile(bskyProfile, syntax.DatetimeNow().String())
		record := map[string]any{
			"$type":       currentsProfileNSID,
			"displayName": currentsProfile.DisplayName,
			"description": currentsProfile.Description,
			"createdAt":   currentsProfile.CreatedAt,
		}
		if currentsProfile.Avatar != nil {
			record["avatar"] = currentsProfile.Avatar
		}
		if currentsProfile.Banner != nil {
			record["banner"] = currentsProfile.Banner
		}
		if err := c.Post(ctx, "com.atproto.repo.putRecord", map[string]any{
			"repo":       did,
			"collection": currentsProfileNSID,
			"rkey":       "self",
			"record":     record,
		}, nil); err != nil {
			slog.Error("creating is.currents.actor.profile", "did", did, "err", err)
		}
		currentsProfileLoaded = true

		// No Currents profile record means this account has never used Currents:
		// this is the sign-up. Pre-dismiss the announcements that would otherwise
		// greet them as a wall of red dots (see onboardingSeenFeatures).
		if err := store.SeedSeenFeatures(ctx, did, onboardingSeenFeatures); err != nil {
			slog.Error("seeding seen features", "did", did, "err", err)
		}
	}

	userRecord := UserRecord{
		DID:         did,
		Handle:      handle,
		CreatedAt:   time.Now(),
		PDSEndpoint: pdsEndpoint,
	}
	if currentsProfileLoaded {
		userRecord = userRecordFromCurrentsProfile(did, handle, pdsEndpoint, cdnBaseURL, currentsProfile, time.Now())
	} else if existing, err := store.GetActorByDID(ctx, did); err == nil && existing != nil {
		createdAt := time.Now()
		if existing.CreatedAt != nil {
			createdAt = *existing.CreatedAt
		}
		userRecord = UserRecord{
			DID:         did,
			Handle:      handle,
			DisplayName: existing.DisplayName,
			Description: existing.Description,
			Pronouns:    existing.Pronouns,
			Website:     existing.Website,
			Avatar:      existing.Avatar,
			Banner:      existing.Banner,
			CreatedAt:   createdAt,
			PDSEndpoint: pdsEndpoint,
		}
	}

	if err := store.CreateUser(ctx, userRecord); err != nil {
		slog.Error("creating user in db", "did", did, "err", err)
	}
}
