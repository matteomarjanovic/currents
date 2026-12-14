"""Offline comparison against recent saves in the local staging stack.

Use the inference venv with ImageHash==4.3.2 and pdqhash==0.2.10 on PYTHONPATH.
Run from the repo root: inference/.venv/bin/python experiments/dedup.py
Use --seed to add completed pairs to the local admin review queue.
The optional --review flag prints staging links for disagreements to stderr.
"""

import argparse
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
import csv
import hashlib
import io
import json
from pathlib import Path
import subprocess
import sys
from urllib.error import URLError
from urllib.parse import quote
from urllib.request import urlopen

import imagehash
import numpy as np
import pdqhash
from PIL import Image, ImageOps

# Select different bytes, one pair per group. Shared URLs are a source of
# difficult comparisons: they can identify a single image or a whole page.
SAMPLE = """
BEGIN READ ONLY;
SET LOCAL statement_timeout = '90s';
WITH recent AS MATERIALIZED (
    SELECT DISTINCT ON (s.pds_blob_cid)
        s.pds_blob_cid AS cid, s.author_did AS did,
        s.visual_identity_id AS vi, s.origin_url AS origin
    FROM save s
    WHERE s.created_at >= now() - interval '30 days'
      AND s.content_nsid = 'is.currents.content.image'
      AND s.visual_identity_id IS NOT NULL AND s.pds_blob_cid <> ''
      AND coalesce(s.resave_of_uri, '') = ''
      AND s.author_did <> ALL(string_to_array(:'hidden', ','))
      AND NOT EXISTS (SELECT FROM blob_moderation_state b
                      WHERE b.blob_cid=s.pds_blob_cid AND b.harm_state <> 'clean')
      AND NOT EXISTS (SELECT FROM label l WHERE l.blob_cid=s.pds_blob_cid AND NOT l.neg)
      AND NOT EXISTS (SELECT FROM external_label l WHERE l.uri=s.uri AND NOT l.neg)
    ORDER BY s.pds_blob_cid, s.uri
), linked AS (
    SELECT array_agg(cid ORDER BY cid) AS blobs
    FROM recent GROUP BY vi HAVING count(*) > 1
), separate AS (
    SELECT array_agg(cid ORDER BY vi,cid) AS blobs
    FROM recent WHERE origin <> '' GROUP BY origin HAVING count(DISTINCT vi)>1
), pairs AS (
    (SELECT 'linked' AS cohort, blobs[1] AS a, blobs[2] AS b
     FROM linked ORDER BY md5(blobs[1]) LIMIT 120)
    UNION ALL
    (SELECT 'separate', blobs[1], blobs[cardinality(blobs)]
     FROM separate ORDER BY md5(blobs[1]) LIMIT 120)
)
SELECT json_build_array(cohort,a.did,a.cid,b.did,b.cid)
FROM pairs JOIN recent a ON a.cid=pairs.a JOIN recent b ON b.cid=pairs.b
ORDER BY cohort, md5(a.cid);
ROLLBACK;
"""


def sample(query=SAMPLE):
    hidden = subprocess.check_output(
        ['docker', 'exec', 'currents-appview-1', 'printenv', 'HIDDEN_DIDS'], text=True
    ).strip()
    output = subprocess.check_output(
        ['docker', 'exec', '-i', 'currents-db-1', 'psql', '-XqAt', '-U', 'appview',
         '-d', 'appview', '-v', 'ON_ERROR_STOP=1', '-v', 'hidden=' + hidden],
        input=query, text=True,
    )
    return [json.loads(line) for line in output.splitlines()]


def features(did, cid):
    path = '/img/' + quote(did, safe=':') + '/' + quote(cid, safe='')
    with urlopen('http://currents-appview-1.orb.local:8080' + path, timeout=12) as res:
        data = res.read()
    with Image.open(io.BytesIO(data)) as original:
        im = ImageOps.exif_transpose(original).convert('RGB')

    def thumbnail(size):
        return np.asarray(im.resize((size, size), Image.Resampling.LANCZOS))

    pdq, quality = pdqhash.compute(thumbnail(256))
    hashes = [imagehash.phash(im).hash, imagehash.dhash(im).hash,
              imagehash.whash(im).hash, pdq]
    return (hashes, int(quality), thumbnail(16).astype(float), thumbnail(64).astype(float),
            (im.size, hashlib.sha256(im.tobytes()).digest()))


