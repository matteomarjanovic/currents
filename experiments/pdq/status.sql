BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
WITH progress AS (
    SELECT count(*) processed, max(pos) last_position, count(failure) unavailable,
           count(*) FILTER (WHERE pos = anchor) AS groups,
           count(*) FILTER (WHERE anchor < pos) AS copies,
           max(processed_at) last_checkpoint
    FROM pdq_replay.results
)
SELECT progress.*, total, total - processed AS remaining,
       round(100.0 * processed / nullif(total, 0), 2) AS percent
FROM progress CROSS JOIN (SELECT count(*) total FROM pdq_replay.files) snapshot;

SELECT failure, count(*) FROM pdq_replay.results
WHERE failure IS NOT NULL GROUP BY failure ORDER BY 2 DESC;

-- Only include files that have both an old group and a successful PDQ result.
SELECT * FROM pdq_replay.comparison;
ROLLBACK;
