package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bluesky-social/indigo/atproto/syntax"
)

// paletteHexes parses the stored dominant_colors array (sorted most-dominant
// first) into a flat list of hex strings. Returns nil when unset/unparseable.
func paletteHexes(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var colors []struct {
		Hex string `json:"hex"`
	}
	if json.Unmarshal(raw, &colors) != nil || len(colors) == 0 {
		return nil
	}
	out := make([]string, len(colors))
	for i, c := range colors {
		out[i] = c.Hex
	}
	return out
}

func firstHex(raw json.RawMessage) string {
	hexes := paletteHexes(raw)
	if len(hexes) == 0 {
		return ""
	}
	return hexes[0]
}

type saveAttribution struct {
	URL     string `json:"url,omitempty"`
	License string `json:"license,omitempty"`
	Credit  string `json:"credit,omitempty"`
}

func (s *Server) WellKnownDID(w http.ResponseWriter, r *http.Request) {
	// Two DIDs share this binary's TCP port — appview and labeler — distinguished
	// by Host header (the reverse proxy preserves Host so we can route here).
	if s.LabelerHost != "" && requestHost(r) == s.LabelerHost {
		s.LabelerWellKnownDID(w, r)
		return
	}
	doc := map[string]any{
		"@context": []string{"https://www.w3.org/ns/did/v1"},
		"id":       s.ServiceDID,
		"service": []map[string]string{
			{
				"id":              "#atproto_appview",
				"type":            "AtprotoAppView",
				"serviceEndpoint": s.ServiceURL,
			},
		},
	}
	w.Header().Set("Content-Type", "application/did+ld+json")
	json.NewEncoder(w).Encode(doc)
}

// requestHost returns the request's host without the port portion, lowercased
// so comparisons against s.LabelerHost are stable across "Host: x" vs "Host: x:443".
func requestHost(r *http.Request) string {
	h := r.Host
	if i := strings.IndexByte(h, ':'); i >= 0 {
		// Strip the port only if it's a default 80/443 — otherwise (dev environments,
		// did:web with explicit port) the port is meaningful and must stay.
		port := h[i+1:]
		if port == "80" || port == "443" {
			h = h[:i]
		}
	}
	return strings.ToLower(h)
}

