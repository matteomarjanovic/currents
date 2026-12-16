# PostgreSQL recovery points on Scaleway

Production switched to the archived recovery-point gate on 2026-12-16.
A fresh host takes a logical dump before each release until the root-owned file
`/etc/currents/pitr/verified` exists. Keep the nightly logical timer for
portability and selective recovery. Do not mark the repository verified based
on a local test alone.

## Installed production configuration

The main VM's `/opt/currents/docker-compose.scaleway.yml` is a wrapper.
When updating the checkout on the VM, copy the repository's base Compose
file to `docker-compose.scaleway.base.yml` and preserve the wrapper below.
Use the wrapper alone in production. The two-file commands below are for
initial installation before the wrapper is in place.

```yaml
include:
  - path:
      - docker-compose.scaleway.base.yml
      - /etc/currents/pitr/compose.yml
    env_file: .env.production
```

Compare resolved configurations privately with `docker compose config`
before installing the wrapper. They contain secrets. Roll back the wrapper
only together with a deliberate change to the archiving policy.

Production checks the archive every five minutes via systemd. The physical
timer runs daily at 00:10 UTC at low CPU and disk priority. The logical
backup runs around 04:10 UTC. Check the systemd journal for physical backups.
The operations dashboard tracks logical dumps only.

## Rehearse locally

Run `sh deploy/scaleway/pitr/rehearse.sh` with Docker and Python 3. It builds
against the pinned production pgvector PG18 image, starts a disposable cluster and a TLS
repository on an internal network, makes a full and a differential backup,
inserts a sentinel, creates a deployment point, then deletes the sentinel.
The recovered server must pause with the row present while the source is
empty. This uses a filesystem repository in memory and no staging volumes,
real credentials, cloud storage or production rows.

## Storage and prerequisites

Use a **dedicated private bucket** in fr-par with no independent object
expiration policy. The existing logical dump bucket expires **all** objects
after 30 days, including long-lived repository metadata, and the shared
storage principal lacks DeleteObject. Leave both alone. Give a separate
application access only to the recovery bucket. Test list, read, write,
multipart and delete there. Store shell assignments for `PITR_BUCKET`,
`S3_ACCESS_KEY`, and `S3_SECRET_KEY` in root-only mode 0600 at
`/etc/currents/pitr-storage`. Keep recovery access and the exact database
image available independently of this VM.

The repository container has its own credentials, no published port and
mutual TLS. PostgreSQL gets a client certificate restricted to the currents
stanza. The database service can operate on that repository, so protect
database superuser access. Rotate client/server certificates within five
years, and the private CA within ten. Keep the Dockerfile base digest aligned
with the actual pgvector PG18 production image. Both containers must use the
same pgBackRest build.

At the December baseline the database occupied 20 GiB and generated about
8 GiB/day of raw WAL. Retain two weekly full backups and their daily
differentials plus continuous WAL. Measure actual billed storage and requests
after a week. Two full backups give roughly 7–14 days of history after
warmup. Archive timeout is five minutes when WAL is generated. This is a
target for quiet periods, not a guarantee of zero data loss.

## Enable archiving before switching the release gate

Run from the root-owned rollout directory containing `pitr/` and
`deploy-main-release.sh`. Confirm a fresh logical backup and a clean schema.
Take the release lock while changing database configuration. Schedule a brief
database restart. Do not proceed during another rollout.

```sh
set -eu
exec 9>/run/lock/currents-deploy-main.lock
flock -n 9
docker build -t currents-pitr:18 pitr
sh pitr/configure.sh
install -m 600 pitr/compose.yml /etc/currents/pitr/compose.yml
install -m 755 pitr/backup.sh /usr/local/sbin/currents-physical-backup
install -m 755 pitr/monitor.sh /usr/local/sbin/currents-archive-monitor
install -m 755 pitr/point.py /usr/local/sbin/currents-pitr-point
install -m 644 pitr/*.service pitr/*.timer /etc/systemd/system/
systemctl daemon-reload
compose() {
  (cd /opt/currents && docker compose --env-file .env.production \
    -f docker-compose.scaleway.yml -f /etc/currents/pitr/compose.yml "$@")
}
compose config --quiet
compose up -d --no-deps repo
compose exec -T repo pgbackrest --stanza=currents info
# For first boot the only expected error is a missing stanza path.
compose up -d --no-deps --wait --wait-timeout 120 db
backrest() {
  docker exec -u postgres currents-db-1 pgbackrest --stanza=currents "$@"
}
backrest stanza-create
backrest check
systemctl enable --now currents-archive-monitor.timer
systemctl start currents-physical-backup.service
backrest verify
systemctl enable --now currents-physical-backup.timer
flock -u 9
```

