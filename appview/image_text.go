package main

import (
	"container/heap"
	"context"
	"errors"
	"slices"
	"sync/atomic"

	lru "github.com/hashicorp/golang-lru/v2"
)

const (
	textCacheDepth = 1024
	textMaxDepth   = 16384
)

var errTextFallback = errors.New("use indexed text search")

// Cache only scores over immutable codes. Each snapshot owns its cache.
// New and pending files go to FP32 scoring on every request.
type imageSnapshot struct {
	blocks    []imageCodes
	count     int
	lastID    int64
	completed map[int64]*imageCode
	pending   []int64
	cache     *lru.Cache[[768]int8, []imageHit]
	scan      chan struct{}
	stale     atomic.Bool
}

func newImageSnapshot() *imageSnapshot {
	// About 2 MiB of ranked IDs and scores. The size is a positive constant.
	cache, _ := lru.New[[768]int8, []imageHit](128)
	return &imageSnapshot{completed: make(map[int64]*imageCode), cache: cache, scan: make(chan struct{}, 1)}
}

// Keep the worst retained hit at the root. IDs are scanned in ascending
// order, so a later tie cannot displace an earlier one.
type textHeap []imageHit

func (h textHeap) Len() int           { return len(h) }
func (h textHeap) Less(i, j int) bool { return compareImageHits(h[i], h[j]) > 0 }
func (h textHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *textHeap) Push(v any)        { *h = append(*h, v.(imageHit)) }
func (h *textHeap) Pop() any {
	last := len(*h) - 1
	v := (*h)[last]
	*h = (*h)[:last]
	return v
}

// ARM chips with dot-product support replace this portable implementation.
var imageDot = scalarImageDot

func scalarImageDot(a, b *[768]int8) int32 {
	var sum int32
	for i, x := range a {
		sum += int32(x) * int32(b[i])
	}
	return sum
}

func (s *imageSnapshot) textHits(ctx context.Context, q *[768]int8, k int) ([]imageHit, error) {
	if hits, ok := s.cache.Get(*q); ok && k == textCacheDepth+1 {
		return hits, nil
	}
	// A scan reads up to 1 GiB. Serialize misses and coalesce concurrent
	// copies of the same search. The initial scan precedes the transaction.
	select {
	case s.scan <- struct{}{}:
		defer func() { <-s.scan }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if hits, ok := s.cache.Get(*q); ok && k == textCacheDepth+1 {
		return hits, nil
	}
	hits := make(textHeap, 0, k)
	for _, block := range s.blocks {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		for i := range block {
			c := &block[i]
			if c.invNorm == 0 {
				c = s.completed[c.id]
				if c == nil {
					continue
				}
			}
			// Query norm is constant for all files.
			score := float32(imageDot(&c.values, q)) * c.invNorm
			if len(hits) < k {
				heap.Push(&hits, imageHit{c.id, score})
			} else if score > hits[0].score {
				hits[0] = imageHit{c.id, score}
				heap.Fix(&hits, 0)
			}
		}
	}
	slices.SortFunc(hits, compareImageHits)
	if k == textCacheDepth+1 {
		s.cache.Add(*q, hits)
	}
	return hits, nil
}

func (s *imageSnapshot) textIDs(ctx context.Context, embedding []float32, depth int) ([]int64, error) {
	if s.stale.Load() || len(s.pending) > hybridPaletteLimit || depth > textMaxDepth/2 {
		return nil, errTextFallback
	}
	var q imageCode
	q.encode(embedding)
	if q.invNorm == 0 {
		return nil, errTextFallback
	}
	// One extra hit detects a tie extending beyond the retained prefix.
	// Retry with more candidates for ties, deep pages or heavy deduplication.
	for n := max(textCacheDepth, 2*depth); n <= textMaxDepth; n *= 2 {
		hits, err := s.textHits(ctx, &q.values, n+1)
		if err != nil {
			return nil, err
		}
		ids := shortlistIDs(hits, 0, depth)
		if len(ids) <= n {
			return ids, nil
		}
	}
	return nil, errTextFallback
}