// optionalAuth returns the viewer DID if the request is authenticated, nil if
// unauthenticated, or an error if auth was attempted but failed (caller should return 401).
func (s *Server) optionalAuth(r *http.Request) (*syntax.DID, error) {
	// Session cookie — first-party web client
	did, _, _ := s.currentSessionDID(r)
	if did != nil {
		return did, nil
	}
	// Bearer inter-service JWT — PDS proxy (atproto-proxy)
	hdr := r.Header.Get("Authorization")
	if hdr == "" {
		return nil, nil
	}
	scheme, token, ok := strings.Cut(hdr, " ")
	if !ok || scheme != "Bearer" {
		return nil, fmt.Errorf("unsupported auth scheme")
	}
	d, err := s.AuthValidator.Validate(r.Context(), token, nil)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// Preview items retain the existing blob label values and carry the issuing
// DID and subject URI for labels hydrated from Bluesky.
type previewItem struct {
	SaveURI             string      `json:"saveUri,omitempty"`
	BlobCID             string      `json:"blobCid,omitempty"`
	SuspectedCategories []string    `json:"suspectedCategories,omitempty"`
	URL                 string      `json:"url"`
	Labels              []string    `json:"labels,omitempty"`
	ExternalLabels      []labelView `json:"externalLabels,omitempty"`
}

type collectionPreview struct {
	UnavailableCoverCount int           `json:"unavailableCoverCount,omitempty"`
	Previews              []previewItem `json:"previews,omitempty"`
	CustomCover           bool          `json:"customCover,omitempty"`
}

func (s *Server) collectionPreviews(ctx context.Context, rows []CollectionRow, single bool) map[string]collectionPreview {
	covers, err := s.Store.coverImages(ctx, rows)
	if err != nil {
		slog.Warn("resolve collection covers", "err", err)
		return nil
	}
	if len(covers) > 0 {
		rows = slices.Clone(rows)
	}
	for i, row := range rows {
		if images := covers[row.URI]; len(images) > 0 {
			rows[i].PreviewBlobs = nil
			for _, img := range images {
				rows[i].PreviewBlobs = append(rows[i].PreviewBlobs, img.uri+","+img.blob)
				if single {
					break
				}
			}
		}
	}

	targets := make(map[string]string)
	var cids []string
	for _, row := range rows {
		for _, blob := range row.PreviewBlobs {
			uri, cid, _ := strings.Cut(blob, ",")
			parsed, err := syntax.ParseATURI(uri)
			if err == nil {
				targets[uri] = parsed.Authority().String()
				cids = append(cids, cid)
			}
		}
	}
	suspected, err := s.Store.suspectedCategories(ctx, cids)
	if err != nil {
		slog.Warn("hydrate preview categories", "err", err)
		return nil
	}
	local, err := s.Store.GetActiveLabelsByBlobCIDs(ctx, cids)
	if err != nil {
		slog.Warn("hydrate preview labels", "err", err)
		return nil
	}
	external, err := s.Store.getBlueskyLabels(ctx, targets)
	if err != nil {
		slog.Warn("hydrate Bluesky labels", "err", err)
		return nil
	}
	out := make(map[string]collectionPreview)
	for _, row := range rows {
		preview := collectionPreview{
			CustomCover:           len(covers[row.URI]) > 0,
			UnavailableCoverCount: len(row.CoverSaves) - len(covers[row.URI]),
		}
		for _, blob := range row.PreviewBlobs {
			uri, cid, _ := strings.Cut(blob, ",")
			if did := targets[uri]; did != "" {
				item := previewItem{
					URL:    s.CDNBaseURL + "/img/" + did + "/" + cid,
					Labels: local[cid], ExternalLabels: external[uri], SuspectedCategories: suspected[cid],
				}
				if preview.CustomCover {
					item.SaveURI, item.BlobCID = uri, cid
				}
				preview.Previews = append(preview.Previews, item)
			}
		}
		out[row.URI] = preview
	}
	return out
}

func (s *Server) XRPCGetActorCollections(w http.ResponseWriter, r *http.Request) {
	viewerDID, err := s.optionalAuth(r)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": err.Error()})
		return
	}

	actorParam := r.URL.Query().Get("actor")
	if actorParam == "" {
		http.Error(w, `{"error":"InvalidRequest","message":"actor is required"}`, http.StatusBadRequest)
		return
	}

	// Resolve actor: DID or handle → DID
	var actorDID syntax.DID
	if parsed, err := syntax.ParseDID(actorParam); err == nil {
		actorDID = parsed
	} else if handle, err := syntax.ParseHandle(actorParam); err == nil {
		ident, err := s.Dir.LookupHandle(r.Context(), handle)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(map[string]string{"error": "NotFound", "message": "actor not found"})
			return
		}
		actorDID = ident.DID
	} else {
		http.Error(w, `{"error":"InvalidRequest","message":"invalid actor"}`, http.StatusBadRequest)
		return
	}

	limit := 50
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			limit = max(1, min(n, 100))
		}
	}
	cursor := r.URL.Query().Get("cursor")
	parent := r.URL.Query().Get("parent")

	viewerStr := ""
	if viewerDID != nil {
		viewerStr = viewerDID.String()
	}

	if s.denyBlocked(w, r, viewerStr, actorDID.String()) {
		return
	}
	rows, nextCursor, err := s.Store.GetActorCollectionsPage(r.Context(), actorDID.String(), viewerStr, parent, limit, cursor)
	if err != nil {
		slog.Error("GetActorCollectionsPage", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// Hydrate actor profile
	type profileView struct {
		DID         string `json:"did"`
		Handle      string `json:"handle"`
		DisplayName string `json:"displayName,omitempty"`
		Avatar      string `json:"avatar,omitempty"`
	}
	actor := profileView{DID: actorDID.String()}
	if row, err := s.Store.GetActorByDID(r.Context(), actorDID.String()); err == nil && row != nil {
		actor.Handle = row.Handle
		actor.DisplayName = row.DisplayName
		actor.Avatar = row.Avatar
	} else {
		// Fall back to DID resolution for handle
		if ident, err := s.Dir.LookupDID(r.Context(), actorDID); err == nil {
			actor.Handle = ident.Handle.String()
		}
	}

	type collectionViewerState struct {
		Favourite string `json:"favourite,omitempty"`
		Pinned    bool   `json:"pinned,omitempty"`
	}
	type collectionView struct {
		URI            string                 `json:"uri"`
		CID            string                 `json:"cid"`
		Author         profileView            `json:"author"`
		Name           string                 `json:"name"`
		Description    string                 `json:"description,omitempty"`
		ParentURI      string                 `json:"parentUri,omitempty"`
		SaveCount      int                    `json:"saveCount,omitempty"`
		SectionCount   int                    `json:"sectionCount,omitempty"`
		FavouriteCount int                    `json:"favouriteCount,omitempty"`
		CreatedAt      string                 `json:"createdAt"`
		LastSavedAt    string                 `json:"lastSavedAt,omitempty"`
		Viewer         *collectionViewerState `json:"viewer,omitempty"`
		collectionPreview
	}

	previews := s.collectionPreviews(r.Context(), rows, false)

	views := make([]collectionView, 0, len(rows))
	for _, row := range rows {
		cv := collectionView{
			URI:            row.URI,
			CID:            row.CID,
			Author:         actor,
			Name:           row.Name,
			Description:    row.Description,
			ParentURI:      row.ParentURI,
			SaveCount:      row.SaveCount,
			SectionCount:   row.SectionCount,
			FavouriteCount: row.FavouriteCount,
		}
		if row.CreatedAt != nil {
			cv.CreatedAt = row.CreatedAt.UTC().Format(time.RFC3339)
		}
		if row.LastSavedAt != nil {
			cv.LastSavedAt = row.LastSavedAt.UTC().Format(time.RFC3339)
		}
		cv.collectionPreview = previews[row.URI]
		if viewerDID != nil && (row.FavouriteURI != nil || row.Pinned) {
			cv.Viewer = &collectionViewerState{Pinned: row.Pinned}
			if row.FavouriteURI != nil {
				cv.Viewer.Favourite = *row.FavouriteURI
			}
		}
		views = append(views, cv)
	}

	type response struct {
		Cursor      string           `json:"cursor,omitempty"`
		Collections []collectionView `json:"collections"`
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response{Cursor: nextCursor, Collections: views})
}

func (s *Server) XRPCGetActorProfile(w http.ResponseWriter, r *http.Request) {
	viewerDID, err := s.optionalAuth(r)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": err.Error()})
		return
	}

	actorParam := r.URL.Query().Get("actor")
	if actorParam == "" {
		http.Error(w, `{"error":"InvalidRequest","message":"actor is required"}`, http.StatusBadRequest)
		return
	}

	var actorDID syntax.DID
	var resolvedHandle string
	if parsed, err := syntax.ParseDID(actorParam); err == nil {
		actorDID = parsed
	} else if handle, err := syntax.ParseHandle(actorParam); err == nil {
		ident, err := s.Dir.LookupHandle(r.Context(), handle)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(map[string]string{"error": "NotFound", "message": "actor not found"})
			return
		}
		actorDID = ident.DID
		resolvedHandle = ident.Handle.String()
	} else {
		http.Error(w, `{"error":"InvalidRequest","message":"invalid actor"}`, http.StatusBadRequest)
		return
	}

	type profileViewerState struct {
		Blocking   string `json:"blocking,omitempty"`
		BlockedBy  bool   `json:"blockedBy,omitempty"`
		Following  string `json:"following,omitempty"`
		FollowedBy string `json:"followedBy,omitempty"`
	}

	type profileView struct {
		DID            string              `json:"did"`
		Handle         string              `json:"handle"`
		DisplayName    string              `json:"displayName,omitempty"`
		Description    string              `json:"description,omitempty"`
		Pronouns       string              `json:"pronouns,omitempty"`
		Website        string              `json:"website,omitempty"`
		Avatar         string              `json:"avatar,omitempty"`
		Banner         string              `json:"banner,omitempty"`
		CreatedAt      string              `json:"createdAt,omitempty"`
		FollowersCount int                 `json:"followersCount"`
		FollowsCount   int                 `json:"followsCount"`
		Supporter      bool                `json:"supporter,omitempty"`
		Viewer         *profileViewerState `json:"viewer,omitempty"`
	}

	view := profileView{DID: actorDID.String(), Handle: resolvedHandle}
	if viewerDID != nil && viewerDID.String() != actorDID.String() {
		uri, by, err := s.Store.blockState(r.Context(), viewerDID.String(), actorDID.String())
		if err != nil {
			http.Error(w, "could not check blocks", 500)
			return
		}
		if by || uri != "" {
			view.Viewer = &profileViewerState{Blocking: uri, BlockedBy: by}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "private, no-store")
			json.NewEncoder(w).Encode(view)
			return
		}
	}
	if ok, err := s.Store.HasSupporterSubscription(r.Context(), actorDID.String()); err == nil {
		view.Supporter = ok
	}
	if followers, follows, err := s.Store.CountFollows(r.Context(), actorDID.String()); err == nil {
		view.FollowersCount = followers
		view.FollowsCount = follows
	}
	if row, err := s.Store.GetActorByDID(r.Context(), actorDID.String()); err == nil && row != nil {
		view.Handle = row.Handle
		view.DisplayName = row.DisplayName
		view.Description = row.Description
		view.Pronouns = row.Pronouns
		view.Website = row.Website
		view.Avatar = row.Avatar
		view.Banner = row.Banner
		if row.CreatedAt != nil {
			view.CreatedAt = row.CreatedAt.UTC().Format(time.RFC3339)
		}
	} else if view.Handle == "" {
		if ident, err := s.Dir.LookupDID(r.Context(), actorDID); err == nil {
			view.Handle = ident.Handle.String()
		}
	}

	if viewerDID != nil && viewerDID.String() != actorDID.String() {
		vs := &profileViewerState{}
		if uri, err := s.Store.GetFollowURI(r.Context(), viewerDID.String(), actorDID.String()); err == nil {
			vs.Following = uri
		}
		if uri, err := s.Store.GetFollowURI(r.Context(), actorDID.String(), viewerDID.String()); err == nil {
			vs.FollowedBy = uri
		}
		if vs.Following != "" || vs.FollowedBy != "" {
			view.Viewer = vs
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(view)
}

func (s *Server) XRPCGetCollectionSaves(w http.ResponseWriter, r *http.Request) {
	viewerDID, err := s.optionalAuth(r)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": err.Error()})
		return
	}

	collectionParam := r.URL.Query().Get("collection")
	if collectionParam == "" {
		http.Error(w, `{"error":"InvalidRequest","message":"collection is required"}`, http.StatusBadRequest)
		return
	}
	if _, err := syntax.ParseATURI(collectionParam); err != nil {
		http.Error(w, `{"error":"InvalidRequest","message":"invalid collection AT-URI"}`, http.StatusBadRequest)
		return
	}

	limit := 50
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			limit = max(1, min(n, 100))
		}
	}
	cursor := r.URL.Query().Get("cursor")

	viewerStr := ""
	if viewerDID != nil {
		viewerStr = viewerDID.String()
	}

	collRow, err := s.Store.GetCollectionByURI(r.Context(), collectionParam, viewerStr)
	if err != nil {
		slog.Error("GetCollectionByURI", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if collRow == nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]string{"error": "NotFound", "message": "collection not found"})
		return
	}

	// Hydrate collection author.
	collATURI, _ := syntax.ParseATURI(collectionParam)
	author := profileView{DID: collATURI.Authority().String()}
	if row, err := s.Store.GetActorByDID(r.Context(), author.DID); err == nil && row != nil {
		author.Handle = row.Handle
		author.DisplayName = row.DisplayName
		author.Avatar = row.Avatar
	} else {
		if did, err := syntax.ParseDID(author.DID); err == nil {
			if ident, err := s.Dir.LookupDID(r.Context(), did); err == nil {
				author.Handle = ident.Handle.String()
			}
		}
	}

	type collectionViewerState struct {
		Favourite string `json:"favourite,omitempty"`
	}
	type collectionView struct {
		URI            string                 `json:"uri"`
		CID            string                 `json:"cid"`
		Author         profileView            `json:"author"`
		Name           string                 `json:"name"`
		Description    string                 `json:"description,omitempty"`
		ParentURI      string                 `json:"parentUri,omitempty"`
		SaveCount      int                    `json:"saveCount,omitempty"`
		FavouriteCount int                    `json:"favouriteCount,omitempty"`
		CreatedAt      string                 `json:"createdAt"`
		Viewer         *collectionViewerState `json:"viewer,omitempty"`
		collectionPreview
	}
	cv := collectionView{
		URI:            collRow.URI,
		CID:            collRow.CID,
		Author:         author,
		Name:           collRow.Name,
		Description:    collRow.Description,
		ParentURI:      collRow.ParentURI,
		SaveCount:      collRow.SaveCount,
		FavouriteCount: collRow.FavouriteCount,
	}
	if collRow.CreatedAt != nil {
		cv.CreatedAt = collRow.CreatedAt.UTC().Format(time.RFC3339)
	}
	cv.collectionPreview = s.collectionPreviews(r.Context(), []CollectionRow{*collRow}, false)[cv.URI]
	if viewerDID != nil && collRow.FavouriteURI != nil {
		cv.Viewer = &collectionViewerState{Favourite: *collRow.FavouriteURI}
	}

	saveRows, nextCursor, err := s.Store.GetSavesPage(r.Context(), collectionParam, viewerStr, limit, cursor)
	if err != nil {
		slog.Error("GetSavesPage", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	views := make([]saveView, 0, len(saveRows))
	for _, row := range saveRows {
		views = append(views, buildSaveView(row, author, viewerDID != nil, s.CDNBaseURL))
	}
	if err := s.hydrateLabels(r.Context(), views); err != nil {
		slog.Error("hydrateLabels", "endpoint", "getCollectionSaves", "err", err)
	}
	if err := hydrateSuspected(r.Context(), s.Store, views); err != nil {
		slog.Error("hydrateSuspected", "endpoint", "getCollectionSaves", "err", err)
	}

	type response struct {
		Collection collectionView `json:"collection"`
		Cursor     string         `json:"cursor,omitempty"`
		Saves      []saveView     `json:"saves"`
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response{Collection: cv, Cursor: nextCursor, Saves: views})
}

// XRPCGetUnsortedSaves lists an actor's saves that belong to no collection.
func (s *Server) XRPCGetUnsortedSaves(w http.ResponseWriter, r *http.Request) {
	viewerDID, err := s.optionalAuth(r)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": err.Error()})
		return
	}

	actorParam := r.URL.Query().Get("actor")
	if actorParam == "" {
		http.Error(w, `{"error":"InvalidRequest","message":"actor is required"}`, http.StatusBadRequest)
		return
	}

	// Resolve actor: DID or handle → DID
	var actorDID syntax.DID
	if parsed, err := syntax.ParseDID(actorParam); err == nil {
		actorDID = parsed
	} else if handle, err := syntax.ParseHandle(actorParam); err == nil {
		ident, err := s.Dir.LookupHandle(r.Context(), handle)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(map[string]string{"error": "NotFound", "message": "actor not found"})
			return
		}
		actorDID = ident.DID
	} else {
		http.Error(w, `{"error":"InvalidRequest","message":"invalid actor"}`, http.StatusBadRequest)
		return
	}

	limit := 50
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			limit = max(1, min(n, 100))
		}
	}
	cursor := r.URL.Query().Get("cursor")

	viewerStr := ""
	if viewerDID != nil {
		viewerStr = viewerDID.String()
	}

	// Hydrate the actor profile once — every row shares the same author.
	if s.denyBlocked(w, r, viewerStr, actorDID.String()) {
		return
	}
	author := profileView{DID: actorDID.String()}
	if row, err := s.Store.GetActorByDID(r.Context(), actorDID.String()); err == nil && row != nil {
		author.Handle = row.Handle
		author.DisplayName = row.DisplayName
		author.Avatar = row.Avatar
	} else if ident, err := s.Dir.LookupDID(r.Context(), actorDID); err == nil {
		author.Handle = ident.Handle.String()
	}

	saveRows, nextCursor, err := s.Store.GetUnsortedSavesPage(r.Context(), actorDID.String(), viewerStr, limit, cursor)
	if err != nil {
		slog.Error("GetUnsortedSavesPage", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	views := make([]saveView, 0, len(saveRows))
	for _, row := range saveRows {
		views = append(views, buildSaveView(row, author, viewerDID != nil, s.CDNBaseURL))
	}
	if err := s.hydrateLabels(r.Context(), views); err != nil {
		slog.Error("hydrateLabels", "endpoint", "getUnsortedSaves", "err", err)
	}
	if err := hydrateSuspected(r.Context(), s.Store, views); err != nil {
		slog.Error("hydrateSuspected", "endpoint", "getUnsortedSaves", "err", err)
	}

	type response struct {
		Cursor string     `json:"cursor,omitempty"`
		Saves  []saveView `json:"saves"`
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response{Cursor: nextCursor, Saves: views})
}

func (s *Server) XRPCSearchSaves(w http.ResponseWriter, r *http.Request) {
	viewerDID, err := s.optionalAuth(r)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": err.Error()})
		return
	}

	q := r.URL.Query().Get("q")
	if q == "" {
		http.Error(w, `{"error":"InvalidRequest","message":"q is required"}`, http.StatusBadRequest)
		return
	}

	limit := 25
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			limit = max(1, min(n, 100))
		}
	}

	offset := 0
	if c := r.URL.Query().Get("cursor"); c != "" {
		if raw, err := base64.RawURLEncoding.DecodeString(c); err == nil {
			if n, err := strconv.Atoi(string(raw)); err == nil && n > 0 {
				offset = n
			}
		}
	}

	viewerStr := ""
	if viewerDID != nil {
		viewerStr = viewerDID.String()
	}
	embedding, err := s.Inference.EmbedText(r.Context(), q, viewerStr)
	if err != nil {
		slog.Error("EmbedText", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	excludeSaved := r.URL.Query().Get("excludeSaved") == "true" && viewerDID != nil
	page, err := s.Store.SearchSavesPageByEmbedding(r.Context(), embedding, viewerStr, excludeSaved, limit, offset)
	if err != nil {
		slog.Error("SearchSavesByEmbedding", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	saveRows := page.Rows

	// Hydrate author profiles (deduplicated).
	authorCache := map[string]profileView{}
	for _, row := range saveRows {
		if _, ok := authorCache[row.AuthorDID]; ok {
			continue
		}
		pv := profileView{DID: row.AuthorDID}
		if actorRow, err := s.Store.GetActorByDID(r.Context(), row.AuthorDID); err == nil && actorRow != nil {
			pv.Handle = actorRow.Handle
			pv.DisplayName = actorRow.DisplayName
			pv.Avatar = actorRow.Avatar
		}
		authorCache[row.AuthorDID] = pv
	}

	views := make([]saveView, 0, len(saveRows))
	for _, row := range saveRows {
		views = append(views, buildSaveView(row, authorCache[row.AuthorDID], viewerDID != nil, s.CDNBaseURL))
	}
	if err := s.hydrateLabels(r.Context(), views); err != nil {
		slog.Error("hydrateLabels", "endpoint", "searchSaves", "err", err)
	}
	if err := hydrateSuspected(r.Context(), s.Store, views); err != nil {
		slog.Error("hydrateSuspected", "endpoint", "searchSaves", "err", err)
	}

	var nextCursor string
	if page.HasMore {
		nextCursor = base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset + len(saveRows))))
	}

	type response struct {
		Cursor string     `json:"cursor,omitempty"`
		Saves  []saveView `json:"saves"`
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response{Cursor: nextCursor, Saves: views})
}

