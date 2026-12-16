<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import { invalidateAll } from '$app/navigation';
	import { page } from '$app/state';
	import { apiFetch } from '$lib/api';
	import * as Tabs from '$lib/components/ui/tabs';
	import { auth } from '$lib/stores/auth.svelte';
	import { deletedCollectionUris } from '$lib/stores/collections.svelte';
	import { onSaveRemoved } from '$lib/stores/save-events.svelte';
	import { useInfiniteScroll } from '$lib/hooks/use-infinite-scroll.svelte';
	import ProfileHeader from '$lib/components/profile-header.svelte';
	import ProfileEditDialog from '$lib/components/profile-edit-dialog.svelte';
	import CollectionCard from '$lib/components/collection-card.svelte';
	import MasonryGrid from '$lib/components/masonry-grid.svelte';
	import PullToRefresh from '$lib/components/pull-to-refresh.svelte';
	import type { ActorProfileView, CollectionView } from '$lib/types';
	import { bunnyImageUrl } from '$lib/image-url';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	let profile = $state<ActorProfileView | null>(untrack(() => data.profile));
	let editOpen = $state(false);
	let activeImport = $state(false);
	let activeTab = $state('collections');
	let profilePage = $state<HTMLDivElement>();
	let profileMinHeight = $state(0);

	function switchTab(tab: string) {
		if (tab === activeTab) return;
		// Lazy or short panes can otherwise shrink the document enough to clamp scrollY.
		if (profilePage) {
			profileMinHeight = Math.max(0, window.innerHeight - profilePage.getBoundingClientRect().top);
		}
		activeTab = tab;
	}

	const isOwner = $derived(!!auth.user && !!profile && auth.user.did === profile.did);
	const notFound = $derived(!profile);
	const pageTitle = $derived(profile?.displayName || '@' + (profile?.handle ?? page.params.handle));
	const description = $derived(
		(
			profile?.description?.trim() || `See @${profile?.handle ?? page.params.handle} on Currents.`
		).slice(0, 200)
	);
	const ogImage = $derived(
		profile?.banner || profile?.avatar
			? bunnyImageUrl((profile.banner || profile.avatar)!, { width: 1200, quality: 85 })
			: ''
	);
	const canonical = $derived(page.url.origin + page.url.pathname);

	const collectionScroll = useInfiniteScroll<CollectionView>(
		async (cursor) => {
			const handle = page.params.handle ?? '';
			const params = new URLSearchParams({ actor: handle, parent: 'root', limit: '16' });
			if (cursor) params.set('cursor', cursor);
			const res = await apiFetch(`/xrpc/is.currents.feed.getActorCollections?${params}`);
			if (!res.ok) return { items: [], cursor: undefined };
			const data = await res.json();
			return { items: data.collections ?? [], cursor: data.cursor };
		},
		(c) => c.uri,
		{
			items: untrack(() => data.collections),
			cursor: untrack(() => data.collectionsCursor)
		}
	);

	// The endpoint already returns root collections newest-first. Keep that order
	// while appending pages so scrolling never makes cards jump around.
	const roots = $derived(collectionScroll.items.filter((c) => !deletedCollectionUris.has(c.uri)));

	// Image tabs are fetched lazily the first time they are opened.
	const unsorted = useInfiniteScroll(async (cursor) => {
		const handle = page.params.handle ?? '';
		const params = new URLSearchParams({ actor: handle, limit: '50' });
		if (cursor) params.set('cursor', cursor);
		const res = await apiFetch(`/xrpc/is.currents.feed.getUnsortedSaves?${params}`);
		if (!res.ok) return { items: [], cursor: undefined };
		const data = await res.json();
		return { items: data.saves ?? [], cursor: data.cursor };
	});
	const all = useInfiniteScroll(async (cursor) => {
		const handle = page.params.handle ?? '';
		const params = new URLSearchParams({ actor: handle, limit: '50' });
		if (cursor) params.set('cursor', cursor);
		const res = await apiFetch(`/xrpc/is.currents.feed.getLibrarySaves?${params}`);
		if (!res.ok) return { items: [], cursor: undefined };
		const data = await res.json();
		return { items: data.saves ?? [], cursor: data.cursor };
	});

	// Drop an unsorted save from the grid when it's unsaved from the profile elsewhere
	// (UNSORTED_URI is the empty-string sentinel). Matches by the deleted record's uri.
	onMount(() =>
		onSaveRemoved(({ saveUri, collectionUri }) => {
			if (collectionUri === '') unsorted.removeItem(saveUri);
			all.removeItem(saveUri);
		})
	);

	// Collections this user has favourited (public, like GitHub stars). Fetched
	// lazily the first time the Favourites tab is opened.
	const favourites = useInfiniteScroll<CollectionView>(async (cursor) => {
		const handle = page.params.handle ?? '';
		const params = new URLSearchParams({ actor: handle, limit: '30' });
		if (cursor) params.set('cursor', cursor);
		const res = await apiFetch(`/xrpc/is.currents.graph.getFavouriteCollections?${params}`);
		if (!res.ok) return { items: [], cursor: undefined };
		const data = await res.json();
		return { items: data.collections ?? [], cursor: data.cursor };
	});

	$effect(() => {
		const next = data;
		untrack(() => {
			profile = next.profile;
			collectionScroll.reset({ items: next.collections, cursor: next.collectionsCursor });
			activeTab = 'collections';
			profileMinHeight = 0;
			unsorted.reset();
			all.reset();
			favourites.reset();
		});
	});

	// The server-rendered response is intentionally public. Once the browser discovers a viewer,
	// rerun this universal load once so follow/favourite viewer state is hydrated with their cookie.
	// During client navigation auth is already known and the load was authenticated; invalidating
	// there would supersede the navigation before SvelteKit performs its normal scroll reset.
	let viewerHydrated = untrack(() => !!auth.user);
	$effect(() => {
		if (!auth.user || viewerHydrated) return;
		viewerHydrated = true;
		void invalidateAll();
	});

	// On your own profile, surface an in-flight Pinterest import so you can jump
	// to its status (imports run server-side and can take a long time).
	$effect(() => {
		if (!isOwner) {
			activeImport = false;
			return;
		}
		void (async () => {
			try {
				const res = await apiFetch(`/api/import/active-session`);
				if (!res.ok) return;
				const data = await res.json();
				activeImport = !!data.sessionId;
			} catch {
				// best-effort; no banner on failure
			}
		})();
	});

	// Load the first page of each lazy tab the first time it is opened.
	$effect(() => {
		if (activeTab === 'unsorted' && unsorted.items.length === 0 && unsorted.hasMore) {
			unsorted.loadMore();
		}
	});
	$effect(() => {
		if (activeTab === 'all' && all.items.length === 0 && all.hasMore) {
			all.loadMore();
		}
	});
	$effect(() => {
		if (activeTab === 'favourites' && favourites.items.length === 0 && favourites.hasMore) {
			favourites.loadMore();
		}
	});

	let collectionSentinel: HTMLDivElement | undefined = $state(undefined);
	$effect(() => {
		if (!collectionSentinel) return;
		const observer = new IntersectionObserver(
			(entries) => {
				if (entries[0].isIntersecting && activeTab === 'collections') collectionScroll.loadMore();
			},
			{ rootMargin: '0px' }
		);
		observer.observe(collectionSentinel);
		return () => observer.disconnect();
	});

	let unsortedSentinel: HTMLDivElement | undefined = $state(undefined);
	$effect(() => {
		if (!unsortedSentinel) return;
		const observer = new IntersectionObserver(
			(entries) => {
				if (entries[0].isIntersecting && activeTab === 'unsorted') unsorted.loadMore();
			},
			{ rootMargin: '1200px 0px' }
		);
		observer.observe(unsortedSentinel);
		return () => observer.disconnect();
	});

	let allSentinel: HTMLDivElement | undefined = $state(undefined);
	$effect(() => {
		if (!allSentinel) return;
		const observer = new IntersectionObserver(
			(entries) => {
				if (entries[0].isIntersecting && activeTab === 'all') all.loadMore();
			},
			{ rootMargin: '1200px 0px' }
		);
		observer.observe(allSentinel);
		return () => observer.disconnect();
	});

	let favSentinel: HTMLDivElement | undefined = $state(undefined);
	$effect(() => {
		if (!favSentinel) return;
		const observer = new IntersectionObserver(
			(entries) => {
				if (entries[0].isIntersecting && activeTab === 'favourites') favourites.loadMore();
			},
			{ rootMargin: '1200px 0px' }
		);
		observer.observe(favSentinel);
		return () => observer.disconnect();
	});

	function onProfileSaved(updated: ActorProfileView) {
		profile = updated;
		if (auth.user && auth.user.did === updated.did) {
			auth.user = {
				...auth.user,
				handle: updated.handle,
				displayName: updated.displayName,
				avatar: updated.avatar
			};
		}
	}

	async function refreshProfile() {
		const handle = page.params.handle ?? '';
		const profileRequest = apiFetch(
			`/xrpc/is.currents.actor.getProfile?actor=${encodeURIComponent(handle)}`
		)
			.then(async (res) => {
				if (res.ok) profile = await res.json();
			})
			.catch(() => {});

		let tabRequest: Promise<void>;
		switch (activeTab) {
			case 'unsorted':
				unsorted.reset();
				tabRequest = unsorted.loadMore();
				break;
			case 'all':
				all.reset();
				tabRequest = all.loadMore();
				break;
			case 'favourites':
				favourites.reset();
				tabRequest = favourites.loadMore();
				break;
			default:
				collectionScroll.reset();
				tabRequest = collectionScroll.loadMore();
		}
		await Promise.all([profileRequest, tabRequest]);
	}
