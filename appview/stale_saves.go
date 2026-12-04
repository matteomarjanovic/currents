package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/bluesky-social/indigo/atproto/atclient"
	"github.com/bluesky-social/indigo/atproto/syntax"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/urfave/cli/v2"
)

type staleSaveOwner struct {
	DID          string `json:"did"`
	IndexedSaves int    `json:"indexedSaves" db:"indexed_saves"`
}

func staleSaveOwners(ctx context.Context, pool *pgxpool.Pool) ([]staleSaveOwner, error) {
	rows, err := pool.Query(ctx, `
		SELECT s.author_did AS did, count(*) AS indexed_saves
		FROM save s
		LEFT JOIN "user" u ON u.did = s.author_did
		LEFT JOIN jetstream_repo r ON r.did = s.author_did
		WHERE u.did IS NULL OR r.state = 'opted_out'
		GROUP BY s.author_did ORDER BY indexed_saves DESC, did
	`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[staleSaveOwner])
}

type staleSaveReport struct {
	DID          string   `json:"did"`
	Revision     string   `json:"revision"`
	IndexedSaves int      `json:"indexedSaves"`
	PDSSaves     int      `json:"pdsSaves"`
	StaleURIs    []string `json:"staleUris"`
	Removed      int      `json:"removed"`
}

func purgeStaleSaves(ctx context.Context, store *PgStore, client *atclient.APIClient, did string, apply bool) (staleSaveReport, error) {
	report := staleSaveReport{DID: did, StaleURIs: []string{}}
	unlock, err := store.lockRepository(ctx, did)
	if err != nil {
		return report, err
	}
	defer unlock()
	if apply {
		busy, err := store.repositoryBusy(ctx, did)
		if err != nil {
			return report, err
		}
		if busy {
			return report, fmt.Errorf("repository has an import or deletion in progress")
		}
	}

	rows, err := store.pool.Query(ctx, `SELECT uri FROM save WHERE author_did = $1 ORDER BY uri`, did)
	if err != nil {
		return report, err
	}
	indexed, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return report, err
	}
	report.IndexedSaves = len(indexed)

	records, revision, err := readStableRepositoryRecords(ctx, client, did, []string{saveNSID})
	if err != nil {
		return report, err
	}
	present := make(map[string]bool, len(records[saveNSID]))
	for _, record := range records[saveNSID] {
		if present[record.URI] {
			return report, fmt.Errorf("PDS listed save twice: %s", record.URI)
		}
		present[record.URI] = true
	}
	report.Revision = revision
	report.PDSSaves = len(present)
	for _, uri := range indexed {
		if !present[uri] {
			report.StaleURIs = append(report.StaleURIs, uri)
		}
	}
	if apply {
		for _, uri := range report.StaleURIs {
			if err := store.DeleteSave(ctx, uri); err != nil {
				return report, fmt.Errorf("removing stale save %s: %w", uri, err)
			}
			report.Removed++
		}
	}
	return report, nil
}

func runPurgeStaleSaves(cctx *cli.Context) error {
	did, apply := cctx.String("did"), cctx.Bool("apply")
	if apply && did == "" {
		return fmt.Errorf("--apply requires --did")
	}
	if did != "" {
		if _, err := syntax.ParseDID(did); err != nil {
			return err
		}
	}
	dsn := cctx.String("database-url")
	ctx, stop := signal.NotifyContext(cctx.Context, os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Use the deployed schema as-is so inspecting it never runs migrations.
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()
	output := json.NewEncoder(cctx.App.Writer)
	if did == "" {
		owners, err := staleSaveOwners(ctx, pool)
		if err != nil {
			return err
		}
		return output.Encode(owners)
	}

	ident, err := publicIdentityDirectory().LookupDID(ctx, syntax.DID(did))
	if err != nil {
		return err
	}
	endpoint, err := validateFetchURL(ident.PDSEndpoint())
	if err != nil {
		return err
	}
	client := atclient.NewAPIClient(endpoint.String())
	client.Client = urlFetchClient
	store := &PgStore{pool: pool, cfg: &PgStoreConfig{DSN: dsn}}
	report, err := purgeStaleSaves(ctx, store, client, did, apply)
	if report.Revision != "" {
		if encodeErr := output.Encode(report); encodeErr != nil {
			return encodeErr
		}
	}
	return err
}
