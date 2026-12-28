# Image search migration rehearsal — 28 December 2026

**Recommendation — keep the 50 GB database volume for the additive rollout.**
Recheck free space before starting. Keep the 6 GiB operating reserve proposed
in the [runbook](README.md) and monitor WAL archiving, queue depth, latency and
free space throughout. A full historical regrouping still needs separate review.

## What ran

The Mac restored the checksum-verified 04:15 UTC logical backup into a
network-isolated PostgreSQL 18.6 container. It had 4 CPUs, 5,700 MiB memory,
2 GiB shared buffers, 1 GiB shared memory, 512 MiB maintenance memory, WAL
compression and a separate local pgBackRest repository. The test restored
all table data and omitted the three pre-existing ANN indexes
`idx_vi_embedding`, `idx_vi_embedding_half` and `idx_vic_lab`. Production
already has those indexes. Their space is included in its used space.
The test measured incremental storage and did not benchmark legacy ANN speed.

The database migration took **2h 21m 56s** from preparation to validation,
excluding download, restore, backup and the separate merge experiment.

| Phase | Local elapsed | Highest sampled extra space so far |
|---|---:|---:|
| Seed, interrupt and resume | 4m 58s | 5.33 GiB |
| Convert 6,235,868 colors | 37s | 6.23 GiB |
| Replace available vectors and refresh 9,562 collections | 16m 33s | 6.25 GiB |
| Build three search indexes | 46m 14s | 9.09 GiB |
| Freeze snapshot and import verified fingerprints | 48s | 10.48 GiB |
| Replay with checkpoint restart | 1h 11m 54s | 10.48 GiB |
| Seed anchors and validate | 52s | 10.50 GiB |
| Separate historical merge and reversal sample | 33s | 10.68 GiB |

PostgreSQL data-directory usage, including WAL, was sampled every five
seconds. The last pre-migration sample was 13,541,300 KiB, including the
local input fixture. The highest sample was 24,743,060 KiB. Production
had 22,089,838,592 available bytes. Subtracting the measured growth leaves
about **9.9 GiB**. Brief peaks between samples are possible. About 22.54 GiB
of WAL was generated through the reversal, with a peak sampled WAL
directory of 1.31 GiB and zero archive failures. The remote archive, real
traffic and production hardware can change the peak and duration.

## Verification

- The seed connection was terminated after 25,000 committed files. A clean
  restart yielded 1,260,489 distinct linked files with vectors and palettes.
  The 890 files without a prior identity remained unlinked.
- Of 94,675 ambiguous vectors, the offline harness replaced 89,134 using
  existing per-CID inference results from staging. 5,541 retained fallback
  vectors. This tested database writes, not live inference cost. Production
  should regenerate ambiguous vectors using production inference.
- The HNSW graph spilled after 238,409 files. Eight test writes succeeded
  during the concurrent build and were rolled back. All new indexes were
  ready and valid.
- Of 1,261,379 files, 1,230,692 had matching verified fingerprints and
  30,687 were marked unavailable offline. The replay resumed at 10,000,
  yielding 1,143,419 proposed groups and 87,273 additional copies with zero
  anchor or distance errors. This did not rewrite historical memberships.
  Of 1,209,172 active identities, 1,181,083 received an anchor. 31 had
  zero quality, leaving 1,181,052 eligible for perceptual matching.
- Read-only Go queries returned two pages of 50 for text, related, green,
  hybrid, muted hybrid and library search. No repeated discovery groups
  occurred in those pages. Switching the store back to the old read path
  reproduced the pre-migration library result in the same order.
- The separate merge plan contained 31,561 groups and 60,356 save moves.
  Two batches covering 32 groups and 306 saves, including the largest
  group, committed and were reversed. The test restored the sampled
  fingerprints and collection representatives with no concurrent writers.
  Counts and checksums for save memberships and identity representatives
  matched the baseline. This does not verify reversal under live changes.
- A second local PostgreSQL instance recovered from pgBackRest to the
  named pre-migration restore point. Wait for recovery to finish, since
  read-only availability comes earlier. The original schema, counts and
  membership checksums matched. Restoring a live database to that point
  would lose later writes, so prefer the independent feature switches.

## Limits before production

The offline run used a temporary Go build overlay for cached inference
inputs and missing-fingerprint handling. It did not contact PDSes, deploy
the public service, exercise full upload concurrency, or test remote backup
throughput. Use the production worker to fill the missing fingerprints,
check coverage and validate the capture-only phase before switching reads.
Keep historical merges off until deletions, resaves and hidden groups have
been tested against concurrent changes.
