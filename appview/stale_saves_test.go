package main

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

func TestPurgeStaleSavesUsesCompletePDSSnapshot(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	const other = "did:plc:other"
	stale := saveTestURI("stale")
	present := saveTestURI("present")
	otherURI := "at://" + other + "/" + saveNSID + "/one"
	seedImageSave(t, store, stale, repairTestDID, "", "shared-blob", 1, testBase)
	seedImageSave(t, store, present, repairTestDID, "", "other-blob", 1, testBase)
	seedImageSave(t, store, otherURI, other, "", "shared-blob", 1, testBase)
	if err := store.CreateUser(ctx, UserRecord{DID: other, Handle: "other.example.test", CreatedAt: testBase}); err != nil {
		t.Fatal(err)
	}
	var vi string
	if err := store.pool.QueryRow(ctx, `INSERT INTO visual_identity (canonical_blob_did, canonical_blob_cid, canonical_save_uri)
		VALUES ($1, 'shared-blob', $2) RETURNING id`, repairTestDID, stale).Scan(&vi); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE save SET visual_identity_id = $1 WHERE pds_blob_cid = 'shared-blob'`, vi); err != nil {
		t.Fatal(err)
	}
	owners, err := staleSaveOwners(ctx, store.pool)
	if err != nil || !slices.Equal(owners, []staleSaveOwner{{DID: repairTestDID, IndexedSaves: 2}}) {
		t.Fatalf("candidate owners = %+v, %v", owners, err)
	}

	// The indexed save that still exists is on the second PDS page.
	records := make([]repositoryRecord, 0, 101)
	for i := range 100 {
		records = append(records, testRepositoryRecord(saveTestURI(fmt.Sprintf("a-%03d", i)), `{}`))
	}
	records = append(records, testRepositoryRecord(present, `{}`))
	pds, client := newMaintenancePDS(t, records...)
	assertSaved := func(uri string, want bool) {
		t.Helper()
		var exists bool
		if err := store.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM save WHERE uri = $1)`, uri).Scan(&exists); err != nil || exists != want {
			t.Fatalf("save %s exists = %v, want %v (err %v)", uri, exists, want, err)
		}
	}

	report, err := purgeStaleSaves(ctx, store, client, repairTestDID, false)
	if err != nil || report.IndexedSaves != 2 || report.PDSSaves != 101 || !slices.Equal(report.StaleURIs, []string{stale}) || report.Removed != 0 {
		t.Fatalf("preview = %+v, %v", report, err)
	}
	assertSaved(stale, true)
	for _, failure := range []struct {
		name string
		flag *bool
	}{
		{"second page unavailable", &pds.failPage},
		{"repo changed during scan", &pds.changeDuringRead},
		{"repository not found", &pds.repoMissing},
	} {
		t.Run(failure.name, func(t *testing.T) {
			*failure.flag = true
			defer func() { *failure.flag = false }()
			report, err := purgeStaleSaves(ctx, store, client, repairTestDID, true)
			if err == nil || report.Removed != 0 {
				t.Fatalf("unsafe scan result = %+v, %v", report, err)
			}
			assertSaved(stale, true)
			assertSaved(present, true)
		})
	}

	report, err = purgeStaleSaves(ctx, store, client, repairTestDID, true)
	if err != nil || !slices.Equal(report.StaleURIs, []string{stale}) || report.Removed != 1 {
		t.Fatalf("apply = %+v, %v", report, err)
	}
	assertSaved(stale, false)
	assertSaved(present, true)
	assertSaved(otherURI, true)
	var canonical string
	if err := store.pool.QueryRow(ctx, `SELECT canonical_save_uri FROM visual_identity WHERE id = $1`, vi).Scan(&canonical); err != nil || canonical != otherURI {
		t.Fatalf("canonical after cleanup = %q, %v", canonical, err)
	}
	if len(pds.calls) != 0 {
		t.Fatalf("cleanup wrote to the PDS: %v", pds.calls)
	}
	report, err = purgeStaleSaves(ctx, store, client, repairTestDID, true)
	if err != nil || len(report.StaleURIs) != 0 || report.Removed != 0 {
		t.Fatalf("rerun = %+v, %v", report, err)
	}
}
