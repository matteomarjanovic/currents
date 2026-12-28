-- One-time, merge-only trial. Run through psql on the staging snapshot.
\set ON_ERROR_STOP on
\timing on
BEGIN ISOLATION LEVEL REPEATABLE READ;
SET LOCAL lock_timeout='10s';
SET LOCAL work_mem='96MB';
CREATE SCHEMA pdq_trial;
-- A group must be completely covered, including its original anchor.
-- Leave splits, changed memberships and hidden items alone.
CREATE TEMP TABLE eligible ON COMMIT DROP AS
SELECT s.visual_identity_id id,min(r.anchor) anchor
FROM save s LEFT JOIN pdq_replay.files f ON f.cid=s.pds_blob_cid
LEFT JOIN pdq_replay.results r USING(pos)
WHERE s.visual_identity_id IS NOT NULL
GROUP BY s.visual_identity_id
HAVING count(*)=count(r.anchor) AND min(r.anchor)=max(r.anchor)
AND bool_and(s.content_nsid='is.currents.content.image')
AND NOT EXISTS (SELECT FROM hidden_feed_image h WHERE h.visual_identity_id=s.visual_identity_id);
ANALYZE eligible;
CREATE TABLE pdq_trial.plan AS
WITH ranked AS (
 SELECT e.id,e.anchor,first_value(e.id) OVER w AS target,
 bool_or(f.pos=e.anchor) OVER (PARTITION BY e.anchor) present
 FROM eligible e JOIN visual_identity v USING(id)
 JOIN save s ON s.uri=v.canonical_save_uri AND s.visual_identity_id=e.id
 JOIN pdq_replay.files f ON f.cid=s.pds_blob_cid
 WHERE v.embedding IS NOT NULL
 WINDOW w AS (PARTITION BY e.anchor ORDER BY s.quality_score DESC NULLS LAST,
 (s.width::bigint*s.height) DESC NULLS LAST, (coalesce(s.alt_text,'')<>'') DESC,f.pos,s.uri)
)
SELECT id,anchor,target FROM ranked WHERE present;
ALTER TABLE pdq_trial.plan ADD PRIMARY KEY(id);
ANALYZE pdq_trial.plan;
CREATE TABLE pdq_trial.moves AS
SELECT s.uri,s.pds_blob_cid,p.id,p.target FROM pdq_trial.plan p JOIN save s ON s.visual_identity_id=p.id WHERE p.id<>p.target;
ALTER TABLE pdq_trial.moves ADD PRIMARY KEY(uri);
CREATE INDEX ON pdq_trial.moves(target);
CREATE INDEX ON pdq_trial.plan(target);
ANALYZE pdq_trial.moves;
CREATE TABLE pdq_trial.previous_vi AS SELECT v.* FROM visual_identity v JOIN pdq_trial.plan p USING(id) WHERE p.id<>p.target;
CREATE TABLE pdq_trial.previous_colors AS SELECT c.* FROM visual_identity_color c JOIN pdq_trial.previous_vi v ON v.id=c.visual_identity_id;
CREATE TABLE pdq_trial.previous_hashes AS TABLE visual_identity_pdq;
CREATE TABLE pdq_trial.queue AS
SELECT target,max(anchor) anchor,count(*) n,NULL::boolean applied
FROM pdq_trial.moves JOIN pdq_trial.plan USING(id,target)
GROUP BY target;
ALTER TABLE pdq_trial.queue ADD PRIMARY KEY(target);
CREATE INDEX ON pdq_trial.queue(anchor DESC) WHERE applied IS NULL;
COMMIT;
