package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/bluesky-social/indigo/atproto/identity"
	"github.com/bluesky-social/indigo/atproto/syntax"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5"
	pgvector "github.com/pgvector/pgvector-go"
)

const (
	defaultBlobEnrichmentConcurrency = 2
	defaultCollectionEmbeddingDelay  = 30 * time.Second
)

// errSkipRecord marks a TAP record that can never be processed no matter how
// many times it is redelivered — a malformed or empty body, a record missing a
// required field. handleTapConn acks (skips) these instead of leaving them
// unacked, so one bad record can't head-of-line-block TAP's ordered outbox and
// stall all ingestion behind it. Store/DB/network failures are NOT wrapped with
// it: those are transient and must stay unacked so TAP redelivers them.
var errSkipRecord = errors.New("unprocessable record; skipping")

type TapEvent struct {
	ID       int64             `json:"id"`
	Type     string            `json:"type"`
	Record   *TapRecordEvent   `json:"record"`
	Identity *TapIdentityEvent `json:"identity"`
}

type TapRecordEvent struct {
	Live       bool            `json:"live"`
	DID        string          `json:"did"`
	Collection string          `json:"collection"`
	Rkey       string          `json:"rkey"`
	Action     string          `json:"action"`
	CID        string          `json:"cid"`
	Record     json.RawMessage `json:"record"`
}

type TapIdentityEvent struct {
	DID      string `json:"did"`
	Handle   string `json:"handle"`
	IsActive bool   `json:"isActive"`
	Status   string `json:"status"`
}

type TapAck struct {
	Type string `json:"type"`
	ID   int64  `json:"id"`
}

