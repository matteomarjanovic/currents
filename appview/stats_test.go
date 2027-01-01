package main

import (
	"testing"
	"time"
)

func TestStatsPeriods(t *testing.T) {
	now := time.Date(2026, 1, 2, 15, 30, 0, 0, time.FixedZone("CET", 3600))
	for window, want := range map[string]string{
		"24h": "hour", "7d": "day", "30d": "day", "90d": "week", "1y": "month", "all": "month",
	} {
		p, ok := statsPeriodFor(window, "", now)
		if !ok || p.Interval != want || p.End.Location() != time.UTC {
			t.Fatalf("%s: %+v", window, p)
		}
		if window != "all" && p.End.Sub(p.Start) != p.previousEnd.Sub(p.previousStart) {
			t.Fatalf("unequal periods: %+v", p)
		}
	}
	p, ok := statsPeriodFor("7d", "hour", now)
	if !ok || p.Interval != "hour" || p.Start.Format(time.RFC3339) != "2025-12-27T00:00:00Z" {
		t.Fatalf("7d: %+v", p)
	}
	for _, bad := range [][2]string{{"other", "day"}, {"all", "hour"}, {"7d", "other"}} {
		if _, ok := statsPeriodFor(bad[0], bad[1], now); ok {
			t.Errorf("accepted %v", bad)
		}
	}
}

func TestActivityStats(t *testing.T) {
	s := newTestStore(t)
	now := time.Date(2026, 3, 4, 12, 30, 0, 0, time.UTC)
	p, _ := statsPeriodFor("7d", "", now)
	load := func(period statsPeriod) activityStats {
		t.Helper()
		got, err := s.activityStats(t.Context(), period)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO "user" (did,created_at) VALUES ('old',$1)`, p.previousStart.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := load(p); got.TotalUsers != 1 || got.Current != (statsCounts{}) || len(got.Buckets) != 0 || got.Previous == nil {
		t.Fatalf("quiet period: %+v", got)
	}
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO "user" (did,created_at) VALUES ('new',$1)`, p.Start); err != nil {
		t.Fatal(err)
	}
	seedCollection(t, s, "a", "alice", "A", "", p.Start)
	seedCollection(t, s, "b", "bob", "B", "", p.Start)
	seedImageSave(t, s, "one", "alice", "a", "img", 1, p.Start)
	seedImageSave(t, s, "two", "alice", "", "img", 1, now.Add(-time.Hour))
	seedImageSave(t, s, "prior", "bob", "b", "img", 1, p.previousStart)
	seedImageSave(t, s, "gap", "bob", "b", "img", 1, p.previousEnd)
	seedImageSave(t, s, "future", "bob", "b", "img", 1, now)
	if _, err := s.pool.Exec(t.Context(), `UPDATE save SET resave_of_uri='source' WHERE uri='two'`); err != nil {
		t.Fatal(err)
	}
	got := load(p)
	if got.TotalUsers != 2 || got.Current != (statsCounts{ActiveUsers: 2, Registrations: 1, Saves: 2, Resaves: 1, Collections: 2}) || *got.Previous != (statsCounts{ActiveUsers: 1, Saves: 1}) {
		t.Fatalf("totals: %+v, previous %+v", got, got.Previous)
	}
	if len(got.Buckets) != 2 || !got.Buckets[0].Date.Equal(p.Start) || got.Buckets[0].ActiveUsers != 2 || got.Buckets[1].ActiveUsers != 1 {
		t.Fatalf("buckets: %+v", got.Buckets)
	}
	all, _ := statsPeriodFor("all", "", now)
	if got := load(all); got.Previous != nil || got.Current.Saves != 4 || got.Current.ActiveUsers != 2 || got.Current.Registrations != 2 {
		t.Fatalf("all time: %+v", got)
	}
}
