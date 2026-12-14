-- Report each rule independently. Round two is deliberately enriched for
-- disagreements, so keep its controls separate and exclude unsure verdicts.
WITH labeled AS (
    SELECT batch, CASE WHEN sample_group LIKE 'control-%' THEN 'controls'
                       WHEN batch = 1 THEN 'baseline' ELSE 'challenge' END AS stratum,
           reviewer, verdict, phash, dhash, whash, pdq
    FROM dedup_review_pair p
    JOIN dedup_review_vote v ON p.id = v.pair_id
), counts AS (
    SELECT batch, stratum, reviewer, rule,
           count(*) FILTER (WHERE verdict = 'same' AND matched) AS found,
           count(*) FILTER (WHERE verdict = 'different' AND matched) AS false_merges,
           count(*) FILTER (WHERE verdict = 'same' AND NOT matched) AS missed,
           count(*) FILTER (WHERE verdict = 'unsure') AS unsure
    FROM labeled
    CROSS JOIN LATERAL (VALUES
        ('dHash 6', dhash <= 6), ('dHash 7', dhash <= 7),
        ('pHash 6', phash <= 6), ('wHash 6', whash <= 6), ('PDQ 30', pdq <= 30)
    ) AS rules(rule, matched)
    GROUP BY batch, stratum, reviewer, rule
)
SELECT batch, stratum, dense_rank() OVER (ORDER BY reviewer) AS reviewer_number,
       rule, found, false_merges, missed, unsure,
       round(100.0 * found / nullif(found + false_merges, 0), 1) AS precision_pct,
       round(100.0 * found / nullif(found + missed, 0), 1) AS recall_pct
FROM counts ORDER BY batch, stratum, reviewer_number, rule;
