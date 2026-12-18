#!/bin/sh
set -eu
# Retry a missed weekly full on the next day.
backrest() {
    docker exec -u postgres currents-db-1 ionice -c3 nice -n 15 pgbackrest --stanza=currents "$@"
}
last=$(backrest --output=json info | python3 -c '
import json,sys
print(max((b["timestamp"]["start"] for b in json.load(sys.stdin)[0]["backup"]
           if b["type"]=="full" and not b["error"]), default=0))')
kind=diff
if [ "$(( $(date +%s) - last ))" -ge 594000 ]; then kind=full; fi
backrest --type="$kind" --log-level-console=info backup
