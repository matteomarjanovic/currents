package main

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	pgvector "github.com/pgvector/pgvector-go"
)

const (
	hybridShortlistLimit = 131072
	imageShortlistMin    = 256
)

// Hybrid scores only IDs that passed the live color gate. Text scans
// the same codes. Original vectors and visibility stay in Postgres.
type imageCode struct {
	id      int64
	values  [768]int8
	invNorm float32
}

func (c *imageCode) encode(vector []float32) {
	var peak float32
	for _, v := range vector {
		peak = max(peak, v, -v)
	}
	if peak == 0 || len(vector) != len(c.values) {
		return
	}
	scale := 127 / peak
	var squares int32
	for i, v := range vector {
		n := int8(math.Round(float64(v * scale)))
		c.values[i] = n
		squares += int32(n) * int32(n)
	}
	c.invNorm = float32(1 / math.Sqrt(float64(squares)))
}

type imageCodes []imageCode

// Each immutable block is sorted by database ID. Sequence gaps cost no
// space. A refresh copies only the block list, never the existing vectors.
const imageCodeLimit = (1 << 30) / 784 // ID, 768 bytes, inverse norm and padding

var errImageWriteBusy = errors.New("image uploads in progress")

func (m *PgStore) runImageCodes(ctx context.Context) {
	for ctx.Err() == nil {
		old := m.imageCodes.Load()
		start := time.Now()
		err := m.loadImageCodes(ctx)
		delay := 5 * time.Minute
		current := m.imageCodes.Load()
		switch {
		case errors.Is(err, errImageWriteBusy):
			delay = 5 * time.Second
		case err != nil:
			slog.Warn("image shortlist refresh failed", "err", err)
			delay = time.Minute
		case current != old:
			slog.Info("image shortlist ready", "duration", time.Since(start), "files", current.count, "lastID", current.lastID, "pending", len(current.pending))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

// One background writer. PostgreSQL scores new and pending files while
// batches are read, and a failed refresh leaves the previous snapshot live.
func (m *PgStore) loadImageCodes(ctx context.Context) error {
	var last int64
	if err := m.pool.QueryRow(ctx, `SELECT coalesce(max(id),0) FROM image_features`).Scan(&last); err != nil {
		return err
	}
	old := m.imageCodes.Load()
	next := newImageSnapshot()
	remaining := imageCodeLimit
	if old != nil {
		remaining -= old.count + len(old.completed)
		if remaining == 0 || last == old.lastID && len(old.pending) == 0 {
			return nil
		}
		next.blocks = slices.Clone(old.blocks)
		next.count, next.lastID = old.count, old.lastID
		next.scan = old.scan
		next.pending = slices.Clone(old.pending)
		next.completed = maps.Clone(old.completed)
		if len(old.pending) > 0 {
			rows, err := m.pool.Query(ctx, `
				SELECT id, embedding FROM image_features
				WHERE id=ANY($1::bigint[]) AND source<>'pending' AND embedding IS NOT NULL
				LIMIT $2`, old.pending, min(256, remaining))
			if err != nil {
				return err
			}
			var id int64
			var vec pgvector.Vector
			_, err = pgx.ForEachRow(rows, []any{&id, &vec}, func() error {
				c := &imageCode{id: id}
				c.encode(vec.Slice())
				if c.invNorm != 0 {
					next.completed[id] = c
					remaining--
				}
				return nil
			})
			if err != nil {
				return err
			}
			next.pending = slices.DeleteFunc(next.pending, func(id int64) bool { return next.completed[id] != nil })
		}
	}
	if last > next.lastID && remaining > 0 {
		// IDs are allocated before commit. After observing the upper bound,
		// defer advancement if another transaction could still commit below it.
		var writing bool
		if err := m.pool.QueryRow(ctx, `SELECT EXISTS(
			SELECT FROM pg_locks WHERE relation='image_features'::regclass
			AND mode IN ('RowExclusiveLock','ShareRowExclusiveLock','AccessExclusiveLock') AND granted
		)`).Scan(&writing); err != nil {
			return err
		}
		if writing {
			return errImageWriteBusy
		}
	}
	for next.lastID < last && remaining > 0 {
		size := min(2048, remaining)
		rows, err := m.pool.Query(ctx, `
			SELECT id, CASE WHEN source<>'pending' THEN embedding END
			FROM image_features WHERE id>$1 AND id<=$2 ORDER BY id LIMIT $3`, next.lastID, last, size)
		if err != nil {
			return err
		}
		block := make(imageCodes, 0, min(int64(size), last-next.lastID))
		var id int64
		var vec *pgvector.Vector
		_, err = pgx.ForEachRow(rows, []any{&id, &vec}, func() error {
			block = append(block, imageCode{id: id})
			c := &block[len(block)-1]
			if vec != nil {
				c.encode(vec.Slice())
			}
			if c.invNorm == 0 {
				next.pending = append(next.pending, id)
			}
			return nil
		})
		if err != nil {
			return err
		}
		if len(block) == 0 {
			break
		}
		if len(block) < cap(block) {
			block = slices.Clone(block)
		}
		next.blocks = append(next.blocks, block)
		next.count += len(block)
		remaining -= len(block)
		next.lastID = block[len(block)-1].id
		if next.lastID < last {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
		}
	}
	if old != nil && next.count == old.count && len(next.pending) == len(old.pending) {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m.imageCodes.Store(next)
	if remaining == 0 {
		slog.Warn("image shortlist reached memory limit", "files", next.count, "lastID", next.lastID)
	}
	return nil
}

func (s *imageSnapshot) lookup(id int64) *imageCode {
	i := sort.Search(len(s.blocks), func(i int) bool {
		block := s.blocks[i]
		return block[len(block)-1].id >= id
	})
	if i == len(s.blocks) {
		return nil
	}
	block := s.blocks[i]
	j := sort.Search(len(block), func(j int) bool { return block[j].id >= id })
	if j == len(block) || block[j].id != id {
		return nil
	}
	c := &block[j]
	if c.invNorm == 0 {
		return s.completed[id]
	}
	return c
}

type imageHit struct {
	id    int64
	score float32
}

// Missing codes (new or pending files) go straight to full scoring.
func (s *imageSnapshot) rank(ids []int64, query []float32) ([]imageHit, int) {
	scores := make([]imageHit, 0, len(ids))
	missing := 0
	for _, id := range ids {
		c := s.lookup(id)
		if c == nil {
			scores = append(scores, imageHit{id, math.MaxFloat32})
			missing++
			continue
		}
		var dot float32
		for i, q := range query {
			dot += q * float32(c.values[i])
		}
		scores = append(scores, imageHit{id, dot * c.invNorm})
	}
	slices.SortFunc(scores, compareImageHits)
	return scores, missing
}

func compareImageHits(a, b imageHit) int {
	if a.score == b.score {
		return cmp.Compare(a.id, b.id)
	}
	return cmp.Compare(b.score, a.score)
}

// Keep the same shortlist across the first pages. Never split equal codes.
func shortlistIDs(scores []imageHit, missing, depth int) []int64 {
	n := min(len(scores), missing+max(imageShortlistMin, 2*depth))
	for n < len(scores) && scores[n].score == scores[n-1].score {
		n++
	}
	ids := make([]int64, n)
	for i := range ids {
		ids[i] = scores[i].id
	}
	return ids
}
