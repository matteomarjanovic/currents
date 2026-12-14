"""Select a blind second round from the two offline JSONL candidate streams."""
import argparse
from collections import Counter
import json

from dedup import seed


def select(candidates):
    chosen = []
    used = set()

    def take(group, limit, accepts, key=None):
        ordered = candidates if key is None else sorted(candidates, key=key)
        for pair, result in ordered:
            if len(chosen) == 240 or not limit:
                break
            _, did1, cid1, did2, cid2, vi1, vi2, _, _ = pair
            if vi1 in used or vi2 in used or not accepts(pair, result):
                continue
            if cid1 > cid2:
                did1, cid1, did2, cid2 = did2, cid2, did1, cid1
            distances, quality, verified, identical = result
            chosen.append([did1, cid1, did2, cid2, vi1 == vi2, *distances,
                           quality, verified, identical, False, 2, group])
            used.update([vi1, vi2])
            limit -= 1

    # These first 60 come from the deterministic CID shuffle, independent
    # of any hash result. Keep them separate in subsequent evaluation.
    for source in ('linked', 'source'):
        take('control-' + source, 30, lambda pair, result: pair[0] == source)

    def dhash(row):
        return row[1][0][1]

    # Selection criteria only. No votes, algorithm hints or combined merge rule.
    take('linked-far', 35, lambda p, r: p[5] == p[6] and r[0][1] > 7)
    take('separate-close', 60, lambda p, r: p[5] != p[6] and r[0][1] <= 7)
    take('boundary', 35, lambda p, r: 4 <= r[0][1] <= 12, lambda row: abs(dhash(row) - 7))
    take('detail', 25, lambda p, r: r[0][1] <= 7 and not r[2])
    take('aspect', 25, lambda p, r: p[8] > .03 and p[0] != 'design', dhash)
    take('design', 40, lambda p, r: p[7] and p[5] != p[6], dhash)
    take('hash-disagreement', 25, lambda p, r: (r[0][0] <= 6) != (r[0][3] <= 30))
    take('neighbors', 180, lambda p, r: p[0] == 'design-neighbors', dhash)
    return chosen


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('inputs', nargs='+', type=argparse.FileType('r'))
    parser.add_argument('--seed', action='store_true')
    args = parser.parse_args()
    pairs = select([json.loads(line) for stream in args.inputs for line in stream])
    print(len(pairs), Counter(p[-1] for p in pairs))
    if args.seed:
        if len(pairs) != 240:
            raise SystemExit('Incomplete sample')
        seed(pairs)