type collectionRecord struct {
	CoverSaves  []strongRef `json:"coverSaves"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Parent      *struct {
		URI string `json:"uri"`
	} `json:"parent"`
	CreatedAt string `json:"createdAt"`
}

// TapHandler holds the dependencies for the TAP event listener.
type TapHandler struct {
	Context                     context.Context
	Store                       *PgStore
	Dir                         identity.Directory
	Inference                   *InferenceClient
	PDQURL                      string
	PDQCaptureOnly              bool
	Labeler                     *LabelerIssuer // optional; nil disables label issuance
	CDNBaseURL                  string
	IngestSource                string
	CollectionEmbeddingDebounce time.Duration

	asyncMu          sync.Mutex
	collectionTimers map[string]*time.Timer
	inflightBlobCIDs map[string]struct{}
	blobTokens       chan struct{}
}

func runTapListener(ctx context.Context, tapURL, adminPassword string, handler *TapHandler) {
	// When TAP runs with an admin password, its auth middleware covers the
	// event channel too, not just the admin API.
	var hdr http.Header
	if adminPassword != "" {
		hdr = http.Header{"Authorization": {"Basic " + base64.StdEncoding.EncodeToString([]byte("admin:"+adminPassword))}}
	}
	for {
		slog.Info("connecting to TAP", "url", tapURL)
		conn, _, err := websocket.DefaultDialer.DialContext(ctx, tapURL, hdr)
		if err != nil {
			slog.Warn("TAP dial failed", "err", err)
		} else {
			slog.Info("connected to TAP")
			handleTapConn(ctx, conn, handler)
			conn.Close()
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func handleTapConn(ctx context.Context, conn *websocket.Conn, handler *TapHandler) {
	// Close the connection when ctx is cancelled to unblock ReadMessage.
	go func() {
		<-ctx.Done()
		conn.Close()
	}()

	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("TAP read error", "err", err)
			}
			return
		}

		var evt TapEvent
		if err := json.Unmarshal(msg, &evt); err != nil {
			slog.Warn("TAP unmarshal error", "err", err)
			continue
		}

		switch evt.Type {
		case "record":
			if evt.Record == nil {
				continue
			}
			if err := applyTapRecord(ctx, handler, evt.Record); err != nil {
				if !errors.Is(err, errSkipRecord) {
					slog.Error("TAP record handler error", "err", err, "collection", evt.Record.Collection, "action", evt.Record.Action, "did", evt.Record.DID, "rkey", evt.Record.Rkey)
					continue // transient; don't ack, TAP will redeliver
				}
				// Permanently unprocessable: log and fall through to ack so it
				// doesn't block every record queued behind it.
				slog.Warn("TAP record skipped", "err", err, "collection", evt.Record.Collection, "action", evt.Record.Action, "did", evt.Record.DID, "rkey", evt.Record.Rkey)
			}
		case "identity":
			if evt.Identity != nil {
				if err := handleTapIdentity(ctx, handler, evt.Identity); err != nil {
					slog.Error("TAP identity handler error", "err", err, "did", evt.Identity.DID)
					continue // transient; TAP will redeliver
				}
			}
		default:
			continue // unknown type; don't ack
		}

		if err := conn.WriteJSON(TapAck{Type: "ack", ID: evt.ID}); err != nil {
			slog.Warn("TAP ack write error", "err", err)
			return
		}
	}
}

func handleTapIdentity(ctx context.Context, handler *TapHandler, ev *TapIdentityEvent) error {
	// TAP folds account status changes into identity events. A deleted account
	// often has an invalid handle, so handle its status before parsing the handle.
	if ev.Status == "deleted" && !ev.IsActive {
		unlock, err := handler.Store.lockRepository(ctx, ev.DID)
		if err != nil {
			return err
		}
		defer unlock()
		return handler.Store.deleteIndexedAccount(ctx, ev.DID)
	}
	if ev.Status == "active" && ev.IsActive {
		unlock, err := handler.Store.lockRepository(ctx, ev.DID)
		if err != nil {
			return err
		}
		defer unlock()
		var deleted bool
		if err := handler.Store.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tap_deleted_repo WHERE did = $1)`, ev.DID).Scan(&deleted); err != nil {
			return err
		}
		if deleted {
			// A historical audit can overtake buffered active events. Only the
			// current PDS can authorize removing its deletion marker again.
			if err := handler.Dir.Purge(ctx, syntax.DID(ev.DID).AtIdentifier()); err != nil {
				return err
			}
			ident, err := handler.Dir.LookupDID(ctx, syntax.DID(ev.DID))
			if err != nil {
				return err
			}
			status, missing, err := readRepoAccountStatus(ctx, ident.PDSEndpoint(), ev.DID)
			if err != nil || missing || !*status.Active {
				return err
			}
			if _, err := handler.Store.pool.Exec(ctx, `DELETE FROM tap_deleted_repo WHERE did = $1`, ev.DID); err != nil {
				return err
			}
		}
	}
	handle, err := syntax.ParseHandle(ev.Handle)
	if err != nil || handle.IsInvalidHandle() {
		return nil // No valid handle to index.
	}
	if err := handler.Dir.Purge(ctx, syntax.DID(ev.DID).AtIdentifier()); err != nil {
		return err
	}
	if err := handler.Dir.Purge(ctx, handle.AtIdentifier()); err != nil {
		return err
	}
	return handler.Store.UpdateUserHandle(ctx, ev.DID, handle.Normalize().String())
}

