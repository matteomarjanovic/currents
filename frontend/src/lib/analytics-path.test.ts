import { expect, it } from 'vitest';
import { stardustPath } from './analytics-path';

it('keeps only public paths and fixed templates', () => {
	for (const path of [
		'/admin/stats',
		'/moderation/queue/123',
		'/unknown/private',
		'/explore/private'
	])
		expect(stardustPath(path)).toBeUndefined();
	for (const path of ['/explore/collection', '/explore/personal', '/organize', '/'])
		expect(stardustPath(path)).toBe(path);
	expect(stardustPath('/search/saves/red%20dress')).toBe('/search/:type/:query');
	expect(stardustPath('/profile/alice.example/save/3abc')).toBe('/profile/:actor/save/:save');
	expect(stardustPath('/profile/alice.example/collection/3abc')).toBe(
		'/profile/:actor/collection/:collection'
	);
	expect(stardustPath('/profile/alice')).toBe('/profile/:actor');
	expect(stardustPath('/save/123')).toBe('/save/:save');
	expect(stardustPath('/collection/abc')).toBe('/collection/:collection');
	for (const path of [
		'/explore/collection/3abc',
		'/explore/collection/studio.example/3abc',
		'/explore/collection/did:plc:other/3abc',
		'/organize/collection/3abc',
		'/organize/collection/did:plc:other/3abc'
	])
		expect(stardustPath(path)).toBe('/' + path.split('/')[1] + '/collection/:collection');
});
