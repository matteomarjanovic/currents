import { browser } from '$app/env';
import { resolve } from '$app/paths';
import { apiFetch } from '$lib/api';
import { findFeedLevel, type FeedLevelSlug } from '$lib/feed-levels';
import { auth } from '$lib/stores/auth.svelte';
import { redirect } from '@sveltejs/kit';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ fetch, parent, setHeaders }) => {
	if (browser) {
		// The Explore entry route restores the last feed when navigating within the app.
		if (auth.checked && auth.user) redirect(302, resolve('explore'));
		return;
	}

	setHeaders({ 'cache-control': 'private, no-store' });

	const { viewer } = await parent();
	if (!viewer) return;

	let level: FeedLevelSlug = 'personal';
	try {
		const res = await apiFetch('/api/feed/preferences', {}, fetch);
		if (res.ok) {
			const { defaultFeed } = await res.json();
			level = findFeedLevel(defaultFeed)?.slug ?? level;
		}
	} catch {
		// Use the default feed when preferences are unavailable.
	}

	redirect(302, resolve('/(with-navbar)/explore/[...level]', { level }));
};