func handleTapRecord(ctx context.Context, handler *TapHandler, ev *TapRecordEvent) error {
	atURI := fmt.Sprintf("at://%s/%s/%s", ev.DID, ev.Collection, ev.Rkey)

	switch ev.Collection {
	case collectionNSID:
		slog.Info("Currents collection received", "source", handler.IngestSource, "uri", atURI, "action", ev.Action, "did", ev.DID)
		if ev.Action == "delete" {
			return handler.Store.DeleteCollection(ctx, atURI)
		}
		var col collectionRecord
		if err := json.Unmarshal(ev.Record, &col); err != nil {
			return fmt.Errorf("unmarshal collection record: %w: %w", err, errSkipRecord)
		}
		createdAt := parseTimestamp(col.CreatedAt)
		parentURI := ""
		if col.Parent != nil {
			parentURI = col.Parent.URI
		}
		return handler.Store.UpsertCollection(ctx, atURI, ev.CID, ev.DID, col.Name, col.Description, parentURI, createdAt, coverURIs(ev.DID, col.CoverSaves)...)

	case saveNSID:
		slog.Info("Currents save received", "source", handler.IngestSource, "uri", atURI, "action", ev.Action, "did", ev.DID)
		if ev.Action == "delete" {
			previous, err := handler.Store.saveCollectionURI(ctx, atURI)
			if err != nil {
				return err
			}
			if err := handler.Store.DeleteSave(ctx, atURI); err != nil {
				return err
			}
			handler.scheduleEmbeddingUpdate(previous)
			return nil
		}
		var s saveRecord
		if err := json.Unmarshal(ev.Record, &s); err != nil {
			return fmt.Errorf("unmarshal save record: %w: %w", err, errSkipRecord)
		}
		contentNSID, err := saveContentNSID(s.Content)
		if err != nil {
			return fmt.Errorf("save content nsid: %w: %w", err, errSkipRecord)
		}
		pdsBlobCID := ""
		if contentNSID == saveContentImageNSID {
			content, err := decodeSaveImageContent(s.Content)
			if err != nil {
				return fmt.Errorf("decode save image content: %w: %w", err, errSkipRecord)
			}
			pdsBlobCID = content.Image.Ref["$link"]
			if pdsBlobCID == "" {
				return fmt.Errorf("save record missing image blob CID: %w", errSkipRecord)
			}
		}
		createdAt := parseTimestamp(s.CreatedAt)
		previous, err := handler.Store.saveCollectionURI(ctx, atURI)
		if err != nil {
			return err
		}
		if err := handleSaveUpsert(ctx, handler, ev, s, atURI, contentNSID, pdsBlobCID, createdAt); err != nil {
			return err
		}
		if contentNSID == saveContentImageNSID {
			handler.scheduleEmbeddingUpdate(s.Collection.URI)
		}
		if previous != s.Collection.URI {
			handler.scheduleEmbeddingUpdate(previous)
		}
		return nil

	case blockNSID:
		if ev.Action == "delete" {
			return handler.Store.deleteBlock(ctx, atURI)
		}
		var record struct {
			Subject string `json:"subject"`
		}
		if err := json.Unmarshal(ev.Record, &record); err != nil {
			return errSkipRecord
		}
		if _, err := syntax.ParseDID(record.Subject); err != nil || record.Subject == ev.DID {
			return errSkipRecord
		}
		return handler.Store.indexBlock(ctx, atURI, ev.DID, record.Subject)

	case followNSID:
		slog.Info("Currents follow received", "source", handler.IngestSource, "uri", atURI, "action", ev.Action, "did", ev.DID)
		if ev.Action == "delete" {
			return handler.Store.DeleteFollow(ctx, atURI)
		}
		var f struct {
			Subject   string `json:"subject"`
			CreatedAt string `json:"createdAt"`
		}
		if err := json.Unmarshal(ev.Record, &f); err != nil {
			return fmt.Errorf("unmarshal follow record: %w: %w", err, errSkipRecord)
		}
		return handler.Store.UpsertFollow(ctx, atURI, ev.DID, f.Subject)

	case favouriteNSID:
		slog.Info("Currents favourite received", "source", handler.IngestSource, "uri", atURI, "action", ev.Action, "did", ev.DID)
		if ev.Action == "delete" {
			return handler.Store.DeleteFavourite(ctx, atURI)
		}
		var f struct {
			Subject struct {
				URI string `json:"uri"`
			} `json:"subject"`
			CreatedAt string `json:"createdAt"`
		}
		if err := json.Unmarshal(ev.Record, &f); err != nil {
			return fmt.Errorf("unmarshal favourite record: %w: %w", err, errSkipRecord)
		}
		if f.Subject.URI == "" {
			return fmt.Errorf("favourite record missing subject uri: %w", errSkipRecord)
		}
		return handler.Store.UpsertFavourite(ctx, atURI, ev.DID, f.Subject.URI)

	case "is.currents.actor.profile":
		if ev.Action == "delete" {
			return nil // profile deletion not meaningful; skip
		}
		var p currentsProfileRecord
		if err := json.Unmarshal(ev.Record, &p); err != nil {
			return fmt.Errorf("unmarshal profile record: %w: %w", err, errSkipRecord)
		}
		ident, err := handler.Dir.LookupDID(ctx, syntax.DID(ev.DID))
		if err != nil {
			slog.Warn("resolving DID for profile upsert", "did", ev.DID, "err", err)
		}
		handle := ""
		if ident != nil {
			handle = ident.Handle.String()
		}
		if err := handler.Store.CreateUser(ctx, userRecordFromCurrentsProfile(
			ev.DID,
			handle,
			"",
			handler.CDNBaseURL,
			p,
			time.Now(),
		)); err != nil {
			return err
		}
		if handler.IngestSource != "jetstream" {
			_, err := handler.Store.RegisterJetstreamRepo(ctx, ev.DID)
			return err
		}
		return nil
	}

	return nil
}

