import { expect, test } from 'vitest';
import { comparePDQ, distance, distinctImages, type Candidate } from './pdq-preview';

const image = (uri: string, source = uri): Candidate => ({
	uri,
	source,
	cid: uri,
	did: 'did:plc:test'
});
const fp = (hash: string) => ({ hash: hash.padStart(64, '0'), quality: 100 });

test('counts differing bits across the whole fingerprint', () => {
	expect(distance('0'.repeat(64), 'f'.repeat(64))).toBe(256);
});
test('honors the cutoff and ignores matches through hidden images', () => {
	const current = ['a', 'b', 'c'].map((key) => image(key));
	const hashes = { a: fp('0'), b: fp('1'), c: fp('3') };
	const result = comparePDQ(current, { images: current, hashes }, 1);
	expect(result.ordered.map((i) => i.uri)).toEqual(['a', 'c']);
	expect(result.changes.map((c) => c.kind)).toEqual(['Hidden']);
});
test('restores a distinct variant, keeps unscored originals and skips unknown variants', () => {
	const current = [image('a'), image('b')];
	const images = [...current, image('c', 'a'), image('d', 'a'), image('e', 'b'), image('f', 'a')];
	const hashes = { a: fp('0'), b: null, c: fp('ff'), d: fp('1'), e: fp('ab'), f: null };
	const result = comparePDQ(current, { images, hashes }, 2);
	expect(result.ordered.map((i) => i.uri)).toEqual(['a', 'c', 'b']);
	expect(result.changes.map((c) => c.kind)).toEqual(['Restored']);
});

test('staging suppresses 64 differences, keeps 65 and preserves unscored tiles', () => {
	const first = fp('0').hash;
	const near = fp('f'.repeat(16)).hash;
	const far = fp('1' + 'f'.repeat(16)).hash;
	expect(distinctImages([first, near, undefined, far], (x) => x)).toEqual([first, undefined, far]);
	expect(distinctImages([near, far], (x) => x, first)).toEqual([far]);
});
