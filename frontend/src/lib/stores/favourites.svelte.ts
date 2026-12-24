import { apiFetch } from '$lib/api';
import type { CollectionView } from '$lib/types';

// Collections the viewer has favourited (other users' collections). Loaded once
// per session in the organize layout; the left sidebar lists them and the page
// resolves breadcrumbs against them (they aren't in the `collections` store,
// which only holds the viewer's own collections).
export const favouriteCollections = $state({
	items: [] as CollectionView[],
	// Navigation context only. These extra parents and sections are not favourites.
	tree: [] as CollectionView[],
	loaded: false,
	failed: false
});

export async function loadFavouriteCollections(did: string) {
	favouriteCollections.failed = false;
	try {
		await fetchFavouriteCollections(did);
	} catch {
		favouriteCollections.failed = true;
	}
}

async function fetchFavouriteCollections(did: string) {
	const items: CollectionView[] = [];
	const hierarchy: CollectionView[] = [];
	const params = new URLSearchParams({ actor: did, limit: '100', includeHierarchy: 'true' });
	let cursor: string | undefined;
	do {
		if (cursor) params.set('cursor', cursor);
		const res = await apiFetch(`/xrpc/is.currents.graph.getFavouriteCollections?${params}`);
		if (!res.ok) throw new Error('Could not load favourites');
		const data = await res.json();
		items.push(...(data.collections ?? []));
		hierarchy.push(...(data.hierarchy ?? []));
		cursor = data.cursor;
	} while (cursor);
	// A relative on one page may itself be a favourite on a later page.
	const tree = new Map(items.map((item) => [item.uri, item]));
	for (const item of hierarchy) if (!tree.has(item.uri)) tree.set(item.uri, item);
	favouriteCollections.tree = [...tree.values()];
	favouriteCollections.items = items;
	favouriteCollections.loaded = true;
}
