<script lang="ts">
	import { organizeCollectionPath } from '$lib/organize-path';
	import { recordUri, recordKey } from '$lib/record-path';
	import { tick, untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { apiFetch } from '$lib/api';
	import { onBackButton } from '$lib/back-button';
	import { page } from '$app/state';
	import { SvelteSet } from 'svelte/reactivity';
	import * as Sidebar from '$lib/components/ui/sidebar';
	import * as Breadcrumb from '$lib/components/ui/breadcrumb';
	import * as Popover from '$lib/components/ui/popover';
	import * as Command from '$lib/components/ui/command';
	import * as DropdownMenu from '$lib/components/ui/dropdown-menu';
	import { Separator } from '$lib/components/ui/separator';
	import { Button } from '$lib/components/ui/button';
	import TopBar from '$lib/components/top-bar.svelte';
	import { auth } from '$lib/stores/auth.svelte';
	import OrganizeSidebarLeft from '$lib/components/organize/sidebar-left.svelte';
	import OrganizeCanvas from '$lib/components/organize/canvas.svelte';
	import OrganizeSidebarRight from '$lib/components/organize/sidebar-right.svelte';
	import OrganizeSearchCommand from '$lib/components/organize/search-command.svelte';
	import ImageFocusDialog from '$lib/components/image-focus-dialog.svelte';
	import BulkActionBar from '$lib/components/organize/bulk-action-bar.svelte';
	import type { BulkApi } from '$lib/organize-bulk';
	import CollectionFilterItems from '$lib/components/organize/collection-filter-items.svelte';
	import CollectionActions from '$lib/components/collection-actions.svelte';
	import SearchLensIcon from '$lib/components/search-lens-icon.svelte';
	import {
		measureSearch,
		searchPill,
		type SearchOrigin
	} from '$lib/components/search-panel.svelte';
	import { collections } from '$lib/stores/collections.svelte';
	import { favouriteCollections } from '$lib/stores/favourites.svelte';
	import { preferences, preferencesLoaded } from '$lib/stores/preferences.svelte';
	import { requireSupporter, requireColorSearch } from '$lib/stores/supporter.svelte';
	import { getImageContent, type SaveView } from '$lib/types';
	import { bunnyImageUrl } from '$lib/image-url';
	import { IsMobile } from '$lib/hooks/is-mobile.svelte';
	import SearchIcon from '@lucide/svelte/icons/search';
	import Sparkles from '@lucide/svelte/icons/sparkles';
	import ListFilter from '@lucide/svelte/icons/list-filter';
	import Library from '@lucide/svelte/icons/library';
	import Folder from '@lucide/svelte/icons/folder';
	import ListChecks from '@lucide/svelte/icons/list-checks';
	import X from '@lucide/svelte/icons/x';

	let source = $derived(page.params.source ?? '');
	let selectedUri = $derived(
		source.startsWith('collection/')
			? recordUri(source.slice('collection/'.length), 'collection', auth.user!.did)
			: (page.url.searchParams.get('c') ?? '')
	);
	let unsorted = $derived(
		!selectedUri && (source === 'unsorted' || page.url.searchParams.get('unsorted') === '1')
	);
	let similarUri = $derived(
		recordUri(page.url.searchParams.get('sim') ?? '', 'save', auth.user!.did)
	);

	// Keep bookmarked query links and the native share handoff working without
	// inserting a second history entry for the same view.
	$effect(() => {
		if (source || !(page.url.searchParams.has('c') || page.url.searchParams.has('unsorted')))
			return;
		const url = new URL(page.url.href);
		url.pathname = sourceHref();
		url.searchParams.delete('c');
		url.searchParams.delete('unsorted');
		void goto(url, { replace: true, reset: false });
	});

	// Text (ephemeral `searchQuery`) and color (URL `?color=`, below) can combine
	// into a hybrid search: the color filters, the text orders. They share one
	// live-editable collection `scope`. Find-similar (`?sim=`) is exclusive with
	// both. Navigating to a collection clears the text query and scope; the
	// URL-driven ?color / ?sim clear themselves on navigation.
	let searchOpen = $state(false);
	let searchTrigger = $state<HTMLElement | null>(null);
	let searchOrigin = $state<SearchOrigin>();
	function openLibrarySearch() {
		searchOrigin = measureSearch(searchTrigger);
		searchOpen = true;
	}
	let searchQuery = $state<string | null>(null);
	let scope = new SvelteSet<string>();
	let search = $derived(searchQuery ? { query: searchQuery, collections: [...scope] } : null);
	$effect(() => {
		void selectedUri;
		void unsorted;
		untrack(() => {
			searchQuery = null;
			scope.clear();
		});
	});
	function toggleScope(uri: string) {
		if (scope.has(uri)) scope.delete(uri);
		else scope.add(uri);
	}
	let scopeLabel = $derived(
		scope.size === 0 ? 'Whole library' : `${scope.size} collection${scope.size === 1 ? '' : 's'}`
	);

	// The source save (for the chip thumbnail) and the collection scope for find-similar,
	// both ephemeral; the scope resets whenever the source changes.
	let similarSource = $state<SaveView | null>(null);
	let similarScope = new SvelteSet<string>();
	let prevSimUri = '';
	$effect(() => {
		void similarUri;
		untrack(() => {
			if (similarUri !== prevSimUri) {
				similarScope.clear();
				prevSimUri = similarUri;
			}
		});
	});
	let similarImage = $derived(
		similarSource && similarSource.uri === similarUri ? getImageContent(similarSource) : null
	);

	// A hard load into a `?sim=` URL has no stashed source save, which would leave
	// the header chip without its thumbnail (and nothing to reopen details from) —
	// refetch it by uri.
	$effect(() => {
		const uri = similarUri;
		if (!uri || similarSource?.uri === uri) return;
		let stale = false;
		(async () => {
			try {
				const res = await apiFetch(
					`/xrpc/is.currents.feed.getSaves?uris=${encodeURIComponent(uri)}`
				);
				if (!res.ok) return;
				const save = ((await res.json()).saves ?? [])[0] as SaveView | undefined;
				if (save && !stale) similarSource = save;
			} catch {
				// the thumbnail simply stays hidden
			}
		})();
		return () => {
			stale = true;
		};
	});
	let similar = $derived(similarUri ? { uri: similarUri, collections: [...similarScope] } : null);

	function toggleSimScope(uri: string) {
		if (similarScope.has(uri)) similarScope.delete(uri);
		else similarScope.add(uri);
	}

	// Color search lives in the URL (`?color=<hex>`, no leading #) for its own
	// history entry. It shares `scope` and combines with `searchQuery` into a
	// hybrid search.
	let colorParam = $derived(page.url.searchParams.get('color') ?? '');
	let colorSearch = $derived(
		colorParam ? { hex: '#' + colorParam, collections: [...scope] } : null
	);
	// Resolve against own + favourited collections (a selection can be either).
	let known = $derived([...collections.items, ...favouriteCollections.tree]);
	let selected = $derived(known.find((c) => c.uri === selectedUri) ?? null);
	let parent = $derived(
		selected?.parentUri ? (known.find((c) => c.uri === selected!.parentUri) ?? null) : null
	);
	// The actions menu edits records on the viewer's own PDS, so it's offered only
	// for own collections — `collections` holds exactly those (favourites don't).
	let ownSelected = $derived(collections.items.find((c) => c.uri === selectedUri) ?? null);

	function sourceHref() {
		return unsorted ? '/organize/unsorted' : organizeCollectionPath(selectedUri);
	}

	// Library search and find-similar are supporter-tier features (enforced
	// server-side too); requireSupporter opens the shared paywall for
	// non-supporters. Color search runs through requireColorSearch instead —
	// same paywall, but only once the free trial colors are used up. The
	// paywall itself is mounted once in the root layout.
	async function findSimilar(s: SaveView) {
		if (!(await requireSupporter('similar_library', () => void findSimilar(s)))) return;
		searchQuery = null;
		scope.clear();
		similarSource = s;
		// On mobile the detail panel is a full-screen overlay that would cover the
		// results, so close it; the header chip's thumbnail reopens it on demand.
		if (isMobile.current) selection = null;
		goto(`${sourceHref()}?sim=${recordKey(s.uri, auth.user!.did)}`);
	}

	// Color search in the library, optionally with a text query (hybrid: the color
	// filters, the text orders). Navigates to a `?color=` URL (dropping any
	// find-similar); the ephemeral text query survives the same-collection nav.
	async function searchColorInLibrary(hex: string, text?: string) {
		if (!(await requireColorSearch(() => void searchColorInLibrary(hex, text)))) return;
		searchQuery = text?.trim() ? text.trim() : null;
		scope.clear();
		if (isMobile.current) selection = null;
		goto(`${sourceHref()}?color=${hex.replace('#', '').toLowerCase()}`);
	}
	async function onColorSearch(hex: string, where: 'explore' | 'library') {
		if (where === 'library') return searchColorInLibrary(hex);
		const q = hex.replace('#', '').toLowerCase();
		const go = () =>
			goto(resolve('/(with-navbar)/search/[type]/[query]', { type: 'color', query: q }));
		if (await requireColorSearch(go)) go();
	}

	// ⌘K / Ctrl+K opens the library search from anywhere in organize mode.
	function onWindowKeydown(e: KeyboardEvent) {
		if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
			e.preventDefault();
			openLibrarySearch();
		}
	}
	const isMac =
		typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform ?? '');

	// The image detail panel opens on tile click. The selection is scoped to the
	// collection it was made in, so switching collections closes the panel for free
	// (selectedSave derives to null once the collection no longer matches).
	let sourceKey = $derived(unsorted ? 'unsorted' : selectedUri);
	let selection = $state<{ source: string; save: SaveView; sequence?: SaveView[] } | null>(null);
	let rightSidebarWidth = $state(352);
	let rightSidebarResizing = $state(false);
	let selectedSave = $derived(selection && selection.source === sourceKey ? selection.save : null);
	type FocusPointer = { id: number; x: number; y: number };
	let focusSave = $state<SaveView | null>(null);
	let focusOpen = $state(false);
	let focusDialog: { continuePinch: (pointers: FocusPointer[]) => void } | undefined = $state();
	let focusImage = $derived(focusSave ? getImageContent(focusSave) : null);

	function openFullScreen(save: SaveView) {
		if (!getImageContent(save)) return;
		focusSave = save;
		focusOpen = true;
	}

	async function continueFullScreenPinch(save: SaveView, pointers: FocusPointer[]) {
		focusSave = save;
		await tick();
		focusDialog?.continuePinch(pointers);
	}
	// The panel's X closes it, and so should Android's back button — otherwise back
	// leaves organize mode with the (full-screen, on mobile) panel still open.
	$effect(() => {
		if (!selectedSave) return;
		return onBackButton(() => (selection = null));
	});
	const isMobile = new IsMobile();
	let sidebarOpen = $state(true);
	$effect(() => {
		if (preferencesLoaded.value) sidebarOpen = !preferences.organizeSidebarAutoClose;
	});

	// ── Multi-select ──────────────────────────────────────────────────────────
	// A single selection shared by the header toggle and the canvas. It's scoped to
	// the current feed, so any navigation (collection / search / color / similar)
	// exits the mode and drops the selection.
	let selectMode = $state(false);
	let bulkSelected = new SvelteSet<string>();
	// Handed up by the canvas (which owns the feed the selection is derived from) so
	// the bar can render as a sibling of the rounded panel instead of inside it.
	let bulk = $state<BulkApi | null>(null);
	function toggleSelectMode() {
		if (selectMode) {
			bulkSelected.clear();
			selectMode = false;
		} else {
			selectMode = true;
		}
	}
	// Treat bulk selection like every other mobile overlay: Android Back exits it
	// before falling through to the browser history.
	$effect(() => {
		if (!selectMode) return;
		return onBackButton(toggleSelectMode);
	});
	$effect(() => {
		void selectedUri;
		void unsorted;
		void similarUri;
		void colorParam;
		void searchQuery;
		untrack(() => {
			selectMode = false;
			bulkSelected.clear();
		});
	});
	// True everywhere except a favourited (someone else's) collection — search/color/
	// similar always run over the viewer's own library. Gates label/attribution.
	let ownContext = $derived(
		!!(searchQuery || colorParam || similarUri) || !selectedUri || !!ownSelected
	);