func (s *Server) XRPCSearchLibrarySaves(w http.ResponseWriter, r *http.Request) {
	viewerDID, err := s.optionalAuth(r)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": err.Error()})
		return
	}
	if viewerDID == nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": "authentication required"})
		return
	}

	if !s.requireSupporter(w, r, viewerDID.String()) {
		return
	}

	q := r.URL.Query().Get("q")
	if q == "" {
		http.Error(w, `{"error":"InvalidRequest","message":"q is required"}`, http.StatusBadRequest)
		return
	}

	collections := r.URL.Query()["collections"]

	limit := 25
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			limit = max(1, min(n, 100))
		}
	}

	offset := 0
	if c := r.URL.Query().Get("cursor"); c != "" {
		if raw, err := base64.RawURLEncoding.DecodeString(c); err == nil {
			if n, err := strconv.Atoi(string(raw)); err == nil && n > 0 {
				offset = n
			}
		}
	}

	embedding, err := s.Inference.EmbedText(r.Context(), q, viewerDID.String())
	if err != nil {
		slog.Error("EmbedText", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	page, err := s.Store.SearchLibrarySavesPageByEmbedding(r.Context(), embedding, viewerDID.String(), collections, limit, offset)
	if err != nil {
		slog.Error("SearchLibrarySavesByEmbedding", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	saveRows := page.Rows

	// Hydrate author profiles (deduplicated).
	authorCache := map[string]profileView{}
	for _, row := range saveRows {
		if _, ok := authorCache[row.AuthorDID]; ok {
			continue
		}
		pv := profileView{DID: row.AuthorDID}
		if actorRow, err := s.Store.GetActorByDID(r.Context(), row.AuthorDID); err == nil && actorRow != nil {
			pv.Handle = actorRow.Handle
			pv.DisplayName = actorRow.DisplayName
			pv.Avatar = actorRow.Avatar
		}
		authorCache[row.AuthorDID] = pv
	}

	views := make([]saveView, 0, len(saveRows))
	for _, row := range saveRows {
		views = append(views, buildSaveView(row, authorCache[row.AuthorDID], true, s.CDNBaseURL))
	}
	if err := s.hydrateLabels(r.Context(), views); err != nil {
		slog.Error("hydrateLabels", "endpoint", "searchLibrarySaves", "err", err)
	}
	if err := hydrateSuspected(r.Context(), s.Store, views); err != nil {
		slog.Error("hydrateSuspected", "endpoint", "searchLibrarySaves", "err", err)
	}

	var nextCursor string
	if page.HasMore {
		nextCursor = base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset + len(saveRows))))
	}

	type response struct {
		Cursor string     `json:"cursor,omitempty"`
		Saves  []saveView `json:"saves"`
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response{Cursor: nextCursor, Saves: views})
}