</script>

<svelte:head>
	<title>{pageTitle} · Currents</title>
	<link rel="canonical" href={canonical} />
	<meta name="description" content={description} />
	<meta property="og:type" content="profile" />
	<meta property="og:url" content={canonical} />
	<meta property="og:title" content={pageTitle + ' · Currents'} />
	<meta property="og:description" content={description} />
	{#if ogImage}
		<meta property="og:image" content={ogImage} />
		<meta name="twitter:image" content={ogImage} />
	{/if}
	<meta name="twitter:card" content={ogImage ? 'summary_large_image' : 'summary'} />
	<meta name="twitter:title" content={pageTitle + ' · Currents'} />
	<meta name="twitter:description" content={description} />
</svelte:head>

<div
	bind:this={profilePage}
	class="mx-auto max-w-5xl pb-16"
	style:min-height={`${profileMinHeight}px`}
>
	<PullToRefresh
		label="profile"
		disabled={activeTab === 'collections'
			? collectionScroll.loading
			: activeTab === 'unsorted'
				? unsorted.loading
				: activeTab === 'all'
					? all.loading
					: favourites.loading}
		onRefresh={refreshProfile}
	/>
	{#if notFound || !profile}
		<div class="py-24 text-center">
			<h1 class="text-lg font-medium text-foreground">Profile not found</h1>
			<p class="mt-1 text-sm text-muted-foreground">
				We couldn't find a user for <span class="font-mono">@{page.params.handle}</span>.
			</p>
		</div>
	{:else if profile.viewer?.blocking || profile.viewer?.blockedBy}
		<p class="py-24 text-center text-muted-foreground">This profile is unavailable.</p>
	{:else}
		<ProfileHeader {profile} {isOwner} onEdit={() => (editOpen = true)} />

		{#if isOwner && activeImport}
			<a
				href="/import/pinterest"
				class="mb-6 flex items-center gap-2.5 rounded-lg border bg-muted/40 px-4 py-3 text-sm transition-colors hover:bg-muted"
			>
				<span class="relative flex size-2">
					<span
						class="absolute inline-flex size-full animate-ping rounded-full bg-primary opacity-75"
					></span>
					<span class="relative inline-flex size-2 rounded-full bg-primary"></span>
				</span>
				<span
					>A Pinterest import is in progress — <span class="font-medium underline">view status</span
					></span
				>
			</a>
		{/if}

		<Tabs.Root bind:value={() => activeTab, switchTab}>
			<!-- Horizontal scroll so the tab strip never overflows the page on mobile.
			     pb/-mb pair keeps room for the line-variant underline (sits ~1px below the
			     list) which overflow-x would otherwise clip. -->
			<div
				class="-mb-1.5 [scrollbar-width:none] overflow-x-auto pb-1.5 [&::-webkit-scrollbar]:hidden"
			>
				<Tabs.List variant="line" class="w-fit">
					<Tabs.Trigger value="collections">Collections</Tabs.Trigger>
					<Tabs.Trigger value="unsorted">Unsorted</Tabs.Trigger>
					<Tabs.Trigger value="all">All</Tabs.Trigger>
					<Tabs.Trigger value="favourites">Favourite collections</Tabs.Trigger>
				</Tabs.List>
			</div>

			<Tabs.Content value="collections" class="mt-4">
				{#if roots.length === 0 && !collectionScroll.loading && !collectionScroll.hasMore}
					<div class="py-12 text-center text-sm text-muted-foreground">No collections yet.</div>
				{:else}
					<div class="grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-4">
						{#each roots as c (c.uri)}
							<CollectionCard collection={c} sectionCount={c.sectionCount ?? 0} />
						{/each}
					</div>
					{#if collectionScroll.hasMore}
						<div bind:this={collectionSentinel} class="h-1"></div>
					{/if}
				{/if}
			</Tabs.Content>

			<Tabs.Content value="unsorted" class="mt-4">
				{#if unsorted.items.length === 0 && !unsorted.loading && !unsorted.hasMore}
					<div class="py-12 text-center text-sm text-muted-foreground">No unsorted saves yet.</div>
				{:else}
					<MasonryGrid
						items={unsorted.items}
						loading={unsorted.loading}
						loadMore={unsorted.loadMore}
						longPressSave
					/>
					{#if unsorted.hasMore}
						<div bind:this={unsortedSentinel} class="h-1"></div>
					{/if}
				{/if}
			</Tabs.Content>

			<Tabs.Content value="all" class="mt-4">
				{#if all.items.length === 0 && !all.loading && !all.hasMore}
					<div class="py-12 text-center text-sm text-muted-foreground">No saves yet.</div>
				{:else}
					<MasonryGrid
						items={all.items}
						loading={all.loading}
						loadMore={all.loadMore}
						longPressSave
					/>
					{#if all.hasMore}
						<div bind:this={allSentinel} class="h-1"></div>
					{/if}
				{/if}
			</Tabs.Content>

			<Tabs.Content value="favourites" class="mt-4">
				{#if favourites.items.length === 0 && !favourites.loading && !favourites.hasMore}
					<div class="py-12 text-center text-sm text-muted-foreground">
						No favourite collections yet.
					</div>
				{:else}
					<div class="grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-4">
						{#each favourites.items as c (c.uri)}
							<CollectionCard collection={c} sectionCount={0} />
						{/each}
					</div>
					{#if favourites.hasMore}
						<div bind:this={favSentinel} class="h-1"></div>
					{/if}
				{/if}
			</Tabs.Content>
		</Tabs.Root>

		{#if isOwner}
			<ProfileEditDialog bind:open={editOpen} {profile} onSaved={onProfileSaved} />
		{/if}
	{/if}
</div>
