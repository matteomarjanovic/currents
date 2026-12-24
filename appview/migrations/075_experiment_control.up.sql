-- Each change starts a new interval. The unique revision serializes edits
-- from multiple admin tabs without a process-local flag or background poll.
CREATE TABLE ml_control (
    experiment text NOT NULL,
    revision integer NOT NULL,
    state text NOT NULL CHECK (state IN ('ready','running','paused','stopped')),
    traffic smallint NOT NULL CHECK (traffic BETWEEN 1 AND 100),
    changed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (experiment, revision)
);
INSERT INTO ml_control (experiment, revision, state, traffic) VALUES ('for-you-aa-v1', 0, 'ready', 100);

CREATE VIEW ml_current AS
SELECT DISTINCT ON (experiment) * FROM ml_control ORDER BY experiment, revision DESC;

CREATE VIEW ml_period AS
SELECT *, lead(changed_at, 1, now()) OVER (PARTITION BY experiment ORDER BY revision) AS ended_at
FROM ml_control;

-- The dashboard and the command-line report share one metric definition.
CREATE VIEW ml_for_you_report AS
WITH pages AS MATERIALIZED (
    SELECT * FROM ml_request WHERE experiment = 'for-you-aa-v1'
      AND served_at >= now() - interval '30 days'
), interactions AS (
    SELECT p.variant, p.participant, p.run_id, p.id, e.position,
           p.images[e.position] AS image, p.sources[e.position] AS source,
           min(e.received_at) AS exposed_at, max(e.received_at) AS latest,
           bool_or(kind = 'view') AS viewed, bool_or(kind = 'open') AS opened,
           min(e.received_at) FILTER (WHERE kind = 'save') AS saved_at
    FROM pages p JOIN ml_event e ON e.request_id = p.id
    GROUP BY p.variant, p.participant, p.run_id, p.id, e.position, p.images[e.position], p.sources[e.position]
), per_image AS (
    SELECT *, min(exposed_at) OVER (PARTITION BY participant) AS enrolled,
           row_number() OVER (PARTITION BY participant, image, viewed ORDER BY exposed_at, id, position) AS appearance
    FROM interactions
), per_user AS (
    SELECT variant, participant, enrolled,
           count(DISTINCT image) FILTER (WHERE saved_at < enrolled + interval '168 hours') AS saves_7d,
           bool_or(exposed_at >= enrolled + interval '24 hours' AND exposed_at < enrolled + interval '168 hours') AS returned
    FROM per_image GROUP BY variant, participant, enrolled
), per_run AS (
    SELECT variant, participant, run_id, count(DISTINCT source) AS sources
    FROM per_image WHERE viewed GROUP BY variant, participant, run_id
), delivery AS (
    SELECT variant, count(DISTINCT participant) AS assigned, count(*) AS pages,
           count(*) FILTER (WHERE first_page) AS starts,
           count(*) FILTER (WHERE cardinality(images) = 0) AS empty_pages,
           sum(cardinality(images)) AS delivered,
           max(served_at) AS last_page,
           count(*) FILTER (WHERE cardinality(images)>0 AND served_at >= now()-interval '1 hour') AS recent_pages,
           percentile_disc(.95) WITHIN GROUP (ORDER BY latency_ms) AS p95_ms
    FROM pages GROUP BY variant
), engagement AS (
    SELECT variant, count(DISTINCT id) AS pages_with_action, max(latest) AS last_action,
           count(*) FILTER (WHERE viewed) AS views, count(*) FILTER (WHERE opened) AS opens,
           count(*) FILTER (WHERE viewed AND latest >= now()-interval '1 hour') AS recent_views,
           count(*) FILTER (WHERE saved_at IS NOT NULL) AS saves,
           count(*) FILTER (WHERE NOT viewed) AS actions_without_dwell,
           round(100.0 * count(*) FILTER (WHERE viewed AND appearance > 1)
                 / nullif(count(*) FILTER (WHERE viewed),0),2) AS repeat_view_pct
    FROM per_image GROUP BY variant
), outcomes AS (
    SELECT variant, count(*) AS mature_users,
           round(avg(saves_7d),3) AS mean_saves_7d, round(stddev_samp(saves_7d),3) AS sd_saves_7d,
           round(100 * avg((saves_7d > 0)::int),2) AS saver_pct,
           round(100 * avg(returned::int),2) AS return_pct
    FROM per_user
    -- A pause or stop cuts off follow-up. Never treat missing days as zero activity.
    WHERE EXISTS (SELECT FROM ml_period WHERE experiment = 'for-you-aa-v1'
                  AND state = 'running' AND enrolled >= changed_at
                  AND enrolled + interval '168 hours' <= ended_at)
    GROUP BY variant
), allocation AS (
    SELECT count(*) AS users, count(*) FILTER (WHERE arms > 1) AS crossovers,
           round(abs(sum(balance)) / nullif(sqrt(count(*)::numeric),0),2) AS split_abs_z
    FROM (SELECT participant, count(DISTINCT variant) AS arms,
                 CASE min(variant) WHEN 'a' THEN 1 ELSE -1 END AS balance
          FROM pages GROUP BY participant) u
)
SELECT variant, allocation.*, coalesce(assigned,0) AS assigned, coalesce(exposed,0) AS exposed,
       pages, starts, empty_pages, delivered, p95_ms, last_page, last_action, recent_pages, recent_views, pages_with_action, views, opens, saves,
       actions_without_dwell, repeat_view_pct, mean_sources_per_run,
       coalesce(mature_users,0) AS mature_users, mean_saves_7d, sd_saves_7d, saver_pct, return_pct
FROM (VALUES ('a'), ('b')) arms(variant)
CROSS JOIN allocation
LEFT JOIN delivery USING (variant)
LEFT JOIN engagement USING (variant)
LEFT JOIN (SELECT variant, round(avg(sources),2) AS mean_sources_per_run FROM per_run GROUP BY variant) r USING (variant)
LEFT JOIN (SELECT variant, count(*) AS exposed FROM per_user GROUP BY variant) u USING (variant)
LEFT JOIN outcomes USING (variant)
ORDER BY variant;