func handleSaveUpsert(
	ctx context.Context,
	handler *TapHandler,
	ev *TapRecordEvent,
	s saveRecord,
	atURI, contentNSID, pdsBlobCID string,
	createdAt *time.Time,
) error {
	base := UpsertSaveParams{
		URI:           atURI,
		RecordCID:     ev.CID,
		AuthorDID:     ev.DID,
		CollectionURI: s.Collection.URI,
		PdsBlobCID:    pdsBlobCID,
		ContentNSID:   contentNSID,
		Text:          s.Text,
		OriginURL:     s.OriginURL,
		ResaveOfURI:   s.ResaveOf.URI,
		ResaveOfCID:   s.ResaveOf.CID,
		CreatedAt:     createdAt,
	}
	if s.OriginAtprotoRef != nil {
		base.OriginAtprotoURI = s.OriginAtprotoRef.URI
		base.OriginAtprotoCID = s.OriginAtprotoRef.CID
	}
	if contentNSID == saveContentImageNSID {
		content, err := decodeSaveImageContent(s.Content)
		if err != nil {
			return err
		}
		if content != nil {
			base.AltText = content.Alt
			base.MimeType = content.Image.MimeType
			if attr := saveAttributionOrNil(content.Attribution); attr != nil {
				base.AttributionURL = attr.URL
				base.AttributionLicense = attr.License
				base.AttributionCredit = attr.Credit
			}
		}
	}

	if contentNSID != saveContentImageNSID || pdsBlobCID == "" {
		if err := handler.Store.UpsertSave(ctx, base); err != nil {
			return err
		}
		applyModerationAfterSaveUpsert(ctx, handler, atURI, ev.DID, pdsBlobCID, s.Labels)
		return nil
	}

	// Case 1: Resave of a known save — reuse its visual identity and quality score.
	if s.ResaveOf.URI != "" && !handler.Store.imageSearch {
		viID, qs, w, h, colors, err := handler.Store.GetSaveViIDAndQuality(ctx, s.ResaveOf.URI)
		if err == nil && viID != nil {
			base.VisualIdentityID = viID
			base.QualityScore = qs
			base.Width = w
			base.Height = h
			base.DominantColors = colors
			if err := handler.Store.UpsertSave(ctx, base); err != nil {
				return err
			}
			applyModerationAfterSaveUpsert(ctx, handler, atURI, ev.DID, pdsBlobCID, s.Labels)
			promoteCanonicalForAlt(ctx, handler, base, ev.DID, pdsBlobCID, atURI)
			return nil
		}
		// Original not in DB yet — fall through.
	}

	// Per-file search also takes this path for resaves. A provenance reference
	// alone cannot establish that the saved file has the same bytes.
	// Case 2: Same CID already linked to a visual identity.
	viID, qs, w, h, colors, err := handler.Store.GetViIDAndQualityByCID(ctx, pdsBlobCID)
	if err == nil && viID != nil {
		base.VisualIdentityID = viID
		base.QualityScore = qs
		base.Width = w
		base.Height = h
		base.DominantColors = colors
		if err := handler.Store.UpsertSave(ctx, base); err != nil {
			return err
		}
		applyModerationAfterSaveUpsert(ctx, handler, atURI, ev.DID, pdsBlobCID, s.Labels)
		promoteCanonicalForAlt(ctx, handler, base, ev.DID, pdsBlobCID, atURI)
		return nil
	}

	// Case 3: Novel image — persist immediately, then enrich asynchronously.
	if err := handler.Store.UpsertSave(ctx, base); err != nil {
		return err
	}
	applyModerationAfterSaveUpsert(ctx, handler, atURI, ev.DID, pdsBlobCID, s.Labels)
	handler.enqueueBlobEnrichment(pdsBlobCID)
	return nil
}