def compare(pair):
    _, did1, cid1, did2, cid2 = pair
    try:
        left, q1, rgb1, large1, pixels1 = features(did1, cid1)
        right, q2, rgb2, large2, pixels2 = features(did2, cid2)
    except (OSError, URLError, ValueError, Image.DecompressionBombError):
        return None
    distances = [int(np.count_nonzero(a != b)) for a, b in zip(left, right)]
    rgb = np.abs(rgb1 - rgb2)
    detail = np.abs((large1 - large2) @ np.array([0.299, 0.587, 0.114]))
    verified = rgb.mean() <= 3 and rgb.max() <= 20 and detail.max() <= 20
    return distances, min(q1, q2), bool(verified), pixels1 == pixels2


def seed(rows):
    host = subprocess.check_output(
        ['docker', 'exec', 'currents-appview-1', 'printenv', 'SERVICE_HOSTNAME'], text=True
    ).strip()
    if host != 'dev.currents.is':
        raise RuntimeError('Review seeding is only available on staging')
    schema = Path(__file__).with_name('dedup-review.sql').read_text()
    sql = schema + """
CREATE TEMP TABLE candidates AS
SELECT left_did, left_cid, right_did, right_cid, linked, phash, dhash, whash, pdq,
       quality, verified, identical, priority, batch, sample_group
FROM dedup_review_pair WITH NO DATA;
COPY candidates FROM STDIN WITH (FORMAT csv);
"""
    data = io.StringIO()
    csv.writer(data, lineterminator='\n', quoting=csv.QUOTE_ALL).writerows(rows)
    sql += data.getvalue()
    sql += r"""\.
INSERT INTO dedup_review_pair (left_did, left_cid, right_did, right_cid, linked,
    phash, dhash, whash, pdq, quality, verified, identical, priority, batch, sample_group)
SELECT * FROM candidates
WHERE batch = 1 OR NOT EXISTS (SELECT FROM dedup_review_pair WHERE batch = 2)
ON CONFLICT (left_cid, right_cid) DO NOTHING;
DO $$
BEGIN
    IF EXISTS (SELECT FROM candidates WHERE batch = 2) AND
       (SELECT count(*) FROM dedup_review_pair WHERE batch = 2) <> 240 THEN
        RAISE EXCEPTION 'Incomplete second round';
    END IF;
END $$;
"""
    subprocess.run(['docker', 'exec', '-i', 'currents-db-1', 'psql', '-Xq', '-1',
                    '-v', 'ON_ERROR_STOP=1', '-U', 'appview', '-d', 'appview', '-f', '-'],
                   input=sql, text=True, check=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--review', action='store_true')
    parser.add_argument('--seed', action='store_true')
    args = parser.parse_args()
    rows = []
    pairs = sample()
    print('Sampled pairs:', Counter(p[0] for p in pairs), file=sys.stderr, flush=True)
    stats = {'linked': Counter(), 'separate': Counter()}
    with ThreadPoolExecutor(max_workers=3) as pool:
        for i, (pair, result) in enumerate(zip(pairs, pool.map(compare, pairs)), 1):
            cohort, did1, cid1, did2, cid2 = pair
            counts = stats[cohort]
            if result is None:
                counts['unavailable'] += 1
                continue
            distances, quality, verified, identical = result
            counts['compared'] += 1
            counts['identical_pixels'] += identical
            counts['phash_or_pdq'] += distances[0] <= 6 or distances[3] <= 30
            counts['phash_and_pdq'] += distances[0] <= 6 and distances[3] <= 30
            counts['low_quality'] += quality < 50
            for name, distance, cutoff in zip(['phash', 'dhash', 'whash', 'pdq'], distances, [6, 6, 6, 30]):
                match = distance <= cutoff
                counts[name] += match
                counts[name + '_verified'] += match and verified
            candidate = distances[0] <= 6 or distances[3] <= 30
            priority = candidate != (cohort == 'linked') or (candidate and not verified)
            if args.seed:
                if cid1 > cid2:
                    did1, cid1, did2, cid2 = did2, cid2, did1, cid1
                rows.append([did1, cid1, did2, cid2, cohort == 'linked', *distances,
                             quality, verified, identical, priority, 1, 'original'])
            if args.review and priority:
                print(cohort, distances, quality, verified,
                      f'https://dev.currents.is/img/{did1}/{cid1}',
                      f'https://dev.currents.is/img/{did2}/{cid2}', file=sys.stderr)
            if i % 40 == 0:
                print(f"Processed {i}/{len(pairs)} pairs", file=sys.stderr, flush=True)
    if args.seed:
        seed(rows)
    print(json.dumps(stats, indent=2))


if __name__ == '__main__':
    main()
