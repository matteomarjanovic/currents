package main

import (
	"context"
	"encoding/binary"
	"errors"
	"log/slog"
	"math/bits"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/bluesky-social/indigo/atproto/identity"
	"github.com/bluesky-social/indigo/atproto/syntax"
	"github.com/ipfs/go-cid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/urfave/cli/v2"
	"golang.org/x/time/rate"
)

// For a distance <= 64, at least one of the sixteen 16-bit words differs
// by at most 3 bits, or all differ by exactly 4. Probe the extra shell for
// word zero only. The final distance always uses all 256 bits.
type replayAnchor struct {
	pos  int32
	hash [4]uint64
}

type replayIndex struct {
	buckets [16][65536][]int32
	masks   []uint16
	extra   []uint16
	anchors []replayAnchor
	seen    []int32
}

func newReplayIndex() *replayIndex {
	idx := new(replayIndex)
	for n := range 65536 {
		switch bits.OnesCount16(uint16(n)) {
		case 0, 1, 2, 3:
			idx.masks = append(idx.masks, uint16(n))
		case 4:
			idx.extra = append(idx.extra, uint16(n))
		}
	}
	return idx
}

func packedPDQ(data []byte) (v [4]uint64) {
	for i := range v {
		v[i] = binary.LittleEndian.Uint64(data[i*8:])
	}
	return v
}

func (idx *replayIndex) add(pos int32, data []byte) {
	id := int32(len(idx.anchors))
	idx.anchors = append(idx.anchors, replayAnchor{pos, packedPDQ(data)})
	idx.seen = append(idx.seen, 0)
	for i := range idx.buckets {
		bucket := &idx.buckets[i]
		word := binary.LittleEndian.Uint16(data[i*2:])
		bucket[word] = append(bucket[word], id)
	}
}

func (idx *replayIndex) match(pos int32, data []byte) (int32, int) {
	query := packedPDQ(data)
	best, dist := pos, pdqMaxDistance+1
	for i := range idx.buckets {
		bucket := &idx.buckets[i]
		word := binary.LittleEndian.Uint16(data[i*2:])
		probe := func(masks []uint16) {
			for _, mask := range masks {
				for _, id := range bucket[word^mask] {
					if idx.seen[id] == pos {
						continue
					}
					idx.seen[id] = pos
					a := idx.anchors[id]
					d := 0
					for j, v := range a.hash {
						d += bits.OnesCount64(query[j] ^ v)
						if d > dist {
							break
						}
					}
					if d <= pdqMaxDistance && (d < dist || d == dist && a.pos < best) {
						best, dist = a.pos, d
					}
				}
			}
		}
		probe(idx.masks)
		if i == 0 {
			probe(idx.extra)
		}
	}
	if best == pos {
		idx.add(pos, data)
		return pos, 0
	}
	return best, dist
}

type replayTransport struct {
	base   http.RoundTripper
	global *rate.Limiter
	mu     sync.Mutex
	hosts  map[string]*rate.Limiter
	until  map[string]time.Time
}

func (t *replayTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	host := req.URL.Hostname()
	t.mu.Lock()
	lim := t.hosts[host]
	if lim == nil {
		lim = rate.NewLimiter(6, 1)
		t.hosts[host] = lim
	}
	t.mu.Unlock()
	if err := lim.Wait(req.Context()); err != nil {
		return nil, err
	}
	if err := t.global.Wait(req.Context()); err != nil {
		return nil, err
	}
	t.mu.Lock()
	wait := time.Until(t.until[host])
	t.mu.Unlock()
	if wait > 0 {
		return nil, errReplayCooldown
	}
	resp, err := t.base.RoundTrip(req)
	if err == nil && resp.StatusCode == 429 {
		now := time.Now()
		until := now.Add(importUploadRetry(resp.Header, now))
		t.mu.Lock()
		if until.After(t.until[host]) {
			t.until[host] = until
		}
		t.mu.Unlock()
	}
	return resp, err
}

var errReplayCooldown = errors.New("PDS cooling down")

type replaySource struct {
	DID      string
	Endpoint string
}
type replayFile struct {
	Pos     int32
	CID     string
	Sources []replaySource
	Hash    pgtype.Bits
	Quality int
	Failure string
}

