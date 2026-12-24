<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import { beforeNavigate, goto } from '$app/navigation';
	import { page } from '$app/state';
	import { attributePage, measureRecommendations } from '$lib/experiment';
	import { apiFetch } from '$lib/api';
	import { useInfiniteScroll } from '$lib/hooks/use-infinite-scroll.svelte';
	import MasonryGrid from '$lib/components/masonry-grid.svelte';
	import PullToRefresh from '$lib/components/pull-to-refresh.svelte';
	import { Button } from '$lib/components/ui/button';
	import Compass from '@lucide/svelte/icons/compass';
	import Upload from '@lucide/svelte/icons/upload';
	import Download from '@lucide/svelte/icons/download';
	import { findFeedLevel } from '$lib/feed-levels';
	import {
		exploreFeedKey,
		exploreFeedPath,
		feedCollection,
		exploreFeedRefresh,
		exploreFeedScope,
		resumeExploreFeed,
		rememberExploreFeed,
		forgetExploreFeed,
		type ExploreFeedKey,
		type FeedPosition
	} from '$lib/explore-feed';
	import { bodyScrollY, scrollBodyTo } from '$lib/scroll-lock';
	import {
		feedPreferences,
		feedPreferencesLoaded,
		loadFeedPreferences
	} from '$lib/stores/feed-preferences.svelte';
	import { favouriteCollections } from '$lib/stores/favourites.svelte';
	import { auth } from '$lib/stores/auth.svelte';
	import { preferences } from '$lib/stores/preferences.svelte';
	import {
		exploreFeedRestoration,
		finishExploreFeedReturn
	} from '$lib/stores/explore-feed-restoration.svelte';
	import {
		endExploreSaveSession,
		startExploreSaveSession
	} from '$lib/stores/save-suggestions.svelte';

	const level = $derived(findFeedLevel(page.params.level));
	const feedKey = $derived(
		exploreFeedKey(
			page.params.level,
			page.url.searchParams.get('collection'),
			auth.user,
			favouriteCollections.tree
		)
	);
	const collection = $derived(feedCollection(feedKey));
	const scope = $derived(
		exploreFeedScope(auth.user?.did ?? '', feedPreferences.excludedCollections)
	);
	let activeLevel: ExploreFeedKey | undefined;
	let activeScope = '';
	let positionBeforeOverlay: FeedPosition | undefined;
	let ready = $state(false);
	let pendingPosition = $state<FeedPosition | null>(null);
	let gridRoot: HTMLDivElement | undefined = $state();

	onMount(() => {
		startExploreSaveSession(preferences.saveSuggestionMode);
		exploreFeedRefresh.addEventListener('refresh', refreshFeed);
		return () => {
			exploreFeedRefresh.removeEventListener('refresh', refreshFeed);
			endExploreSaveSession();
			exploreFeedRestoration.holdingOverlay = false;
		};
	});
	$effect(() => {
		if (auth.checked && auth.user) {
			untrack(() => {
				if (!feedPreferencesLoaded.value) void loadFeedPreferences();
			});
		}
	});

	// Unknown slugs and auth-only feeds for logged-out visitors fall back to general.
	$effect(() => {
		if (!auth.checked) return;
		// On a fresh load a favourite's handle resolves once its hierarchy arrives.
		if (
			auth.user &&
			!feedKey &&
			page.params.level?.startsWith('collection/') &&
			!favouriteCollections.loaded &&
			!favouriteCollections.failed
		)
			return;
		if (page.params.level === 'new-worlds' && auth.user) {
			void goto('/explore/personal', { replace: true });
		} else if (!feedKey || (!auth.user && feedKey !== 'general')) {
			void goto('/explore/general', { replace: true });
		} else if (collection && auth.user) {
			const path = exploreFeedPath(feedKey, auth.user, favouriteCollections.tree);
			if (page.url.pathname !== path) void goto(path, { replace: true, reset: false });
		}
	});

	const feed = useInfiniteScroll(async (cursor) => {
		const params = new URLSearchParams({
			limit: '50',
			excludeSaved: 'true'
		});
		if (collection) params.set('collection', collection);
		else params.set('personalized', String(level?.value ?? 0));
		if (cursor) params.set('cursor', cursor);

		const measure = feedKey === 'personal' && measureRecommendations();
		const res = await apiFetch(`/xrpc/is.currents.feed.getFeed?${params}`, {
			headers: measure ? { 'X-Currents-Measure': '1' } : undefined
		});
		const data = await res.json();
		if (!res.ok) throw new Error(data.error === 'ExpiredCursor' ? 'ExpiredCursor' : 'FeedError');
		if (measure) attributePage(res, data.feed);
		return { items: data.feed, cursor: data.cursor };
	});

	function rememberFeed() {
		if (!activeLevel || pendingPosition || (feed.items.length === 0 && feed.hasMore)) return;
		const visible = [...(gridRoot?.querySelectorAll<HTMLElement>('[data-save-uri]') ?? [])]
			.map((element) => ({ uri: element.dataset.saveUri!, rect: element.getBoundingClientRect() }))
			.filter(({ rect }) => rect.bottom > 0 && rect.top < window.innerHeight)
			.sort((a, b) => a.rect.top - b.rect.top || a.rect.left - b.rect.left)[0];
		const position =
			document.body.classList.contains('scroll-locked') && positionBeforeOverlay
				? positionBeforeOverlay
				: {
						y: bodyScrollY(),
						anchor: visible ? { uri: visible.uri, top: visible.rect.top } : undefined
					};
		positionBeforeOverlay = position;
		rememberExploreFeed(activeScope, activeLevel, {
			items: $state.snapshot(feed.items),
			cursor: feed.cursor,
			error: feed.error,
			position
		});
	}

	beforeNavigate((navigation) => {
		if (!navigation.shallow) rememberFeed();
	});

	const overlayOpen = $derived(!!page.state.save || (page.state.saveStack?.length ?? 0) > 0);
	let overlayWasOpen = false;
	$effect.pre(() => {
		if (overlayWasOpen && !overlayOpen) {
			// Body unlocking restores synchronously, but browser/history restoration
			// can run later. Reapply the feed anchor after the normal grid settles.
			untrack(() => {
				if (!pendingPosition && positionBeforeOverlay) pendingPosition = positionBeforeOverlay;
				if (pendingPosition) exploreFeedRestoration.holdingOverlay = true;
			});
		}
		overlayWasOpen = overlayOpen;
	});

	// Restore pages before scrolling, including when SvelteKit reuses this route
	// for a different feed. An old request cannot append to the newly active feed.
	$effect(() => {
		if (!auth.checked || !feedKey || (!auth.user && feedKey !== 'general')) return;
		const slug = feedKey;
		const nextScope = scope;
		untrack(() => {
			if (activeLevel === slug && activeScope === nextScope) return;
			if (activeScope === nextScope) rememberFeed();
			activeLevel = slug;
			activeScope = nextScope;
			const cached = resumeExploreFeed(nextScope, slug);
			positionBeforeOverlay = cached?.position;
			feed.reset(cached);
			pendingPosition = cached && cached.items.length > 0 ? cached.position : null;
			if (!pendingPosition) finishExploreFeedReturn();
			ready = true;
			if (!cached) {
				scrollBodyTo(0);
				void feed.loadMore();
			}
		});
	});

	// Restore before the next paint, then refine the anchor on each frame until
	// masonry settles. Waiting to scroll until it settles exposes the page's top.
	$effect(() => {
		if (!gridRoot || !pendingPosition) return;
		const root = gridRoot;
		const position = pendingPosition;
		// The locked body's width can differ from the normal page (scrollbar
		// gutter). Keep the saved offset underneath an image; align its anchor
		// only after that overlay closes and the normal grid width is restored.
		if (overlayOpen) {
			scrollBodyTo(position.y);
			return;
		}
		scrollBodyTo(position.y);
		let previousHeight = -1;
		let frame: number;
		const restore = () => {
			const height = root.getBoundingClientRect().height;
			const anchor = position.anchor
				? [...root.querySelectorAll<HTMLElement>('[data-save-uri]')].find(
						(element) => element.dataset.saveUri === position.anchor?.uri
					)
				: undefined;
			const y = anchor
				? bodyScrollY() + anchor.getBoundingClientRect().top - position.anchor!.top
				: position.y;
			scrollBodyTo(Math.max(0, y));
			if (height === previousHeight) {
				pendingPosition = null;
				exploreFeedRestoration.holdingOverlay = false;
				finishExploreFeedReturn();
			} else {
				previousHeight = height;
				frame = requestAnimationFrame(restore);
			}
		};
		frame = requestAnimationFrame(restore);
		return () => cancelAnimationFrame(frame);
	});

	const showEmpty = $derived(
		ready &&
			!!feedKey &&
			feedKey !== 'general' &&
			!feed.error &&
			!feed.loading &&
			!feed.hasMore &&
			feed.items.length === 0
	);

	let sentinel: HTMLDivElement = $state(undefined!);
	const feedLoadAhead = 1200;

	function loadFeedIfNearEnd() {
		if (
			!ready ||
			pendingPosition ||
			!sentinel ||
			!feed.hasMore ||
			feed.loading ||
			sentinel.getBoundingClientRect().top > window.innerHeight + feedLoadAhead
		)
			return;
		void feed.loadMore();
	}

	function refreshFeed() {
		if (activeLevel) forgetExploreFeed(activeScope, activeLevel);
		pendingPosition = null;
		scrollBodyTo(0);
		feed.reset();
		return feed.loadMore();
	}

	$effect(() => {
		if (!sentinel) return;
		const observer = new IntersectionObserver(
			(entries) => {
				if (entries[0].isIntersecting) loadFeedIfNearEnd();
			},
			{ rootMargin: `${feedLoadAhead}px 0px` }
		);
		observer.observe(sentinel);

		// IntersectionObserver can miss a target whose position changes during the
		// masonry reflow. Keep the same early-load threshold as a cheap fallback on
		// scroll/resize, and check once more after Svelte and masonry have painted.
		const check = () => loadFeedIfNearEnd();
		window.addEventListener('scroll', check, { passive: true });
		window.addEventListener('resize', check);
		const frame = requestAnimationFrame(check);
		return () => {
			observer.disconnect();
			window.removeEventListener('scroll', check);
			window.removeEventListener('resize', check);
			cancelAnimationFrame(frame);
		};
	});

	// A page landing changes the sentinel's position without necessarily changing
	// its intersection state. Re-check after each append so the next request is not
	// dependent on a later viewport resize.
	$effect(() => {
		void feed.items.length;
		void ready;
		void pendingPosition;
		if (!sentinel) return;
		const frame = requestAnimationFrame(loadFeedIfNearEnd);
		return () => cancelAnimationFrame(frame);
	});
