-- Seed one matchable file per current production identity. Run with
-- assignment OFF. Do not copy identity IDs or group decisions from staging.
\set ON_ERROR_STOP on
SET lock_timeout='3s';
INSERT INTO visual_identity_pdq(visual_identity_id,blob_cid,fingerprint,quality,anchor)
SELECT v.id,f.cid,r.bits,r.quality,true
FROM visual_identity v JOIN save s ON s.uri=v.canonical_save_uri AND s.visual_identity_id=v.id
JOIN pdq_replay.files f ON f.cid=s.pds_blob_cid AND v.canonical_blob_cid=f.cid
JOIN pdq_replay.results r ON r.pos=f.pos AND r.failure IS NULL
WHERE NOT EXISTS(SELECT FROM visual_identity_pdq h WHERE h.visual_identity_id=v.id AND h.anchor)
ON CONFLICT(visual_identity_id,blob_cid) DO UPDATE SET anchor=true
WHERE visual_identity_pdq.fingerprint=excluded.fingerprint AND visual_identity_pdq.quality=excluded.quality;
SELECT count(*) AS active, count(p.blob_cid) AS seeded, count(*) FILTER(WHERE p.quality>0) AS matchable
FROM visual_identity v LEFT JOIN visual_identity_pdq p ON p.visual_identity_id=v.id AND p.anchor
WHERE v.canonical_save_uri IS NOT NULL;
