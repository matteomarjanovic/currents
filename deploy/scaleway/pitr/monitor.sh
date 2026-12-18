#!/bin/sh
set -eu
db=${1:-currents-db-1}
# Measure waiting segments rather than time since last upload on idle systems.
metrics=$(docker exec -u postgres "$db" psql -XAt -U appview -v ON_ERROR_STOP=1 -c "
SELECT current_setting('archive_mode'), count(*),
       coalesce(extract(epoch from now()-min(modification))::bigint,0),
       (SELECT sum(size) FROM pg_ls_waldir()),
       (SELECT failed_count FROM pg_stat_archiver)
FROM pg_ls_archive_statusdir() WHERE name LIKE '%.ready'")
IFS='|' read -r mode waiting age bytes failures <<METRICS
$metrics
METRICS
available=$(docker exec "$db" sh -ec 'df -kP "$PGDATA"' | awk 'NR==2 {print $4}')
echo "archive=$mode waiting=$waiting oldest_seconds=$age wal_bytes=$bytes failed_total=$failures free_kib=$available"
[ "$mode" = on ] && [ "$age" -lt 600 ] && [ "$bytes" -lt 4294967296 ] && [ "$available" -gt 5242880 ]