</script>

<PullToRefresh label="feed" disabled={feed.loading} onRefresh={refreshFeed} />

<svelte:head>
	<title>Explore · Currents</title>
</svelte:head>

{#if showEmpty && collection}
	<p class="py-16 text-center text-sm text-muted-foreground">
		No related images yet. Try a collection with more images.
	</p>
{:else if showEmpty}
	<div
		class="mx-auto flex min-h-[60vh] max-w-md flex-col items-center justify-center gap-6 px-4 text-center"
	>
		<div>
			<h2 class="text-lg font-medium text-foreground">Start personalising your feed!</h2>
			<p class="mt-2 text-sm text-muted-foreground">
				Save a few images to your collections to get recommendations in For you.
			</p>
		</div>
		<div class="flex flex-col items-center justify-center gap-2">
			<Button href="/explore/general">
				<Compass class="size-4" />
				Browse Discover
			</Button>
			<Button href="/upload" variant="outline">
				<Upload class="size-4" />
				Upload an image
			</Button>
			<Button href="/import/pinterest" variant="outline">
				<Download class="size-4" />
				Import from Pinterest
			</Button>
		</div>
	</div>
{:else}
	<div bind:this={gridRoot} inert={overlayOpen} aria-hidden={overlayOpen ? 'true' : undefined}>
		<MasonryGrid
			items={feed.items}
			loading={feed.loading}
			loadMore={feed.loadMore}
			onOpen={rememberFeed}
			longPressSave
			discoveryFeed
		/>
	</div>
	{#if feed.error}
		<div role="alert" class="flex flex-col items-center gap-3 py-8 text-center">
			<p class="text-sm text-muted-foreground">
				{feed.error instanceof Error && feed.error.message === 'ExpiredCursor'
					? 'The feed has refreshed. Load the latest images to keep exploring.'
					: 'Couldn’t load the feed. Refresh to try again.'}
			</p>
			<Button variant="outline" onclick={refreshFeed}>Refresh feed</Button>
		</div>
	{:else if feed.hasMore}
		<div bind:this={sentinel} class="h-1"></div>
	{/if}
{/if}