func (s *Server) XRPCSearchSavesByColor(w http.ResponseWriter, r *http.Request) {
	viewerDID, err := s.optionalAuth(r)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": err.Error()})
		return
	}
	if viewerDID == nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": "authentication required"})
		return
	}

	hex := r.URL.Query().Get("color")
	lab, err := hexToLab(hex)
	if err != nil {
		http.Error(w, `{"error":"InvalidRequest","message":"color must be a hex color like #e63946"}`, http.StatusBadRequest)
		return
	}

	// Non-supporters sample this on a lifetime allowance of distinct colors,
	// spent here — a color already spent stays free, so paginating and
	// refining the text query don't cost anything.
	if !s.requireColorSearch(w, r, viewerDID.String(), hex, lab) {
		return
	}

	library := r.URL.Query().Get("library") == "true"
	collections := r.URL.Query()["collections"]

	limit := 25
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			limit = max(1, min(n, 100))
		}
	}

	offset := 0
	if c := r.URL.Query().Get("cursor"); c != "" {
		if raw, err := base64.RawURLEncoding.DecodeString(c); err == nil {
			if n, err := strconv.Atoi(string(raw)); err == nil && n > 0 {
				offset = n
			}
		}
	}

	// Optional text query turns this into a hybrid search: the color becomes a
	// strict palette filter and semantic relevance to the text orders the results.
	q := strings.TrimSpace(r.URL.Query().Get("q"))

	var page annSavePage
	if q != "" {
		embedding, embErr := s.Inference.EmbedText(r.Context(), q, viewerDID.String())
		if embErr != nil {
			slog.Error("EmbedText", "err", embErr)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		page, err = s.Store.SearchHybridSavesPage(r.Context(), embedding, lab, viewerDID.String(), library, collections, limit, offset)
	} else {
		page, err = s.Store.SearchSavesByColorPage(r.Context(), lab, viewerDID.String(), library, collections, limit, offset)
	}
	if err != nil {
		slog.Error("SearchSavesByColorPage", "err", err, "hybrid", q != "")
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	saveRows := page.Rows

	// Hydrate author profiles (deduplicated).
	authorCache := map[string]profileView{}
	for _, row := range saveRows {
		if _, ok := authorCache[row.AuthorDID]; ok {
			continue
		}
		pv := profileView{DID: row.AuthorDID}
		if actorRow, err := s.Store.GetActorByDID(r.Context(), row.AuthorDID); err == nil && actorRow != nil {
			pv.Handle = actorRow.Handle
			pv.DisplayName = actorRow.DisplayName
			pv.Avatar = actorRow.Avatar
		}
		authorCache[row.AuthorDID] = pv
	}

	views := make([]saveView, 0, len(saveRows))
	for _, row := range saveRows {
		views = append(views, buildSaveView(row, authorCache[row.AuthorDID], true, s.CDNBaseURL))
	}
	if err := s.hydrateLabels(r.Context(), views); err != nil {
		slog.Error("hydrateLabels", "endpoint", "searchSavesByColor", "err", err)
	}
	if err := hydrateSuspected(r.Context(), s.Store, views); err != nil {
		slog.Error("hydrateSuspected", "endpoint", "searchSavesByColor", "err", err)
	}

	var nextCursor string
	if page.HasMore {
		nextCursor = base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset + len(saveRows))))
	}

	type response struct {
		Cursor string     `json:"cursor,omitempty"`
		Saves  []saveView `json:"saves"`
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response{Cursor: nextCursor, Saves: views})
}

func (s *Server) XRPCGetLibrarySaves(w http.ResponseWriter, r *http.Request) {
	viewerDID, err := s.optionalAuth(r)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": err.Error()})
		return
	}

	actorParam := r.URL.Query().Get("actor")
	var actorDID syntax.DID
	if actorParam == "" {
		if viewerDID == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": "authentication required"})
			return
		}
		actorDID = *viewerDID
	} else if parsed, err := syntax.ParseDID(actorParam); err == nil {
		actorDID = parsed
	} else if handle, err := syntax.ParseHandle(actorParam); err == nil {
		ident, err := s.Dir.LookupHandle(r.Context(), handle)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(map[string]string{"error": "NotFound", "message": "actor not found"})
			return
		}
		actorDID = ident.DID
	} else {
		http.Error(w, `{"error":"InvalidRequest","message":"invalid actor"}`, http.StatusBadRequest)
		return
	}

	limit := 50
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			limit = max(1, min(n, 100))
		}
	}
	cursor := r.URL.Query().Get("cursor")

	viewerStr := ""
	if viewerDID != nil {
		viewerStr = viewerDID.String()
	}
	actorStr := actorDID.String()
	if s.denyBlocked(w, r, viewerStr, actorStr) {
		return
	}

	// Every row shares the same author. Hydrate the profile once.
	author := profileView{DID: actorStr}
	if row, err := s.Store.GetActorByDID(r.Context(), actorStr); err == nil && row != nil {
		author.Handle = row.Handle
		author.DisplayName = row.DisplayName
		author.Avatar = row.Avatar
	} else if ident, err := s.Dir.LookupDID(r.Context(), actorDID); err == nil {
		author.Handle = ident.Handle.String()
	}

	saveRows, nextCursor, err := s.Store.GetLibrarySavesPage(r.Context(), actorStr, viewerStr, limit, cursor)
	if err != nil {
		slog.Error("GetLibrarySavesPage", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	views := make([]saveView, 0, len(saveRows))
	for _, row := range saveRows {
		views = append(views, buildSaveView(row, author, viewerDID != nil, s.CDNBaseURL))
	}
	if err := s.hydrateLabels(r.Context(), views); err != nil {
		slog.Error("hydrateLabels", "endpoint", "getLibrarySaves", "err", err)
	}
	if err := hydrateSuspected(r.Context(), s.Store, views); err != nil {
		slog.Error("hydrateSuspected", "endpoint", "getLibrarySaves", "err", err)
	}

	type response struct {
		Cursor string     `json:"cursor,omitempty"`
		Saves  []saveView `json:"saves"`
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response{Cursor: nextCursor, Saves: views})
}

func (s *Server) XRPCFindSimilarInLibrary(w http.ResponseWriter, r *http.Request) {
	viewerDID, err := s.optionalAuth(r)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": err.Error()})
		return
	}
	if viewerDID == nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": "authentication required"})
		return
	}

	if !s.requireSupporter(w, r, viewerDID.String()) {
		return
	}

	uri := r.URL.Query().Get("uri")
	if uri == "" {
		http.Error(w, `{"error":"InvalidRequest","message":"uri is required"}`, http.StatusBadRequest)
		return
	}

	collections := r.URL.Query()["collections"]

	limit := 25
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			limit = max(1, min(n, 100))
		}
	}

	offset := 0
	if c := r.URL.Query().Get("cursor"); c != "" {
		if raw, err := base64.RawURLEncoding.DecodeString(c); err == nil {
			if n, err := strconv.Atoi(string(raw)); err == nil && n > 0 {
				offset = n
			}
		}
	}

	page, err := s.Store.FindSimilarLibrarySavesPageByURI(r.Context(), uri, viewerDID.String(), collections, limit, offset)
	if err != nil {
		slog.Error("FindSimilarLibrarySavesByURI", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	saveRows := page.Rows

	// Hydrate author profiles (deduplicated).
	authorCache := map[string]profileView{}
	for _, row := range saveRows {
		if _, ok := authorCache[row.AuthorDID]; ok {
			continue
		}
		pv := profileView{DID: row.AuthorDID}
		if actorRow, err := s.Store.GetActorByDID(r.Context(), row.AuthorDID); err == nil && actorRow != nil {
			pv.Handle = actorRow.Handle
			pv.DisplayName = actorRow.DisplayName
			pv.Avatar = actorRow.Avatar
		}
		authorCache[row.AuthorDID] = pv
	}

	views := make([]saveView, 0, len(saveRows))
	for _, row := range saveRows {
		views = append(views, buildSaveView(row, authorCache[row.AuthorDID], true, s.CDNBaseURL))
	}
	if err := s.hydrateLabels(r.Context(), views); err != nil {
		slog.Error("hydrateLabels", "endpoint", "findSimilarInLibrary", "err", err)
	}
	if err := hydrateSuspected(r.Context(), s.Store, views); err != nil {
		slog.Error("hydrateSuspected", "endpoint", "findSimilarInLibrary", "err", err)
	}

	var nextCursor string
	if page.HasMore {
		nextCursor = base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset + len(saveRows))))
	}

	type response struct {
		Cursor string     `json:"cursor,omitempty"`
		Saves  []saveView `json:"saves"`
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response{Cursor: nextCursor, Saves: views})
}

