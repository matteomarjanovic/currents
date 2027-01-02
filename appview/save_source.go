package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bluesky-social/indigo/atproto/syntax"
	"github.com/hashicorp/golang-lru/v2/expirable"
)

type sourcePreview struct {
	URI         string `json:"uri"`
	CID         string `json:"cid"`
	Status      string `json:"status"`
	Handle      string `json:"handle,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
	Avatar      string `json:"avatar,omitempty"`
	Text        string `json:"text,omitempty"`
}

// Only public metadata is shared. Check the viewer's access to both accounts
// on every request. The web URL distinguishes galleries containing the same photo.
var sourceCache = expirable.NewLRU[[3]string, sourcePreview](1024, nil, 2*time.Minute)

func (s *Server) APISaveSource(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	viewer, err := s.optionalAuth(r)
	if err != nil {
		http.Error(w, "invalid session", 401)
		return
	}
	var did string
	if viewer != nil {
		did = viewer.String()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := s.Store.GetSavesByURIs(ctx, []string{r.URL.Query().Get("uri")}, did)
	if err != nil {
		http.Error(w, "could not load save", 500)
		return
	}
	if len(rows) == 0 || rows[0].OriginAtprotoCID == "" {
		http.NotFound(w, r)
		return
	}
	row := rows[0]
	uri, err := syntax.ParseATURI(row.OriginAtprotoURI)
	if err != nil || !uri.Authority().IsDID() || uri.RecordKey() == "" {
		http.NotFound(w, r)
		return
	}
	if s.denyBlocked(w, r, did, uri.Authority().String()) {
		return
	}

	key := [3]string{row.OriginAtprotoURI, row.OriginAtprotoCID, row.OriginURL}
	preview, ok := sourceCache.Get(key)
	if !ok {
		preview = s.resolveSource(ctx, uri, row.OriginAtprotoCID, row.OriginURL)
		// Do not retain oversized fields from unvalidated third-party records.
		preview.Text = fmt.Sprintf("%.512s", strings.TrimSpace(preview.Text))
		preview.DisplayName = fmt.Sprintf("%.128s", preview.DisplayName)
		if ctx.Err() == nil && preview.Status != "unavailable" {
			sourceCache.Add(key, preview)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(preview)
}

// Never fetch originUrl. Only talk to known appviews or the DID's public
// repository, without viewer credentials, using the existing restricted dialer.
func readSourceJSON(ctx context.Context, endpoint string, args url.Values, out any) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+args.Encode(), nil)
	if err != nil || req.URL.Scheme != "https" || req.URL.User != nil {
		return false
	}
	res, err := urlFetchClient.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out) == nil
}

type sourcePost struct {
	URI    string
	CID    string
	Labels []labelView
	Record struct{ Text string }
	Author struct {
		DID         string
		Handle      string
		DisplayName string
		Avatar      string
		Labels      []labelView
	}
}

func (s *Server) resolveSource(ctx context.Context, uri syntax.ATURI, cid, web string) sourcePreview {
	preview := sourcePreview{URI: uri.String(), CID: cid, Status: "unavailable"}
	did := uri.Authority().String()
	nsid := uri.Collection().String()
	link, _ := url.Parse(web)
	switch nsid {
	case "app.bsky.feed.post":
		apis := []string{"https://public.api.bsky.app"}
		if link != nil {
			switch link.Hostname() {
			case "northsky.app", "blacksky.community":
				apis = []string{"https://api.blacksky.community"}
			case "mu.social":
				apis = append(apis, "https://api.eurosky.network")
			}
		}
		for _, api := range apis {
			var response struct{ Posts []sourcePost }
			if !readSourceJSON(ctx, api+"/xrpc/app.bsky.feed.getPosts", url.Values{"uris": {uri.String()}}, &response) || len(response.Posts) == 0 {
				continue
			}
			post := response.Posts[0]
			if post.URI != uri.String() || post.Author.DID != did {
				return preview
			}
			for _, l := range append(post.Labels, post.Author.Labels...) {
				switch l.Val {
				case "!hide", "!warn", "!no-unauthenticated", "porn", "sexual", "nudity", "graphic-media":
					preview.Status = "restricted"
					return preview
				}
			}
			if post.CID != cid {
				preview.Status = "changed"
				return preview
			}
			preview.Status = "ok"
			preview.Handle = post.Author.Handle
			preview.DisplayName = post.Author.DisplayName
			if strings.HasPrefix(post.Author.Avatar, "https://cdn.bsky.app/img/avatar/") {
				preview.Avatar = post.Author.Avatar
			}
			preview.Text = post.Record.Text
			return preview
		}
		return preview
	case "site.standard.document", "pub.leaflet.document", "blog.pckt.document", "social.grain.photo", "app.bsky.actor.profile":
	default:
		preview.Status = "unknown"
		return preview
	}

	ident, err := s.Dir.LookupDID(ctx, syntax.DID(did))
	if err != nil || ident.PDSEndpoint() == "" {
		return preview
	}
	read := func(collection, key string) (repositoryRecord, bool) {
		var rec repositoryRecord
		ok := readSourceJSON(ctx, strings.TrimRight(ident.PDSEndpoint(), "/")+"/xrpc/com.atproto.repo.getRecord", url.Values{"repo": {did}, "collection": {collection}, "rkey": {key}}, &rec)
		return rec, ok && rec.URI == "at://"+did+"/"+collection+"/"+key
	}
	rec, ok := read(nsid, uri.RecordKey().String())
	if !ok {
		return preview
	}
	if rec.CID != cid {
		preview.Status = "changed"
		return preview
	}
	if _, labeled := rec.Value["labels"]; labeled {
		preview.Status = "restricted"
		return preview
	}
	preview.Status = "ok"
	preview.Handle = ident.Handle.String()
	if preview.Handle == "handle.invalid" {
		preview.Handle = ""
	}
	if nsid == "social.grain.photo" && link != nil && link.Host == "grain.social" {
		path := strings.Split(strings.Trim(link.Path, "/"), "/")
		if len(path) == 4 && path[0] == "profile" && (path[1] == did || path[1] == preview.Handle) && path[2] == "gallery" {
			if gallery, ok := read("social.grain.gallery", path[3]); ok && gallery.Value["labels"] == nil {
				_ = json.Unmarshal(gallery.Value["title"], &preview.Text)
			}
		}
	} else if nsid == "app.bsky.actor.profile" {
		_ = json.Unmarshal(rec.Value["displayName"], &preview.DisplayName)
	} else {
		_ = json.Unmarshal(rec.Value["title"], &preview.Text)
	}
	return preview
}