</script>

<svelte:head>
	<title>
		{selected
			? selected.name + ' · Organize · Currents'
			: unsorted
				? 'Unsorted · Organize · Currents'
				: 'Organize · Currents'}
	</title>
</svelte:head>

<svelte:window onkeydown={onWindowKeydown} />

<!-- The shared collection-scope filter used by the text, color, and hybrid chips
     (find-similar keeps its own, on similarScope). -->
{#snippet scopeFilter()}
	<Popover.Root>
		<Popover.Trigger>
			{#snippet child({ props })}
				<Button
					{...props}
					variant="ghost"
					size="icon-sm"
					class="relative"
					aria-label="Filter by collection"
				>
					<ListFilter />
					{#if scope.size > 0}
						<span
							class="absolute -top-0.5 -right-0.5 flex size-3.5 items-center justify-center rounded-full bg-primary text-[10px] leading-none font-semibold text-primary-foreground"
						>
							{scope.size}
						</span>
					{/if}
				</Button>
			{/snippet}
		</Popover.Trigger>
		<Popover.Content align="start" class="w-64 p-0">
			<Command.Root shouldFilter={false} class="bg-transparent">
				<Command.List>
					<CollectionFilterItems
						collections={collections.items}
						favourites={favouriteCollections.items}
						selected={scope}
						onToggle={toggleScope}
					/>
				</Command.List>
			</Command.Root>
		</Popover.Content>
	</Popover.Root>
{/snippet}

<!-- Bound the shell to the viewport (the wrapper is min-h-svh by default) so the
     central canvas and right panel scroll internally instead of the whole page.
     Use dvh, not svh: with internal scrolling the mobile URL bar stays retracted,
     so an svh shell falls short of the visible viewport and leaks a strip of body
     background at the bottom. dvh tracks the live viewport (and can't jitter here,
     since the page itself never scrolls). -->
<Sidebar.Provider
	bind:open={sidebarOpen}
	class="organize-shell h-dvh overflow-hidden"
	style="--sidebar: color-mix(in srgb, var(--background) 60%, var(--muted) 40%); {selectedSave
		? '--sidebar-width: clamp(12rem, 100vw - 36rem, 16rem);'
		: ''}"
>
	<OrganizeSidebarLeft {selectedUri} {unsorted} />
	<!-- The inset must stay a direct sibling of the sidebar: its gutter margins come
	     from `peer-data-[variant=inset]` classes, and Tailwind's peer-* is a sibling
	     combinator, so wrapping it would silently drop them. So the inset keeps the
	     margins but hands its panel look (rounding/background/border) to the inner
	     div below, leaving it free to act as the column that the panel and the bulk
	     bar stack inside. -->
	<Sidebar.Inset
		class="overflow-hidden bg-transparent {selectedSave
			? 'md:mr-1!'
			: 'md:mr-2!'} md:peer-data-[variant=inset]:rounded-none md:peer-data-[variant=inset]:shadow-none"
	>
		<!-- The rounded panel. flex-1, so when the bar slides in below it the panel
		     shrinks to make room — the same reflow the sidebars cause horizontally.
		     Rounding/border are md-only: below that the inset has no gutter and the
		     view is edge-to-edge, where rounded corners would just expose the page
		     background behind them. -->
		<div
			class="@container/panel flex min-h-0 flex-1 flex-col overflow-hidden bg-background md:rounded-[calc(1.25rem+--spacing(2))] md:ring-1 md:ring-border/50 md:ring-inset"
		>
			<header
				data-organize-header
				class="flex h-[calc(3.5rem+env(safe-area-inset-top))] shrink-0 items-center gap-2 px-4 pt-[env(safe-area-inset-top)] shadow-[inset_0_-1px_var(--border)] md:pr-2 {selectedSave
					? ''
					: 'md:[scrollbar-gutter:stable] md:overflow-hidden'} md:@max-[27rem]/panel:grid md:@max-[27rem]/panel:h-auto md:@max-[27rem]/panel:grid-cols-[auto_auto_minmax(0,1fr)] md:@max-[27rem]/panel:gap-y-1 md:@max-[27rem]/panel:py-2"
			>
				<Sidebar.Trigger class="-ml-1" />
				<Separator orientation="vertical" class="mr-1 data-[orientation=vertical]:h-4" />
				{#if search && colorSearch}
					<!-- Hybrid: the color filters, the text orders. The chip shows the color
				     (click to adjust it), the text, the shared scope filter, and a clear-all. -->
					<div class="flex min-w-0 items-center gap-2 text-sm font-medium">
						<button
							type="button"
							onclick={openLibrarySearch}
							class="size-4 shrink-0 rounded-full border transition-transform hover:scale-110"
							style="background-color: {colorSearch.hex}"
							aria-label="Change color"
							title="Change color"
						></button>
						<span class="min-w-0 truncate">“{search.query}”</span>
						{@render scopeFilter()}
						<button
							type="button"
							onclick={() => {
								searchQuery = null;
								goto(sourceHref());
							}}
							class="rounded p-1 text-muted-foreground hover:bg-muted"
							aria-label="Clear search"
						>
							<X class="size-3.5" />
						</button>
					</div>
				{:else if search}
					<div class="flex min-w-0 items-center gap-2 text-sm font-medium">
						<SearchIcon class="size-4 shrink-0 text-muted-foreground" />
						<span class="hidden truncate @min-[42rem]:inline">Search results</span>
						<span class="truncate @min-[42rem]:hidden">{search.query}</span>
						<span class="shrink-0 text-muted-foreground @max-[26rem]:hidden">·</span>
						<span class="shrink-0 text-muted-foreground @max-[26rem]:hidden">{scopeLabel}</span>
						<Popover.Root>
							<Popover.Trigger>
								{#snippet child({ props })}
									<Button
										{...props}
										variant="ghost"
										size="icon-sm"
										aria-label="Filter by collection"
									>
										<ListFilter />
									</Button>
								{/snippet}
							</Popover.Trigger>
							<Popover.Content align="start" class="w-64 p-0">
								<Command.Root shouldFilter={false} class="bg-transparent">
									<Command.List>
										<CollectionFilterItems
											collections={collections.items}
											favourites={favouriteCollections.items}
											selected={scope}
											onToggle={toggleScope}
										/>
									</Command.List>
								</Command.Root>
							</Popover.Content>
						</Popover.Root>
						<button
							type="button"
							onclick={() => (searchQuery = null)}
							class="rounded p-1 text-muted-foreground hover:bg-muted"
							aria-label="Clear search"
						>
							<X class="size-3.5" />
						</button>
					</div>
				{:else if similarUri}
					<!-- Find-similar overlays the grid with visually similar images; this chip
				     (in place of the breadcrumb) shows the source, a collection filter, and
				     a clear button that navigates back to the underlying view. -->
					<div class="flex min-w-0 items-center gap-2 text-sm font-medium">
						<Sparkles class="size-4 shrink-0 text-muted-foreground" />
						{#if similarImage && similarSource}
							{@const source = similarSource}
							<button
								type="button"
								class="shrink-0 rounded transition-opacity hover:opacity-75"
								onclick={() => (selection = { source: sourceKey, save: source })}
								aria-label="Show image details"
							>
								<img
									src={bunnyImageUrl(similarImage.imageUrl, {
										aspectRatio: '1:1',
										width: 64,
										quality: 75
									})}
									alt=""
									class="size-6 rounded object-cover"
								/>
							</button>
						{/if}
						<span class="truncate">Similar images</span>
						<Popover.Root>
							<Popover.Trigger>
								{#snippet child({ props })}
									<Button
										{...props}
										variant="ghost"
										size="icon-sm"
										class="relative"
										aria-label="Filter by collection"
									>
										<ListFilter />
										{#if similarScope.size > 0}
											<span
												class="absolute -top-0.5 -right-0.5 flex size-3.5 items-center justify-center rounded-full bg-primary text-[10px] leading-none font-semibold text-primary-foreground"
											>
												{similarScope.size}
											</span>
										{/if}
									</Button>
								{/snippet}
							</Popover.Trigger>
							<Popover.Content align="start" class="w-64 p-0">
								<Command.Root shouldFilter={false} class="bg-transparent">
									<Command.List>
										<CollectionFilterItems
											collections={collections.items}
											favourites={favouriteCollections.items}
											selected={similarScope}
											onToggle={toggleSimScope}
										/>
									</Command.List>
								</Command.Root>
							</Popover.Content>
						</Popover.Root>
						<button
							type="button"
							onclick={() => goto(sourceHref())}
							class="rounded p-1 text-muted-foreground hover:bg-muted"
							aria-label="Clear find similar"
						>
							<X class="size-3.5" />
						</button>
					</div>
				{:else if colorSearch}
					<!-- Color search overlays the grid with library images matching a color;
				     this chip shows the color (click to adjust it), a collection filter,
				     and a clear button. -->
					<div class="flex min-w-0 items-center gap-2 text-sm font-medium">
						<button
							type="button"
							onclick={openLibrarySearch}
							class="size-4 shrink-0 rounded-full border transition-transform hover:scale-110"
							style="background-color: {colorSearch.hex}"
							aria-label="Change color"
							title="Change color"
						></button>
						<span class="truncate">Color search</span>
						<Popover.Root>
							<Popover.Trigger>
								{#snippet child({ props })}
									<Button
										{...props}
										variant="ghost"
										size="icon-sm"
										class="relative"
										aria-label="Filter by collection"
									>
										<ListFilter />
										{#if scope.size > 0}
											<span
												class="absolute -top-0.5 -right-0.5 flex size-3.5 items-center justify-center rounded-full bg-primary text-[10px] leading-none font-semibold text-primary-foreground"
											>
												{scope.size}
											</span>
										{/if}
									</Button>
								{/snippet}
							</Popover.Trigger>
							<Popover.Content align="start" class="w-64 p-0">
								<Command.Root shouldFilter={false} class="bg-transparent">
									<Command.List>
										<CollectionFilterItems
											collections={collections.items}
											favourites={favouriteCollections.items}
											selected={scope}
											onToggle={toggleScope}
										/>
									</Command.List>
								</Command.Root>
							</Popover.Content>
						</Popover.Root>
						<button
							type="button"
							onclick={() => goto(sourceHref())}
							class="rounded p-1 text-muted-foreground hover:bg-muted"
							aria-label="Clear color search"
						>
							<X class="size-3.5" />
						</button>
					</div>
				{:else}
					<div class="flex min-w-0 items-center gap-0.5">
						<!-- flex-nowrap + a truncating page: a long collection name must eat its
					     own width rather than wrap the trail onto a second line or push the
					     actions menu off-screen. -->
						<Breadcrumb.Root class="min-w-0">
							<Breadcrumb.List class="flex-nowrap whitespace-nowrap">
								{#if unsorted}
									<Breadcrumb.Item>
										<Breadcrumb.Link href="/organize">My library</Breadcrumb.Link>
									</Breadcrumb.Item>
									<Breadcrumb.Separator />
									<Breadcrumb.Item>
										<Breadcrumb.Page>Unsorted</Breadcrumb.Page>
									</Breadcrumb.Item>
								{:else if selected}
									<!-- Collapse ancestors when either sidebar leaves a narrow header. -->
									<Breadcrumb.Item class="@min-[39rem]:hidden">
										<DropdownMenu.Root>
											<DropdownMenu.Trigger aria-label="Go to a parent collection">
												<Breadcrumb.Ellipsis />
											</DropdownMenu.Trigger>
											<DropdownMenu.Content align="start" class="w-48">
												<DropdownMenu.Item onSelect={() => goto('/organize')}>
													<Library />
													My library
												</DropdownMenu.Item>
												{#if parent}
													{@const p = parent}
													<DropdownMenu.Item onSelect={() => goto(organizeCollectionPath(p.uri))}>
														<Folder />
														<span class="truncate">{p.name}</span>
													</DropdownMenu.Item>
												{/if}
											</DropdownMenu.Content>
										</DropdownMenu.Root>
									</Breadcrumb.Item>
									<Breadcrumb.Item class="hidden @min-[39rem]:inline-flex">
										<Breadcrumb.Link href="/organize">My library</Breadcrumb.Link>
									</Breadcrumb.Item>
									{#if parent}
										<Breadcrumb.Separator class="hidden @min-[39rem]:block" />
										<Breadcrumb.Item class="hidden @min-[39rem]:inline-flex">
											<Breadcrumb.Link href={organizeCollectionPath(parent.uri)}
												>{parent.name}</Breadcrumb.Link
											>
										</Breadcrumb.Item>
									{/if}
									<Breadcrumb.Separator />
									<Breadcrumb.Item class="min-w-0">
										<Breadcrumb.Page class="truncate">{selected.name}</Breadcrumb.Page>
									</Breadcrumb.Item>
								{:else}
									<Breadcrumb.Item>
										<Breadcrumb.Page>My library</Breadcrumb.Page>
									</Breadcrumb.Item>
								{/if}
							</Breadcrumb.List>
						</Breadcrumb.Root>
						<!-- Same actions as the sidebar's right-click menu. This is the only way
					     in on touch, so it's the one that has to be visible. Favourited
					     collections belong to someone else — no actions there. -->
						{#if ownSelected}
							<CollectionActions collection={ownSelected} onDeleted={() => goto('/organize')} />
						{/if}
					</div>
				{/if}

				<div class="col-span-full ml-auto flex shrink-0 items-center gap-1 md:gap-2">
					<!-- Multi-select toggle: enter/leave bulk-selection mode for the grid. -->
					<Button
						variant={selectMode ? 'default' : 'ghost'}
						size="sm"
						class="shrink-0"
						aria-pressed={selectMode}
						aria-label={selectMode ? 'Done selecting' : 'Select'}
						onclick={toggleSelectMode}
					>
						<ListChecks class="size-4" />
						<span class="hidden @min-[42rem]:inline">{selectMode ? 'Done' : 'Select'}</span>
					</Button>

					<div data-desktop-actions class="flex items-center gap-2">
						<Button
							bind:ref={searchTrigger}
							variant="glass"
							size="icon"
							class="rounded-full {searchPill} @max-[42rem]:size-10! @max-[42rem]:px-0!"
							aria-label="Search your library"
							aria-keyshortcuts="Meta+k Control+k"
							title="Search your library ({isMac ? '⌘' : 'Ctrl'} K)"
							onclick={openLibrarySearch}
						>
							<SearchLensIcon class="size-4 md:size-[18px]" color={colorSearch?.hex} />
							<span class="hidden min-w-0 truncate @min-[42rem]:block"
								>{search?.query || 'Search library'}</span
							>
						</Button>
						<TopBar user={auth.user} actionsOnly inlineActions />
					</div>
				</div>
			</header>

			<OrganizeCanvas
				{selectedUri}
				parentUri={selected?.parentUri}
				{unsorted}
				{search}
				{similar}
				color={colorSearch}
				bind:selectMode
				bind:bulk
				selected={bulkSelected}
				{ownContext}
				selectedSaveUri={selectedSave?.uri ?? null}
				{rightSidebarWidth}
				{rightSidebarResizing}
				onSelectSave={(s, sequence) => (selection = { source: sourceKey, save: s, sequence })}
				onOpenFullScreen={openFullScreen}
				onFindSimilar={findSimilar}
			/>
		</div>

		{#if selectMode && bulk}
			<BulkActionBar {...bulk} {ownContext} />
		{/if}
	</Sidebar.Inset>

	{#if selectedSave}
		<OrganizeSidebarRight
			initialSequence={selection?.sequence}
			bind:width={rightSidebarWidth}
			bind:resizing={rightSidebarResizing}
			save={selectedSave}
			onClose={() => (selection = null)}
			onSelectSave={(save) => {
				if (selection) selection.save = save;
			}}
			onSavesChange={(saves) => {
				if (selection) selection.save.viewer = { ...(selection.save.viewer ?? {}), saves };
			}}
			onOriginUrlChange={(url) => {
				if (selection) selection.save.originUrl = url ?? undefined;
			}}
			onOriginAtprotoRefChange={(ref) => {
				if (selection) selection.save.originAtprotoRef = ref ?? undefined;
			}}
			onOpenFullScreen={openFullScreen}
			onContinueFullScreenPinch={continueFullScreenPinch}
			onFindSimilar={findSimilar}
			{onColorSearch}
		/>
	{/if}

	<OrganizeSearchCommand
		bind:open={searchOpen}
		origin={searchOrigin}
		collections={collections.items}
		favourites={favouriteCollections.tree}
		initial={search ? search.collections : selectedUri ? [selectedUri] : []}
		initialText={searchQuery ?? ''}
		canSearch={() => requireSupporter('library_search', openLibrarySearch)}
		onSearch={(q, cols) => {
			// Text search is ephemeral; drop any find-similar or color search from the URL.
			if (similarUri || colorParam) goto(sourceHref());
			scope.clear();
			if (q) for (const c of cols) scope.add(c);
			searchQuery = q || null;
		}}
		onColorSearch={(hex, text) => searchColorInLibrary(hex, text)}
	/>
</Sidebar.Provider>

{#if focusSave && focusImage}
	<ImageFocusDialog
		bind:this={focusDialog}
		bind:open={focusOpen}
		image={focusImage}
		alt={focusImage.alt ?? focusSave.text ?? ''}
	/>
{/if}

<style>
	/* Match the details panel's cubicOut. The inset must move with the gap
	   or the canvas jumps in the opposite direction on the first frame. */
	:global(.organize-shell [data-slot='sidebar-inset']) {
		transition-property: margin-left, margin-right;
	}
	:global(.organize-shell [data-slot='sidebar-gap']),
	:global(.organize-shell [data-slot='sidebar-container']),
	:global(.organize-shell [data-slot='sidebar-inset']) {
		transition-duration: 260ms;
		transition-timing-function: cubic-bezier(0.33333, 1, 0.66667, 1);
		@media (prefers-reduced-motion: reduce) {
			transition: none;
		}
	}
</style>
