# Per-file search rollout on Scaleway

This is the manual rollout plan. No part of it runs on push. The appview
image itself deploys automatically on a successful release from main.
Keep new settings off until the corresponding preparation is complete.
Never copy the staging database, save assignments or user data to production.

## Where the rollout stands on December 31

* **Production is collecting per-file data.** The appview is on
  `5f8b3ef3`. All three indexes passed the readiness and validity checks.
  Both backup jobs and the archive monitor last succeeded. The existing
  search and grouping rules remain active. Skip the completed seed and
  index builds after rechecking coverage and index validity.
* **Search is the next release.** The text embedding cache works with
  either search path and starts automatically with the new appview.
  Verify it first. Switching to per-file search and enabling INT8 are
  separate operator steps. Check latency, memory, fresh uploads and
  backup health during warmup, then refresh collection representatives.
* **Automatic refresh is included.** The appview checks for new image
  embeddings and finished backfills every five minutes. Verify that
  the last ID in the ready logs advances as uploads arrive. An idle
  refresh keeps the current snapshot and emits no new ready log.
  The ten-minute text cache is independent.
* **Duplicate grouping can follow separately.** Production captures
  fingerprints but has no replay snapshot or active anchors yet.
  Steps 5 and 6 prepare matching on new uploads. Rewriting existing
  groups requires a separate rollback rehearsal and decision.

## Capacity

On December 28 the main VM had a 50 GB block device and 20.49 GiB
available to PostgreSQL. Staging's three additional relations including
indexes occupied 9.72 GiB. The staging replay and trial schemas used about
0.79 GiB together. These are final sizes, **not** peak space. PostgreSQL
also needs space for WAL, temporary files, growth and interrupted builds.

Keep 50 GB for the rehearsal. [Scaleway only supports increases](https://www.scaleway.com/en/docs/block-storage/api-cli/increasing-volume-size/).
Reducing capacity requires replacing the device. Before the live rollout,
rehearse on an isolated full-size restore with the production memory limits
and measure the lowest available space while also archiving WAL. I suggest
a 6 GiB operating reserve in addition to the measured remaining work.
Pause if the reserve is threatened or WAL archiving falls behind. If the
rehearsal fails that budget, reassess the smallest appropriate increase.

## Order of operations

1. Confirm a fresh, restorable [recovery point](../pitr/README.md).
   Check schema version, disk space, the archive monitor and the WAL queue.
   Use the existing production Compose wrapper. Preserve its pgBackRest
   overlay and env file. Include this directory's compose.yml after those
   files and verify the resolved service diff privately. The PDQ worker
   needs a separately built and pinned image from experiments/pdq and the
   pdq profile. Start it privately, with no published ports. Confirm the
   main VM has memory for it under real upload load.
2. Run prepare.sql with psql -X -f from the matching repository checkout
   connected to the target database. Its relative includes require the
   two appview SQL files. Set IMAGE_WRITE=true, PDQ_URL=http://pdq:8011,
   IMAGE_SEARCH=false and PDQ_ASSIGN=false for the appview and repair jobs.
   Recreate only the appview. Check logs for capture failures. The old
   assignment and search paths still serve users.
3. Run seed.sql in its own psql session to import local production vectors
   in 5,000-file batches. Run appview seed-image-palettes. Repeat for gaps
   on live arrivals. Run appview backfill-images for ambiguous vectors
   using production inference. Throttle or pause on user-visible queue
   growth. Inspect inaccessible sources separately. This avoids transferring
   staging vectors between different inference environments.
   The paced worker supports a pilot with `backfill-images --limit 24 --interval 6s`.
   Omit the limit for the full run. It allows one request at a time and
   waits at least six times the previous inference duration between starts.
   A pending queue or slow health check delays the next request by 15s.
   Image calls over 1.5s trigger at least 30s of rest. Check both search
   latency and queue depth. The capture-only release 5f8b3ef3 predates
   these options, so verify the worker's help before restarting a job.
   Completed files commit individually. A restart can retry unavailable
   sources and skips completed files with palettes.
4. Run indexes.sql in autocommit. The three builds run concurrently with
   writes, one index at a time. Monitor pg_stat_progress_create_index, free
   space and pending WAL. Check invalid indexes explicitly after any
   interruption. Verify live coverage with experiments/pdq/image-status.sql.
   Leave IMAGE_SHORTLIST off unless the host can accommodate an extra
   GiB of resident codes per appview process and the warmup overhead.
   The shortlist is optional and applies to plain text and hybrid
   discovery. Plain text shares the same codes and caches up to 128
   candidate lists. Allow for the cost of scanning these codes on
   uncached queries. ARM64 dot-product support accelerates this step.
   Check the [benchmark](BENCHMARK.md) and watch memory, disk reads and
   app latency during startup. The `image shortlist ready` log marks
   completion. A failed build leaves PostgreSQL retrieval available.
   The overlay sets a soft Go memory target of 1,450 MiB by default.
   Watch for `text shortlist behind ingestion` when more than 4,096
   files require live scoring. A successful catch-up restores the scan
   automatically. If `image shortlist reached memory limit` appears,
   revisit capacity. Restarting cannot make a full catalog fit.
   Set IMAGE_SHORTLIST=false to disable both
   shortlists and retain per-file PostgreSQL search.
   Switch IMAGE_SEARCH on first. Rerun backfill-images with that switch
   enabled to refresh collection medoids after the read cutover. Compare search, related images, library
   color queries, feeds, blocks, latency and pagination with the baseline.
5. Freeze a production-only chronological snapshot with experiments/pdq/replay.sql.
   Verify the exact worker preprocessing version and sample fingerprint
   parity before reuse. Stream export-pdq.sql from staging with psql -Xq
   through an authenticated private connection to psql -X -f import-pdq.sql
   on the target, with pipefail. Only the exact CID, bits and quality travel.
   Check overlap counts after transfer. Use appview pdq-replay --through N
   with the production snapshot's maximum position. It reuses known hashes
   and fetches missing files. Inspect failures, zero-quality hashes and
   agreement before continuing.
6. Run anchors.sql with assignment off. It only seeds current group
   representatives, leaving existing save memberships unchanged. Check
   uncovered identities including post-snapshot arrivals. Load-test imports
   under production limits. Only then enable PDQ_ASSIGN for new uploads.
   Verify live save processing, queue depth, latency and appview memory.

## Rollback and scope

Turn PDQ_ASSIGN off to resume the old assignment rule. Clear PDQ_URL to
bypass the worker completely. Turn IMAGE_SEARCH off to restore old reads.
IMAGE_WRITE can stay on to collect data, or be turned off with search.
Recreate the appview with those settings. Keep the prior image, the original
tables and all indexes. No down migration is needed for these switches.
These switches cannot undo assignments already made, or refresh cached
collection representatives automatically. Reconcile those separately.

Historical merges are a separate operation. Do not run activate-staging.sql
on production. Rehearse a reversible merge log on the restore first,
including removals, new resaves and hidden groups. Verify the reversal
against live URIs and CIDs before authorizing historical regrouping.