func (s *Server) XRPCSearchCollections(w http.ResponseWriter, r *http.Request) {
	viewerDID, err := s.optionalAuth(r)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": err.Error()})
		return
	}

	q := r.URL.Query().Get("q")
	if q == "" {
		http.Error(w, `{"error":"InvalidRequest","message":"q is required"}`, http.StatusBadRequest)
		return
	}

	limit := 25
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			limit = max(1, min(n, 100))
		}
	}
	offset := 0
	if c := r.URL.Query().Get("cursor"); c != "" {
		if raw, err := base64.RawURLEncoding.DecodeString(c); err == nil {
			if n, err := strconv.Atoi(string(raw)); err == nil && n > 0 {
				offset = n
			}
		}
	}

	viewerStr := ""
	if viewerDID != nil {
		viewerStr = viewerDID.String()
	}

	autocomplete := r.URL.Query().Get("autocomplete") == "true"
	var rows []CollectionRow
	if autocomplete {
		rows, err = s.Store.SuggestCollections(r.Context(), q, viewerStr, limit)
	} else {
		rows, err = s.Store.SearchCollections(r.Context(), q, viewerStr, limit, offset)
	}
	if err != nil {
		slog.Error("SearchCollections", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	type profileView struct {
		DID         string `json:"did"`
		Handle      string `json:"handle"`
		DisplayName string `json:"displayName,omitempty"`
		Avatar      string `json:"avatar,omitempty"`
	}
	type collectionViewerState struct {
		Favourite string `json:"favourite,omitempty"`
	}
	type collectionView struct {
		URI            string                 `json:"uri"`
		CID            string                 `json:"cid"`
		Author         profileView            `json:"author"`
		Name           string                 `json:"name"`
		Description    string                 `json:"description,omitempty"`
		ParentURI      string                 `json:"parentUri,omitempty"`
		SaveCount      int                    `json:"saveCount,omitempty"`
		FavouriteCount int                    `json:"favouriteCount,omitempty"`
		CreatedAt      string                 `json:"createdAt"`
		LastSavedAt    string                 `json:"lastSavedAt,omitempty"`
		Viewer         *collectionViewerState `json:"viewer,omitempty"`
		collectionPreview
	}

	authorCache := map[string]profileView{}
	previews := s.collectionPreviews(r.Context(), rows, autocomplete)

	views := make([]collectionView, 0, len(rows))
	for _, row := range rows {
		author, ok := authorCache[row.AuthorDID]
		if !ok {
			author = profileView{DID: row.AuthorDID}
			if actorRow, err := s.Store.GetActorByDID(r.Context(), row.AuthorDID); err == nil && actorRow != nil {
				author.Handle = actorRow.Handle
				author.DisplayName = actorRow.DisplayName
				author.Avatar = actorRow.Avatar
			}
			authorCache[row.AuthorDID] = author
		}

		cv := collectionView{
			URI:            row.URI,
			CID:            row.CID,
			Author:         author,
			Name:           row.Name,
			Description:    row.Description,
			ParentURI:      row.ParentURI,
			SaveCount:      row.SaveCount,
			FavouriteCount: row.FavouriteCount,
		}
		if row.CreatedAt != nil {
			cv.CreatedAt = row.CreatedAt.UTC().Format(time.RFC3339)
		}
		if row.LastSavedAt != nil {
			cv.LastSavedAt = row.LastSavedAt.UTC().Format(time.RFC3339)
		}
		cv.collectionPreview = previews[row.URI]
		if viewerDID != nil && row.FavouriteURI != nil {
			cv.Viewer = &collectionViewerState{Favourite: *row.FavouriteURI}
		}
		views = append(views, cv)
	}

	var nextCursor string
	if !autocomplete && len(rows) == limit {
		nextCursor = base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset + len(rows))))
	}

	type response struct {
		Cursor      string           `json:"cursor,omitempty"`
		Collections []collectionView `json:"collections"`
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response{Cursor: nextCursor, Collections: views})
}

func (s *Server) XRPCGetImageCollections(w http.ResponseWriter, r *http.Request) {
	viewerDID, err := s.optionalAuth(r)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": err.Error()})
		return
	}

	uri := r.URL.Query().Get("uri")
	if uri == "" {
		http.Error(w, `{"error":"InvalidRequest","message":"uri is required"}`, http.StatusBadRequest)
		return
	}

	limit := 50
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			limit = max(1, min(n, 100))
		}
	}
	offset := 0
	if c := r.URL.Query().Get("cursor"); c != "" {
		if raw, err := base64.RawURLEncoding.DecodeString(c); err == nil {
			if n, err := strconv.Atoi(string(raw)); err == nil && n > 0 {
				offset = n
			}
		}
	}

	viewerStr := ""
	if viewerDID != nil {
		viewerStr = viewerDID.String()
	}

	rows, err := s.Store.GetImageCollectionsPage(r.Context(), uri, viewerStr, limit, offset)
	if err != nil {
		slog.Error("GetImageCollectionsPage", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	type profileView struct {
		DID         string `json:"did"`
		Handle      string `json:"handle"`
		DisplayName string `json:"displayName,omitempty"`
		Avatar      string `json:"avatar,omitempty"`
		Supporter   bool   `json:"supporter,omitempty"`
	}
	type collectionViewerState struct {
		Favourite string `json:"favourite,omitempty"`
	}
	type collectionView struct {
		URI            string                 `json:"uri"`
		CID            string                 `json:"cid"`
		Author         profileView            `json:"author"`
		Name           string                 `json:"name"`
		Description    string                 `json:"description,omitempty"`
		ParentURI      string                 `json:"parentUri,omitempty"`
		SaveCount      int                    `json:"saveCount,omitempty"`
		FavouriteCount int                    `json:"favouriteCount,omitempty"`
		CreatedAt      string                 `json:"createdAt"`
		LastSavedAt    string                 `json:"lastSavedAt,omitempty"`
		Viewer         *collectionViewerState `json:"viewer,omitempty"`
		collectionPreview
	}

	authorCache := map[string]profileView{}
	previews := s.collectionPreviews(r.Context(), rows, false)
	authorDIDSet := map[string]bool{}
	for _, row := range rows {
		authorDIDSet[row.AuthorDID] = true
	}
	authorDIDs := make([]string, 0, len(authorDIDSet))
	for did := range authorDIDSet {
		authorDIDs = append(authorDIDs, did)
	}
	supporters, err := s.Store.SupporterDIDs(r.Context(), authorDIDs)
	if err != nil {
		slog.Warn("hydrate supporters", "err", err)
		supporters = map[string]bool{}
	}

	views := make([]collectionView, 0, len(rows))
	for _, row := range rows {
		author, ok := authorCache[row.AuthorDID]
		if !ok {
			author = profileView{DID: row.AuthorDID, Supporter: supporters[row.AuthorDID]}
			if actorRow, err := s.Store.GetActorByDID(r.Context(), row.AuthorDID); err == nil && actorRow != nil {
				author.Handle = actorRow.Handle
				author.DisplayName = actorRow.DisplayName
				author.Avatar = actorRow.Avatar
			}
			authorCache[row.AuthorDID] = author
		}

		cv := collectionView{
			URI:            row.URI,
			CID:            row.CID,
			Author:         author,
			Name:           row.Name,
			Description:    row.Description,
			ParentURI:      row.ParentURI,
			SaveCount:      row.SaveCount,
			FavouriteCount: row.FavouriteCount,
		}
		if row.CreatedAt != nil {
			cv.CreatedAt = row.CreatedAt.UTC().Format(time.RFC3339)
		}
		if row.LastSavedAt != nil {
			cv.LastSavedAt = row.LastSavedAt.UTC().Format(time.RFC3339)
		}
		cv.collectionPreview = previews[row.URI]
		if viewerDID != nil && row.FavouriteURI != nil {
			cv.Viewer = &collectionViewerState{Favourite: *row.FavouriteURI}
		}
		views = append(views, cv)
	}

	var nextCursor string
	if len(rows) == limit {
		nextCursor = base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset + len(rows))))
	}

	type response struct {
		Cursor      string           `json:"cursor,omitempty"`
		Collections []collectionView `json:"collections"`
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response{Cursor: nextCursor, Collections: views})
}

func (s *Server) XRPCSearchActors(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if q == "" {
		http.Error(w, `{"error":"InvalidRequest","message":"q is required"}`, http.StatusBadRequest)
		return
	}

	limit := 25
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			limit = max(1, min(n, 100))
		}
	}
	offset := 0
	if c := r.URL.Query().Get("cursor"); c != "" {
		if raw, err := base64.RawURLEncoding.DecodeString(c); err == nil {
			if n, err := strconv.Atoi(string(raw)); err == nil && n > 0 {
				offset = n
			}
		}
	}

	viewer, err := s.optionalAuth(r)
	if err != nil {
		http.Error(w, "authentication failed", 401)
		return
	}
	viewerStr := ""
	if viewer != nil {
		viewerStr = viewer.String()
	}
	rows, err := s.Store.SearchActors(r.Context(), q, limit, offset, viewerStr)
	if err != nil {
		slog.Error("SearchActors", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	type profileView struct {
		DID         string `json:"did"`
		Handle      string `json:"handle"`
		DisplayName string `json:"displayName,omitempty"`
		Description string `json:"description,omitempty"`
		Avatar      string `json:"avatar,omitempty"`
		Supporter   bool   `json:"supporter,omitempty"`
	}
	actorDIDs := make([]string, 0, len(rows))
	for _, row := range rows {
		actorDIDs = append(actorDIDs, row.DID)
	}
	supporters, err := s.Store.SupporterDIDs(r.Context(), actorDIDs)
	if err != nil {
		slog.Warn("hydrate supporters", "err", err)
		supporters = map[string]bool{}
	}
	views := make([]profileView, 0, len(rows))
	for _, row := range rows {
		views = append(views, profileView{
			DID:         row.DID,
			Handle:      row.Handle,
			DisplayName: row.DisplayName,
			Description: row.Description,
			Avatar:      row.Avatar,
			Supporter:   supporters[row.DID],
		})
	}

	var nextCursor string
	if len(rows) == limit {
		nextCursor = base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset + len(rows))))
	}

	type response struct {
		Cursor string        `json:"cursor,omitempty"`
		Actors []profileView `json:"actors"`
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response{Cursor: nextCursor, Actors: views})
}

func (s *Server) XRPCGetFollowers(w http.ResponseWriter, r *http.Request) {
	s.xrpcFollowList(w, r, "followers")
}

