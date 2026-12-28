-- Seed surviving standalone anchors without replacing newer ingestion decisions.
\set ON_ERROR_STOP on
INSERT INTO visual_identity_pdq(visual_identity_id,blob_cid,fingerprint,quality,anchor)
SELECT p.id,f.cid,r.bits,r.quality,true
FROM pdq_trial.plan p JOIN visual_identity v USING(id)
JOIN pdq_replay.files f ON f.pos=p.anchor
JOIN pdq_replay.results r ON r.pos=f.pos AND r.pos=r.anchor
JOIN save s ON s.uri=v.canonical_save_uri AND s.visual_identity_id=v.id AND s.pds_blob_cid=f.cid
WHERE p.id=p.target AND NOT EXISTS (SELECT FROM pdq_trial.queue q WHERE q.target=p.target)
AND NOT EXISTS (SELECT FROM visual_identity_pdq h WHERE h.visual_identity_id=p.id AND h.anchor)
ON CONFLICT DO NOTHING;
