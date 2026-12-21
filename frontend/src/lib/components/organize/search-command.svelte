<script lang="ts">
	import { untrack } from 'svelte';
	import SearchPanel, { type SearchOrigin } from '../search-panel.svelte';
	import { page } from '$app/state';
	import { SvelteSet } from 'svelte/reactivity';
	import * as Command from '$lib/components/ui/command';
	import type { CollectionView } from '$lib/types';
	import CollectionOptions from '../collection-options.svelte';
	import ChevronLeft from '@lucide/svelte/icons/chevron-left';
	import ListFilter from '@lucide/svelte/icons/list-filter';
	import CornerDownLeft from '@lucide/svelte/icons/corner-down-left';
	import FolderSearchIcon from '@lucide/svelte/icons/folder-search';

	let {
		open = $bindable(false),
		origin,
		collections,
		favourites,
		initial = [],
		initialText = '',
		canSearch,
		onSearch,
		onColorSearch
	}: {
		open?: boolean;
		origin?: SearchOrigin;
		collections: CollectionView[];
		favourites: CollectionView[];
		initial?: string[];
		// The active text query, so reopening during a hybrid search restores it.
		initialText?: string;
		// Supporter gate: resolves whether searching is allowed; the caller shows
		// its upgrade dialog on a false, so a rejection just closes the command.
		canSearch?: () => Promise<boolean>;
		onSearch: (query: string, collections: string[]) => void;
		// Color search (optionally with text = hybrid). Scoped via the header chip
		// afterwards, so it doesn't carry the command's collection selection.
		onColorSearch?: (hex: string, text?: string) => void;
	} = $props();

	let query = $state('');
	let searchText = $state('');
	let drillParent = $state<CollectionView | null>(null);
	let results = $state<HTMLDivElement>();
	let rootSearch = '';
	let rootScroll = 0;
	let inFavourites = $derived(drillParent && favourites.some((c) => c.uri === drillParent?.uri));

	function openParent(parent: CollectionView | null) {
		const list = results!;
		if (parent) {
			rootSearch = searchText;
			rootScroll = list.scrollTop;
		}
		drillParent = parent;
		searchText = parent ? '' : rootSearch;
		requestAnimationFrame(() => (list.scrollTop = parent ? 0 : rootScroll));
	}

	let colorMode = $state(false);
	let color = $state('#e63946');

	// Collection URIs the search is narrowed to (empty = whole library).
	let selected = new SvelteSet<string>();
	// Collections pinned to the top of the list: a snapshot of the selection taken each
	// time the dialog opens, frozen for that session. Selecting/deselecting while open
	// doesn't reorder; reopening recomputes it, so a since-deselected collection drops
	// back to its normal place.
	let pinned = new SvelteSet<string>();

	let scopeLabel = $derived(
		selected.size > 0 ? ` in ${selected.size} collection${selected.size > 1 ? 's' : ''}` : ''
	);

	// The selection persists across opens (so a prior search's collections stay pinned on
	// reopen); only reseed from the current view collection when it actually changes
	// (navigating collections), not on every open.
	let prevOpen = false;
	let prevInitialKey = '';
	$effect(() => {
		const isOpen = open;
		untrack(() => {
			if (isOpen && !prevOpen) {
				// Opening while a color search is active starts in color mode on that
				// color (with any hybrid text restored), so the picker reopens to adjust it.
				const activeColor = page.url.searchParams.get('color');
				colorMode = !!activeColor;
				if (activeColor) color = '#' + activeColor;
				query = initialText;
				searchText = '';
				drillParent = null;
				gateChecked = false;
				const key = initial.join(' ');
				if (key !== prevInitialKey) {
					selected.clear();
					for (const uri of initial) selected.add(uri);
					prevInitialKey = key;
				}
				pinned.clear();
				for (const uri of selected) pinned.add(uri);
			}
			prevOpen = isOpen;
		});
	});

	// Run the supporter gate once per open, on the first typed character; when
	// rejected, close the command (the caller's upgrade dialog takes over).
	let gateChecked = false;
	$effect(() => {
		if (!open || !canSearch || !query.trim()) return;
		untrack(() => {
			if (gateChecked) return;
			gateChecked = true;
			void canSearch().then((ok) => {
				if (!ok) open = false;
			});
		});
	});

	// Library search accepts exact URIs, so include each section in a whole collection.
	function toggleCollection(uri: string, sections: CollectionView[] = []) {
		const targets = [uri, ...sections.map((s) => s.uri)];
		const remove = targets.every((target) => selected.has(target));
		for (const target of targets) {
			if (remove) selected.delete(target);
			else selected.add(target);
		}
	}

	async function submit() {
		const q = query.trim();
		if (!q) return;
		// Re-check on submit: typing may have raced the async gate above.
		if (canSearch && !(await canSearch())) return;
		onSearch(q, [...selected]);
		open = false;
	}

	function submitColor() {
		onColorSearch?.(color, query.trim() || undefined);
		open = false;
	}
