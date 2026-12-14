"""Collect fresh staging comparisons, reserving controls before scoring."""
import json
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
import sys

from dedup import compare, sample


def collect():
    sql = Path(__file__).with_name('dedup-round-two.sql').read_text()
    pairs = sample("BEGIN READ ONLY; SET LOCAL statement_timeout = '180s';\n" + sql + "\nROLLBACK;")
    print(Counter(p[0] for p in pairs), file=sys.stderr, flush=True)
    with ThreadPoolExecutor(max_workers=3) as pool:
        for i, (pair, result) in enumerate(zip(pairs, pool.map(compare, (p[:5] for p in pairs))), 1):
            if result is not None:
                print(json.dumps([pair, result]), flush=True)
            if i % 100 == 0:
                print('Processed', i, file=sys.stderr, flush=True)


if __name__ == '__main__':
    collect()
