# Backlog — deferred features

Things we know we want but have deliberately postponed. Check this file before
proposing new work; delete an entry when it ships.

## Supporter launch operations

- **Embedding backfill as a deploy routine.** Saves indexed while the inference
  server was unreachable have `visual_identity_id IS NULL` and are invisible to
  the paid library search and find-similar. Run the repair pass
  (`APPVIEW_MODE=repair`) after deploys/outages so paid search coverage stays
  complete — and consider scheduling it.
- **Colors backfill as a deploy step.** Visual identities enriched before the
  color-search deploy have no `visual_identity_color` rows and are invisible to
  search-by-color until `appview backfill-colors` runs (one-shot, resumable).

## Organize mode

- **Drag & drop saves onto collections** in the left sidebar.
- **Organize canvas virtualization** for very large libraries. The separate
  organize canvas still keeps its loaded tiles mounted. Explore and the shared
  image grids now release offscreen interactive cards while preserving frames.

## Engineering

- **Search quality and compression experiments.** Compare text-only HNSW
  search depths 200 and 350 against 100 under cold cache and concurrent load.
  Review individual regressions and keep feed settings separate. Benchmark INT8
  with FP32 rescoring and multi-bit RaBitQ on production-like queries, including
  selective colors. Revisit DiskANN only at comparable recall. See the
  [measurements and experiment designs](docs/SCALING.md#text-search-depth).

- **Post-quantum migration.** Track provider and protocol authentication
  upgrades. Private HTTPS for the cross-VM inference link is deferred.
  See [the audit and action plan](docs/POST_QUANTUM.md).

- **Svelte build dependency advisory.** `deepmerge` 4.3.1 has no published fix
  for [GHSA-gcqx-w48m-w2h4](https://github.com/advisories/GHSA-gcqx-w48m-w2h4).
  It remains in `@sveltejs/vite-plugin-svelte` for merging trusted build
  configuration; the 11 low-severity frontend audit findings all trace to this
  one dependency. Upgrade when a supported fix is available; do not use the
  obsolete SvelteKit/adapter downgrades suggested by `npm audit fix --force`.

- **CVE-2026-98432 kernel remediation.** Both production VMs have persistent
  IPv4-options filtering, and Caddy/appview/TAP have MPTCP disabled. They still
  run Ubuntu `7.0.0-38-generic`; on 2026-10-31 the fixed `7.0.0-43.43` build
  was not yet available. Install a vendor-confirmed fixed kernel on both VMs,
  reboot, and verify the running versions before retiring the mitigations.
  See `deploy/CVE-2026-98432.md` for rollout evidence and startup dependencies.

- **Physical PostgreSQL backups and point-in-time recovery.** Replace repeated
  full logical dumps as the primary disaster-recovery mechanism with periodic
  physical base backups plus continuously archived WAL in Object Storage.
  Evaluate pgBackRest for block-level incremental/differential backups,
  parallel recovery, and S3-compatible storage; retain logical dumps for
  portability and selective recovery. Define recovery-point and recovery-time
  targets, monitor archive lag and WAL disk growth, coordinate retention so backup chains remain restorable,
  and rehearse recovery on an isolated instance to a time before a bad write.
  Preserve a fresh recovery point before every appview deployment: evaluate a
  named restore point with confirmed durable WAL archival and a valid base/WAL
  chain as the future gate.
  Size and test against unique images, embeddings, and index size rather than
  user count. Do not remove the current nightly/per-appview-deployment backups
  until the replacement and recovery procedure have been verified. See
  `docs/SCALING.md` for the measured baseline and recovery tradeoffs.

- **Scaleway migration (completed 2026-09-13).** Motivation: the
  2026-08-04 incident — the mac mini's ISP had a degraded route to
  `relay1.us-west` and TAP fell hours behind (mitigated by pinning
  `relay1.us-east`); a datacenter VM is immune to residential peering
  roulette and moves the full-firehose bandwidth off the home line. The
  plan, compose file, and cost/growth analysis are written up:
  `docs/SCALEWAY_MIGRATION.md` (step-by-step, `docker-compose.scaleway.yml`) and
  `docs/SCALING.md` (phased plan for when the vector data grows). The settled
  topology is an 8 GB main VM (`db + tap + appview + clustering + SvelteKit
  SSR + Caddy`) plus a private 4 GB CPU inference VM, with models exchanged
  through Object Storage. Production DNS-only records point directly from
  Cloudflare DNS to the VM's Flexible IPv4; Cloudflare Tunnel remains for dev
  hostnames but is not in the production traffic path. The web and OAuth
  client live at `currents.is`, the appview DID/native API remains
  `api.currents.is`, and Bunny serves immutable images from `cdn.currents.is`.
  The migration is live: the root frontend/OAuth client runs on the main VM,
  production DNS is direct to the Flexible IPv4, and the release pipeline
  deploys changed frontend images. The mac mini leaves the production topology
  after the rollback window.

- **Collapse the per-field save-edit endpoints into one.** Editing a save's
  metadata is currently spread over five handlers — `PUT /save/{id}/alt`,
  `PUT /save/{id}/labels`, `PUT /save/attribution`, `PUT /save/labels/bulk`,
  `PUT /save/{id}/origin-atproto-ref` —
  each re-implementing "read the record, change one field, write the whole thing
  back" (`RepoPutRecord` replaces the record, so every untouched field has to be
  copied across or it's lost). A single PATCH-style endpoint taking optional
  fields would be the better design; `/alt` followed the existing per-field
  pattern rather than breaking it mid-feature. Two notes for whoever does it:
  `putSaveContentForRkey` already unifies the alt and attribution rewrites, so
  the content path is half-done; labels genuinely differ (add-only merge, and
  resaves are refused) and shouldn't be flattened into the same semantics.
  Related: **`PUT /save/{id}` looks like dead code** — it 302s to `/save`, a
  server-rendered page that no longer exists, and no client calls it. Worth
  deleting in the same pass, after one more grep for external consumers.
