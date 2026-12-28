\set ON_ERROR_STOP on
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
select applied,count(*),sum(n) from pdq_trial.queue group by applied;select now()-xact_start,wait_event,left(query,50) from pg_stat_activity where query ILIKE 'call pdq_trial.merge_groups%' and state='active';
WITH live AS (
 SELECT q.target,q.anchor,v.canonical_save_uri,v.save_count,v.saver_count
 FROM pdq_trial.queue q JOIN visual_identity v ON v.id=q.target WHERE q.applied
)
SELECT count(*) checked,count(*) FILTER (WHERE c.n<>l.save_count OR c.authors<>l.saver_count OR NOT c.canonical OR f.cid IS DISTINCT FROM h.blob_cid) errors
FROM live l JOIN pdq_replay.files f ON f.pos=l.anchor
LEFT JOIN visual_identity_pdq h ON h.visual_identity_id=l.target AND h.anchor
CROSS JOIN LATERAL (SELECT count(*) n,count(distinct author_did) authors,bool_or(s.uri=l.canonical_save_uri) canonical FROM save s WHERE s.visual_identity_id=l.target) c;
select count(*) from visual_identity_pdq where anchor;
select count(*) from pg_stat_activity where wait_event_type='Lock';
ROLLBACK;
