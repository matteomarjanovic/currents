<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { favouriteCollections } from '$lib/stores/favourites.svelte';
	import { auth } from '$lib/stores/auth.svelte';
	import { exploreFeedPath, exploreFeedScope, lastExploreFeed } from '$lib/explore-feed';
	import {
		feedPreferences,
		feedPreferencesLoaded,
		loadFeedPreferences
	} from '$lib/stores/feed-preferences.svelte';

	let redirecting = false;

	// Personalization lives in the route now. Logged-in visitors get their saved
	// default feed; everyone else gets the general one.
	$effect(() => {
		if (!auth.checked || redirecting) return;
		redirecting = true;
		const viewer = auth.user;
		if (!viewer) {
			goto(resolve('/(with-navbar)/explore/[...level]', { level: 'general' }), {
				replace: true
			});
			return;
		}
		void (async () => {
			if (!feedPreferencesLoaded.value) await loadFeedPreferences();
			const scope = exploreFeedScope(auth.user?.did ?? '', feedPreferences.excludedCollections);
			await goto(
				exploreFeedPath(
					lastExploreFeed(scope) ?? feedPreferences.defaultFeed,
					viewer,
					favouriteCollections.tree
				),
				{
					replace: true
				}
			);
		})();
	});
</script>

<svelte:head>
	<title>Explore · Currents</title>
</svelte:head>