func (s *Server) XRPCGetFollows(w http.ResponseWriter, r *http.Request) {
	s.xrpcFollowList(w, r, "follows")
}

func (s *Server) XRPCGetFavouriteCollections(w http.ResponseWriter, r *http.Request) {
	viewerDID, err := s.optionalAuth(r)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": err.Error()})
		return
	}

	actorParam := r.URL.Query().Get("actor")
	if actorParam == "" {
		http.Error(w, `{"error":"InvalidRequest","message":"actor is required"}`, http.StatusBadRequest)
		return
	}

	var actorDID syntax.DID
	if parsed, err := syntax.ParseDID(actorParam); err == nil {
		actorDID = parsed
	} else if handle, err := syntax.ParseHandle(actorParam); err == nil {
		ident, err := s.Dir.LookupHandle(r.Context(), handle)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(map[string]string{"error": "NotFound", "message": "actor not found"})
			return
		}
		actorDID = ident.DID
	} else {
		http.Error(w, `{"error":"InvalidRequest","message":"invalid actor"}`, http.StatusBadRequest)
		return
	}

	limit := 50
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			limit = max(1, min(n, 100))
		}
	}
	cursor := r.URL.Query().Get("cursor")

	viewerStr := ""
	if viewerDID != nil {
		viewerStr = viewerDID.String()
	}

	if s.denyBlocked(w, r, viewerStr, actorDID.String()) {
		return
	}
	rows, nextCursor, err := s.Store.GetFavouriteCollectionsPage(r.Context(), actorDID.String(), viewerStr, limit, cursor)
	if err != nil {
		slog.Error("GetFavouriteCollectionsPage", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	count := len(rows)
	if count > 0 && r.URL.Query().Get("includeHierarchy") == "true" {
		related, err := s.Store.GetFavouriteHierarchy(r.Context(), rows)
		if err != nil {
			slog.Error("GetFavouriteHierarchy", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		rows = append(rows, related...)
	}

	type profileView struct {
		DID         string `json:"did"`
		Handle      string `json:"handle"`
		DisplayName string `json:"displayName,omitempty"`
		Avatar      string `json:"avatar,omitempty"`
	}
	type collectionViewerState struct {
		Favourite string `json:"favourite,omitempty"`
	}
	type collectionView struct {
		URI            string                 `json:"uri"`
		CID            string                 `json:"cid"`
		Author         profileView            `json:"author"`
		Name           string                 `json:"name"`
		Description    string                 `json:"description,omitempty"`
		ParentURI      string                 `json:"parentUri,omitempty"`
		SaveCount      int                    `json:"saveCount,omitempty"`
		FavouriteCount int                    `json:"favouriteCount,omitempty"`
		CreatedAt      string                 `json:"createdAt"`
		LastSavedAt    string                 `json:"lastSavedAt,omitempty"`
		Viewer         *collectionViewerState `json:"viewer,omitempty"`
		collectionPreview
	}

	authorCache := map[string]profileView{}
	previews := s.collectionPreviews(r.Context(), rows, false)

	views := make([]collectionView, 0, len(rows))
	for _, row := range rows {
		author, ok := authorCache[row.AuthorDID]
		if !ok {
			author = profileView{DID: row.AuthorDID}
			if actorRow, err := s.Store.GetActorByDID(r.Context(), row.AuthorDID); err == nil && actorRow != nil {
				author.Handle = actorRow.Handle
				author.DisplayName = actorRow.DisplayName
				author.Avatar = actorRow.Avatar
			}
			authorCache[row.AuthorDID] = author
		}

		cv := collectionView{
			URI:            row.URI,
			CID:            row.CID,
			Author:         author,
			Name:           row.Name,
			Description:    row.Description,
			ParentURI:      row.ParentURI,
			SaveCount:      row.SaveCount,
			FavouriteCount: row.FavouriteCount,
		}
		if row.CreatedAt != nil {
			cv.CreatedAt = row.CreatedAt.UTC().Format(time.RFC3339)
		}
		if row.LastSavedAt != nil {
			cv.LastSavedAt = row.LastSavedAt.UTC().Format(time.RFC3339)
		}
		cv.collectionPreview = previews[row.URI]
		if viewerDID != nil && row.FavouriteURI != nil {
			cv.Viewer = &collectionViewerState{Favourite: *row.FavouriteURI}
		}
		views = append(views, cv)
	}

	type response struct {
		Cursor      string           `json:"cursor,omitempty"`
		Collections []collectionView `json:"collections"`
		Hierarchy   []collectionView `json:"hierarchy,omitempty"`
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response{Cursor: nextCursor, Collections: views[:count], Hierarchy: views[count:]})
}

// xrpcFollowList serves both getFollowers (actors following the subject) and
// getFollows (actors the subject follows); kind is the response array key.
func (s *Server) xrpcFollowList(w http.ResponseWriter, r *http.Request, kind string) {
	viewerDID, err := s.optionalAuth(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	actorParam := r.URL.Query().Get("actor")
	if actorParam == "" {
		http.Error(w, `{"error":"InvalidRequest","message":"actor is required"}`, http.StatusBadRequest)
		return
	}

	var actorDID syntax.DID
	if parsed, err := syntax.ParseDID(actorParam); err == nil {
		actorDID = parsed
	} else if handle, err := syntax.ParseHandle(actorParam); err == nil {
		ident, err := s.Dir.LookupHandle(r.Context(), handle)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(map[string]string{"error": "NotFound", "message": "actor not found"})
			return
		}
		actorDID = ident.DID
	} else {
		http.Error(w, `{"error":"InvalidRequest","message":"invalid actor"}`, http.StatusBadRequest)
		return
	}

	limit := 50
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			limit = max(1, min(n, 100))
		}
	}
	offset := 0
	if c := r.URL.Query().Get("cursor"); c != "" {
		if raw, err := base64.RawURLEncoding.DecodeString(c); err == nil {
			if n, err := strconv.Atoi(string(raw)); err == nil && n > 0 {
				offset = n
			}
		}
	}

	viewerStr := ""
	if viewerDID != nil {
		viewerStr = viewerDID.String()
	}
	if s.denyBlocked(w, r, viewerStr, actorDID.String()) {
		return
	}
	var rows []ActorRow
	if kind == "followers" {
		rows, err = s.Store.GetFollowers(r.Context(), actorDID.String(), limit, offset, viewerStr)
	} else {
		rows, err = s.Store.GetFollows(r.Context(), actorDID.String(), limit, offset, viewerStr)
	}
	if err != nil {
		slog.Error("follow list", "kind", kind, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	type followViewerState struct {
		Following string `json:"following,omitempty"`
	}
	type profileView struct {
		DID         string             `json:"did"`
		Handle      string             `json:"handle"`
		DisplayName string             `json:"displayName,omitempty"`
		Description string             `json:"description,omitempty"`
		Avatar      string             `json:"avatar,omitempty"`
		Supporter   bool               `json:"supporter,omitempty"`
		Viewer      *followViewerState `json:"viewer,omitempty"`
	}
	memberDIDs := make([]string, 0, len(rows))
	for _, row := range rows {
		memberDIDs = append(memberDIDs, row.DID)
	}
	var follows map[string]string
	if viewerDID != nil {
		follows, err = s.Store.FollowURIs(r.Context(), viewerDID.String(), memberDIDs)
		if err != nil {
			slog.Error("hydrate follow state", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}
	supporters, err := s.Store.SupporterDIDs(r.Context(), memberDIDs)
	if err != nil {
		slog.Warn("hydrate supporters", "err", err)
		supporters = map[string]bool{}
	}
	views := make([]profileView, 0, len(rows))
	for _, row := range rows {
		view := profileView{
			DID:         row.DID,
			Handle:      row.Handle,
			DisplayName: row.DisplayName,
			Description: row.Description,
			Avatar:      row.Avatar,
			Supporter:   supporters[row.DID],
		}
		if uri := follows[row.DID]; uri != "" {
			view.Viewer = &followViewerState{Following: uri}
		}
		views = append(views, view)
	}

	resp := map[string]any{kind: views}
	if len(rows) == limit {
		resp["cursor"] = base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset + len(rows))))
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

func (s *Server) XRPCGetRelatedSaves(w http.ResponseWriter, r *http.Request) {
	viewerDID, err := s.optionalAuth(r)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": err.Error()})
		return
	}

	uri := r.URL.Query().Get("uri")
	if uri == "" {
		http.Error(w, `{"error":"InvalidRequest","message":"uri is required"}`, http.StatusBadRequest)
		return
	}

	limit := 50
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			limit = max(1, min(n, 100))
		}
	}

	offset := 0
	if c := r.URL.Query().Get("cursor"); c != "" {
		if raw, err := base64.RawURLEncoding.DecodeString(c); err == nil {
			if n, err := strconv.Atoi(string(raw)); err == nil && n > 0 {
				offset = n
			}
		}
	}

	viewerStr := ""
	if viewerDID != nil {
		viewerStr = viewerDID.String()
	}

	page, err := s.Store.GetRelatedSavesPageByURI(r.Context(), uri, viewerStr, limit, offset)
	if err != nil {
		slog.Error("GetRelatedSavesByURI", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	saveRows := page.Rows

	authorCache := map[string]profileView{}
	for _, row := range saveRows {
		if _, ok := authorCache[row.AuthorDID]; ok {
			continue
		}
		pv := profileView{DID: row.AuthorDID}
		if actorRow, err := s.Store.GetActorByDID(r.Context(), row.AuthorDID); err == nil && actorRow != nil {
			pv.Handle = actorRow.Handle
			pv.DisplayName = actorRow.DisplayName
			pv.Avatar = actorRow.Avatar
		}
		authorCache[row.AuthorDID] = pv
	}

	views := make([]saveView, 0, len(saveRows))
	for _, row := range saveRows {
		views = append(views, buildSaveView(row, authorCache[row.AuthorDID], viewerDID != nil, s.CDNBaseURL))
	}
	if err := s.hydrateLabels(r.Context(), views); err != nil {
		slog.Error("hydrateLabels", "endpoint", "getRelatedSaves", "err", err)
	}
	if err := hydrateSuspected(r.Context(), s.Store, views); err != nil {
		slog.Error("hydrateSuspected", "endpoint", "getRelatedSaves", "err", err)
	}

	var nextCursor string
	if page.HasMore {
		nextCursor = base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset + len(saveRows))))
	}

	type response struct {
		Cursor string     `json:"cursor,omitempty"`
		Saves  []saveView `json:"saves"`
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response{Cursor: nextCursor, Saves: views})
}

