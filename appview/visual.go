package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"log/slog"

	"github.com/bluesky-social/indigo/atproto/identity"
	"github.com/bluesky-social/indigo/atproto/syntax"
)

// Blob traffic concentrates on a handful of large PDS hosts, and the default
// transport keeps only 2 idle connections per host — enough to force a fresh
// TLS handshake on almost every fetch once anything runs concurrently.
var blobHTTPClient = &http.Client{
	Timeout: 30 * time.Second,
	Transport: &http.Transport{
		DialContext:         publicDialer.DialContext,
		MaxIdleConns:        200,
		MaxIdleConnsPerHost: 32,
		IdleConnTimeout:     90 * time.Second,
	},
	CheckRedirect: checkFetchRedirect,
}

// ── Inference client ──────────────────────────────────────────────────────────

type InferenceClient struct {
	baseURL                           string
	client                            *http.Client
	texts                             atomic.Pointer[textEmbeddingCache]
	textRequests, textHits, textCalls atomic.Uint64
}

type InferenceQueueHealth struct {
	Pending int `json:"pending"`
	Max     int `json:"max"`
}

type InferenceHealth struct {
	Status string `json:"status"`
	Device string `json:"device"`
	DType  string `json:"dtype"`
	Model  string `json:"model"`
	UMAP   bool   `json:"umap"`
	Queues struct {
		Text  InferenceQueueHealth `json:"text"`
		Image InferenceQueueHealth `json:"image"`
	} `json:"queues"`
}

func NewInferenceClient(baseURL string) *InferenceClient {
	c := &InferenceClient{
		baseURL: baseURL,
		client:  &http.Client{Timeout: 30 * time.Second},
	}
	c.texts.Store(newTextEmbeddingCache(""))
	return c
}