func (f *replayFile) fetch(ctx context.Context, dir identity.Directory, worker string) error {
	if f.Hash.Valid {
		return nil
	}
	if len(f.Sources) == 0 {
		f.Failure = "removed"
		return nil
	}
	key, err := cid.Decode(f.CID)
	if err != nil {
		f.Failure = "invalid_cid"
		return nil
	}
	for attempt := range 3 {
		for _, source := range f.Sources {
			endpoint := source.Endpoint
			if attempt == 1 || endpoint == "" {
				user, e := dir.LookupDID(ctx, syntax.DID(source.DID))
				if e != nil {
					f.Failure = "resolution"
					continue
				}
				endpoint = user.PDSEndpoint()
			}
			data, _, e := getBlobFromEndpoint(ctx, endpoint, source.DID, f.CID)
			if e != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if isBlobRateLimited(e) || errors.Is(e, errReplayCooldown) {
					return errReplayCooldown
				}
				f.Failure = enrichmentFailureKind(e)
				continue
			}
			got, e := key.Prefix().Sum(data)
			if e != nil || !got.Equals(key) {
				f.Failure = "cid_mismatch"
				continue
			}
			fp, e := replayFingerprint(ctx, worker, data)
			if e != nil {
				var remote *remoteHTTPError
				if errors.As(e, &remote) && remote.status == 422 {
					f.Failure = "decode"
					return nil
				}
				return e
			}
			f.Hash, f.Quality, f.Failure = fp.bits, fp.quality, ""
			return nil
		}
		if attempt < 2 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second << attempt):
			}
		}
	}
	return nil
}

// Keep the verified bytes during a worker restart. Retrying the whole fetch
// would redownload the image and charge the PDS rate limit again.
func replayFingerprint(ctx context.Context, worker string, data []byte) (pdqFingerprint, error) {
	for attempt := 0; ; attempt++ {
		fp, err := fetchPDQ(ctx, worker, data)
		if err == nil || attempt == 4 {
			return fp, err
		}
		var remote *remoteHTTPError
		if errors.As(err, &remote) && remote.status < 500 && remote.status != http.StatusTooManyRequests {
			return fp, err
		}
		slog.Warn("retrying PDQ fingerprint", "retry", attempt+1, "err", err)
		select {
		case <-ctx.Done():
			return pdqFingerprint{}, ctx.Err()
		case <-time.After(time.Second << attempt):
		}
	}
}

func replayBatch(ctx context.Context, conn *pgx.Conn, after, limit int32) ([]replayFile, error) {
	rows, err := conn.Query(ctx, `
		WITH batch AS MATERIALIZED (
			SELECT pos,cid,original_vi FROM pdq_replay.files WHERE pos>$1 AND pos<=$2 ORDER BY pos LIMIT 100
		)
		SELECT b.pos,b.cid,s.sources,p.fingerprint,coalesce(p.quality,0)
		FROM batch b
		LEFT JOIN LATERAL (
			SELECT jsonb_agg(DISTINCT jsonb_build_object('DID',s.author_did,'Endpoint',coalesce(u.pds_endpoint,''))) AS sources
			FROM save s LEFT JOIN "user" u ON u.did=s.author_did
			WHERE s.pds_blob_cid=b.cid AND s.content_nsid='is.currents.content.image'
		) s ON true
		LEFT JOIN LATERAL (
			SELECT fingerprint,quality FROM visual_identity_pdq WHERE visual_identity_id=b.original_vi AND blob_cid=b.cid LIMIT 1
		) p ON s.sources IS NOT NULL
		ORDER BY b.pos`, after, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (replayFile, error) {
		var f replayFile
		err := row.Scan(&f.Pos, &f.CID, &f.Sources, &f.Hash, &f.Quality)
		return f, err
	})
}