</script>

<SearchPanel
	bind:open
	bind:query
	bind:color
	bind:colorMode
	{origin}
	{submitColor}
	submitText={submit}
	title="Search your library"
	description="Search your saved images by text or color, optionally narrowed to specific collections."
	placeholder="Search your images…"
>
	<div class="mt-1.5 flex max-h-[min(70dvh,38rem)] flex-col">
		{#if query.trim()}
			<button
				type="button"
				class="flex h-10 shrink-0 items-center gap-2.5 rounded-2xl bg-foreground/5 px-3 text-left hover:bg-foreground/10"
				onclick={submit}
			>
				<FolderSearchIcon class="size-4" />
				<span class="min-w-0 flex-1 truncate">Search for “{query.trim()}”{scopeLabel}</span>
				<CornerDownLeft class="size-4 text-muted-foreground" />
			</button>
		{/if}
		<div
			class="flex shrink-0 items-center justify-between gap-2 py-1.5 pr-1 pl-2 text-xs text-muted-foreground"
		>
			{#if drillParent}
				<button
					type="button"
					class="flex min-w-0 items-center gap-1 font-medium hover:text-foreground"
					aria-label="All collections"
					onclick={() => openParent(null)}
				>
					<ChevronLeft class="size-4 shrink-0" /><span class="truncate">{drillParent.name}</span>
				</button>
			{:else}
				<span class="font-medium">Filter by collection</span>
			{/if}
			<label
				class="flex h-8 w-40 max-w-[48%] shrink-0 items-center gap-1.5 rounded-full bg-foreground/5 px-2.5 ring-1 ring-foreground/10 ring-inset focus-within:ring-ring"
			>
				<ListFilter class="size-3.5 shrink-0" />
				<input
					type="search"
					aria-label="Filter collections"
					placeholder={drillParent ? 'Sections…' : 'Filter…'}
					bind:value={searchText}
					oninput={() => {
						if (results) results.scrollTop = 0;
					}}
					onkeydown={(event) => {
						if (['Home', 'End'].includes(event.key)) event.stopPropagation();
					}}
					autocapitalize="off"
					spellcheck={false}
					class="min-w-0 flex-1 bg-transparent text-base text-foreground outline-none placeholder:text-muted-foreground md:text-xs"
				/>
			</label>
		</div>
		<div
			bind:this={results}
			class="scrollbar-hide min-h-0 overflow-y-auto overscroll-contain pb-1.5"
		>
			<Command.List class="max-h-none overflow-visible">
				<Command.Empty>No collections found.</Command.Empty>
				{#if !inFavourites}
					{@render options(collections, false)}
				{/if}
				{#if favourites.length && (!drillParent || inFavourites)}
					<div class="hidden has-[[role=option]]:block">
						{#if !drillParent}<p class="px-2 py-2 text-xs font-medium text-muted-foreground">
								Favourites from others
							</p>{/if}
						{@render options(favourites, true)}
					</div>
				{/if}
			</Command.List>
		</div>
	</div>
</SearchPanel>

{#snippet options(items: CollectionView[], useFavourites: boolean)}
	<CollectionOptions
		{items}
		{useFavourites}
		{drillParent}
		{searchText}
		{openParent}
		{toggleCollection}
		initialSelection={pinned}
		showRowCheck={(uri) => selected.has(uri)}
	/>
{/snippet}
