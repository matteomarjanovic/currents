package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

//go:embed pdq.sql
var pdqSchema string

const pdqMaxDistance = 64

type pdqFingerprint struct {
	bits    pgtype.Bits
	quality int
}

func fetchPDQ(ctx context.Context, endpoint string, data []byte) (pdqFingerprint, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/fingerprint", bytes.NewReader(data))
	if err != nil {
		return pdqFingerprint{}, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return pdqFingerprint{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return pdqFingerprint{}, &remoteHTTPError{operation: "PDQ worker", status: resp.StatusCode}
	}
	var result struct {
		Hash    string `json:"hash"`
		Quality *int   `json:"quality"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return pdqFingerprint{}, err
	}
	raw, err := hex.DecodeString(result.Hash)
	if err != nil || len(raw) != 32 || result.Quality == nil || *result.Quality < 0 || *result.Quality > 100 {
		return pdqFingerprint{}, errors.New("invalid PDQ response")
	}
	return pdqFingerprint{bits: pgtype.Bits{Bytes: raw, Len: 256, Valid: true}, quality: *result.Quality}, nil
}

// Match only the founding fingerprint. A better display copy may replace the
// canonical save but must not extend the matching radius through a chain.
func (m *PgStore) assignPDQ(ctx context.Context, source BlobSourceCandidate, cid string, image *ImageEmbedding, hash pdqFingerprint) error {
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// Two different CIDs can arrive concurrently and be near copies. Serialize
	// matching and publication across ingestion and repair, after network I/O.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('currents.pdq'))"); err != nil {
		return err
	}
	var id string
	err = tx.QueryRow(ctx, `
		SELECT uri, author_did, COALESCE(visual_identity_id::text, '')
		FROM save WHERE pds_blob_cid=$1
		ORDER BY visual_identity_id IS NULL, (uri=$2) DESC, uri
		LIMIT 1 FOR UPDATE`, cid, source.URI).Scan(&source.URI, &source.AuthorDID, &id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // Deleted or replaced while fetching the blob.
	}
	if err != nil {
		return err
	}

	// Featureless images can have identical hashes for unrelated solid colors.
	// Keep exact-CID reuse but abstain from perceptual matching at zero quality.
	if id == "" && hash.quality > 0 {
		// Rank the few matching hashes first. Joining the whole identity
		// table before the distance check made PostgreSQL scan both tables.
		// Keep every hit so a retired anchor can't mask the next live one.
		err = tx.QueryRow(ctx, `
			SELECT vi.id FROM unnest(ARRAY(
				SELECT p.visual_identity_id FROM visual_identity_pdq p
				WHERE p.anchor AND p.quality > 0
				  AND bit_count(p.fingerprint # $1::bit(256)) <= $2
				ORDER BY bit_count(p.fingerprint # $1::bit(256)), p.visual_identity_id
			)) WITH ORDINALITY AS hit(id, ord)
			JOIN visual_identity vi ON vi.id=hit.id
			WHERE vi.canonical_save_uri IS NOT NULL
			ORDER BY hit.ord
			LIMIT 1 FOR UPDATE OF vi`, hash.bits, pdqMaxDistance).Scan(&id)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	anchor := id == ""
	if anchor {
		id, err = createVI(ctx, tx, source.AuthorDID, cid, image.Embedding, image.UMAPEmbedding, image.JunkScore)
		if err != nil {
			return err
		}
		if err := setVIColors(ctx, tx, id, image.DominantColors); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO visual_identity_pdq (visual_identity_id, blob_cid, fingerprint, quality, anchor)
		VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (visual_identity_id,blob_cid) DO NOTHING`, id, cid, hash.bits, hash.quality, anchor); err != nil {
		return err
	}
	if m.imageWrite {
		if err := writeImage(ctx, tx, cid, image); err != nil {
			return err
		}
	}
	quality := float32(qualityScore(image.Width, image.Height))
	if _, err := tx.Exec(ctx, `
		UPDATE save SET visual_identity_id=$2, quality_score=$3, width=$4, height=$5, dominant_colors=$6
		WHERE pds_blob_cid=$1 AND visual_identity_id IS NULL`,
		cid, id, quality, image.Width, image.Height, []byte(image.DominantColors)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE visual_identity vi SET canonical_blob_did=$2, canonical_blob_cid=$3, canonical_save_uri=$4
		WHERE vi.id=$1 AND NOT EXISTS (
			SELECT FROM save s WHERE s.uri=vi.canonical_save_uri AND s.quality_score >= $5
		)`, id, source.AuthorDID, cid, source.URI, quality); err != nil {
		return err
	}
	if image.JunkScore != nil && !anchor {
		if _, err := tx.Exec(ctx, `UPDATE visual_identity SET junk_score=$2 WHERE id=$1 AND junk_score IS NULL`, id, image.JunkScore); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
