#!/usr/bin/env python3
"""Gate an appview release on a fresh archived PostgreSQL restore point."""
import json
import re
import subprocess
import sys
import time
import uuid


def check_chain(info, system_id, target, listing):
    if info["status"]["code"] or not info["backup"]:
        sys.exit("No usable pgBackRest backup")
    db = info["db"][-1]
    if str(db["system-id"]) != system_id:
        sys.exit("Repository belongs to a different database")
    backups = {item["label"]: item for item in info["backup"]}
    latest = info["backup"][-1]
    if time.time() - latest["timestamp"]["stop"] > 36 * 3600:
        sys.exit("Latest physical backup is over 36 hours old")
    for label in [latest["label"], *(latest["reference"] or [])]:
        item = backups[label]
        if item["error"] or item["database"]["id"] != db["id"]:
            sys.exit("Invalid backup chain")
    start = latest["archive"]["start"]
    if start[:8] != target[:8] or start > target:
        sys.exit("Need a fresh backup on the current timeline")
    # PostgreSQL uses 256 16 MiB segments per 4 GiB WAL log.
    for log in range(int(start[8:16], 16), int(target[8:16], 16) + 1):
        prefix = f"{target[:8]}{log:08X}"
        files = listing(f"archive/currents/18-{db['id']}/{prefix}")
        segments = {f[:24] for f in files if re.fullmatch(r"[0-9A-F]{24}-[a-f0-9]{40}(?:\.\w+)?", f)}
        for i in range(256):
            segment = f"{prefix}{i:08X}"
            if start <= segment <= target and segment not in segments:
                sys.exit(f"Missing archived WAL {segment}")
    return latest["label"]


def main(container, sha):
    if not re.fullmatch("[a-f0-9]{40}", sha):
        sys.exit("Expected a release SHA")
    point = f"deploy_{sha[:12]}_{uuid.uuid4().hex}"

    def run(*args):
        return subprocess.check_output(
            ["docker", "exec", "-u", "postgres", container, *args], text=True, timeout=210
        ).strip()

    def backrest(*args):
        return run("pgbackrest", "--stanza=currents", *args)

    values = run("psql", "-XAt", "-U", "appview", "-v", "ON_ERROR_STOP=1", "-c",
                 f"""SELECT system_identifier, pg_walfile_name(pg_create_restore_point('{point}'))
                     FROM pg_control_system()
                     WHERE current_setting('archive_mode')='on'
                       AND current_setting('wal_segment_size')='16MB'""")
    system_id, target = values.split("|")
    # check forces a WAL switch and waits for the archive, including on idle servers.
    backrest("check")
    info, = json.loads(backrest("--output=json", "info"))
    label = check_chain(info, system_id, target,
                        lambda path: backrest("repo-ls", path).splitlines())
    print(f"release={sha} restore_point={point} wal={target} backup={label}", flush=True)


if __name__ == "__main__":
    main(*sys.argv[1:])
