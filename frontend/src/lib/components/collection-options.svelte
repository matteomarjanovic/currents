<script lang="ts">
	import { preview } from './collection-preview.svelte';
	import type { CollectionView } from '$lib/types';
	import { collectionMatch, highlighted } from './collection-match.svelte';
	import * as Command from '$lib/components/ui/command';
	import { favouriteCollections } from '$lib/stores/favourites.svelte';
	import Check from '@lucide/svelte/icons/check';
	import Minus from '@lucide/svelte/icons/minus';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import User from '@lucide/svelte/icons/user';
	import {
		orderCollectionSelectorEntries,
		orderCollectionSelectorSections
	} from '$lib/collection-selector-order';

	let {
		items,
		searchText,
		drillParent,
		openParent,
		toggleCollection,
		showRowCheck,
		feedPicker = true,
		useFavourites = false,
		lastUsed = '',
		initialSelection
	}: {
		items: CollectionView[];
		searchText: string;
		drillParent: CollectionView | null;
		openParent: (parent: CollectionView) => void;
		toggleCollection: (uri: string, sections?: CollectionView[]) => void;
		showRowCheck: (uri: string) => boolean;
		feedPicker?: boolean;
		useFavourites?: boolean;
		lastUsed?: string;
		initialSelection?: ReadonlySet<string>;
	} = $props();

	const UNSORTED_URI = '';
	let childrenByParent = $derived.by(() => {
		const m = new Map<string, CollectionView[]>();
		for (const c of items) {
			if (c.parentUri) {
				const arr = m.get(c.parentUri) ?? [];
				arr.push(c);
				m.set(c.parentUri, arr);
			}
		}
		return m;
	});
	let roots = $derived(
		useFavourites
			? items.filter((c) => !c.parentUri)
			: orderCollectionSelectorEntries(items, lastUsed)
	);
	// Keep the initial library selection at the top without moving rows on each click.
	let topLevelEntries = $derived.by(() => {
		if (!initialSelection?.size) return roots;
		const first = new Set(
			items.filter((c) => initialSelection?.has(c.uri)).map((c) => c.parentUri || c.uri)
		);
		return [...roots].sort((a, b) => Number(first.has(b.uri)) - Number(first.has(a.uri)));
	});
	let drillSections = $derived(
		drillParent ? orderCollectionSelectorSections(items, drillParent.uri, lastUsed) : []
	);

	let match = $derived(collectionMatch(searchText));
	let visibleSections = $derived(match ? drillSections.filter(matchesSearch) : drillSections);
	function feedAuthor(col: CollectionView) {
		return useFavourites ? col.author?.displayName || col.author?.handle || '' : '';
	}
	function matchesSearch(col: CollectionView) {
		return !match || match.test(col.name) || match.test(feedAuthor(col));
	}

	function sectionCount(uri: string): number {
		return childrenByParent.get(uri)?.length ?? 0;
	}

	function sectionSubtitle(section: CollectionView): string {
		const parent = items.find((collection) => collection.uri === section.parentUri);
		return parent ? `Section in ${parent.name}` : 'Section';
	}

	function showTreeCheck(root: CollectionView) {
		return (
			showRowCheck(root.uri) || childrenByParent.get(root.uri)?.some((c) => showRowCheck(c.uri))
		);
	}
</script>

