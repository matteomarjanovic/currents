<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import CollectionSelector from '$lib/components/collection-selector.svelte';
	import { IsMobile } from '$lib/hooks/is-mobile.svelte';
	import { FEED_LEVELS, type FeedLevelSlug } from '$lib/feed-levels';
	import {
		feedCollection,
		exploreFeedKey,
		exploreFeedPath,
		exploreFeedRefresh
	} from '$lib/explore-feed';
	import { auth } from '$lib/stores/auth.svelte';
	import { collections } from '$lib/stores/collections.svelte';
	import { favouriteCollections, loadFavouriteCollections } from '$lib/stores/favourites.svelte';
	import { promptLogin } from '$lib/stores/login-prompt.svelte';

	const mobile = new IsMobile();
	const viewer = $derived(auth.checked ? auth.user : page.data.viewer);
	const feed = $derived(
		exploreFeedKey(
			page.params.level,
			page.url.searchParams.get('collection'),
			viewer,
			favouriteCollections.tree
		)
	);
	const collection = $derived(feedCollection(feed));
	const activeCollection = $derived(
		collections.items.find((item) => item.uri === collection) ??
			favouriteCollections.tree.find((item) => item.uri === collection)
	);

	$effect(() => {
		if (viewer) void loadFavouriteCollections(viewer.did);
	});

	function onFeedClick(event: MouseEvent, target: FeedLevelSlug) {
		if (target === 'personal' && !viewer) {
			event.preventDefault();
			promptLogin();
		} else if (
			feed === target &&
			!event.metaKey &&
			!event.ctrlKey &&
			!event.shiftKey &&
			!event.altKey
		) {
			event.preventDefault();
			exploreFeedRefresh.dispatchEvent(new Event('refresh'));
		}
	}
</script>

<nav
	aria-label="Explore feeds"
	class={[
		'relative isolate flex w-full min-w-0 items-center justify-center gap-4 text-[0.9375rem] leading-5 font-[550] sm:gap-6',
		feed
			? 'mt-1 px-2 md:absolute md:top-[calc(50%-0.25rem)] md:left-1/2 md:mt-0 md:w-max md:max-w-[36%] md:-translate-1/2'
			: 'max-[960px]:gap-3 max-[960px]:text-sm max-[360px]:gap-2 xl:absolute xl:top-[calc(50%-0.25rem)] xl:left-1/2 xl:w-max xl:-translate-1/2'
	]}
	data-sveltekit-replacestate={feed ? '' : undefined}
	data-sveltekit-reset={feed ? 'false' : undefined}
>
	{#each FEED_LEVELS as { slug, label } (slug)}
		<a
			href={`/explore/${slug}`}
			aria-current={feed === slug ? 'page' : undefined}
			class="feed-choice feed-label pointer-events-auto shrink-0 rounded-sm aria-[current=page]:underline"
			onclick={(event) => onFeedClick(event, slug)}>{label}</a
		>
	{/each}
	{#if viewer}
		<CollectionSelector
			feedPicker
			variant={mobile.current ? 'drawer' : 'popover'}
			selectedUri={collection}
			onSelect={(uri) => {
				if (uri !== collection)
					void goto(exploreFeedPath(`collection:${uri}`, viewer, favouriteCollections.tree), {
						replace: !!feed,
						reset: !feed
					});
			}}
		>
			{#snippet trigger({ props })}
				{@render collectionTrigger(props)}
			{/snippet}
		</CollectionSelector>
	{:else}
		{@render collectionTrigger({ onclick: promptLogin })}
	{/if}
</nav>

{#snippet collectionTrigger(props: Record<string, unknown>)}
	<button
		{...props}
		type="button"
		aria-label={activeCollection
			? `Collection based: ${activeCollection.name}`
			: 'Collection based'}
		aria-current={collection ? 'page' : undefined}
		class="feed-choice pointer-events-auto inline-flex min-w-0 items-center gap-1 rounded-sm"
	>
		<span class="feed-label -mb-1 truncate pb-1" class:underline={!!collection}>
			{activeCollection?.name ?? 'Collection based'}
		</span>
		<ChevronDown class="size-3 shrink-0" aria-hidden="true" />
	</button>
{/snippet}

<style>
	nav::before {
		content: '';
		position: absolute;
		inset-block: calc(-6rem - env(safe-area-inset-top)) -1.375rem;
		left: 50%;
		z-index: -1;
		width: min(calc(100% + 6rem), 27rem, calc(100vw - 1rem));
		translate: -50% 0;
		pointer-events: none;
		background: linear-gradient(
			to bottom,
			color-mix(in srgb, var(--background) 58%, transparent) 0 calc(100% - 1.375rem),
			transparent
		);
		mask-image: linear-gradient(to right, transparent, black 20% 80%, transparent);
	}
	.feed-choice {
		filter: drop-shadow(0 1px 3px var(--background)) drop-shadow(0 0 5px var(--background));
	}
	.feed-choice:not([aria-current='page']) {
		color: color-mix(in srgb, var(--foreground) 78%, transparent);
	}
	@media (hover: hover) {
		.feed-choice:hover {
			color: var(--foreground);
		}
	}
	.feed-label {
		text-decoration-thickness: 2px;
		text-underline-offset: 4px;
	}
</style>
