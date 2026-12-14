"""Seed a bounded batch of missing PDQ anchors on the local staging stack."""
import argparse
import csv
import io
import json
import subprocess
from pathlib import Path


def database(sql):
    return subprocess.check_output(
        ['docker', 'exec', '-i', 'currents-db-1', 'psql', '-XqAt', '-v', 'ON_ERROR_STOP=1',
         '-U', 'appview', '-d', 'appview'], input=sql, text=True
    ).splitlines()


def backfill(limit):
    hostname = subprocess.check_output(
        ['docker', 'exec', 'currents-appview-1', 'printenv', 'SERVICE_HOSTNAME'], text=True
    ).strip()
    if hostname != 'dev.currents.is':
        raise RuntimeError('Only run on the staging stack')
    database((Path(__file__).resolve().parents[2] / 'appview' / 'pdq.sql').read_text())
    rows = database(f"""
        SELECT json_build_object('id', v.id, 'did', v.canonical_blob_did, 'cid', v.canonical_blob_cid)
        FROM visual_identity v
        WHERE v.canonical_save_uri IS NOT NULL AND v.canonical_blob_cid IS NOT NULL
          AND NOT EXISTS (SELECT FROM visual_identity_pdq p WHERE p.visual_identity_id=v.id AND p.anchor)
        ORDER BY v.created_at DESC, v.id LIMIT {limit}
    """)
    total = 0
    for start in range(0, len(rows), 20):
        batch = [json.loads(row) for row in rows[start:start+20]]
        response = subprocess.check_output(
            ['docker', 'exec', '-i', 'currents-pdq-1', 'python', '-B', '-c',
             "import sys, urllib.request; print(urllib.request.urlopen('http://localhost:8011/hash',"
             "sys.stdin.buffer.read(), timeout=100).read().decode())"],
            input=json.dumps(batch), text=True
        )
        hashes = json.loads(response)
        data = io.StringIO()
        values = csv.writer(data, quoting=csv.QUOTE_ALL, lineterminator='\n')
        for image in batch:
            result = hashes.get(image['cid'])
            if result is None:
                continue
            bits = f"{int(result['hash'], 16):0256b}"
            values.writerow([image['id'], image['cid'], bits, result['quality']])
        if data.tell():
            # Recheck the canonical file after the network round trip.
            inserted = database("""
                BEGIN;
                CREATE TEMP TABLE incoming (id uuid, cid text, bits bit(256), quality smallint) ON COMMIT DROP;
                COPY incoming FROM STDIN WITH (FORMAT csv);
""" + data.getvalue() + """\\.
                INSERT INTO visual_identity_pdq (visual_identity_id, blob_cid, fingerprint, quality, anchor)
                SELECT v.id, i.cid, i.bits, i.quality, true
                FROM incoming i JOIN visual_identity v ON v.id=i.id
                WHERE v.canonical_blob_cid=i.cid AND v.canonical_save_uri IS NOT NULL
                ON CONFLICT DO NOTHING RETURNING 1;
                COMMIT;
""")
            total += len(inserted)
        print(f'{min(start+20, len(rows))}/{len(rows)} checked, {total} indexed', flush=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--limit', type=int, required=True)
    args = parser.parse_args()
    if args.limit < 1:
        parser.error('limit must be positive')
    backfill(args.limit)
