import { recordUri } from './record-path';
import { findFeedLevel, type FeedLevelSlug } from './feed-levels';
import type { CollectionView, SaveView } from './types';

export interface FeedPosition {
	y: number;
	anchor?: { uri: string; top: number };
}

export interface ExploreFeedState {
	items: SaveView[];
	cursor?: string;
	error: unknown;
	position: FeedPosition;
}

// Client navigation state only: a reload deliberately starts a fresh feed.
export type ExploreFeedKey = FeedLevelSlug | `collection:${string}`;
export const exploreFeedRefresh = new EventTarget();
const feeds = new Map<ExploreFeedKey, ExploreFeedState>();
let scope: string | undefined;
let lastLevel: ExploreFeedKey | undefined;

type Owner = { did: string; handle: string };

// Feed state and XRPC always use stable DIDs. Handles belong only in the URL.
export function exploreFeedKey(
	level: string | undefined,
	legacy: string | null,
	viewer: Owner | null,
	favourites: CollectionView[]
): ExploreFeedKey | undefined {
	if (
		level === 'collection' &&
		legacy &&
		/^at:\/\/did:[^/]+\/is\.currents\.feed\.collection\/[a-zA-Z0-9._~:-]+$/.test(legacy)
	)
		return `collection:${legacy}`;
	const match = level?.match(/^collection\/(?:(did:[^/]+|[a-zA-Z0-9.-]+)\/)?([a-zA-Z0-9._~:-]+)$/);
	if (!match) return findFeedLevel(level)?.slug;
	const [, owner, key] = match;
	const did =
		!owner || owner === viewer?.handle
			? viewer?.did
			: owner.startsWith('did:')
				? owner
				: favourites.find((c) => c.author?.handle === owner)?.author?.did;
	if (did) return `collection:${recordUri(key, 'collection', did)}`;
}

export function feedCollection(key: ExploreFeedKey | undefined) {
	return key?.startsWith('collection:') ? key.slice('collection:'.length) : '';
}

export function exploreFeedPath(key: ExploreFeedKey, viewer: Owner, favourites: CollectionView[]) {
	if (key === 'general' || key === 'personal') return `/explore/${key}`;
	const [, , did, , tid] = feedCollection(key).split('/');
	const handle =
		did === viewer.did
			? viewer.handle
			: favourites.find((c) => c.author?.did === did)?.author?.handle;
	return `/explore/collection/${handle || did}/${tid}`;
}

export function exploreFeedScope(viewerDID: string, excludedCollections: string[]): string {
	return JSON.stringify([viewerDID, [...excludedCollections].sort()]);
}

function useScope(next: string) {
	if (scope === next) return;
	scope = next;
	feeds.clear();
	lastLevel = undefined;
}

export function resumeExploreFeed(nextScope: string, level: ExploreFeedKey) {
	useScope(nextScope);
	lastLevel = level;
	return feeds.get(level);
}

export function peekExploreFeed(nextScope: string, level: ExploreFeedKey) {
	return scope === nextScope ? feeds.get(level) : undefined;
}

export function rememberExploreFeed(
	nextScope: string,
	level: ExploreFeedKey,
	state: ExploreFeedState
) {
	useScope(nextScope);
	lastLevel = level;
	feeds.set(level, state);
}

export function lastExploreFeed(nextScope: string) {
	useScope(nextScope);
	return lastLevel;
}

export function forgetExploreFeed(nextScope: string, level: ExploreFeedKey) {
	useScope(nextScope);
	feeds.delete(level);
}
