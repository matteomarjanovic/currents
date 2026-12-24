-- Exact inclusion probabilities for the current feed.go sampler on a frozen
-- library. Enumerate at most 5*4*3 ordered draws per viewer. No impression data.
BEGIN READ ONLY;
SET LOCAL statement_timeout = '45s';
WITH scores AS (
    SELECT s.author_did, s.collection_uri, sum(exp(-0.01 * extract(epoch FROM (now() - s.created_at)) / 86400))::float8 AS weight
    FROM save s
    JOIN collection c ON c.uri = s.collection_uri AND c.canonical_embedding IS NOT NULL
    WHERE s.created_at IS NOT NULL AND NOT EXISTS (
        SELECT FROM feed_pref p WHERE p.viewer_did = s.author_did AND c.uri = ANY(p.excluded_collections)
    )
    GROUP BY s.author_did, s.collection_uri
), ranked AS (
    SELECT author_did, weight, count(*) OVER (PARTITION BY author_did) AS eligible,
           row_number() OVER (PARTITION BY author_did ORDER BY weight DESC, collection_uri) AS i
    FROM scores
), candidates AS MATERIALIZED (
    SELECT *, sum(weight) OVER (PARTITION BY author_did) AS total FROM ranked WHERE i <= 5
), draws AS (
    SELECT a.author_did, a.eligible, ARRAY[a.i,b.i,c.i] AS chosen,
           a.weight/a.total * b.weight/(a.total-a.weight) *
           c.weight/(a.total-a.weight-b.weight) AS probability
    FROM candidates a
    JOIN candidates b ON b.author_did = a.author_did AND b.i <> a.i
    JOIN candidates c ON c.author_did = a.author_did AND c.i NOT IN (a.i,b.i)
    WHERE a.eligible > 3
), inclusion AS (
    SELECT author_did, eligible, i, sum(probability) AS p
    FROM draws CROSS JOIN LATERAL unnest(chosen) i
    GROUP BY author_did, eligible, i
    UNION ALL
    SELECT author_did, eligible, i, 1 FROM candidates WHERE eligible <= 3
), viewers AS (
    SELECT author_did, eligible, sum(p*p) AS repeated, sum(1-power(1-p,5)) AS reached
    FROM inclusion GROUP BY author_did, eligible
)
SELECT CASE WHEN eligible <= 3 THEN '1-3' WHEN eligible <= 5 THEN '4-5'
            WHEN eligible <= 10 THEN '6-10' WHEN eligible <= 20 THEN '11-20'
            ELSE '21+' END AS eligible_sources,
       count(*) AS libraries, round(avg(eligible),2) AS mean_eligible,
       round(avg(greatest(eligible-5,0)),2) AS never_sampled,
       round(avg(repeated)::numeric,2) AS shared_between_two_runs,
       round(avg(reached)::numeric,2) AS distinct_in_five_runs
FROM viewers GROUP BY 1 ORDER BY min(eligible);
COMMIT;
