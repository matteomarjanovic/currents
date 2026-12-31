package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"math"
	"slices"
	"time"

	lru "github.com/hashicorp/golang-lru/v2"
	"golang.org/x/sync/singleflight"
)

const (
	textEmbeddingLimit = 1024
	textEmbeddingTTL   = 10 * time.Minute
)

type cachedEmbedding struct {
	vector  []float32
	expires time.Time
}

type textEmbeddingCache struct {
	model   string
	entries *lru.Cache[[32]byte, cachedEmbedding]
	pending singleflight.Group
}

func newTextEmbeddingCache(model string) *textEmbeddingCache {
	entries, _ := lru.New[[32]byte, cachedEmbedding](textEmbeddingLimit)
	return &textEmbeddingCache{model: model, entries: entries}
}

// Keep health checks off the search path. Swap the entire cache, including
// pending requests, so an old response cannot populate the new model's cache.
func (c *InferenceClient) watchTextModel(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		c.checkTextModel(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (c *InferenceClient) checkTextModel(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	h, err := c.Health(ctx)
	if err == nil && h.Model != "" && h.Model != c.texts.Load().model {
		c.texts.Store(newTextEmbeddingCache(h.Model))
	}
}

// Share only the model output. Each account has its own keys and anonymous
// requests use the empty viewer. Colors, pagination and visibility stay live.
func (c *InferenceClient) EmbedText(ctx context.Context, text, viewer string) ([]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.textRequests.Add(1)
	cache := c.texts.Load()
	key := sha256.Sum256([]byte(viewer + "\x00" + text))
	get := func() []float32 {
		if v, ok := cache.entries.Get(key); ok && time.Now().Before(v.expires) {
			return v.vector
		}
		return nil
	}
	if v := get(); v != nil {
		c.textHits.Add(1)
		return slices.Clone(v), nil
	}

	ch := cache.pending.DoChan(string(key[:]), func() (any, error) {
		if v := get(); v != nil {
			c.textHits.Add(1)
			return v, nil
		}
		// The HTTP client's 30s timeout bounds the shared call. One caller
		// leaving must not cancel inference for others waiting on this key.
		c.textCalls.Add(1)
		v, err := c.requestTextEmbedding(context.Background(), text)
		if err != nil {
			return nil, err
		}
		var norm float64
		for _, x := range v {
			norm += float64(x) * float64(x)
		}
		if len(v) != 768 || norm == 0 || math.IsNaN(norm) || math.IsInf(norm, 0) {
			return nil, errors.New("invalid text embedding")
		}
		cache.entries.Add(key, cachedEmbedding{v, time.Now().Add(textEmbeddingTTL)})
		return v, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-ch:
		if result.Err != nil {
			return nil, result.Err
		}
		return slices.Clone(result.Val.([]float32)), nil
	}
}
