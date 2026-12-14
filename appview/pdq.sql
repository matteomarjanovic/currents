-- The anchor stays with the identity when a better display copy is elected.
CREATE TABLE IF NOT EXISTS visual_identity_pdq (
    visual_identity_id uuid NOT NULL REFERENCES visual_identity(id) ON DELETE CASCADE,
    blob_cid text NOT NULL,
    fingerprint bit(256) NOT NULL,
    quality smallint NOT NULL CHECK (quality BETWEEN 0 AND 100),
    anchor boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (visual_identity_id, blob_cid)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_pdq_anchor
    ON visual_identity_pdq (visual_identity_id) WHERE anchor;