// promoteCanonicalForAlt promotes a freshly-upserted save to its visual identity's
// canonical when the save carries alt text and the current canonical does not, so the
// deduped surfaces (search, related, feed) surface accessible alt text whenever any
// saver of the image provides it. No-op for saves without alt or without a resolved VI.
func promoteCanonicalForAlt(ctx context.Context, handler *TapHandler, base UpsertSaveParams, blobDID, blobCID, saveURI string) {
	if base.AltText == "" || base.VisualIdentityID == nil {
		return
	}
	if err := handler.Store.MaybePromoteCanonicalForAlt(ctx, *base.VisualIdentityID, blobDID, blobCID, saveURI); err != nil {
		slog.Error("MaybePromoteCanonicalForAlt", "uri", saveURI, "err", err)
	}
}

func (h *TapHandler) backgroundContext() context.Context {
	if h.Context != nil {
		return h.Context
	}
	return context.Background()
}

func (h *TapHandler) enqueueBlobEnrichment(blobCID string) {
	ctx := h.backgroundContext()

	h.asyncMu.Lock()
	if h.inflightBlobCIDs == nil {
		h.inflightBlobCIDs = make(map[string]struct{})
	}
	if _, exists := h.inflightBlobCIDs[blobCID]; exists {
		h.asyncMu.Unlock()
		return
	}
	if h.blobTokens == nil {
		h.blobTokens = make(chan struct{}, defaultBlobEnrichmentConcurrency)
	}
	h.inflightBlobCIDs[blobCID] = struct{}{}
	tokens := h.blobTokens
	h.asyncMu.Unlock()

	go func() {
		defer h.finishBlobEnrichment(blobCID)

		select {
		case tokens <- struct{}{}:
		case <-ctx.Done():
			return
		}
		defer func() { <-tokens }()

		if err := processBlobEnrichment(ctx, h, blobCID); err != nil && ctx.Err() == nil {
			slog.Warn("async blob enrichment failed", "blob_cid", blobCID, "err", err)
		}
	}()
}
func (h *TapHandler) finishBlobEnrichment(blobCID string) {
	h.asyncMu.Lock()
	delete(h.inflightBlobCIDs, blobCID)
	h.asyncMu.Unlock()
}

func (h *TapHandler) scheduleEmbeddingUpdate(collectionURI string) {
	if collectionURI == "" {
		return
	}
	delay := h.CollectionEmbeddingDebounce
	if delay <= 0 {
		delay = defaultCollectionEmbeddingDelay
	}
	ctx := h.backgroundContext()

	h.asyncMu.Lock()
	if h.collectionTimers == nil {
		h.collectionTimers = make(map[string]*time.Timer)
	}
	if timer, ok := h.collectionTimers[collectionURI]; ok {
		timer.Reset(delay)
		h.asyncMu.Unlock()
		return
	}
	h.collectionTimers[collectionURI] = time.AfterFunc(delay, func() {
		h.asyncMu.Lock()
		delete(h.collectionTimers, collectionURI)
		h.asyncMu.Unlock()

		if err := recomputeCollectionEmbedding(ctx, h.Store, collectionURI); err != nil && ctx.Err() == nil {
			slog.Warn("collection embedding update failed", "collection_uri", collectionURI, "err", err)
		}
	})
	h.asyncMu.Unlock()
}

