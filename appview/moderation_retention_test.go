package main

import (
	"context"
	"testing"
)

func TestAccountModerationRetention(t *testing.T) {
	m := newTestStore(t)
	ctx := context.Background()
	const did = "did:plc:owner"
	const other = did + "2"
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := m.pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	check := func(q string, args ...any) {
		t.Helper()
		var ok bool
		if err := m.pool.QueryRow(ctx, q, args...).Scan(&ok); err != nil || !ok {
			t.Fatalf("%s: %v", q, err)
		}
	}
	report := func(from, subject string) int64 {
		t.Helper()
		var id int64
		err := m.pool.QueryRow(ctx, `WITH r AS (INSERT INTO report(reporter_did,subject_uri,reason_type,reason_text)
		 VALUES ($1,$2,'spam','private details') RETURNING id)
		 INSERT INTO review_item(source,source_ref,subject_uri,category)
		 SELECT 'report',id,$2,'account' FROM r RETURNING id`, from, subject).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	unrelated := report("did:plc:someone", other)
	outgoing := report(did, other)
	closed := report(other, did)
	resolve := report(other, did)
	expire := report(other, did)
	if err := m.ResolveReviewItem(ctx, closed, "dismissed", other); err != nil {
		t.Fatal(err)
	}
	uri := "at://" + did + "/" + saveNSID + "/image"
	seedImageSave(t, m, "at://"+other+"/"+saveNSID+"/copy", other, "", "shared", 0.5, testBase)
	exec(`INSERT INTO review_item(source,subject_uri,blob_cid,category)
		VALUES ('ai',$1,'shared','nsfw'),('ai',$1,'gone','violence'),('ai',$2,'other-image','nsfw')`, uri, "at://"+other+"/"+saveNSID+"/other")
	exec(`INSERT INTO moderation_event(actor_did,action,subject_uri,payload) VALUES ($1,'self_label',$2,'{"notes":"text"}')`, did, uri)
	exec(`INSERT INTO blob_moderation_state(blob_cid,harm_state,decided_by,notes) VALUES ('shared','blocked',$1,'notes')`, did)
	exec(`INSERT INTO label(src,uri,val,cts,sig,blob_cid) VALUES ('labeler',$1,'porn',now(),'sig','shared')`, uri)
	if err := m.DeleteUserData(ctx, did, ""); err != nil {
		t.Fatal(err)
	}
	item := func(id int64) ReviewItemRow {
		t.Helper()
		v, err := m.GetReviewItem(ctx, id)
		if err != nil || v == nil {
			t.Fatal(id, err)
		}
		return *v
	}
	if v := item(unrelated); v.Status != "pending" || v.ReportReasonText != "private details" || v.SubjectURI != other {
		t.Fatal(v)
	}
	if v := item(outgoing); v.Status != "pending" || v.ReportReporterDID != "" || v.ReportReasonText != "" || v.ReportReasonType != "spam" {
		t.Fatal(v)
	}
	if v := item(closed); v.Status != "dismissed" || v.SubjectURI != "" || v.ReportReasonText != "" {
		t.Fatal(v)
	}
	check(`SELECT actor_did='deleted' AND payload IS NULL AND subject_uri IS NULL FROM moderation_event`)
	check(`SELECT harm_state='blocked' AND decided_by IS NULL AND notes IS NULL FROM blob_moderation_state WHERE blob_cid='shared'`)
	check(`SELECT uri=$1 AND sig='sig' FROM label WHERE blob_cid='shared'`, uri)
	check(`SELECT status='dismissed' AND subject_uri='' FROM review_item WHERE blob_cid='gone'`)
	check(`SELECT status='pending' FROM review_item WHERE blob_cid='other-image'`)
	queue, err := m.ListPendingReviewItems(ctx, "ai", "", "", 20, 0)
	if err != nil || len(queue) != 2 {
		t.Fatal(queue, err)
	}
	for _, it := range queue {
		if it.BlobCID == "shared" && (it.SubjectURI != "" || toReviewItemView(it, "").PreviewURL != "/img/"+other+"/shared") {
			t.Fatal(it)
		}
	}
	if v := item(resolve); v.Status != "pending" || v.ReportReasonText == "" {
		t.Fatal(v)
	}
	if err := m.ResolveReviewItem(ctx, resolve, "resolved", other); err != nil {
		t.Fatal(err)
	}
	if v := item(resolve); v.SubjectURI != "" || v.ReportReasonText != "" || v.Status != "resolved" {
		t.Fatal(v)
	}
	exec(`UPDATE review_item SET subject_deleted_at=now()-interval '31 days' WHERE id=$1`, expire)
	if err := m.DeleteUserData(ctx, did, ""); err != nil {
		t.Fatal(err)
	}
	if v, err := m.GetReviewItem(ctx, expire); err != nil || v != nil {
		t.Fatal("expired case readable before daily cleanup", v, err)
	}
	if err := m.expireDeletedAccountReports(ctx); err != nil {
		t.Fatal(err)
	}
	if v := item(expire); v.Status != "expired" || v.SubjectURI != "" || v.ReportReasonText != "" {
		t.Fatal(v)
	}
	check(`SELECT NOT EXISTS(SELECT 1 FROM report WHERE subject_uri=$1 OR reporter_did=$1)`, did)
	if err := m.DeleteUserData(ctx, other, ""); err != nil {
		t.Fatal(err)
	}
	check(`SELECT status='dismissed' FROM review_item WHERE blob_cid='shared'`)
	check(`SELECT harm_state='blocked' FROM blob_moderation_state WHERE blob_cid='shared'`)
}
