package main

import (
	"context"
	"errors"
	"slices"

	"github.com/bluesky-social/indigo/atproto/atclient"
	"github.com/bluesky-social/indigo/atproto/syntax"
	"github.com/ipfs/go-cid"
)

const maxCoverSaves = 4

func ownSave(did, uri string) bool {
	p, err := syntax.ParseATURI(uri)
	return err == nil && p.Authority().String() == did && p.Collection().String() == saveNSID && p.RecordKey().String() != ""
}

// Like collection.parent, the CID records the version selected. Resolve by URI
// so later metadata edits don't invalidate the cover. Saves may arrive later.
func coverURIs(did string, refs []strongRef) []string {
	if len(refs) > maxCoverSaves {
		return nil
	}
	var uris []string
	for _, ref := range refs {
		if c, err := cid.Decode(ref.CID); err == nil && c.Version() == 1 && ownSave(did, ref.URI) {
			uris = append(uris, ref.URI)
		}
	}
	return uris
}

type coverImage struct {
	uri, blob, source string
}

// One lookup per page, limited to explicit picks. Always check membership and
// takedowns again, including for covers authored by other clients.
func (m *PgStore) coverImages(ctx context.Context, collections []CollectionRow) (map[string][]coverImage, error) {
	var roots, picks []string
	for _, c := range collections {
		for _, uri := range c.CoverSaves {
			roots = append(roots, c.URI)
			picks = append(picks, uri)
		}
	}
	if len(picks) == 0 {
		return nil, nil
	}
	rows, err := m.pool.Query(ctx, `
		SELECT c.uri, s.uri, s.pds_blob_cid, src.uri
		FROM unnest($1::text[], $2::text[]) WITH ORDINALITY AS p(root, pick, pos)
		JOIN collection c ON c.uri = p.root
		JOIN save s ON s.uri = p.pick AND s.author_did = c.author_did
		JOIN collection src ON src.uri = s.collection_uri AND src.author_did = c.author_did
		WHERE (src.uri = c.uri OR (c.parent_uri IS NULL AND src.parent_uri = c.uri))
		  AND src.cid IS NOT NULL AND s.content_nsid = 'is.currents.content.image' AND s.pds_blob_cid <> ''
		  AND NOT EXISTS (SELECT 1 FROM collection_delete_job j WHERE j.collection_uri IN (src.uri, c.uri, c.parent_uri))
		  AND NOT EXISTS (SELECT 1 FROM blob_moderation_state b WHERE b.blob_cid = s.pds_blob_cid AND b.harm_state = 'blocked')
		ORDER BY p.pos`, roots, picks)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][]coverImage)
	for rows.Next() {
		var root string
		var img coverImage
		if err := rows.Scan(&root, &img.uri, &img.blob, &img.source); err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(out[root], func(other coverImage) bool { return other.blob == img.blob }) {
			out[root] = append(out[root], img)
		}
	}
	return out, rows.Err()
}

var errCoverUnavailable = errors.New("Choose up to four different images still saved in this collection or its sections.")

// Check the live repository before writing. Older indexed saves have no record
// CID, and a move or image change may not have reached the index yet.
func (m *PgStore) coverRefs(ctx context.Context, client *atclient.APIClient, did, root string, picks []string) ([]strongRef, error) {
	if len(picks) > maxCoverSaves {
		return nil, errCoverUnavailable
	}
	for _, uri := range picks {
		if !ownSave(did, uri) {
			return nil, errCoverUnavailable
		}
	}
	images, err := m.coverImages(ctx, []CollectionRow{{URI: root, CoverSaves: picks}})
	if err != nil {
		return nil, err
	}
	if len(images[root]) != len(picks) {
		return nil, errCoverUnavailable
	}
	var refs []strongRef
	checked := map[string]bool{root: true}
	for _, img := range images[root] {
		var rec repositoryRecord
		if err := client.Get(ctx, "com.atproto.repo.getRecord", map[string]any{"repo": did, "collection": saveNSID, "rkey": rkeyFromURI(img.uri)}, &rec); err != nil {
			return nil, err
		}
		content, err := decodeSaveImageContent(rec.Value["content"])
		if err != nil || content == nil || content.Image.Ref["$link"] != img.blob || recordRef(rec, "collection") != img.source || rec.CID == "" {
			return nil, errCoverUnavailable
		}
		if !checked[img.source] {
			var section repositoryRecord
			if err := client.Get(ctx, "com.atproto.repo.getRecord", map[string]any{"repo": did, "collection": collectionNSID, "rkey": rkeyFromURI(img.source)}, &section); err != nil {
				return nil, err
			}
			if recordRef(section, "parent") != root {
				return nil, errCoverUnavailable
			}
			checked[img.source] = true
		}
		refs = append(refs, strongRef{URI: img.uri, CID: rec.CID})
	}
	return refs, nil
}
