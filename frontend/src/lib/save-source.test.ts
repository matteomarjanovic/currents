import { expect, test } from 'vitest';
import { sourceLinks } from './save-source';
const did = 'did:plc:sample';
const post = `at://${did}/app.bsky.feed.post/one`;
const path = `/profile/${did}/post/one`;
test('the last chosen client changes the destination without duplicating the source link', () => {
	const original = new URL('https://mu.social' + path);
	expect(sourceLinks(post, original, '')?.primary.href).toBe(original.href);
	const result = sourceLinks(post, original, 'witchsky.app')!;
	expect(result.primary.href).toBe('https://witchsky.app' + path);
	expect(result.extra).toBeNull();
	expect(result.original).toBe('Mu');
	expect(result.record.href).toBe('https://pdsls.dev/' + post);
	expect(
		sourceLinks(post, new URL('https://bsky.app/profile/a.example/post/one'), '', 'a.example')
			?.extra
	).toBeNull();
});
test('unrelated website and record stay separate', () => {
	const site = new URL('https://bsky.app.other.example' + path);
	const result = sourceLinks(post, site, 'other.example')!;
	expect(result.extra).toEqual(site);
	expect(result.primary.href).toBe('https://bsky.app' + path);
	expect(sourceLinks(post, null, '')?.primary.label).toBe('Bluesky');
	expect(sourceLinks('at://did:plc:a/x/..', site, '')).toBeNull();
});
test('photo, document and unknown records keep their own destinations', () => {
	for (const [ns, host, label] of [
		['social.grain.photo', 'grain.social', 'Grain'],
		['site.standard.document', 'art.leaflet.pub', 'Leaflet'],
		['site.standard.document', 'art.pckt.blog', 'Pckt'],
		['site.standard.document', 'art.offprint.app', 'Offprint'],
		['com.example.other', 'example.com', 'example.com']
	]) {
		const url = new URL('https://' + host + '/article');
		const links = sourceLinks('at://' + did + '/' + ns + '/abc', url, 'mu.social')!;
		expect(links.primary).toEqual({ label, href: url.href });
		expect(links.apps).toHaveLength(0);
	}
	expect(
		sourceLinks('at://' + did + '/example.test.item/key', null, 'mu.social')?.primary.label
	).toBe('PDSls');
});
