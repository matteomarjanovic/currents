package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/ipfs/go-cid"
	"github.com/jackc/pgx/v5"
	"github.com/urfave/cli/v2"
	"golang.org/x/sync/errgroup"
	"golang.org/x/time/rate"
)

// Health reports waiting requests only. Leave room for live work even if
// the model is busy but the queues have already been drained.
func waitForInference(ctx context.Context, client *InferenceClient, next time.Time) error {
	for {
		if delay := time.Until(next); delay > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
		start := time.Now()
		h, err := client.Health(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil && h.Status == "ok" && h.Queues.Text.Pending == 0 &&
			h.Queues.Image.Pending == 0 && time.Since(start) < 250*time.Millisecond {
			return nil
		}
		slog.Info("yielding to live inference", "text", h.Queues.Text.Pending, "images", h.Queues.Image.Pending, "err", err)
		next = time.Now().Add(15 * time.Second)
	}
}

// Recompute only ambiguous embeddings and missing palettes. A failed download
// leaves the old search fallback intact. Each successful CID commits separately.
func backfillImages(c *cli.Context) error {
	interval, limit := c.Duration("interval"), c.Int("limit")
	if interval < 0 || limit < 0 {
		return errors.New("interval and limit must be nonnegative")
	}
	if interval == 0 && c.String("service-hostname") == "api.currents.is" {
		interval = 6 * time.Second
	}
	parent, cancel := signal.NotifyContext(c.Context, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	ctx := parent
	pool, err := imageMigrationPool(ctx, c)
	if err != nil {
		return err
	}
	defer pool.Close()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	var locked bool
	if err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext('currents.backfill-images'))`).Scan(&locked); err != nil {
		return err
	}
	if !locked {
		return errors.New("image backfill already active")
	}
	inference := NewInferenceClient(c.String("inference-url"))
	if _, err := inference.Health(ctx); err != nil {
		return err
	}
	store := &PgStore{pool: pool}
	dir := publicIdentityDirectory()
	// Use the replay's host limits in addition to the normal fetch restrictions.
	blobHTTPClient.Transport = &replayTransport{base: blobHTTPClient.Transport, global: rate.NewLimiter(6, 1), hosts: make(map[string]*rate.Limiter), until: make(map[string]time.Time)}
	rows, err := conn.Query(ctx, `
  SELECT f.blob_cid FROM image_features f
  WHERE (f.source='pending' OR NOT EXISTS (SELECT FROM image_color c WHERE c.image_id=f.id))
    AND EXISTS(SELECT FROM save s WHERE s.pds_blob_cid=f.blob_cid AND s.visual_identity_id IS NOT NULL)
  ORDER BY f.id DESC`)
	if err != nil {
		return err
	}
	files, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if limit > 0 && len(files) > limit {
		files = files[:limit]
	}
	slog.Info("starting image backfill", "files", len(files), "interval", interval)
	var failed, processed atomic.Int64
	group, ctx := errgroup.WithContext(ctx)
	var next time.Time
	if interval > 0 {
		group.SetLimit(1)
	} else {
		group.SetLimit(4)
	}
	for _, file := range files {
		if ctx.Err() != nil {
			break
		}
		group.Go(func() error {
			candidates, err := store.ListBlobSourceCandidates(ctx, file)
			if err != nil {
				return err
			}
			_, data, mime, err := fetchBlobFromCandidates(ctx, store, dir, candidates, file)
			if err != nil {
				failed.Add(1)
				return nil
			}
			key, err := cid.Decode(file)
			if err != nil {
				failed.Add(1)
				return nil
			}
			got, err := key.Prefix().Sum(data)
			if err != nil || !got.Equals(key) {
				failed.Add(1)
				return nil
			}
			if interval > 0 {
				if err := waitForInference(ctx, inference, next); err != nil {
					return err
				}
			}
			start := time.Now()
			image, err := inference.EmbedImage(ctx, data, mime)
			elapsed := time.Since(start)
			if interval > 0 {
				// Spend at most about a sixth of wall time on inference.
				gap := max(interval, 6*elapsed)
				if err != nil || elapsed > 1500*time.Millisecond {
					gap = max(gap, elapsed+30*time.Second)
				}
				next = start.Add(gap)
			}
			if err != nil {
				var remote *remoteHTTPError
				if errors.As(err, &remote) && remote.status >= 400 && remote.status < 500 && remote.status != 429 {
					failed.Add(1)
					return nil
				}
				return err
			}
			err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
				var live bool
				if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM save WHERE pds_blob_cid=$1 AND visual_identity_id IS NOT NULL)", file).Scan(&live); err != nil || !live {
					return err
				}
				return writeImage(ctx, tx, file, &image)
			})
			if err != nil {
				return err
			}
			if n := processed.Add(1); n%100 == 0 || n == 1 || limit > 0 || (interval > 0 && n%10 == 0) {
				slog.Info("image backfill", "updated", n, "unavailable", failed.Load(), "inference_ms", elapsed.Milliseconds())
			}
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return err
	}
	if parent.Err() != nil {
		return parent.Err()
	}
	slog.Info("image backfill finished", "updated", processed.Load(), "unavailable", failed.Load())
	// During capture the existing medoids still serve recommendations.
	if !c.Bool("image-search") || limit > 0 {
		return nil
	}

	// Existing collection medoids can still reflect a previous group representative.
	// Refresh once per affected collection, after all available files have been updated.
	rows, err = conn.Query(parent, `
   SELECT DISTINCT s.collection_uri FROM save s
   JOIN image_features f ON f.blob_cid=s.pds_blob_cid
   WHERE s.collection_uri<>'' AND s.visual_identity_id IS NOT NULL AND
    (f.source='inferred' OR EXISTS(SELECT FROM visual_identity vi WHERE vi.id=s.visual_identity_id AND vi.canonical_blob_cid<>f.blob_cid))`)
	if err != nil {
		return err
	}
	boards, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	store.imageSearch = true
	for _, uri := range boards {
		if err := recomputeCollectionEmbedding(parent, store, uri); err != nil {
			return err
		}
	}
	slog.Info("refreshed image collections", "count", len(boards))
	return nil
}
