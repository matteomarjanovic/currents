import { apiFetch } from '$lib/api';
import type { CollectionView } from '$lib/types';

// Collections the viewer has favourited (other users' collections). Loaded once
// per session in the organize layout; the left sidebar lists them and the page
// resolves breadcrumbs against them (they aren't in the `collections` store,
// which only holds the viewer's own collections).
export const favouriteCollections = $state({
	items: [] as CollectionView[],
	loaded: false
});

export async function loadFavouriteCollections(did: string) {
	const items: CollectionView[] = [];
	const params = new URLSearchParams({ actor: did, limit: '100' });
	let cursor: string | undefined;
	do {
		if (cursor) params.set('cursor', cursor);
		const res = await apiFetch(`/xrpc/is.currents.graph.getFavouriteCollections?${params}`);
		if (!res.ok) return;
		const data = await res.json();
		items.push(...(data.collections ?? []));
		cursor = data.cursor;
	} while (cursor);
	favouriteCollections.items = items;
	favouriteCollections.loaded = true;
}
