#!/bin/sh
# Use a private Docker network, a disposable repo and a fresh cluster. No live data.
set -eu
cd "$(dirname "$0")"
id="currents-drill-$$"
image=currents-pitr:test
docker build -t "$image" .
docker network create --internal "$id" >/dev/null
cleanup() {
    docker rm -fv "$id-restore" "$id-db" "$id-repo" >/dev/null 2>&1 || true
    docker volume rm "$id-config" >/dev/null
    docker network rm "$id" >/dev/null
}
trap cleanup EXIT
docker volume create "$id-config" >/dev/null
docker run --rm -i -v "$id-config:/conf" --entrypoint sh "$image" -s -- /conf/pitr <configure.sh
start() {
    role=$1
    config=$2
    shift 2
    docker run -d --name "$id-$role" --network "$id" \
        --mount "type=volume,source=$id-config,target=/etc/pgbackrest,volume-subpath=pitr/$config,readonly" \
        "$@"
}
sql() {
    docker exec "$id-$1" psql -XAt -U appview -v ON_ERROR_STOP=1 -c "$2"
}
wait_for_db() {
    for attempt in $(seq 1 60); do
        if docker exec "$id-$1" pg_isready -h 127.0.0.1 -U appview >/dev/null 2>&1 || [ "$1" = restore ]; then
            if sql "$1" "SELECT $2" 2>/dev/null | grep -qx t; then return; fi
        fi
        sleep 1
    done
    docker logs --tail 20 "$id-$1"
    exit 1
}
start repo repo --network-alias repo --user postgres --tmpfs /pgbackrest:uid=999,gid=999 \
    --entrypoint pgbackrest "$image" server
start db db -e POSTGRES_USER=appview -e POSTGRES_PASSWORD=localtest "$image" postgres \
    -c archive_mode=on -c 'archive_command=pgbackrest --stanza=currents archive-push %p'
wait_for_db db 'not pg_is_in_recovery() AND pg_postmaster_start_time() IS NOT NULL'
backrest() {
    docker exec -u postgres "$id-db" pgbackrest --stanza=currents "$@"
}
backrest stanza-create
backrest --start-fast --type=full backup
sql db 'CREATE TABLE sentinel (id int)'
backrest --start-fast --type=diff backup
sql db 'INSERT INTO sentinel VALUES (1)'
point=$(python3 point.py "$id-db" "$(git rev-parse HEAD)")
echo "$point"
name=$(echo "$point" | cut -d' ' -f2 | cut -d= -f2)
sql db 'DELETE FROM sentinel'
backrest check
backrest verify
sh monitor.sh "$id-db"
start restore db -e TARGET="$name" --entrypoint sh "$image" -ec '
    install -d -o postgres -g postgres -m 700 "$PGDATA"
    gosu postgres pgbackrest --stanza=currents --type=name --target="$TARGET" --target-action=pause restore
    exec gosu postgres postgres -c archive_mode=off -c listen_addresses='
wait_for_db restore 'pg_is_in_recovery() AND pg_is_wal_replay_paused()'
test "$(sql restore 'SELECT id FROM sentinel')" = 1
test "$(sql db 'SELECT count(*) FROM sentinel')" = 0
echo "Restore proved the insert was replayed and the later deletion was excluded."
