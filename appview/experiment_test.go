package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/sessions"
)

func TestExperimentAssignment(t *testing.T) {
	store := &PgStore{cfg: &PgStoreConfig{ExperimentSecret: []byte("test")}}
	counts := map[string]int{}
	for i := range 10000 {
		did := fmt.Sprintf("did:plc:test%d", i)
		variant := experimentVariant(store.participant(did), forYouAA)
		if variant != experimentVariant(store.participant(did), forYouAA) {
			t.Fatal("unstable assignment")
		}
		counts[variant]++
	}
	if counts["a"] < 4800 || counts["b"] < 4800 {
		t.Fatalf("unexpected allocation %v", counts)
	}
	t.Logf("synthetic 50/50 split: %v", counts)
}

func TestExperimentConfigCache(t *testing.T) {
	store := newTestStore(t)
	srv := &Server{Store: store}
	ctx := t.Context()
	checkBurst := func(revision int, traffic uint32) {
		t.Helper()
		before := store.pool.Stat().AcquireCount()
		var wg sync.WaitGroup
		for range 32 {
			wg.Go(func() {
				r, p := srv.forYouConfig(ctx, uuid.Nil)
				if r != revision || p != traffic {
					t.Errorf("config = (%d, %d), want (%d, %d)", r, p, revision, traffic)
				}
			})
		}
		wg.Wait()
		if reads := store.pool.Stat().AcquireCount() - before; reads != 1 {
			t.Fatalf("one cache refresh acquired %d connections", reads)
		}
	}
	checkBurst(0, 0)
	// Another instance starts the experiment. Advance past expiry without sleeping.
	if _, err := store.pool.Exec(ctx, `INSERT INTO ml_control (experiment,revision,state,traffic) VALUES ($1,1,'running',25)`, forYouAA); err != nil {
		t.Fatal(err)
	}
	if _, traffic := srv.forYouConfig(ctx, uuid.Nil); traffic != 0 {
		t.Fatal("inactive configuration was not cached")
	}
	srv.forYou.expires = time.Now().Add(-time.Second)
	checkBurst(1, 25)
}