<!-- A collection with sections: clicking it drills into its sections. -->
{#snippet navRow(root: CollectionView)}
	{@const n = sectionCount(root.uri)}
	{@const prefix = feedPicker ? feedAuthor(root) : 'Public'}
	<button
		class="flex w-full items-center gap-2.5 rounded-2xl p-1.5 text-sm hover:bg-foreground/10"
		onkeydown={(event) => {
			if (event.key === 'Enter') event.stopPropagation();
		}}
		onclick={() => openParent(root)}
	>
		{@render preview(root)}
		<span class="flex flex-1 flex-col items-start truncate">
			<span class="truncate">{root.name}</span>
			<span class="text-xs text-muted-foreground">
				{prefix ? prefix + ' • ' : ''}{n}
				{n === 1 ? 'section' : 'sections'}
			</span>
		</span>
		{#if showTreeCheck(root)}
			<Check class="size-4 shrink-0 text-muted-foreground" />
		{/if}
		<ChevronRight class="size-4 shrink-0 text-muted-foreground" />
	</button>
{/snippet}

{#snippet sectionsHeading()}
	<span
		class="block px-2 pt-3 pb-1 text-[0.6875rem] font-semibold tracking-wider text-muted-foreground uppercase"
		>Sections</span
	>
{/snippet}

{#snippet collectionOption(col: CollectionView, detail = '', count = 0)}
	{@const whole = initialSelection && drillParent?.uri === col.uri}
	{@const checked = count
		? showTreeCheck(col)
		: showRowCheck(col.uri) && (!whole || drillSections.every((s) => showRowCheck(s.uri)))}
	{@const partial = whole && !checked && showTreeCheck(col)}
	<Command.Item
		value={col.uri}
		aria-label={[col.name, detail].filter(Boolean).join(' ')}
		data-checked={checked}
		aria-checked={partial ? 'mixed' : initialSelection && !count ? checked : undefined}
		class="gap-2.5 rounded-2xl p-1.5 hover:bg-foreground/10 data-selected:bg-foreground/10"
		onSelect={() =>
			count ? openParent(col) : toggleCollection(col.uri, whole ? drillSections : undefined)}
	>
		{@render preview(col)}
		<span class="flex min-w-0 flex-1 flex-col">
			<span class="truncate">{@render highlighted(col.name, match)}</span>
			{#if detail}<span class="truncate text-xs text-muted-foreground">{detail}</span>{/if}
		</span>
		{#if initialSelection}
			{#if count}
				{#if checked}<Check class="size-4 text-muted-foreground" />{/if}
			{:else}
				<span
					class="mr-1 flex size-4 shrink-0 items-center justify-center rounded-[4px] border {checked ||
					partial
						? 'border-primary bg-primary text-primary-foreground'
						: 'border-input'}"
				>
					{#if partial}<Minus class="size-3.5" />{:else if checked}<Check class="size-3.5" />{/if}
				</span>
			{/if}
		{/if}
		{#if count}<ChevronRight class="order-last size-4 text-muted-foreground" />{/if}
	</Command.Item>
{/snippet}

{#if drillParent}
	{#if matchesSearch(drillParent) && (!useFavourites || favouriteCollections.items.some((c) => c.uri === drillParent?.uri))}
		{@render collectionOption(
			drillParent,
			feedPicker ? 'Whole collection' : 'Whole collection · Public'
		)}
	{/if}
	{#if visibleSections.length}
		{@render sectionsHeading()}
		{#each visibleSections as section (section.uri)}
			{@render collectionOption(section, feedPicker ? '' : 'Public')}
		{/each}
	{/if}
{:else}
	{#if !feedPicker && !match}
		<Command.Item
			value="profile"
			data-checked={showRowCheck(UNSORTED_URI)}
			class="gap-2.5 rounded-2xl p-1.5 hover:bg-foreground/10 data-selected:bg-foreground/10"
			onSelect={() => toggleCollection(UNSORTED_URI)}
		>
			<span
				class="flex size-9 shrink-0 items-center justify-center rounded-collection-preview bg-muted"
			>
				<User class="size-4 text-muted-foreground" />
			</span>
			<span class="flex flex-1 flex-col items-start truncate">
				<span class="truncate">Profile</span>
				<span class="text-xs text-muted-foreground">Save without a collection</span>
			</span>
		</Command.Item>
	{/if}
	{#each topLevelEntries as col (col.uri)}
		{@const count = sectionCount(col.uri)}
		{@const children = match ? childrenByParent.get(col.uri)?.filter(matchesSearch) : null}
		{#if col.parentUri}
			{#if !match}
				{@render collectionOption(col, sectionSubtitle(col))}
			{/if}
		{:else if matchesSearch(col)}
			{@const detail = count ? `${count} ${count === 1 ? 'section' : 'sections'}` : ''}
			{@render collectionOption(
				col,
				[feedPicker ? feedAuthor(col) : 'Public', detail].filter(Boolean).join(' • '),
				count
			)}
		{:else if children?.length}
			<!-- Keep Enter on the first actual match when the parent is just context. -->
			{@render navRow(col)}
		{/if}
		{#if children?.length}
			<div role="group" aria-label={col.name} class="ml-10">
				{#each children as section (section.uri)}
					<div class="collection-branch">
						{@render collectionOption(section, feedPicker ? '' : 'Public')}
					</div>
				{/each}
			</div>
		{/if}
	{/each}
{/if}
