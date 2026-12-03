import { findFeedLevel, type FeedLevelSlug } from './feed-levels';
import type { SaveView } from './types';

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

export function exploreFeedKey(level: string | undefined, collection: string | null) {
	if (level === 'collection' && collection) return `collection:${collection}` as const;
	return findFeedLevel(level)?.slug;
}

export function exploreFeedPath(key: ExploreFeedKey) {
	if (key === 'general' || key === 'personal') return `/explore/${key}`;
	return `/explore/collection?${new URLSearchParams({ collection: key.slice('collection:'.length) })}`;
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
