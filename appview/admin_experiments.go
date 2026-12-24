package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"time"
)

// Definitions and ranking stay in code. The admin can only operate a known experiment.
var forYouBaseline = struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	Surface    string `json:"surface"`
	Hypothesis string `json:"hypothesis"`
}{
	forYouAA, "For You baseline", "For You · Web",
	"Both groups receive the current ranking. Exposure rates and saves per viewer should be similar. A persistent gap could indicate assignment or tracking issues.",
}

func (s *Server) adminExperiments(w http.ResponseWriter, r *http.Request) {
	did, _, _ := s.currentSessionDID(r)
	if did == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var state json.RawMessage
	err := s.Store.pool.QueryRow(r.Context(), `
		SELECT json_build_object(
		    'excludeSelf', EXISTS (SELECT FROM ml_exclusion WHERE participant=$2),
		    'state', c.state, 'revision', c.revision, 'traffic', c.traffic,
		    'startedAt', min(p.changed_at) FILTER (WHERE p.state='running'),
		    'changedAt', c.changed_at,
		    'activeSeconds', coalesce(sum(extract(epoch FROM p.ended_at - p.changed_at))
		        FILTER (WHERE p.state='running'),0)::bigint)
		FROM ml_current c JOIN ml_period p USING (experiment)
		WHERE c.experiment=$1
		GROUP BY c.state, c.revision, c.traffic, c.changed_at`, forYouAA, s.Store.participant(did.String())).Scan(&state)
	if err != nil {
		slog.Error("experiment state", "err", err)
		http.Error(w, "unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"definition": forYouBaseline, "control": state})
}

// Each admin controls their own account across experiments and devices.
func (s *Server) adminExperimentExclusion(w http.ResponseWriter, r *http.Request) {
	did, _, _ := s.currentSessionDID(r)
	if did == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var input struct {
		ExcludeSelf *bool `json:"excludeSelf"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF || input.ExcludeSelf == nil {
		http.Error(w, "expected excludeSelf", http.StatusBadRequest)
		return
	}
	query := `DELETE FROM ml_exclusion WHERE participant=$1`
	if *input.ExcludeSelf {
		query = `INSERT INTO ml_exclusion (participant) VALUES ($1) ON CONFLICT DO NOTHING`
	}
	if _, err := s.Store.pool.Exec(r.Context(), query, s.Store.participant(did.String())); err != nil {
		slog.Error("experiment exclusion", "err", err)
		http.Error(w, "unavailable", http.StatusInternalServerError)
		return
	}
	s.forYou.invalidate()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) adminChangeExperiment(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("key") != forYouAA {
		http.NotFound(w, r)
		return
	}
	var cmd struct {
		Action   string `json:"action"`
		Revision *int32 `json:"revision"`
		Traffic  *int   `json:"traffic"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	if dec.Decode(&cmd) != nil || dec.Decode(new(any)) != io.EOF || cmd.Revision == nil || *cmd.Revision < 0 {
		http.Error(w, "invalid command", http.StatusBadRequest)
		return
	}
	var from []string
	var to string
	switch cmd.Action {
	case "start":
		from, to = []string{"ready"}, "running"
	case "pause":
		from, to = []string{"running"}, "paused"
	case "resume":
		from, to = []string{"paused"}, "running"
	case "stop":
		from, to = []string{"running", "paused"}, "stopped"
	default:
		http.Error(w, "invalid action", http.StatusBadRequest)
		return
	}
	if (to == "running") != (cmd.Traffic != nil) || (cmd.Traffic != nil && (*cmd.Traffic < 1 || *cmd.Traffic > 100)) {
		http.Error(w, "choose 1–100% on start or resume", http.StatusBadRequest)
		return
	}
	result, err := s.Store.pool.Exec(r.Context(), `
		INSERT INTO ml_control (experiment,revision,state,traffic)
		SELECT experiment,revision+1,$3,coalesce($4,traffic) FROM ml_current
		WHERE experiment=$1 AND revision=$2 AND state=ANY($5)
		ON CONFLICT DO NOTHING`, forYouAA, *cmd.Revision, to, cmd.Traffic, from)
	if err != nil {
		slog.Error("change experiment", "err", err)
		http.Error(w, "unavailable", http.StatusInternalServerError)
		return
	}
	if result.RowsAffected() != 1 {
		http.Error(w, "refresh experiment state", http.StatusConflict)
		return
	}
	s.forYou.invalidate()
	w.WriteHeader(http.StatusNoContent)
}

// Keep controls available even when a report on a busy installation times out.
func (s *Server) adminExperimentReport(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("key") != forYouAA {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var report json.RawMessage
	err := s.Store.pool.QueryRow(ctx, `
		WITH daily AS (
		    SELECT (p.served_at AT TIME ZONE 'UTC')::date AS day, variant,
		           count(DISTINCT participant) AS assigned,
		           count(*) FILTER (WHERE kind='view') AS views,
		           count(*) FILTER (WHERE kind='open') AS opens,
		           count(*) FILTER (WHERE kind='save') AS saves
		    FROM ml_included_request p LEFT JOIN ml_event e ON e.request_id=p.id
		    WHERE experiment=$1 AND served_at >= now() - interval '30 days'
		    GROUP BY 1,2
		)
		SELECT json_build_object('asOf',now(),
		    'arms',(SELECT json_agg(a ORDER BY variant) FROM ml_for_you_report a),
		    'daily',coalesce((SELECT json_agg(d ORDER BY day,variant) FROM daily d),'[]'))`, forYouAA).Scan(&report)
	if err != nil {
		slog.Error("experiment report", "err", err)
		http.Error(w, "unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(report)
}
