import { describe, expect, it } from 'vitest';
import {
	exploreFeedScope,
	exploreFeedKey,
	exploreFeedPath,
	forgetExploreFeed,
	lastExploreFeed,
	peekExploreFeed,
	rememberExploreFeed,
	resumeExploreFeed,
	type ExploreFeedState
} from './explore-feed';

const state: ExploreFeedState = {
	items: [],
	cursor: 'opaque-pagination-cursor',
	error: null,
	position: { y: 1200, anchor: { uri: 'at://image', top: -30 } }
};

describe('Explore navigation cache', () => {
	it('retains independent feeds and remembers the last level', () => {
		const scope = exploreFeedScope('viewer-one', []);
		rememberExploreFeed(scope, 'general', state);
		rememberExploreFeed(scope, 'personal', { ...state, cursor: 'personal-cursor' });
		expect(lastExploreFeed(scope)).toBe('personal');
		expect(peekExploreFeed(scope, 'general')).toEqual(state);
		expect(peekExploreFeed(exploreFeedScope('someone-else', []), 'general')).toBeUndefined();
		expect(lastExploreFeed(scope)).toBe('personal');
		expect(resumeExploreFeed(scope, 'general')).toEqual(state);
		expect(lastExploreFeed(scope)).toBe('general');
		expect(resumeExploreFeed(scope, 'personal')?.cursor).toBe('personal-cursor');
	});

	it('drops cached results and the last level when the viewer or exclusions change', () => {
		const first = exploreFeedScope('viewer-two', ['collection']);
		rememberExploreFeed(first, 'general', state);
		const otherViewer = exploreFeedScope('viewer-three', ['collection']);
		expect(lastExploreFeed(otherViewer)).toBeUndefined();
		expect(resumeExploreFeed(otherViewer, 'general')).toBeUndefined();
		rememberExploreFeed(otherViewer, 'personal', state);
		const otherExclusions = exploreFeedScope('viewer-three', []);
		expect(lastExploreFeed(otherExclusions)).toBeUndefined();
		expect(resumeExploreFeed(otherExclusions, 'personal')).toBeUndefined();
	});

	it('refresh discards only the active feed', () => {
		const scope = exploreFeedScope('viewer-four', []);
		rememberExploreFeed(scope, 'general', state);
		rememberExploreFeed(scope, 'personal', state);
		forgetExploreFeed(scope, 'personal');
		expect(lastExploreFeed(scope)).toBe('personal');
		expect(resumeExploreFeed(scope, 'personal')).toBeUndefined();
		expect(resumeExploreFeed(scope, 'general')).toEqual(state);
	});

	it('treats exclusion ordering as the same scope', () => {
		expect(exploreFeedScope('viewer', ['a', 'b'])).toBe(exploreFeedScope('viewer', ['b', 'a']));
	});
});

it('uses owner handles in collection links and DIDs in the feed cache', () => {
	const me = { did: 'did:plc:me', handle: 'me.example' };
	const other = { did: 'did:plc:other', handle: 'other.example' };
	const tid = '3mipedjyyhf2q';
	const favourites = [
		{ uri: `at://${other.did}/is.currents.feed.collection/${tid}`, author: other, name: 'Travel' }
	];
	for (const owner of [me, other]) {
		const uri = `at://${owner.did}/is.currents.feed.collection/${tid}`;
		const key = `collection:${uri}` as const;
		const path = exploreFeedPath(key, me, favourites);
		expect(path).toBe(`/explore/collection/${owner.handle}/${tid}`);
		expect(exploreFeedKey(path.slice('/explore/'.length), null, me, favourites)).toBe(key);
		expect(exploreFeedKey('collection', uri, me, favourites)).toBe(key);
		expect(exploreFeedKey(`collection/${owner.did}/${tid}`, null, me, favourites)).toBe(key);
	}
	expect(exploreFeedKey('collection', 'not-an-at-uri', me, favourites)).toBeUndefined();
	expect(exploreFeedKey(`collection/unknown.example/${tid}`, null, me, favourites)).toBeUndefined();
});