func TestExperimentAttribution(t *testing.T) {
	store := newTestStore(t)
	ctx := t.Context()
	const viewer = "did:plc:experiment"
	const other = "did:plc:other"
	srv := &Server{Store: store, CookieStore: sessions.NewCookieStore([]byte("test"))}
	token := func(did string) string {
		t.Helper()
		value, err := srv.encodeSessionToken(did, "session", "viewer.test")
		if err != nil {
			t.Fatal(err)
		}
		return "Bearer " + value
	}
	uri := "at://" + viewer + "/is.currents.feed.collection/one"
	seedCollection(t, store, uri, viewer, "One", "", testBase)
	for i := range 6 {
		_, _, emb := seedFeedImage(t, store, i, testBase)
		if i == 0 {
			if err := store.UpdateCollectionEmbedding(ctx, uri, emb); err != nil {
				t.Fatal(err)
			}
		}
	}
	cursor, err := encodeFeedCursor(feedCursor{Version: 1, Mode: feedCursorModePositive, Seed: 42, Initialized: true, Collections: []feedCursorCollection{{URI: uri}}})
	if err != nil {
		t.Fatal(err)
	}
	get := func(header string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/xrpc/is.currents.feed.getFeed?personalized=1&excludeSaved=true&limit=4&cursor="+cursor, nil)
		r.Header.Set("Authorization", token(viewer))
		if header != "none" {
			r.Header.Set("X-Currents-Measure", "1")
		}
		if header != "" {
			r.Header.Set(header, "1")
		}
		w := httptest.NewRecorder()
		srv.XRPCGetFeed(w, r)
		if w.Code != 200 {
			t.Fatalf("getFeed %d %s", w.Code, w.Body)
		}
		return w
	}
	const header = "X-Currents-Request"
	control := get("")
	if control.Header().Get(header) != "" {
		t.Fatal("enabled by default")
	}
	if _, err := store.pool.Exec(ctx, `INSERT INTO ml_control (experiment,revision,state,traffic) VALUES ($1,1,'running',100)`, forYouAA); err != nil {
		t.Fatal(err)
	}
	srv.forYou.invalidate()
	for _, h := range []string{"none", "DNT", "Sec-GPC"} {
		if get(h).Header().Get(header) != "" {
			t.Fatalf("tracked with %s", h)
		}
	}
	page := get("")
	if page.Body.String() != control.Body.String() {
		t.Fatal("instrumentation changed results")
	}
	id, err := uuid.Parse(page.Header().Get(header))
	if err != nil {
		t.Fatal(err)
	}
	var n, sources int
	if err := store.pool.QueryRow(ctx, `SELECT cardinality(images), (SELECT count(DISTINCT value) FROM unnest(sources) value) FROM ml_request WHERE id=$1`, id).Scan(&n, &sources); err != nil || n != 4 || sources != 1 {
		t.Fatalf("request images %d, sources %d, err %v", n, sources, err)
	}
	post := func(did string, data []byte, status int) {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/experiments/events", bytes.NewReader(data))
		if did != "" {
			r.Header.Set("Authorization", token(did))
		}
		w := httptest.NewRecorder()
		srv.APIExperimentEvents(w, r)
		if w.Code != status {
			t.Fatalf("events %d %s", w.Code, w.Body)
		}
	}
	count := func(want int) {
		t.Helper()
		var got int
		if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM ml_event`).Scan(&got); err != nil || got != want {
			t.Fatalf("events: got %d want %d err %v", got, want, err)
		}
	}
	data, _ := json.Marshal([]experimentEvent{{id, 1, "view"}, {id, 1, "open"}, {id, 1, "save"}, {id, 5, "view"}})
	post("", data, 401)
	post(viewer, []byte(strings.Replace(string(data), "view", "bogus", 1)), 400)
	post(viewer, append(data, 'x'), 400)
	post(other, data, 204)
	count(0)
	post(viewer, data, 204)
	post(viewer, data, 204)
	count(3)
	if _, err := store.pool.Exec(ctx, `UPDATE ml_request SET served_at=$1 WHERE id=$2`, time.Now().Add(-31*24*time.Hour), id); err != nil {
		t.Fatal(err)
	}
	post(viewer, []byte(strings.ReplaceAll(string(data), `"position":1`, `"position":2`)), 204)
	count(3)
	if err := store.expireExperimentData(ctx); err != nil {
		t.Fatal(err)
	}
	count(0)
	page = get("")
	post(viewer, []byte(strings.ReplaceAll(string(data), id.String(), page.Header().Get(header))), 204)
	count(3)
	if err := store.DeleteUserData(ctx, viewer, ""); err != nil {
		t.Fatal(err)
	}
	count(0)
}

func TestExperimentReport(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	_, err := s.pool.Exec(ctx, `
		INSERT INTO ml_control VALUES ('for-you-aa-v1',1,'running',100,now()-interval '11 days');
		WITH pages AS (
			INSERT INTO ml_request (id, experiment, variant, participant, run_id, first_page, images, sources, latency_ms, served_at)
			SELECT gen_random_uuid(), 'for-you-aa-v1', 'a', '00000000-0000-0000-0000-000000000001', n, true,
				ARRAY[10,20], ARRAY[1,2], 8, now() - n*interval '1 day' FROM unnest(ARRAY[10,8]) n
			RETURNING id, served_at
		)
		INSERT INTO ml_event (request_id, position, kind, received_at)
		SELECT id, position, kind, served_at FROM pages CROSS JOIN (VALUES (1,'view'),(1,'save'),(2,'view')) e(position,kind)
	`)
	if err != nil {
		t.Fatal(err)
	}
	query, err := os.ReadFile("../experiments/for-you/report.sql")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	results, err := conn.Conn().PgConn().Exec(ctx, string(query)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	report := results[2]
	if len(report.Rows) != 2 {
		t.Fatal("missing arm")
	}
	want := map[string]string{"assigned": "1", "exposed": "1", "mean_sources_per_run": "2.00", "repeat_view_pct": "50.00", "mean_saves_7d": "1.000", "return_pct": "100.00", "saves": "2"}
	for i, field := range report.FieldDescriptions {
		if expected, ok := want[field.Name]; ok {
			if got := string(report.Rows[0][i]); got != expected {
				t.Errorf("%s = %s want %s", field.Name, got, expected)
			}
			delete(want, field.Name)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing columns %v", want)
	}
	// The same activity no longer qualifies after a gap during the first week.
	if _, err := conn.Exec(ctx, `
		INSERT INTO ml_control VALUES
			('for-you-aa-v1',2,'paused',100,now()-interval '6 days'),
			('for-you-aa-v1',3,'running',100,now()-interval '5 days')`); err != nil {
		t.Fatal(err)
	}
	var mature int
	if err := conn.QueryRow(ctx, `SELECT mature_users FROM ml_for_you_report WHERE variant='a'`).Scan(&mature); err != nil || mature != 0 {
		t.Fatalf("interrupted observation counted: %d, %v", mature, err)
	}
}

func TestExperimentAdmin(t *testing.T) {
	store := newTestStore(t)
	ctx := t.Context()
	srv := &Server{Store: store, CookieStore: sessions.NewCookieStore([]byte("test"))}
	const did = "did:plc:operator"
	token, err := srv.encodeSessionToken(did, "session", "operator.test")
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, key, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/api/admin/experiments", strings.NewReader(body))
		r.SetPathValue("key", key)
		if want != 401 {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		handler := srv.adminExperiments
		if method == "PUT" {
			handler = srv.adminChangeExperiment
		} else if key != "" {
			handler = srv.adminExperimentReport
		}
		w := httptest.NewRecorder()
		srv.requireAdmin(handler)(w, r)
		if w.Code != want {
			t.Fatalf("%s %s %s = %d (%s), want %d", method, key, body, w.Code, w.Body, want)
		}
		return w.Body.String()
	}
	for _, status := range []int{401, 403} {
		call("GET", "", "", status)
		call("GET", forYouAA, "", status)
		call("PUT", forYouAA, "{}", status)
	}
	if _, err := store.pool.Exec(ctx, `INSERT INTO admin(did) VALUES($1)`, did); err != nil {
		t.Fatal(err)
	}
	state := func(expected string, revision, traffic int) {
		t.Helper()
		var res struct {
			Control struct {
				State             string
				Revision, Traffic int
			}
		}
		body := call("GET", "", "", 200)
		if json.Unmarshal([]byte(body), &res) != nil || res.Control.State != expected || res.Control.Revision != revision || res.Control.Traffic != traffic {
			t.Fatalf("unexpected control: %s", body)
		}
	}
	state("ready", 0, 100)
	if _, traffic := srv.forYouConfig(ctx, uuid.Nil); traffic != 0 {
		t.Fatal("unexpected initial traffic")
	}
	call("PUT", "unknown", "{}", 404)
	call("GET", "unknown", "", 404)
	for _, body := range []string{`{"action":"start","traffic":10}`, `{"action":"start","revision":0,"traffic":0}`, `{"action":"start","revision":0,"traffic":101}`, `{"action":"pause","revision":0,"traffic":50}`} {
		call("PUT", forYouAA, body, 400)
	}
	call("PUT", forYouAA, `{"action":"resume","revision":0,"traffic":10}`, 409)
	start := `{"action":"start","revision":0,"traffic":20}`
	call("PUT", forYouAA, start, 204)
	call("PUT", forYouAA, start, 409)
	state("running", 1, 20)
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-Currents-Measure", "1")
	var enrolled *experimentAssignment
	var viewer string
	for i := range 30 {
		testDID := fmt.Sprintf("did:plc:test%d", i)
		got := srv.assignExperiment(req, testDID)
		if (got != nil) != (trafficBucket(store.participant(testDID), forYouAA) < 20) {
			t.Fatal("wrong traffic allocation")
		}
		if got != nil {
			enrolled, viewer = got, testDID
		}
	}
	if enrolled == nil {
		t.Fatal("no participants")
	}
	rows := []SaveRow{{BlobCID: "private-blob", feedSource: "private-source"}}
	page := httptest.NewRecorder()
	srv.measureFeed(page, req, viewer, enrolled, 1, rows, 15*time.Millisecond)
	id := page.Header().Get("X-Currents-Request")
	if id == "" {
		t.Fatal("missing request id")
	}
	call("PUT", forYouAA, `{"action":"pause","revision":1}`, 204)
	state("paused", 2, 20)
	if srv.assignExperiment(req, viewer) != nil {
		t.Fatal("enrolled while paused")
	}
	call("PUT", forYouAA, `{"action":"resume","revision":2,"traffic":100}`, 204)
	if got := srv.assignExperiment(req, viewer); got == nil || got.variant != enrolled.variant {
		t.Fatal("assignment changed on resume")
	}
	stale := httptest.NewRecorder()
	srv.measureFeed(stale, req, viewer, enrolled, 1, rows, time.Millisecond)
	if stale.Header().Get("X-Currents-Request") != "" {
		t.Fatal("accepted pre-pause assignment")
	}
	event := httptest.NewRequest("POST", "/", strings.NewReader(fmt.Sprintf(`[{"request":"%s","position":1,"kind":"view"}]`, id)))
	viewerToken, err := srv.encodeSessionToken(viewer, "session", "viewer.test")
	if err != nil {
		t.Fatal(err)
	}
	event.Header.Set("Authorization", "Bearer "+viewerToken)
	w := httptest.NewRecorder()
	srv.APIExperimentEvents(w, event)
	if w.Code != 204 {
		t.Fatal(w.Code)
	}
	call("PUT", forYouAA, `{"action":"stop","revision":3}`, 204)
	call("PUT", forYouAA, `{"action":"resume","revision":4,"traffic":100}`, 409)
	state("stopped", 4, 100)
	if srv.assignExperiment(req, viewer) != nil {
		t.Fatal("enrolled after stop")
	}
	body := call("GET", forYouAA, "", 200)
	var report struct {
		Arms  []struct{ Exposed int }
		Daily []struct{ Assigned, Views int }
	}
	if json.Unmarshal([]byte(body), &report) != nil || len(report.Arms) != 2 || len(report.Daily) != 1 || report.Daily[0].Assigned != 1 || report.Daily[0].Views != 0 || strings.Contains(body, id) || strings.Contains(body, "private-") {
		t.Fatalf("unexpected report: %s", body)
	}
}

func TestExperimentSelfExclusion(t *testing.T) {
	store := newTestStore(t)
	ctx := t.Context()
	srv := &Server{Store: store, CookieStore: sessions.NewCookieStore([]byte("test"))}
	const me, other = "did:plc:owner", "did:plc:another"
	if _, err := store.pool.Exec(ctx, `
		INSERT INTO admin(did) VALUES ('did:plc:owner'), ('did:plc:another');
		INSERT INTO ml_control (experiment,revision,state,traffic) VALUES ('for-you-aa-v1',1,'running',100)`); err != nil {
		t.Fatal(err)
	}
	request := func(did, method, body string) *http.Request {
		t.Helper()
		r := httptest.NewRequest(method, "/", strings.NewReader(body))
		if did != "" {
			token, err := srv.encodeSessionToken(did, "session", "viewer.test")
			if err != nil {
				t.Fatal(err)
			}
			r.Header.Set("Authorization", "Bearer "+token)
		}
		r.Header.Set("X-Currents-Measure", "1")
		return r
	}
	set := func(did, body string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		srv.requireAdmin(srv.adminExperimentExclusion)(w, request(did, "PUT", body))
		if w.Code != want {
			t.Fatalf("exclusion: got %d want %d", w.Code, want)
		}
	}
	const on = `{"excludeSelf":true}`
	set("", on, 401)
	set("did:plc:viewer", on, 403)
	set(me, `{}`, 400)
	set(me, `{"excludeSelf":true,"did":"did:plc:another"}`, 400)

	serve := func(did string, assignment *experimentAssignment) string {
		t.Helper()
		w := httptest.NewRecorder()
		srv.measureFeed(w, request(did, "GET", ""), did, assignment, 42, []SaveRow{{BlobCID: "blob", feedSource: "source"}}, time.Millisecond)
		return w.Header().Get("X-Currents-Request")
	}
	send := func(did, id, kind string) {
		t.Helper()
		w := httptest.NewRecorder()
		srv.APIExperimentEvents(w, request(did, "POST", fmt.Sprintf(`[{"request":"%s","position":1,"kind":"%s"}]`, id, kind)))
		if w.Code != 204 {
			t.Fatal(w.Code)
		}
	}
	check := func(excluded bool, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		srv.requireAdmin(srv.adminExperiments)(w, request(me, "GET", ""))
		var state struct {
			Control struct {
				ExcludeSelf bool
				Revision    int
			}
		}
		if json.Unmarshal(w.Body.Bytes(), &state) != nil || state.Control.ExcludeSelf != excluded || state.Control.Revision != 1 {
			t.Fatal(w.Body.String())
		}
		w = httptest.NewRecorder()
		r := request(me, "GET", "")
		r.SetPathValue("key", forYouAA)
		srv.requireAdmin(srv.adminExperimentReport)(w, r)
		type totals struct{ Assigned, Views, Saves int }
		var report struct{ Arms, Daily []totals }
		if json.Unmarshal(w.Body.Bytes(), &report) != nil {
			t.Fatal(w.Body.String())
		}
		for _, rows := range [][]totals{report.Arms, report.Daily} {
			var assigned, views, saves int
			for _, row := range rows {
				assigned += row.Assigned
				views += row.Views
				saves += row.Saves
			}
			if assigned != want || views != want || saves != 0 {
				t.Fatalf("unexpected report %s", w.Body)
			}
		}
	}
	assignment := srv.assignExperiment(request(me, "GET", ""), me)
	id := serve(me, assignment)
	send(me, id, "view")
	send(other, serve(other, srv.assignExperiment(request(other, "GET", ""), other)), "view")
	check(false, 2)
	set(me, on, 204)
	set(me, on, 204)
	check(true, 1)
	if srv.assignExperiment(request(me, "GET", ""), me) != nil || srv.assignExperiment(request(other, "GET", ""), other) == nil {
		t.Fatal("only the excluded participant should bypass assignment")
	}
	if serve(me, assignment) != "" {
		t.Fatal("stale assignment recorded a page")
	}
	send(me, id, "save")
	set(me, `{"excludeSelf":false}`, 204)
	check(false, 2)
	if got := srv.assignExperiment(request(me, "GET", ""), me); got == nil || *got != *assignment {
		t.Fatal("assignment changed after restoring participation")
	}
}
