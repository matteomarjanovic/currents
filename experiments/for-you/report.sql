-- Run within the 30-day retention window. Each column counts either server
-- deliveries, deduplicated interactions or people, never independent page trials.
BEGIN READ ONLY;
SET LOCAL statement_timeout = '30s';
SELECT * FROM ml_for_you_report ORDER BY variant;
COMMIT;
