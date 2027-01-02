package main

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// Per-user general preferences. Server-backed so they follow the user across
// browsers and devices (web + mobile). Distinct from moderation prefs, which
// gate content visibility; these are UI/rendering preferences.

// UserPrefs mirrors the JSON shape consumed by the web client.
type UserPrefs struct {
	PostLinkApp              string `json:"postLinkApp"`
	GifAutoplay              bool   `json:"gifAutoplay"`
	OrganizeCollectionSort   string `json:"organizeCollectionSort"`
	OrganizeSidebarAutoClose bool   `json:"organizeSidebarAutoClose"`
	SaveSuggestionMode       string `json:"saveSuggestionMode"`
	LastSaveRemovalAction    string `json:"lastSaveRemovalAction"`
}

// defaultUserPrefs is returned for users with no stored row. Kept in sync with
// the DB column defaults in migrations 042, 048, 050, 052, and 053.
var defaultUserPrefs = UserPrefs{
	GifAutoplay:            true,
	OrganizeCollectionSort: "name",
	SaveSuggestionMode:     "recommended-then-last-used",
	LastSaveRemovalAction:  "ask",
}

func validSaveSuggestionMode(mode string) bool {
	return mode == "last-used" || mode == "recommended" || mode == "recommended-then-last-used"
}

func validLastSaveRemovalAction(action string) bool {
	return action == "ask" || action == "move-to-profile" || action == "delete"
}

func (s *Server) APIGetPreferences(w http.ResponseWriter, r *http.Request) {
	did, _, _ := s.currentSessionDID(r)
	if did == nil {
		http.Error(w, "not authenticated", http.StatusUnauthorized)
		return
	}
	prefs, err := s.Store.GetUserPrefs(r.Context(), did.String())
	if err != nil {
		http.Error(w, fmt.Sprintf("loading preferences: %s", err), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(prefs)
}

func (s *Server) APIPutPreferences(w http.ResponseWriter, r *http.Request) {
	did, _, _ := s.currentSessionDID(r)
	if did == nil {
		http.Error(w, "not authenticated", http.StatusUnauthorized)
		return
	}
	// Treat PUT as a field-wise update so older mobile clients that only know
	// gifAutoplay do not reset newer preferences.
	var patch struct {
		PostLinkApp              *string `json:"postLinkApp"`
		GifAutoplay              *bool   `json:"gifAutoplay"`
		OrganizeCollectionSort   *string `json:"organizeCollectionSort"`
		OrganizeSidebarAutoClose *bool   `json:"organizeSidebarAutoClose"`
		SaveSuggestionMode       *string `json:"saveSuggestionMode"`
		LastSaveRemovalAction    *string `json:"lastSaveRemovalAction"`
	}
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	prefs, err := s.Store.GetUserPrefs(r.Context(), did.String())
	if err != nil {
		http.Error(w, fmt.Sprintf("loading preferences: %s", err), http.StatusInternalServerError)
		return
	}
	if patch.PostLinkApp != nil {
		switch *patch.PostLinkApp {
		case "", "bsky.app", "mu.social", "witchsky.app", "northsky.app", "blacksky.community", "anisota.net", "tokimeki.blue":
			prefs.PostLinkApp = *patch.PostLinkApp
		default:
			http.Error(w, "invalid postLinkApp", http.StatusBadRequest)
			return
		}
	}
	if patch.GifAutoplay != nil {
		prefs.GifAutoplay = *patch.GifAutoplay
	}
	if patch.OrganizeCollectionSort != nil {
		if *patch.OrganizeCollectionSort != "name" && *patch.OrganizeCollectionSort != "recent" {
			http.Error(w, "invalid organizeCollectionSort", http.StatusBadRequest)
			return
		}
		prefs.OrganizeCollectionSort = *patch.OrganizeCollectionSort
	}
	if patch.OrganizeSidebarAutoClose != nil {
		prefs.OrganizeSidebarAutoClose = *patch.OrganizeSidebarAutoClose
	}
	if patch.SaveSuggestionMode != nil {
		if !validSaveSuggestionMode(*patch.SaveSuggestionMode) {
			http.Error(w, "invalid saveSuggestionMode", http.StatusBadRequest)
			return
		}
		prefs.SaveSuggestionMode = *patch.SaveSuggestionMode
	}
	if patch.LastSaveRemovalAction != nil {
		if !validLastSaveRemovalAction(*patch.LastSaveRemovalAction) {
			http.Error(w, "invalid lastSaveRemovalAction", http.StatusBadRequest)
			return
		}
		prefs.LastSaveRemovalAction = *patch.LastSaveRemovalAction
	}
	if err := s.Store.SetUserPrefs(r.Context(), did.String(), prefs); err != nil {
		http.Error(w, fmt.Sprintf("saving preferences: %s", err), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
