-- Only open account reports need a post-deletion review window.
ALTER TABLE review_item ADD COLUMN subject_deleted_at timestamptz;
CREATE INDEX review_deleted_subject ON review_item(subject_deleted_at)
    WHERE subject_deleted_at IS NOT NULL;