func (c *InferenceClient) Health(ctx context.Context) (InferenceHealth, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/health", nil)
	if err != nil {
		return InferenceHealth{}, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return InferenceHealth{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return InferenceHealth{}, fmt.Errorf("inference server returned %d", resp.StatusCode)
	}
	var health InferenceHealth
	if err := json.NewDecoder(resp.Body).Decode(&health); err != nil {
		return InferenceHealth{}, fmt.Errorf("decoding inference health: %w", err)
	}
	return health, nil
}

// ImageEmbedding holds the result of an /embed/image call.
// UMAPEmbedding is nil when the inference server has no UMAP model loaded.
// SafetyScores is nil when the inference server has no moderation heads loaded;
// the appview treats safety scoring as optional so the backend can deploy ahead
// of the heads being trained.
type ImageEmbedding struct {
	Embedding      []float32       `json:"embedding"`
	UMAPEmbedding  []float32       `json:"umap_embedding"`
	Width          int             `json:"width"`
	Height         int             `json:"height"`
	DominantColors json.RawMessage `json:"dominant_colors"`
	SafetyScores   *SafetyScores   `json:"safety_scores,omitempty"`
	JunkScore      *float32        `json:"junk_score,omitempty"` // nil when no feed junk head is loaded
}

func (c *InferenceClient) doImageRequest(ctx context.Context, path string, imageBytes []byte, mimeType string, fields map[string]string) (*http.Response, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if mimeType == "" {
		mimeType = http.DetectContentType(imageBytes)
	}
	for key, value := range fields {
		if err := mw.WriteField(key, value); err != nil {
			return nil, err
		}
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", `form-data; name="file"; filename="image"`)
	h.Set("Content-Type", mimeType)
	fw, err := mw.CreatePart(h)
	if err != nil {
		return nil, err
	}
	if _, err := fw.Write(imageBytes); err != nil {
		return nil, err
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return c.client.Do(req)
}

func (c *InferenceClient) EmbedImage(ctx context.Context, imageBytes []byte, mimeType string) (ImageEmbedding, error) {
	resp, err := c.doImageRequest(ctx, "/embed/image", imageBytes, mimeType, nil)
	if err != nil {
		return ImageEmbedding{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return ImageEmbedding{}, &remoteHTTPError{operation: "inference server", status: resp.StatusCode, body: string(body)}
	}

	var result ImageEmbedding
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return ImageEmbedding{}, fmt.Errorf("decoding inference response: %w", err)
	}
	return result, nil
}

// Palette extracts the dominant-color palette without running the embedding
// model — used by the colors backfill.
func (c *InferenceClient) Palette(ctx context.Context, imageBytes []byte, mimeType string) (json.RawMessage, error) {
	resp, err := c.doImageRequest(ctx, "/palette", imageBytes, mimeType, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("inference server returned %d: %s", resp.StatusCode, body)
	}

	var result struct {
		DominantColors json.RawMessage `json:"dominant_colors"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decoding inference response: %w", err)
	}
	return result.DominantColors, nil
}

func (c *InferenceClient) TranscodeImage(ctx context.Context, imageBytes []byte, mimeType string) ([]byte, string, error) {
	resp, err := c.doImageRequest(ctx, "/transcode/image", imageBytes, mimeType, nil)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, "", fmt.Errorf("inference server returned %d: %s", resp.StatusCode, body)
	}

	transcoded, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("reading transcoded image response: %w", err)
	}
	outMime := resp.Header.Get("Content-Type")
	if outMime == "" {
		outMime = "image/jpeg"
	}
	return transcoded, outMime, nil
}

func (c *InferenceClient) PrepareImage(ctx context.Context, imageBytes []byte, mimeType string, maxBytes int) ([]byte, string, error) {
	resp, err := c.doImageRequest(ctx, "/prepare/image", imageBytes, mimeType, map[string]string{
		"max_bytes": strconv.Itoa(maxBytes),
	})
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, "", fmt.Errorf("inference server returned %d: %s", resp.StatusCode, body)
	}

	prepared, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("reading prepared image response: %w", err)
	}
	mimeType = resp.Header.Get("Content-Type")
	if mimeType == "" {
		mimeType = http.DetectContentType(prepared)
	}
	return prepared, mimeType, nil
}

// ClassifySafetyEmbeddings posts a batch of pre-computed 768-d embeddings to
// the inference server's CPU-only backfill endpoint and returns one SafetyScores
// per row in input order. The server L2-normalizes server-side, so callers can
// pass raw vectors straight out of visual_identity.embedding.
//
// Returns an error if no safety heads are loaded server-side (503).
func (c *InferenceClient) ClassifySafetyEmbeddings(ctx context.Context, embeddings [][]float32) ([]SafetyScores, error) {
	if len(embeddings) == 0 {
		return nil, nil
	}
	body, err := json.Marshal(map[string]any{"embeddings": embeddings})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/classify/safety/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("inference server returned %d: %s", resp.StatusCode, body)
	}
	var out struct {
		Results []SafetyScores `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decoding inference response: %w", err)
	}
	return out.Results, nil
}

// ClassifyJunkEmbeddings posts a batch of pre-computed 768-d embeddings to the
// inference server's CPU-only backfill endpoint and returns one junk
// probability (1 = unsuitable for the global feed) per row in input order.
// The server L2-normalizes server-side, so callers can pass raw vectors
// straight out of visual_identity.embedding.
//
// Returns an error if no feed junk head is loaded server-side (503).
func (c *InferenceClient) ClassifyJunkEmbeddings(ctx context.Context, embeddings [][]float32) ([]float32, error) {
	if len(embeddings) == 0 {
		return nil, nil
	}
	body, err := json.Marshal(map[string]any{"embeddings": embeddings})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/classify/junk/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("inference server returned %d: %s", resp.StatusCode, body)
	}
	var out struct {
		Results []float32 `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decoding inference response: %w", err)
	}
	return out.Results, nil
}

func (c *InferenceClient) requestTextEmbedding(ctx context.Context, text string) ([]float32, error) {
	body, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/embed/text", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("inference server returned %d: %s", resp.StatusCode, b)
	}
	var result struct {
		Embedding []float32 `json:"embedding"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decoding inference response: %w", err)
	}
	return result.Embedding, nil
}

// ── Colors ────────────────────────────────────────────────────────────────────

type dominantColor struct {
	Hex      string  `json:"hex"`
	Fraction float64 `json:"fraction"`
}

// hybridColorBounds uses chroma, the distance from the neutral gray axis in Lab. Keep the
// radius below that distance for muted hues, with a floor for near-grays.
func hybridColorBounds(lab [3]float32) (radius, minChroma float64) {
	chroma := math.Hypot(float64(lab[1]), float64(lab[2]))
	// A close shade can still be nearly gray. Require 70% of the requested
	// chroma, fading the floor to zero for neutral queries.
	return min(colorHybridMaxDeltaE, max(8, 0.6*chroma)), max(0, min(0.7*chroma, chroma-2))
}

// hybridColorCells lists 4-unit Lab cells intersecting the search sphere.
// The packing matches idx_vic_hybrid_cells. SQL rechecks the exact distance.
func hybridColorCells(lab [3]float32, radius float64) []int32 {
	var lo, hi [3]int
	for i, value := range lab {
		lo[i] = int(math.Floor((float64(value) - radius) / 4))
		hi[i] = int(math.Floor((float64(value) + radius) / 4))
	}
	gapSquared := func(cell int, value float32) float64 {
		gap := max(0, math.Abs(float64(cell*4+2)-float64(value))-2)
		return gap * gap
	}
	var cells []int32
	for a := lo[1]; a <= hi[1]; a++ {
		for b := lo[2]; b <= hi[2]; b++ {
			ab := gapSquared(a, lab[1]) + gapSquared(b, lab[2])
			for l := lo[0]; l <= hi[0]; l++ {
				if ab+gapSquared(l, lab[0]) <= radius*radius {
					cells = append(cells, int32((a*128+b)*32+l))
				}
			}
		}
	}
	return cells
}

// hexToLab converts a #rrggbb color to CIELab (D65). It is the single
// definition of the color space behind visual_identity_color: both stored
// palettes and query colors go through it, so ΔE comparisons are consistent.
func hexToLab(hex string) ([3]float32, error) {
	if len(hex) == 7 && hex[0] == '#' {
		hex = hex[1:]
	}
	if len(hex) != 6 {
		return [3]float32{}, fmt.Errorf("invalid hex color %q", hex)
	}
	v, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return [3]float32{}, fmt.Errorf("invalid hex color %q", hex)
	}

	var lin [3]float64
	for i, ch := range [3]uint64{v >> 16 & 0xff, v >> 8 & 0xff, v & 0xff} {
		c := float64(ch) / 255.0
		if c <= 0.04045 {
			lin[i] = c / 12.92
		} else {
			lin[i] = math.Pow((c+0.055)/1.055, 2.4)
		}
	}
	x := (0.4124564*lin[0] + 0.3575761*lin[1] + 0.1804375*lin[2]) / 0.95047
	y := 0.2126729*lin[0] + 0.7151522*lin[1] + 0.0721750*lin[2]
	z := (0.0193339*lin[0] + 0.1191920*lin[1] + 0.9503041*lin[2]) / 1.08883

	f := func(t float64) float64 {
		if t > 0.008856 {
			return math.Cbrt(t)
		}
		return t*7.787 + 16.0/116.0
	}
	fx, fy, fz := f(x), f(y), f(z)
	return [3]float32{
		float32(116.0*fy - 16.0),
		float32(500.0 * (fx - fy)),
		float32(200.0 * (fy - fz)),
	}, nil
}

// ── Image fetching ────────────────────────────────────────────────────────────

// fetchBlobFromPDS downloads a blob from the author's PDS.
// Tries the cached endpoint first; on failure falls back to DID document
// resolution to handle PDS migrations where the cached endpoint is stale.
// On a successful fallback, updates the cached endpoint in the DB.
func fetchBlobFromPDS(ctx context.Context, store *PgStore, dir identity.Directory, authorDID, blobCID string) ([]byte, string, error) {
	if cached, _ := store.GetUserPDSEndpoint(ctx, authorDID); cached != "" {
		if data, mime, err := getBlobFromEndpoint(ctx, cached, authorDID, blobCID); err == nil {
			return data, mime, nil
		} else if ctx.Err() != nil || errors.As(err, new(*blobThrottle)) {
			return nil, "", err
		}
		slog.Warn("cached PDS endpoint failed, falling back to DID resolution", "did", authorDID, "cached", cached)
	}

	ident, err := dir.LookupDID(ctx, syntax.DID(authorDID))
	if err != nil {
		return nil, "", fmt.Errorf("resolving DID %s: %w", authorDID, err)
	}
	pdsEndpoint := ident.PDSEndpoint()
	if pdsEndpoint == "" {
		return nil, "", fmt.Errorf("no PDS endpoint for DID %s", authorDID)
	}

	data, mime, err := getBlobFromEndpoint(ctx, pdsEndpoint, authorDID, blobCID)
	if err != nil {
		return nil, "", err
	}

	go func() {
		if err := store.UpdateUserPDSEndpoint(context.Background(), authorDID, pdsEndpoint); err != nil {
			slog.Error("failed to update PDS endpoint in DB", "did", authorDID, "endpoint", pdsEndpoint, "err", err)
		}
	}()

	return data, mime, nil
}

// blobUserAgent identifies Currents' own blob traffic to PDSes, so operators can
// attribute and rate-limit it instead of seeing anonymous getBlob hits.
const blobUserAgent = "currents-appview/1.0 (+https://currents.is)"

func getBlobFromEndpoint(ctx context.Context, pdsEndpoint, authorDID, blobCID string) ([]byte, string, error) {
	u, err := validateFetchURL(pdsEndpoint)
	if err != nil {
		return nil, "", err
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, "", fmt.Errorf("invalid PDS endpoint")
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/xrpc/com.atproto.sync.getBlob"
	u.RawPath = ""
	u.RawQuery = url.Values{"did": {authorDID}, "cid": {blobCID}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", blobUserAgent)
	host := strings.ToLower(u.Hostname())
	if err := allowBlob(ctx, host); err != nil {
		return nil, "", err
	}
	resp, err := blobHTTPClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("fetching blob: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, "", &blobThrottle{blobBackoff(host, resp.Header.Get("Retry-After"))}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", &remoteHTTPError{operation: "blob fetch", status: resp.StatusCode}
	}
	if resp.ContentLength > maxFetchedBlobSize {
		return nil, "", fmt.Errorf("%w: blob exceeds %d bytes", errInvalidImage, maxFetchedBlobSize)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchedBlobSize+1))
	if err != nil {
		return nil, "", fmt.Errorf("reading blob: %w", err)
	}
	if len(data) > maxFetchedBlobSize {
		return nil, "", fmt.Errorf("%w: blob exceeds %d bytes", errInvalidImage, maxFetchedBlobSize)
	}
	mimeType, err := blobImageType(data)
	if err != nil {
		return nil, "", err
	}
	return data, mimeType, nil
}

// Match the image lexicon's blob limit. Bound bytes before decoding or proxying.
const maxFetchedBlobSize = maxBlobSize

// Only serve passive raster formats, identified from bytes rather than an
// attacker-controlled Content-Type. In particular, HTML and SVG must never be
// returned as active documents from Currents' authenticated origin.
func blobImageType(data []byte) (string, error) {
	mimeType := http.DetectContentType(data)
	switch mimeType {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/bmp", "image/x-icon":
		return mimeType, nil
	}
	if bytes.HasPrefix(data, []byte("II\x2a\x00")) || bytes.HasPrefix(data, []byte("MM\x00\x2a")) {
		return "image/tiff", nil
	}
	// ISO BMFF's major brand identifies HEIF/HEIC and AVIF. Do not accept
	// generic ftyp containers (such as MP4), even if the PDS calls them images.
	if len(data) >= 16 && string(data[4:8]) == "ftyp" {
		switch string(data[8:12]) {
		case "avif", "avis":
			return "image/avif", nil
		case "heic", "heix", "hevc", "hevx":
			return "image/heic", nil
		case "mif1", "msf1":
			return "image/heif", nil
		}
	}
	if strings.HasPrefix(mimeType, "video/") {
		return "", fmt.Errorf("%w: %s", errUnsupportedMedia, mimeType)
	}
	return "", fmt.Errorf("%w: unrecognized image bytes (%s)", errInvalidImage, mimeType)
}

// ── Image proxy ──────────────────────────────────────────────────────────────

func (s *Server) ImageProxy(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	did := r.PathValue("did")
	cid := r.PathValue("cid")

	// Public images: allow any origin to fetch() them (used by the organize context
	// menu's copy/download). Overrides the credentialed CORS the global middleware sets
	// so the ACAO is a plain "*" — valid without credentials and cacheable as one entry
	// for every caller (the response is Cache-Control: immutable). No Origin echo, so an
	// <img> load that fills the cache and a later fetch() share the same permissive ACAO.
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Del("Access-Control-Allow-Credentials")
	w.Header().Del("Vary")

	img, err := s.images.get(r.Context(), imageKey{did, cid}, func(ctx context.Context) ([]byte, string, error) {
		data, mime, err := fetchBlobFromPDS(ctx, s.Store, s.Dir, did, cid)
		if err != nil || !isHEIC(mime) {
			return data, mime, err
		}
		data, _, err = s.Inference.TranscodeImage(ctx, data, mime)
		if err != nil {
			return nil, "", err
		}
		mime, err = blobImageType(data)
		return data, mime, err
	})
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		var throttle *blobThrottle
		if errors.As(err, &throttle) || errors.Is(err, errImageBusy) {
			seconds := 1
			if throttle != nil {
				seconds = max(1, int(math.Ceil(time.Until(throttle.until).Seconds())))
			}
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
			http.Error(w, "image temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		slog.Error("image proxy failed", "did", did, "cid", cid, "err", err)
		http.Error(w, "could not fetch image", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", img.mime)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Write(img.data)
}

func isHEIC(mimeType string) bool {
	switch mimeType {
	case "image/heic", "image/heif", "image/heic-sequence", "image/heif-sequence":
		return true
	}
	return false
}

// ── Quality score ─────────────────────────────────────────────────────────────

func qualityScore(width, height int) float64 {
	shortSide := math.Min(float64(width), float64(height))
	aspect := float64(width) / float64(height)

	resScore := math.Max(0.0, math.Min(1.0, (shortSide-200)/(600-200)))

	idealMin, idealMax := 0.5, 2.0
	var arScore float64
	if aspect >= idealMin && aspect <= idealMax {
		arScore = 1.0
	} else {
		distance := math.Max(idealMin-aspect, aspect-idealMax)
		arScore = math.Max(0.0, 1.0-distance)
	}

	return math.Round(((resScore+arScore)/2)*1000) / 1000
}