Always include the overlay for **any operation that can recreate db**.
An ordinary appview release uses --no-deps. Confirm archiving is still on
after host maintenance. Until stanza creation succeeds, PostgreSQL retries
the initial WAL segment. Check the queue drains immediately afterward.
If startup fails, return to the original database image and command with
the base compose file and the same volume. Never initialize or wipe PGDATA.
Before retrying a broken archive chain, take a fresh full backup.

## Verify the actual Object Storage recovery

Use a separate empty disk or isolated VM with adequate space (at least
1.5 times the database size). Never point a restore at production PGDATA.
Create a named point with `currents-pitr-point currents-db-1 FULL_SHA`.
Save the emitted point and backup label. Verify the archive again after
subsequent writes. On a separate recovery host start only the matching TLS
repo service with fresh client credentials, preferably with read-only bucket
permissions. The isolated restore container must resolve the TLS service as
`repo`. Supply the recovery host's Docker network in NETWORK, the recorded
label in LABEL and the point name in POINT.

```sh
docker volume create currents-rehearsal-data
docker run -d --name currents-recovery --network "$NETWORK" \
  -v currents-rehearsal-data:/var/lib/postgresql \
  -v /etc/currents/pitr/db:/etc/pgbackrest:ro \
  -e POINT="$POINT" -e LABEL="$LABEL" --entrypoint sh currents-pitr:18 -ec '
    install -d -o postgres -g postgres -m 700 "$PGDATA"
    gosu postgres pgbackrest --stanza=currents --set="$LABEL" --type=name \
      --target="$POINT" --target-action=pause restore
    exec gosu postgres postgres -c archive_mode=off -c listen_addresses='
docker logs --tail 20 currents-recovery
docker exec currents-recovery psql -U appview -X -c \
  'SELECT pg_is_in_recovery(),pg_is_wal_replay_paused(); TABLE schema_migrations;'
```

Both flags must be true. Confirm the exact point in the PostgreSQL logs,
check representative saved records and vector queries, and confirm a later
write is absent. Record restore duration, available disk, recovery point,
backup label, system identifier and verification results. Do not promote the
drill instance. Remove its private copy after verification. Repeat after any
change of major version, repository or cluster identity.

## Switch and monitor

Only after a successful production-data drill, with the deployment lock held,
install the matching deploy-main-release.sh as /usr/local/sbin/currents-deploy-main
(mode 0755, root). Write the drill result to /etc/currents/pitr/verified.
Run the point helper again and check the next deployment in
`journalctl -t currents-deploy`. Each release makes a unique name, forces a
WAL switch via pgBackRest check and confirms the 16 MiB WAL sequence from
the latest backup. The gate checks metadata and filenames. It does not read
every object on every deploy. Continue scheduled integrity checks and restore
drills. Any gate failure stops before appview replacement. Move the verified
file aside under the lock to revert to fresh logical dumps. This does not
stop WAL archiving.

Inspect `journalctl -u currents-archive-monitor` and
`journalctl -u currents-physical-backup`. Forward failed units to operator
alerts. Monitor fails for disabled archiving, a ready segment waiting at
least 10 minutes, 4 GiB of WAL or less than 5 GiB free. On failure check
repository connectivity, certificates, credentials, quota and local disk.
Restore connectivity or expand the disk before WAL fills it. Never manually
discard unarchived segments. Keep the old logical dumps until recovery is proven.