// Restore only anchors. COPY commits a complete ordered batch or none of it.
func restoreReplay(ctx context.Context, conn *pgx.Conn) (*replayIndex, int32, error) {
	var after, count int32
	err := conn.QueryRow(ctx, `SELECT coalesce(max(pos),0),count(*) FROM pdq_replay.results`).Scan(&after, &count)
	if err != nil {
		return nil, 0, err
	}
	if count != after {
		return nil, 0, errors.New("non-contiguous PDQ checkpoint")
	}
	rows, err := conn.Query(ctx, `SELECT pos,bits FROM pdq_replay.results WHERE anchor=pos AND quality>0 ORDER BY pos`)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	idx := newReplayIndex()
	for rows.Next() {
		var pos int32
		var hash pgtype.Bits
		if err := rows.Scan(&pos, &hash); err != nil {
			return nil, 0, err
		}
		idx.add(pos, hash.Bytes)
	}
	return idx, after, rows.Err()
}

func runPDQReplay(cctx *cli.Context) error {
	if !imageMigrationEnabled(cctx) || cctx.String("pdq-url") == "" {
		return errors.New("PDQ replay requires an enabled image migration and PDQ_URL")
	}
	limit := int32(cctx.Int("through"))
	if limit <= 0 {
		return errors.New("positive --through required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	conn, err := pgx.Connect(ctx, cctx.String("database-url"))
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())
	var locked bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext('currents.pdq_replay'))`).Scan(&locked); err != nil {
		return err
	}
	if !locked {
		return errors.New("another PDQ replay is active")
	}
	idx, after, err := restoreReplay(ctx, conn)
	if err != nil {
		return err
	}
	slog.Info("resuming PDQ replay", "after", after, "through", limit, "anchors", len(idx.anchors))
	dir := publicIdentityDirectory()
	blobHTTPClient.Transport = &replayTransport{base: blobHTTPClient.Transport, global: rate.NewLimiter(16, 1), hosts: make(map[string]*rate.Limiter), until: make(map[string]time.Time)}
	for after < limit {
		start := time.Now()
		batch, err := replayBatch(ctx, conn, after, limit)
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			break
		}
		if err := downloadReplay(ctx, dir, cctx.String("pdq-url"), batch); err != nil {
			return err
		}
		groupStart := time.Now()
		failures, matched, transient := 0, 0, 0
		result := make([][]any, 0, len(batch))
		for _, f := range batch {
			if f.Pos != after+1 {
				return errors.New("gap in PDQ input")
			}
			after = f.Pos
			if f.Failure != "" {
				result = append(result, []any{f.Pos, nil, nil, nil, nil, f.Failure})
				failures++
				if f.Failure == "failed" || f.Failure == "resolution" {
					transient++
				}
				continue
			}
			anchor, distance := f.Pos, 0
			if f.Quality > 0 {
				anchor, distance = idx.match(f.Pos, f.Hash.Bytes)
			}
			if anchor != f.Pos {
				matched++
			}
			result = append(result, []any{f.Pos, f.Hash, f.Quality, anchor, distance, nil})
		}
		if transient == len(batch) && len(batch) >= 20 {
			return errors.New("all sources failed, leaving checkpoint intact")
		}
		_, err = conn.CopyFrom(ctx, pgx.Identifier{"pdq_replay", "results"}, []string{"pos", "bits", "quality", "anchor", "distance", "failure"}, pgx.CopyFromRows(result))
		if err != nil {
			return err
		}
		slog.Info("PDQ checkpoint", "through", after, "matched", matched, "failed", failures, "batch_ms", time.Since(start).Milliseconds(), "group_ms", time.Since(groupStart).Milliseconds())
	}
	slog.Info("PDQ replay finished", "through", after)
	return nil
}

func downloadReplay(ctx context.Context, dir identity.Directory, worker string, batch []replayFile) error {
	var wg sync.WaitGroup
	jobs := make(chan *replayFile, len(batch))
	for i := range batch {
		jobs <- &batch[i]
	}
	close(jobs)
	errs := make(chan error, len(batch))
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for f := range jobs {
				for {
					err := f.fetch(ctx, dir, worker)
					if !errors.Is(err, errReplayCooldown) {
						if err != nil {
							errs <- err
						}
						break
					}
					select {
					case <-ctx.Done():
						errs <- ctx.Err()
						return
					case <-time.After(15 * time.Second):
					}
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	return <-errs
}