func processBlobEnrichment(ctx context.Context, handler *TapHandler, blobCID string) (err error) {
	defer func() {
		if ctx.Err() != nil {
			return
		}
		var statusErr error
		if err != nil {
			statusErr = handler.Store.RecordBlobEnrichmentFailure(ctx, blobCID, enrichmentFailureKind(err), err.Error())
		} else {
			statusErr = handler.Store.ClearBlobEnrichmentFailure(ctx, blobCID)
		}
		if statusErr != nil {
			slog.Warn("recording blob enrichment result failed", "blob_cid", blobCID, "err", statusErr)
		}
	}()

	candidates, err := handler.Store.ListBlobSourceCandidates(ctx, blobCID)
	if err != nil {
		return err
	}
	if len(candidates) == 0 {
		slog.Info("blob enrichment skipped; no saves remain", "blob_cid", blobCID)
		return nil
	}

	source, imageBytes, mimeType, err := fetchBlobFromCandidates(ctx, handler.Store, handler.Dir, candidates, blobCID)
	if err != nil {
		return err
	}
	if detected := http.DetectContentType(imageBytes); strings.HasPrefix(detected, "video/") {
		return fmt.Errorf("%w: %s", errUnsupportedMedia, detected)
	}

	inferResult, err := handler.Inference.EmbedImage(ctx, imageBytes, mimeType)
	if err != nil {
		return err
	}

	if inferResult.SafetyScores != nil {
		if err := processSafetyScores(ctx, handler, source, blobCID, *inferResult.SafetyScores); err != nil {
			// Safety scoring is independent of embedding/VI work — log and continue.
			slog.Warn("safety scoring failed", "blob_cid", blobCID, "err", err)
		}
	}

	if err := indexImage(ctx, handler, source, blobCID, imageBytes, &inferResult); err != nil {
		return err
	}

	collections, err := handler.Store.ListCollectionsByBlobCID(ctx, blobCID)
	if err != nil {
		return err
	}
	for _, collectionURI := range collections {
		handler.scheduleEmbeddingUpdate(collectionURI)
	}
	return nil
}

// Allow the new index to fill while the current grouping remains authoritative.
func indexImage(ctx context.Context, h *TapHandler, source BlobSourceCandidate, blobCID string, data []byte, image *ImageEmbedding) error {
	if h.PDQURL != "" && !h.PDQCaptureOnly {
		hash, err := fetchPDQ(ctx, h.PDQURL, data)
		if err != nil {
			return fmt.Errorf("PDQ fingerprint: %w", err)
		}
		return h.Store.assignPDQ(ctx, source, blobCID, image, hash)
	}
	if h.Store.imageWrite {
		err := pgx.BeginFunc(ctx, h.Store.pool, func(tx pgx.Tx) error { return writeImage(ctx, tx, blobCID, image) })
		if err != nil {
			if h.Store.imageSearch {
				return err
			}
			slog.Warn("per-file shadow write failed", "err", err)
		}
	}
	if err := assignByEmbedding(ctx, h.Store, source, blobCID, image); err != nil {
		return err
	}
	if h.PDQCaptureOnly {
		// A shadow worker outage must not undo an otherwise successful save.
		hash, err := fetchPDQ(ctx, h.PDQURL, data)
		if err == nil {
			_, err = h.Store.pool.Exec(ctx, `
      INSERT INTO visual_identity_pdq(visual_identity_id,blob_cid,fingerprint,quality,anchor)
      SELECT DISTINCT visual_identity_id,pds_blob_cid,$2::bit(256),$3::smallint,false
      FROM save WHERE pds_blob_cid=$1 AND visual_identity_id IS NOT NULL
      ON CONFLICT DO NOTHING`, blobCID, hash.bits, hash.quality)
		}
		if err != nil {
			slog.Warn("PDQ capture deferred", "err", err)
		}
	}
	return nil
}

func assignByEmbedding(ctx context.Context, store *PgStore, source BlobSourceCandidate, blobCID string, inferResult *ImageEmbedding) error {
	quality := float32(qualityScore(inferResult.Width, inferResult.Height))
	nearestVI, err := store.FindNearestVI(ctx, inferResult.Embedding, 0.02)
	if err != nil {
		return err
	}

	if nearestVI != nil {
		if err := store.ApplyBlobVisualIdentity(ctx, blobCID, *nearestVI, quality, inferResult.Width, inferResult.Height, inferResult.DominantColors); err != nil {
			return err
		}
		if err := store.MaybePromoteCanonical(ctx, *nearestVI, source.AuthorDID, blobCID, source.URI, quality); err != nil {
			return err
		}
		if inferResult.JunkScore != nil {
			if err := store.SetVIJunkScoreIfNull(ctx, *nearestVI, *inferResult.JunkScore); err != nil {
				return err
			}
		}
	} else {
		newVI, err := store.CreateVI(ctx, source.AuthorDID, blobCID, inferResult.Embedding, inferResult.UMAPEmbedding, inferResult.JunkScore)
		if err != nil {
			return err
		}
		if err := store.ApplyBlobVisualIdentity(ctx, blobCID, newVI, quality, inferResult.Width, inferResult.Height, inferResult.DominantColors); err != nil {
			return err
		}
		if err := store.SetVIColors(ctx, newVI, inferResult.DominantColors); err != nil {
			return err
		}
		if err := store.SetVICanonicalSave(ctx, newVI, source.URI); err != nil {
			return err
		}
	}

	return nil
}

