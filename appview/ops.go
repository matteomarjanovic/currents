package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
)

func runRepairPass(ctx context.Context, handler *TapHandler) (RepairStats, error) {
	blobCIDs, err := handler.Store.ListMissingVisualIdentityBlobCIDs(ctx)
	if err != nil {
		return RepairStats{}, err
	}
	report := RepairStats{BlobCandidates: int64(len(blobCIDs))}
	for _, blobCID := range blobCIDs {
		if err := processBlobEnrichment(ctx, handler, blobCID); err != nil {
			slog.Warn("repair blob enrichment failed", "blob_cid", blobCID, "err", err)
			continue
		}
		report.BlobEnriched++
	}

	collections, err := handler.Store.ListCollectionsMissingEmbedding(ctx)
	if err != nil {
		return report, err
	}
	report.CollectionCandidates = int64(len(collections))
	for _, collectionURI := range collections {
		if err := recomputeCollectionEmbedding(ctx, handler.Store, collectionURI); err != nil {
			slog.Warn("repair collection embedding failed", "collection_uri", collectionURI, "err", err)
			continue
		}
		report.CollectionsRecomputed++
	}
	return report, nil
}

// Keep the operator's full repair pass separate from automatic retries.
func (m *PgStore) dueEnrichmentBlobs(ctx context.Context) ([]string, error) {
	rows, err := m.pool.Query(ctx, `
		SELECT s.pds_blob_cid
		FROM save s
		LEFT JOIN blob_enrichment_failure f ON f.blob_cid = s.pds_blob_cid
		WHERE s.visual_identity_id IS NULL
		  AND ((f.blob_cid IS NULL AND (s.created_at IS NULL OR s.created_at <= now() - interval '15 minutes'))
		    OR (f.kind = 'failed' AND f.failed_at <= now() -
		        interval '1 hour' * least(24, 1 << least(f.retry_count, 5))))
		GROUP BY s.pds_blob_cid
		ORDER BY min(coalesce(f.failed_at, s.created_at)) NULLS FIRST, s.pds_blob_cid
		LIMIT 250
	`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (h *TapHandler) runScheduledRepairs(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for ctx.Err() == nil {
		blobs, err := h.Store.dueEnrichmentBlobs(ctx)
		if err != nil {
			slog.Warn("listing due enrichment repairs", "err", err)
		}
		for _, cid := range blobs {
			h.enqueueBlobEnrichment(cid)
		}
		collections, err := h.Store.ListCollectionsMissingEmbedding(ctx)
		if err != nil {
			slog.Warn("listing missing collection embeddings", "err", err)
		}
		for _, uri := range collections {
			h.scheduleEmbeddingUpdate(uri)
		}
		slog.Info("scheduled repair scan", "blob_candidates", len(blobs), "collection_candidates", len(collections))
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