func (s *Server) XRPCGetFeed(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	viewerDID, err := s.optionalAuth(r)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": err.Error()})
		return
	}

	limit := 50
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			limit = max(1, min(n, 100))
		}
	}

	alpha := 0.0
	if p := r.URL.Query().Get("personalized"); p != "" {
		if f, err := strconv.ParseFloat(p, 64); err == nil {
			alpha = max(-1.0, min(f, 1.0))
		}
	}

	viewerStr := ""
	if viewerDID != nil {
		viewerStr = viewerDID.String()
	} else {
		alpha = 0
	}

	requestedMode := requestedFeedCursorMode(alpha)
	writeInvalidRequest := func(message string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": "InvalidRequest", "message": message})
	}
	collectionURI := r.URL.Query().Get("collection")
	if collectionURI != "" {
		if viewerDID == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": "Sign in to use a collection feed."})
			return
		}
		uri, err := syntax.ParseATURI(collectionURI)
		if err != nil || uri.Collection().String() != "is.currents.feed.collection" || uri.RecordKey().String() == "" || alpha != 0 {
			writeInvalidRequest("invalid collection feed parameters")
			return
		}
		requestedMode = feedCursorModeCollection
	}
	cursorState := feedCursor{Version: 1, Mode: requestedMode}
	if c := r.URL.Query().Get("cursor"); c != "" {
		decoded, err := decodeFeedCursor(c)
		if err != nil {
			writeInvalidRequest("invalid cursor")
			return
		}
		if err := decoded.validateForMode(requestedMode); err != nil ||
			(requestedMode == feedCursorModeCollection && decoded.CollectionURI != collectionURI) {
			writeInvalidRequest("invalid cursor")
			return
		}
		cursorState = decoded
	}

	excludeSaved := r.URL.Query().Get("excludeSaved") == "true" && viewerDID != nil
	// Assign before retrieval. The baseline uses identical ranking in both arms.
	var assignment *experimentAssignment
	if alpha == 1 && excludeSaved {
		assignment = s.assignExperiment(r, viewerStr)
	}
	loadGlobalPool := func(limit int) (*feedCandidatePool, error) {
		pool := &feedCandidatePool{Offset: cursorState.GlobalOffset}
		// Existing v1 cursors retain their offset-based live ranking. New sessions
		// use a persisted generation as soon as the first background build is ready.
		if cursorState.SnapshotID != 0 || r.URL.Query().Get("cursor") == "" {
			page, err := s.Store.GetGlobalFeedPage(r.Context(), viewerStr, excludeSaved, cursorState.SnapshotID, cursorState.GlobalOffset, limit+1)
			if err != nil {
				return nil, err
			}
			cursorState.SnapshotID = page.SnapshotID
			pool.Items, pool.Positions = page.Rows, page.Positions
		}
		if cursorState.SnapshotID == 0 {
			var err error
			pool.Items, err = s.Store.GetGlobalFeedSaves(r.Context(), viewerStr, excludeSaved, limit+1, cursorState.GlobalOffset)
			if err != nil {
				return nil, err
			}
		}
		pool.More = len(pool.Items) > limit
		if pool.More {
			pool.Items = pool.Items[:limit]
			if len(pool.Positions) > 0 {
				pool.Positions = pool.Positions[:limit]
			}
		}
		return pool, nil
	}
	writeExpiredCursor := func(err error) bool {
		if !errors.Is(err, errFeedCursorExpired) {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": "ExpiredCursor", "message": "The feed has refreshed. Refresh to load the latest images."})
		return true
	}

	var saveRows []SaveRow
	nextCursor := ""
	personalizedWeight := alpha
	if personalizedWeight < 0 {
		personalizedWeight = -personalizedWeight
	}

	if requestedMode == feedCursorModeCollection {
		saveRows, nextCursor, err = s.Store.collectionFeedPage(r.Context(), collectionURI, viewerStr, excludeSaved, limit, cursorState)
		if err != nil {
			slog.Error("collection feed", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	} else if requestedMode != feedCursorModeGlobal {
		strictPersonalized := personalizedWeight >= 1.0
		fetchLimit := feedPoolFetchLimit(limit)
		personalizedPools := make([]*feedCandidatePool, 0, feedPersonalizedPoolCount)

		// Per-request variety: mint a seed on the first page, carry it across pages.
		// selectRng samples the source collections; mixRng drives pool interleaving.
		if cursorState.Seed == 0 {
			cursorState.Seed = newFeedSeed()
		}
		selectRng := rand.New(rand.NewSource(cursorState.Seed))
		mixRng := rand.New(rand.NewSource(cursorState.Seed ^ feedMixSeedSalt))
		loadPersonalizedPool := func(pool *feedCandidatePool, embedding []float32) error {
			candidates, err := s.Store.SearchSavesByEmbedding(r.Context(), embedding, viewerStr, excludeSaved, fetchLimit+1, pool.Offset)
			if err != nil {
				return err
			}
			pool.More = len(candidates) > fetchLimit
			if pool.More {
				candidates = candidates[:fetchLimit]
			}
			pool.Items = candidates
			return nil
		}
		var poolLoads sync.WaitGroup
		appendPersonalizedPool := func(key string, embedding []float32, offset int) error {
			pool := &feedCandidatePool{Key: key, Offset: offset}
			if requestedMode == feedCursorModePositive {
				// Reserve the position before starting work: completion order must not
				// change seeded mixing or cursor offsets. At most three searches run.
				personalizedPools = append(personalizedPools, pool)
				poolLoads.Go(func() {
					if err := loadPersonalizedPool(pool, embedding); err != nil {
						slog.Error("SearchSavesByEmbedding (feed)", "collection", key, "err", err)
					}
				})
				return nil
			}
			// New worlds chooses its next cluster only after a successful search.
			if err := loadPersonalizedPool(pool, embedding); err != nil {
				return err
			}
			if len(pool.Items) > 0 {
				personalizedPools = append(personalizedPools, pool)
			}
			return nil
		}

		switch requestedMode {
		case feedCursorModePositive:
			offsets := make(map[string]int, len(cursorState.Collections))
			for _, col := range cursorState.Collections {
				offsets[col.URI] = col.Offset
			}

			if len(cursorState.Collections) > 0 {
				uris := make([]string, 0, len(cursorState.Collections))
				for _, col := range cursorState.Collections {
					uris = append(uris, col.URI)
				}
				cols, err := s.Store.GetCollectionsByURIs(r.Context(), uris)
				if err != nil {
					slog.Error("GetCollectionsByURIs", "err", err)
					http.Error(w, "internal error", http.StatusInternalServerError)
					return
				}
				for _, col := range cols {
					if err := appendPersonalizedPool(col.URI, col.Embedding, offsets[col.URI]); err != nil {
						slog.Error("SearchSavesByEmbedding (feed)", "collection", col.URI, "err", err)
						continue
					}
				}
			}

			if len(cursorState.Collections) == 0 && !cursorState.Initialized {
				cands, err := s.Store.GetCollectionsByImportance(r.Context(), viewerStr, feedCollectionCandidatePool)
				if err != nil {
					slog.Error("GetCollectionsByImportance", "err", err)
					http.Error(w, "internal error", http.StatusInternalServerError)
					return
				}
				for _, col := range sampleCollections(cands, feedPersonalizedPoolCount, selectRng) {
					start := seededStartOffset(cursorState.Seed, col.URI, feedVarietyWindow)
					if err := appendPersonalizedPool(col.URI, col.Embedding, start); err != nil {
						slog.Error("SearchSavesByEmbedding (feed)", "collection", col.URI, "err", err)
						continue
					}
				}
			}
		case feedCursorModeNegative:
			offsets := make(map[string]int, len(cursorState.Seeds))
			for _, seed := range cursorState.Seeds {
				offsets[seed.VisualIdentityID] = seed.Offset
			}

			if len(cursorState.Seeds) > 0 {
				seedIDs := make([]string, 0, len(cursorState.Seeds))
				for _, seed := range cursorState.Seeds {
					seedIDs = append(seedIDs, seed.VisualIdentityID)
				}
				seeds, err := s.Store.GetVisualIdentityEmbeddingsByIDs(r.Context(), seedIDs)
				if err != nil {
					slog.Error("GetVisualIdentityEmbeddingsByIDs", "err", err)
					http.Error(w, "internal error", http.StatusInternalServerError)
					return
				}
				for _, seed := range seeds {
					if err := appendPersonalizedPool(seed.ID, seed.Embedding, offsets[seed.ID]); err != nil {
						slog.Error("SearchSavesByEmbedding (feed)", "seed", seed.ID, "err", err)
						continue
					}
				}
			}

			if len(cursorState.Seeds) == 0 && !cursorState.Initialized {
				cands, err := s.Store.GetCollectionsByImportance(r.Context(), viewerStr, feedCollectionCandidatePool)
				if err != nil {
					slog.Error("GetCollectionsByImportance", "err", err)
					http.Error(w, "internal error", http.StatusInternalServerError)
					return
				}
				viewerClusterIDs, err := s.Store.GetViewerClusterIDs(r.Context(), viewerStr)
				if err != nil {
					slog.Error("GetViewerClusterIDs", "err", err)
					http.Error(w, "internal error", http.StatusInternalServerError)
					return
				}
				selectedClusterIDs := make([]string, 0, feedPersonalizedPoolCount)
				for _, col := range sampleCollections(cands, feedPersonalizedPoolCount, selectRng) {
					excludedClusterIDs := make([]string, 0, len(viewerClusterIDs)+len(selectedClusterIDs))
					excludedClusterIDs = append(excludedClusterIDs, viewerClusterIDs...)
					excludedClusterIDs = append(excludedClusterIDs, selectedClusterIDs...)

					medoid, err := s.Store.GetNearestClusterMedoid(r.Context(), col.Embedding, excludedClusterIDs)
					if err != nil {
						slog.Error("GetNearestClusterMedoid", "collection", col.URI, "err", err)
						continue
					}
					if medoid == nil {
						continue
					}
					start := seededStartOffset(cursorState.Seed, medoid.VisualIdentityID, feedVarietyWindow)
					if err := appendPersonalizedPool(medoid.VisualIdentityID, medoid.Embedding, start); err != nil {
						slog.Error("SearchSavesByEmbedding (feed)", "seed", medoid.VisualIdentityID, "err", err)
						continue
					}
					selectedClusterIDs = append(selectedClusterIDs, medoid.ClusterID)
				}
			}
		}

		poolLoads.Wait()
		personalizedPools = slices.DeleteFunc(personalizedPools, func(pool *feedCandidatePool) bool {
			return len(pool.Items) == 0
		})
		if len(personalizedPools) > 0 {
			colWeight := personalizedWeight / float64(len(personalizedPools))
			for _, pool := range personalizedPools {
				pool.Weight = colWeight
			}
		}

		pools := make([]*feedCandidatePool, 0, len(personalizedPools)+1)
		pools = append(pools, personalizedPools...)

		globalWeight := 1.0 - personalizedWeight
		useGlobal := globalWeight > 0
		if len(personalizedPools) == 0 && !strictPersonalized {
			globalWeight = 1.0
			useGlobal = true
		}

		if useGlobal {
			global, err := loadGlobalPool(fetchLimit)
			if err != nil {
				if writeExpiredCursor(err) {
					return
				}
				slog.Error("GetGlobalFeedSaves", "err", err)
			} else {
				global.Weight = globalWeight
				pools = append(pools, global)
			}
		}

		saveRows = buildFeedPage(mixRng, pools, limit)

		nextState := feedCursor{Version: 1, Mode: requestedMode, Initialized: true, Seed: cursorState.Seed, SnapshotID: cursorState.SnapshotID, GlobalOffset: cursorState.GlobalOffset}
		hasMore := false
		for _, pool := range pools {
			if pool.Key == "" {
				nextState.GlobalOffset = pool.nextOffset()
			}
			if !pool.hasMoreAfterPage() {
				continue
			}
			hasMore = true
			if pool.Key == "" {
				continue
			}
			switch requestedMode {
			case feedCursorModePositive:
				nextState.Collections = append(nextState.Collections, feedCursorCollection{URI: pool.Key, Offset: pool.nextOffset()})
			case feedCursorModeNegative:
				nextState.Seeds = append(nextState.Seeds, feedCursorSeed{VisualIdentityID: pool.Key, Offset: pool.nextOffset()})
			}
		}
		if hasMore {
			nextCursor, err = encodeFeedCursor(nextState)
			if err != nil {
				slog.Error("encodeFeedCursor", "err", err)
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
		}
	} else {
		pool, err := loadGlobalPool(limit)
		if err != nil {
			if writeExpiredCursor(err) {
				return
			}
			slog.Error("GetGlobalFeedSaves", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		pool.Weight = 1
		saveRows = buildFeedPage(nil, []*feedCandidatePool{pool}, limit)
		if pool.hasMoreAfterPage() {
			nextCursor, err = encodeFeedCursor(feedCursor{Version: 1, Mode: feedCursorModeGlobal, GlobalOffset: pool.nextOffset(), SnapshotID: cursorState.SnapshotID})
			if err != nil {
				slog.Error("encodeFeedCursor", "err", err)
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
		}
	}

	authorCache := map[string]profileView{}
	for _, row := range saveRows {
		if _, ok := authorCache[row.AuthorDID]; ok {
			continue
		}
		pv := profileView{DID: row.AuthorDID}
		if actorRow, err := s.Store.GetActorByDID(r.Context(), row.AuthorDID); err == nil && actorRow != nil {
			pv.Handle = actorRow.Handle
			pv.DisplayName = actorRow.DisplayName
			pv.Avatar = actorRow.Avatar
		}
		authorCache[row.AuthorDID] = pv
	}

	views := make([]saveView, 0, len(saveRows))
	for _, row := range saveRows {
		views = append(views, buildSaveView(row, authorCache[row.AuthorDID], viewerDID != nil, s.CDNBaseURL))
	}
	if err := s.hydrateLabels(r.Context(), views); err != nil {
		slog.Error("hydrateLabels", "endpoint", "getFeed", "err", err)
	}
	if err := hydrateSuspected(r.Context(), s.Store, views); err != nil {
		slog.Error("hydrateSuspected", "endpoint", "getFeed", "err", err)
	}

	if assignment != nil {
		s.measureFeed(w, r, viewerStr, assignment, cursorState.Seed, saveRows, time.Since(started))
	}
	type response struct {
		Cursor string     `json:"cursor,omitempty"`
		Feed   []saveView `json:"feed"`
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response{Cursor: nextCursor, Feed: views})
}

func (s *Server) XRPCGetSaves(w http.ResponseWriter, r *http.Request) {
	viewerDID, err := s.optionalAuth(r)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "AuthRequired", "message": err.Error()})
		return
	}

	uris := r.URL.Query()["uris"]
	if len(uris) == 0 {
		http.Error(w, `{"error":"InvalidRequest","message":"uris is required"}`, http.StatusBadRequest)
		return
	}
	if len(uris) > 25 {
		http.Error(w, `{"error":"InvalidRequest","message":"at most 25 uris allowed"}`, http.StatusBadRequest)
		return
	}
	for _, u := range uris {
		if _, err := syntax.ParseATURI(u); err != nil {
			http.Error(w, `{"error":"InvalidRequest","message":"invalid at-uri"}`, http.StatusBadRequest)
			return
		}
	}

	viewerStr := ""
	if viewerDID != nil {
		viewerStr = viewerDID.String()
	}

	saveRows, err := s.Store.GetSavesByURIs(r.Context(), uris, viewerStr)
	if err != nil {
		slog.Error("GetSavesByURIs", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	authorCache := map[string]profileView{}
	for _, row := range saveRows {
		if _, ok := authorCache[row.AuthorDID]; ok {
			continue
		}
		pv := profileView{DID: row.AuthorDID}
		if actorRow, err := s.Store.GetActorByDID(r.Context(), row.AuthorDID); err == nil && actorRow != nil {
			pv.Handle = actorRow.Handle
			pv.DisplayName = actorRow.DisplayName
			pv.Avatar = actorRow.Avatar
		}
		authorCache[row.AuthorDID] = pv
	}

	byURI := map[string]saveView{}
	for _, row := range saveRows {
		byURI[row.URI] = buildSaveView(row, authorCache[row.AuthorDID], viewerDID != nil, s.CDNBaseURL)
	}

	views := make([]saveView, 0, len(saveRows))
	for _, u := range uris {
		if sv, ok := byURI[u]; ok {
			views = append(views, sv)
		}
	}
	if err := s.hydrateLabels(r.Context(), views); err != nil {
		slog.Error("hydrateLabels", "endpoint", "getSaves", "err", err)
	}
	if err := hydrateSuspected(r.Context(), s.Store, views); err != nil {
		slog.Error("hydrateSuspected", "endpoint", "getSaves", "err", err)
	}

	type response struct {
		Saves []saveView `json:"saves"`
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response{Saves: views})
}
