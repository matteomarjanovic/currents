package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Eurosky allows 3000 requests per five minutes. Leave room for non-blob calls.
var euroskyBlobs = rate.NewLimiter(8, 8)
var blobCooldowns sync.Map // hostname -> time.Time

func blobBackoff(host, header string) time.Time {
	now := time.Now()
	until, err := http.ParseTime(header)
	if seconds, e := strconv.Atoi(header); e == nil && seconds >= 0 {
		until = now.Add(time.Duration(seconds) * time.Second)
	} else if err != nil {
		until = now.Add(30 * time.Second)
	}
	for {
		prev, loaded := blobCooldowns.LoadOrStore(host, until)
		if !loaded {
			slog.Warn("PDS rate limited blob requests", "host", host, "until", until)
			break
		}
		if !prev.(time.Time).Before(until) {
			return prev.(time.Time)
		}
		if blobCooldowns.CompareAndSwap(host, prev, until) {
			break
		}
	}
	time.AfterFunc(time.Until(until), func() { blobCooldowns.CompareAndDelete(host, until) })
	return until
}

type blobThrottle struct{ until time.Time }

func (e *blobThrottle) Error() string { return "blob fetch returned 429" }

func allowBlob(ctx context.Context, host string) error {
	if until, ok := blobCooldowns.Load(host); ok && time.Now().Before(until.(time.Time)) {
		return &blobThrottle{until.(time.Time)}
	}
	if host != "eurosky.social" {
		return nil
	}
	wait, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := euroskyBlobs.Wait(wait); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &blobThrottle{time.Now().Add(time.Second)}
	}
	// Another request may have received a 429 while we waited.
	if until, ok := blobCooldowns.Load(host); ok && time.Now().Before(until.(time.Time)) {
		return &blobThrottle{until.(time.Time)}
	}
	return nil
}

type imageKey struct{ did, cid string }
type proxyImage struct {
	data  []byte
	mime  string
	err   error
	ready chan struct{}
}

// Cache validated responses by owner and blob, independent of CDN transforms.
// Bound both retained bytes and outstanding work on a burst of distinct URLs.
type imageCache struct {
	sync.Mutex
	items         map[imageKey]*proxyImage
	fifo          []imageKey
	bytes, active int
}

var errImageBusy = errors.New("image proxy busy")

func (c *imageCache) get(ctx context.Context, key imageKey, load func(context.Context) ([]byte, string, error)) (*proxyImage, error) {
	c.Lock()
	img := c.items[key]
	if img == nil {
		if c.active >= 64 {
			c.Unlock()
			return nil, errImageBusy
		}
		if c.items == nil {
			c.items = make(map[imageKey]*proxyImage)
		}
		img = &proxyImage{ready: make(chan struct{})}
		c.items[key] = img
		c.active++
		// A disconnected first caller must not cancel another caller's download.
		go func() {
			fetch, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			img.data, img.mime, img.err = load(fetch)
			c.Lock()
			defer c.Unlock()
			c.active--
			if img.err != nil {
				delete(c.items, key)
			} else {
				c.bytes += cap(img.data)
				c.fifo = append(c.fifo, key)
				for c.bytes > 64<<20 || len(c.fifo) > 2048 {
					oldest := c.fifo[0]
					c.fifo = c.fifo[1:]
					c.bytes -= cap(c.items[oldest].data)
					delete(c.items, oldest)
				}
			}
			close(img.ready)
		}()
	}
	c.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-img.ready:
		return img, img.err
	}
}
