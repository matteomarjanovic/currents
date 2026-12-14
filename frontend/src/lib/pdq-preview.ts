export type Candidate = { source: string; uri: string; did: string; cid: string };
export type Fingerprint = { hash: string; quality: number };
export type Comparison = {
	images: Candidate[];
	hashes: Record<string, Fingerprint | null>;
};
export type Change = {
	kind: 'Hidden' | 'Restored';
	first: Candidate;
	second: Candidate;
	distance: number;
};

export const PDQ_THRESHOLD = 64;

// The worker returns 32 bytes encoded as lowercase hex. Stop once a
// candidate is too distant, especially on long infinite-scroll runs.
const bits = [0, 1, 1, 2, 1, 2, 2, 3, 1, 2, 2, 3, 2, 3, 3, 4];

function nibble(code: number) {
	return code >= 97 ? code - 87 : code - 48;
}

export function distance(a: string, b: string, limit = 256) {
	let count = 0;
	for (let i = 0; i < a.length && count <= limit; i++) {
		count += bits[nibble(a.charCodeAt(i)) ^ nibble(b.charCodeAt(i))];
	}
	return count;
}

export function distinctImages<T>(
	items: T[],
	fingerprint: (item: T) => string | undefined,
	reference?: string
) {
	const kept = reference ? [reference] : [];
	return items.filter((item) => {
		const hash = fingerprint(item);
		if (!hash) return true;
		if (kept.some((prior) => distance(prior, hash, PDQ_THRESHOLD) <= PDQ_THRESHOLD)) return false;
		kept.push(hash);
		return true;
	});
}

// Keep the earliest visible representative. Never chain a match through
// an already-hidden tile. A variant cannot displace a ranked result.
export function comparePDQ(
	current: Candidate[],
	{ images, hashes }: Comparison,
	threshold: number
) {
	const kept: Candidate[] = [];
	const changes: Change[] = [];
	const visible = new Set<string>();
	const bySource = new Map(current.map((item) => [item.uri, item]));
	const variants = images.filter((item) => item.source !== item.uri);
	for (const item of [...current, ...variants]) {
		const original = bySource.get(item.source);
		const variant = item.uri !== item.source;
		const hash = hashes[item.cid]?.hash;
		if (!original || (variant && (!hash || !hashes[original.cid]))) continue;
		const match =
			hash &&
			kept.find((other) => {
				const prior = hashes[other.cid]?.hash;
				return prior && distance(prior, hash, threshold) <= threshold;
			});
		if (match) {
			if (!variant)
				changes.push({
					kind: 'Hidden',
					first: match,
					second: item,
					distance: distance(hashes[match.cid]!.hash, hash)
				});
			continue;
		}
		if (variant) {
			const gap = distance(hashes[original.cid]!.hash, hash!);
			if (gap <= threshold) continue;
			changes.push({ kind: 'Restored', first: original, second: item, distance: gap });
		}
		kept.push(item);
		visible.add(item.uri);
	}
	const ordered = current
		.flatMap((item) => [item, ...variants.filter((v) => v.source === item.uri)])
		.filter((item) => visible.has(item.uri));
	return { ordered, changes };
}
