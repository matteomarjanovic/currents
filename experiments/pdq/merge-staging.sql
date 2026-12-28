-- Resume with CALL pdq_trial.merge_groups(20). One transaction per batch.
\set ON_ERROR_STOP on
CREATE OR REPLACE PROCEDURE pdq_trial.merge_groups(batch_size int)
LANGUAGE plpgsql AS $$
DECLARE
  ids uuid[];
  moved integer;
BEGIN
 LOOP
  SELECT array_agg(target) INTO ids FROM (
    SELECT target FROM pdq_trial.queue WHERE applied IS NULL
    ORDER BY anchor DESC LIMIT batch_size FOR UPDATE SKIP LOCKED
  ) batch;
  EXIT WHEN ids IS NULL;
  -- Acquire only the affected rows. Skip groups that changed since planning.
  PERFORM 1 FROM pdq_trial.plan p JOIN visual_identity v USING(id)
  WHERE p.target=ANY(ids) ORDER BY v.id FOR UPDATE OF v;
  PERFORM 1 FROM pdq_trial.plan p JOIN save s ON s.visual_identity_id=p.id
  WHERE p.target=ANY(ids) ORDER BY s.uri FOR UPDATE OF s;
  UPDATE pdq_trial.queue SET applied=false WHERE target=ANY(ids);
  SELECT array_agg(target) INTO ids FROM (
    SELECT p.target FROM pdq_trial.plan p
    JOIN pdq_trial.queue q USING(target)
    LEFT JOIN visual_identity v USING(id)
    LEFT JOIN save s ON s.visual_identity_id=p.id
    LEFT JOIN pdq_replay.files f ON f.cid=s.pds_blob_cid
    LEFT JOIN pdq_replay.results r ON r.pos=f.pos
    LEFT JOIN pdq_trial.moves m ON m.uri=s.uri AND m.id=p.id AND m.pds_blob_cid=s.pds_blob_cid
    WHERE p.target=ANY(ids)
    GROUP BY p.target,q.n
    HAVING count(m.uri)=q.n AND bool_and(p.id=p.target OR m.uri IS NOT NULL)
      AND bool_and(v.canonical_save_uri IS NOT NULL AND r.anchor IS NOT DISTINCT FROM p.anchor)
      AND bool_or(f.pos=p.anchor)
      AND NOT EXISTS (SELECT FROM hidden_feed_image h JOIN pdq_trial.plan hp
        ON hp.id=h.visual_identity_id WHERE hp.target=p.target)
  ) live;
  IF ids IS NOT NULL THEN
    UPDATE visual_identity_pdq h SET anchor=false FROM pdq_trial.plan p
    WHERE p.target=ANY(ids) AND h.visual_identity_id=p.id AND h.anchor;
    INSERT INTO visual_identity_pdq(visual_identity_id,blob_cid,fingerprint,quality,anchor)
    SELECT DISTINCT p.target,f.cid,r.bits,r.quality,r.pos=r.anchor
    FROM pdq_trial.plan p JOIN save s ON s.visual_identity_id=p.id
    JOIN pdq_replay.files f ON f.cid=s.pds_blob_cid JOIN pdq_replay.results r USING(pos)
    WHERE p.target=ANY(ids)
    ON CONFLICT (visual_identity_id,blob_cid) DO UPDATE SET anchor=excluded.anchor,
      fingerprint=excluded.fingerprint,quality=excluded.quality;
    UPDATE save s SET visual_identity_id=m.target FROM pdq_trial.moves m
    WHERE m.target=ANY(ids) AND m.uri=s.uri AND s.visual_identity_id=m.id;
    GET DIAGNOSTICS moved=ROW_COUNT;
    IF moved<>(SELECT sum(n) FROM pdq_trial.queue WHERE target=ANY(ids)) THEN
      RAISE EXCEPTION 'membership changed during merge';
    END IF;
    UPDATE visual_identity v SET canonical_save_uri=NULL,canonical_blob_cid=NULL,canonical_blob_did=NULL
    FROM pdq_trial.plan p WHERE p.target=ANY(ids) AND p.id<>p.target AND v.id=p.id AND v.save_count=0;
    IF EXISTS (SELECT FROM pdq_trial.plan p JOIN visual_identity v USING(id)
        WHERE p.target=ANY(ids) AND p.id<>p.target AND (v.save_count<>0 OR v.saver_count<>0 OR v.canonical_save_uri IS NOT NULL))
    THEN RAISE EXCEPTION 'inconsistent retired identity'; END IF;
    UPDATE pdq_trial.queue SET applied=true WHERE target=ANY(ids);
  END IF;
  COMMIT;
 END LOOP;
END $$;
