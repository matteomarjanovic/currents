package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Both arms use the existing For you algorithm. Change the key for every new test.
const forYouAA = "for-you-aa-v1"

func experimentHash(key []byte, domain, value string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("currents/ml/" + domain + "\x00" + value))
	return mac.Sum(nil)
}

func (m *PgStore) participant(did string) uuid.UUID {
	return uuid.UUID(experimentHash(m.cfg.ExperimentSecret, "participant", did))
}

func experimentVariant(participant uuid.UUID, experiment string) string {
	if experimentHash(participant[:], "variant", experiment)[0] < 128 {
		return "a"
	}
	return "b"
}

func measurementAllowed(r *http.Request) bool {
	return r.Header.Get("DNT") != "1" && r.Header.Get("Sec-GPC") != "1"
}

type experimentAssignment struct {
	participant uuid.UUID
	variant     string
	revision    int
}

func trafficBucket(participant uuid.UUID, experiment string) uint32 {
	return binary.BigEndian.Uint32(experimentHash(participant[:], "traffic", experiment)) % 100
}

// Share the control row and small internal exclusion list, never viewer assignments.
type experimentCache struct {
	mu       sync.Mutex
	expires  time.Time
	revision int
	traffic  uint32 // zero when inactive or unavailable
	excluded []uuid.UUID
}

func (c *experimentCache) invalidate() {
	c.mu.Lock()
	c.expires = time.Time{}
	c.mu.Unlock()
}

func (s *Server) forYouConfig(ctx context.Context, participant uuid.UUID) (int, uint32) {
	c := &s.forYou
	// Serialize misses so a burst of feed requests shares one bounded read.
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if !now.Before(c.expires) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 50*time.Millisecond)
		defer cancel()
		err := s.Store.pool.QueryRow(ctx, `
			SELECT revision, CASE WHEN state='running' THEN traffic ELSE 0 END,
			       ARRAY(SELECT participant FROM ml_exclusion)
			FROM ml_current WHERE experiment=$1`, forYouAA).Scan(&c.revision, &c.traffic, &c.excluded)
		if err != nil {
			slog.Warn("experiment unavailable", "err", err)
			c.traffic = 0
		}
		c.expires = now.Add(5 * time.Second)
	}
	if slices.Contains(c.excluded, participant) {
		return c.revision, 0
	}
	return c.revision, c.traffic
}

// Called after optionalAuth. A service JWT cannot enroll a viewer.
func (s *Server) assignExperiment(r *http.Request, viewer string) *experimentAssignment {
	if !measurementAllowed(r) || r.Header.Get("X-Currents-Measure") != "1" {
		return nil
	}
	if r.Header.Get("Authorization") != "" {
		did, _, _ := s.sessionDIDFromAuthHeader(r)
		if did == nil || did.String() != viewer {
			return nil
		}
	}
	participant := s.Store.participant(viewer)
	revision, traffic := s.forYouConfig(r.Context(), participant)
	if traffic == 0 || trafficBucket(participant, forYouAA) >= traffic {
		return nil
	}
	return &experimentAssignment{participant, experimentVariant(participant, forYouAA), revision}
}

func (s *Server) measureFeed(w http.ResponseWriter, r *http.Request, viewer string, assignment *experimentAssignment, seed int64, rows []SaveRow, elapsed time.Duration) {
	// Make image and collection equality meaningful only within one participant.
	privateKey := experimentHash(s.Store.cfg.ExperimentSecret, "items", viewer)
	key := func(domain, value string) int64 {
		return int64(binary.BigEndian.Uint64(experimentHash(privateKey, domain, value)))
	}
	images, sources := make([]int64, len(rows)), make([]int64, len(rows))
	for i, row := range rows {
		images[i] = key("blob", row.BlobCID)
		sources[i] = key("source", row.feedSource)
	}
	id := uuid.New()
	ctx, cancel := context.WithTimeout(r.Context(), 100*time.Millisecond)
	defer cancel()
	result, err := s.Store.pool.Exec(ctx, `
		INSERT INTO ml_request (id, experiment, variant, participant, run_id, first_page, images, sources, latency_ms)
		SELECT $1,experiment,$3,$4,$5,$6,$7,$8,$9 FROM ml_current
		WHERE experiment=$2 AND state='running' AND revision=$10
		  AND NOT EXISTS (SELECT FROM ml_exclusion WHERE participant=$4)`,
		id, forYouAA, assignment.variant, assignment.participant,
		key("run", strconv.FormatInt(seed, 10)), r.URL.Query().Get("cursor") == "", images, sources, elapsed.Milliseconds(), assignment.revision)
	if err != nil {
		slog.Warn("experiment page unavailable", "err", err)
		return
	}
	if result.RowsAffected() == 0 {
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Access-Control-Expose-Headers", "X-Currents-Request")
	w.Header().Set("X-Currents-Request", id.String())
}

type experimentEvent struct {
	Request  uuid.UUID `json:"request"`
	Position int       `json:"position"`
	Kind     string    `json:"kind"`
}

func (s *Server) APIExperimentEvents(w http.ResponseWriter, r *http.Request) {
	if !measurementAllowed(r) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	did, _, _ := s.currentSessionDID(r)
	if did == nil {
		http.Error(w, "not authenticated", http.StatusUnauthorized)
		return
	}
	var events []experimentEvent
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&events); err != nil || len(events) == 0 || len(events) > 100 || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid batch", http.StatusBadRequest)
		return
	}
	for _, event := range events {
		if event.Request == uuid.Nil || event.Position < 1 || event.Position > 100 ||
			(event.Kind != "view" && event.Kind != "open" && event.Kind != "save") {
			http.Error(w, "invalid event", http.StatusBadRequest)
			return
		}
	}
	// The client only knows the page token and rank. Ignore stale/foreign references
	// and deduplicate retries, Back navigation and virtualized remounts in Postgres.
	_, err := s.Store.pool.Exec(r.Context(), `
		INSERT INTO ml_event (request_id, position, kind)
		SELECT p.id, e.position, e.kind
		FROM jsonb_to_recordset($1::jsonb) AS e(request uuid, position int, kind text)
		JOIN ml_included_request p ON p.id = e.request
		JOIN ml_current c ON c.experiment = p.experiment AND c.state = 'running' AND p.served_at >= c.changed_at
		WHERE p.participant = $2 AND p.experiment = $3 AND e.position <= cardinality(p.images)
		  AND p.served_at >= now() - interval '24 hours'
		ON CONFLICT DO NOTHING`, events, s.Store.participant(did.String()), forYouAA)
	if err != nil {
		slog.Warn("experiment events unavailable", "err", err)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *PgStore) expireExperimentData(ctx context.Context) error {
	_, err := m.pool.Exec(ctx, `DELETE FROM ml_request WHERE served_at < now() - interval '30 days'`)
	return err
}
