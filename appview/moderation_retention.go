package main

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Called inside account removal, after the user's saves are gone. Match the
// exact repository authority, never a DID prefix or another person's comments.
func redactModeration(ctx context.Context, tx pgx.Tx, did string, blobs []string) error {
	for _, query := range []string{
		// Reports filed by the user can still tell moderators what to review.
		`UPDATE report SET reporter_did='', reason_text=NULL WHERE reporter_did=$1`,
		`UPDATE report SET resolved_by=NULL WHERE resolved_by=$1`,
		// Only a live account case can retain the subject and report details.
		// A repeated deletion must not prolong the original review window.
		`UPDATE review_item SET subject_deleted_at=COALESCE(subject_deleted_at,now())
		 WHERE subject_uri=$1 AND source='report' AND category='account' AND status='pending'`,
		`UPDATE report r SET subject_uri='', subject_cid=NULL, reason_text=NULL, reporter_did=''
		 WHERE (subject_uri=$1 OR starts_with(subject_uri, 'at://' || $1 || '/'))
		   AND NOT EXISTS (SELECT 1 FROM review_item i WHERE i.source='report' AND i.source_ref=r.id
		     AND i.subject_deleted_at IS NOT NULL AND i.status='pending')`,
		// Shared images remain reviewable by blob. Do not assign the original
		// report to a different person who saved the same image.
		`UPDATE review_item i SET subject_uri='', subject_cid=NULL,
		   status=CASE WHEN status='pending' AND NOT EXISTS (
		      SELECT 1 FROM save s WHERE s.pds_blob_cid=i.blob_cid
		   ) THEN 'dismissed' ELSE status END
		 WHERE (subject_uri=$1 OR starts_with(subject_uri,'at://' || $1 || '/'))
		   AND subject_deleted_at IS NULL`,
		`UPDATE moderation_event SET actor_did='deleted',payload=NULL WHERE actor_did=$1`,
		`UPDATE moderation_event SET subject_uri=NULL,subject_cid=NULL,payload=NULL
		 WHERE subject_uri=$1 OR starts_with(subject_uri,'at://' || $1 || '/')`,
		`UPDATE blob_moderation_state SET decided_by=NULL,notes=NULL WHERE decided_by=$1`,
		`UPDATE moderator SET added_by=NULL WHERE added_by=$1`,
		`UPDATE admin SET added_by=NULL WHERE added_by=$1`,
	} {
		if _, err := tx.Exec(ctx, query, did); err != nil {
			return err
		}
	}
	// A previously redacted image can lose its final copy in a later deletion.
	if len(blobs) > 0 {
		_, err := tx.Exec(ctx, `UPDATE review_item i SET status='dismissed'
			WHERE i.subject_uri='' AND i.status='pending' AND i.blob_cid=ANY($1)
			AND NOT EXISTS (SELECT 1 FROM save s WHERE s.pds_blob_cid=i.blob_cid)`, blobs)
		return err
	}
	return nil
}

// An unanswered report should not preserve the deleted identity indefinitely.
// Expiry is separate from a moderator's finding that a report was unfounded.
func (m *PgStore) expireDeletedAccountReports(ctx context.Context) error {
	_, err := m.pool.Exec(ctx, `WITH expired AS (
		UPDATE review_item SET subject_uri='',subject_cid=NULL,subject_deleted_at=NULL,status='expired'
		WHERE subject_deleted_at <= now() - interval '30 days' AND status='pending'
		RETURNING source_ref
	) DELETE FROM report WHERE id IN (SELECT source_ref FROM expired)`)
	return err
}