func recomputeCollectionEmbedding(ctx context.Context, store *PgStore, collectionURI string) error {
	// Serialize with the save trigger's invalidation. Otherwise a recomputation
	// that read before the last delete could put its obsolete medoid back.
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var uri string
	if err := tx.QueryRow(ctx, `SELECT uri FROM collection WHERE uri = $1 FOR UPDATE`, collectionURI).Scan(&uri); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	if store.imageSearch {
		// Minimizing total cosine distance is equivalent to maximizing the
		// dot product with the sum of unit vectors. Keep the actual winning
		// file as medoid without comparing every pair in large collections.
		if _, err := tx.Exec(ctx, `
     WITH files AS MATERIALIZED (
       SELECT s.uri, f.embedding, l2_normalize(f.embedding) AS unit
       FROM save s JOIN image_features f ON f.blob_cid=s.pds_blob_cid
       WHERE s.collection_uri=$1 AND f.embedding IS NOT NULL AND s.visual_identity_id IS NOT NULL
     ), winner AS (
       SELECT embedding FROM files ORDER BY unit <#> (SELECT sum(unit) FROM files),uri LIMIT 1
     )
     UPDATE collection SET canonical_embedding=(SELECT embedding FROM winner)
     WHERE uri=$1 AND canonical_embedding IS DISTINCT FROM (SELECT embedding FROM winner)`, collectionURI); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	rows, err := tx.Query(ctx, `SELECT vi.embedding FROM save s JOIN visual_identity vi ON vi.id = s.visual_identity_id
        WHERE s.collection_uri = $1 AND vi.embedding IS NOT NULL`, collectionURI)
	if err != nil {
		return err
	}
	var embeddings [][]float32
	for rows.Next() {
		var vec pgvector.Vector
		if err := rows.Scan(&vec); err != nil {
			rows.Close()
			return err
		}
		embeddings = append(embeddings, vec.Slice())
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var medoid any
	if len(embeddings) > 0 {
		medoid = pgvector.NewVector(computeMedoid(embeddings))
	}
	if _, err := tx.Exec(ctx, `UPDATE collection SET canonical_embedding = $2 WHERE uri = $1`, collectionURI, medoid); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func fetchBlobFromCandidates(ctx context.Context, store *PgStore, dir identity.Directory, candidates []BlobSourceCandidate, blobCID string) (BlobSourceCandidate, []byte, string, error) {
	var lastErr error
	for _, candidate := range candidates {
		imageBytes, mimeType, err := fetchBlobFromPDS(ctx, store, dir, candidate.AuthorDID, blobCID)
		if err == nil {
			return candidate, imageBytes, mimeType, nil
		}
		lastErr = fmt.Errorf("fetching blob from %s: %w", candidate.AuthorDID, err)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no blob source candidates for %s", blobCID)
	}
	return BlobSourceCandidate{}, nil, "", lastErr
}

// computeMedoid returns the embedding with minimum total cosine distance to all others.
// O(n²) — fine for typical collection sizes.
func computeMedoid(embeddings [][]float32) []float32 {
	if len(embeddings) == 1 {
		return embeddings[0]
	}
	bestIdx := 0
	bestTotal := float32(math.MaxFloat32)
	for i, a := range embeddings {
		var total float32
		for j, b := range embeddings {
			if i != j {
				total += cosineDistance(a, b)
			}
		}
		if total < bestTotal {
			bestTotal = total
			bestIdx = i
		}
	}
	return embeddings[bestIdx]
}

func cosineDistance(a, b []float32) float32 {
	var dot, normA, normB float32
	for i := range a {
		dot += a[i] * b[i]
		normA += a[i] * a[i]
		normB += b[i] * b[i]
	}
	if normA == 0 || normB == 0 {
		return 1
	}
	return 1 - dot/float32(math.Sqrt(float64(normA)*float64(normB)))
}

func parseTimestamp(s string) *time.Time {
	if s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil
	}
	return &t
}
