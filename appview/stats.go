package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"time"
)

type registrationBucketView struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
}

// Keep the original daily registration response for clients without a window.
func (s *Server) APIAdminStats(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if window := query.Get("window"); window != "" {
		period, ok := statsPeriodFor(window, query.Get("interval"), time.Now().UTC())
		if !ok {
			http.Error(w, "invalid stats window or interval", http.StatusBadRequest)
			return
		}
		stats, err := s.Store.activityStats(r.Context(), period)
		if err != nil {
			slog.Error("activityStats", "err", err)
			http.Error(w, "internal", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(stats)
		return
	}

	buckets, err := s.Store.RegistrationsByDay(r.Context())
	if err != nil {
		slog.Error("RegistrationsByDay", "err", err)
		http.Error(w, "internal", http.StatusInternalServerError)
		return
	}

	total := 0
	views := make([]registrationBucketView, len(buckets))
	for i, b := range buckets {
		views[i] = registrationBucketView{
			Date:  b.Date.UTC().Format(time.RFC3339),
			Count: b.Count,
		}
		total += b.Count
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"totalUsers":    total,
		"registrations": views,
	})
}

type statsPeriod struct {
	Start                      time.Time `json:"start"`
	End                        time.Time `json:"end"`
	Interval                   string    `json:"interval"`
	Intervals                  []string  `json:"intervals"`
	previousStart, previousEnd time.Time
}

// Calendar windows include today. Cut the comparison off at the same time
// of day, so a partial day is never compared with a full one.
func statsPeriodFor(window, interval string, now time.Time) (statsPeriod, bool) {
	p := statsPeriod{End: now.UTC()}
	var days int
	var intervals []string
	switch window {
	case "24h":
		p.Start = p.End.Add(-24 * time.Hour)
		p.previousEnd = p.Start
		p.previousStart = p.Start.Add(-24 * time.Hour)
		intervals = []string{"hour"}
	case "7d":
		days, intervals = 7, []string{"day", "hour"}
	case "30d":
		days, intervals = 30, []string{"day", "week"}
	case "90d":
		days, intervals = 90, []string{"week", "day", "month"}
	case "1y":
		days, intervals = 365, []string{"month", "week"}
	case "all":
		intervals = []string{"month", "week"}
	default:
		return p, false
	}
	if days > 0 {
		p.Start = p.End.Truncate(24*time.Hour).AddDate(0, 0, 1-days)
		p.previousStart = p.Start.AddDate(0, 0, -days)
		p.previousEnd = p.End.AddDate(0, 0, -days)
	}
	if interval == "" {
		interval = intervals[0]
	}
	p.Intervals = intervals
	p.Interval = interval
	return p, slices.Contains(intervals, interval)
}

type statsCounts struct {
	ActiveUsers   int `json:"activeUsers"`
	Registrations int `json:"registrations"`
	Saves         int `json:"saves"`
	Resaves       int `json:"resaves"`
	Collections   int `json:"collections"`
}

type statsBucket struct {
	Date time.Time `json:"date"`
	statsCounts
}

type activityStats struct {
	statsPeriod
	TotalUsers int           `json:"totalUsers"`
	Current    statsCounts   `json:"current"`
	Previous   *statsCounts  `json:"previous"`
	Buckets    []statsBucket `json:"buckets"`
}

func (m *PgStore) activityStats(ctx context.Context, p statsPeriod) (activityStats, error) {
	out := activityStats{statsPeriod: p, Buckets: []statsBucket{}}
	if !p.Start.IsZero() {
		out.Previous = &statsCounts{}
	}
	// Collapse saves by author before counting distinct contributors. ROLLUP
	// deduplicates them again across the whole period, including collection authors.
	rows, err := m.pool.Query(ctx, `
		WITH events AS (
			SELECT created_at, author_did, 'save' AS kind, resave_of_uri <> '' AS resave FROM save
			UNION ALL
			SELECT created_at, author_did, 'collection', false FROM collection
			UNION ALL
			SELECT created_at, NULL, 'registration', false FROM "user"
		), by_author AS (
			SELECT created_at < $1 AS prior,
			       date_trunc($5, created_at, 'UTC') AS bucket, author_did,
			       count(*) FILTER (WHERE kind = 'registration') AS registrations,
			       count(*) FILTER (WHERE kind = 'save') AS saves,
			       count(*) FILTER (WHERE resave) AS resaves,
			       count(*) FILTER (WHERE kind = 'collection') AS collections
			FROM events
			WHERE created_at >= $2 AND created_at < $3
			  AND (created_at >= $1 OR created_at < $4)
			GROUP BY 1, 2, 3
		), counts AS (
			SELECT prior, bucket, count(DISTINCT author_did) AS active, sum(registrations) AS registrations,
			       sum(saves) AS saves, sum(resaves) AS resaves, sum(collections) AS collections
			FROM by_author
			GROUP BY prior, ROLLUP(bucket)
			HAVING NOT prior OR grouping(bucket) = 1
		)
		SELECT coalesce(prior, false), bucket, coalesce(active, 0), coalesce(registrations, 0),
		       coalesce(saves, 0), coalesce(resaves, 0), coalesce(collections, 0), total
		FROM (SELECT count(*) AS total FROM "user" WHERE created_at < $3) users
		LEFT JOIN counts ON true
		ORDER BY bucket
	`, p.Start, p.previousStart, p.End, p.previousEnd, p.Interval)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var prior bool
		var date *time.Time
		var c statsCounts
		if err := rows.Scan(&prior, &date, &c.ActiveUsers, &c.Registrations, &c.Saves, &c.Resaves, &c.Collections, &out.TotalUsers); err != nil {
			return out, err
		}
		switch {
		case prior:
			out.Previous = &c
		case date == nil:
			out.Current = c
		default:
			out.Buckets = append(out.Buckets, statsBucket{date.UTC(), c})
		}
	}
	if p.Start.IsZero() {
		out.Start = p.End
		if len(out.Buckets) > 0 {
			out.Start = out.Buckets[0].Date
		}
	}
	return out, rows.Err()
}
