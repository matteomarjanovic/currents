"""Mine visually close design examples for the second review, without merging."""
import json
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
import sys

import numpy as np

from dedup import compare, sample

# Embeddings are only used to sample existing, distinct visual identities.
# Hashes are evaluated independently after human review.
query = Path(__file__).with_name('dedup-round-two.sql').read_text().split(', linked AS (')[0]
query += """
SELECT json_build_array(vi, did, cid, aspect, embedding::text)
FROM (SELECT DISTINCT ON (vi) vi,did,cid,aspect FROM recent WHERE design ORDER BY vi,cid LIMIT 5000) d
JOIN visual_identity v ON v.id=d.vi WHERE embedding IS NOT NULL;
"""
rows = sample("BEGIN READ ONLY; SET LOCAL statement_timeout='180s';\n" + query + "\nROLLBACK;")
vectors = np.asarray([json.loads(r[4]) for r in rows], dtype=np.float32)
vectors /= np.linalg.norm(vectors, axis=1, keepdims=True)
similarity = vectors @ vectors.T
np.fill_diagonal(similarity, -np.inf)
ranked = sorted(((float(similarity[i,j]), i, j) for i,j in enumerate(similarity.argmax(axis=1))), reverse=True)
used = set()
pairs = []
for score, i, j in ranked:
    if i in used or j in used:
        continue
    used.update((i,j))
    vi, did, cid, aspect, _ = rows[i]
    other_vi, other_did, other_cid, other_aspect, _ = rows[j]
    pairs.append(['design-neighbors', did, cid, other_did, other_cid, vi, other_vi,
                  True, max(aspect/other_aspect, other_aspect/aspect)-1])
    if len(pairs) == 180:
        break
print('Designs screened:', len(rows), 'pairs:', len(pairs), file=sys.stderr)
with ThreadPoolExecutor(max_workers=2) as pool:
    for pair, result in zip(pairs, pool.map(compare, (p[:5] for p in pairs))):
        if result is not None:
            print(json.dumps([pair, result]), flush=True)
