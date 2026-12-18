<script lang="ts">
	import { untrack, type Snippet } from 'svelte';
	import { toast } from 'svelte-sonner';
	import { resaveWithFallback } from '$lib/resave';
	import { getImageContent, type CollectionView, type SaveView } from '$lib/types';
	import { auth } from '$lib/stores/auth.svelte';
	import {
		collections,
		setLastUsedCollection,
		addCollection
	} from '$lib/stores/collections.svelte';
	import { promptLogin } from '$lib/stores/login-prompt.svelte';
	import { favouriteCollections } from '$lib/stores/favourites.svelte';
	import { emitSaveRemoved } from '$lib/stores/save-events.svelte';
	import { RATE_LIMIT_MESSAGE } from '$lib/rate-limit';
	import { Button, type ButtonVariant } from '$lib/components/ui/button';
	import { Toggle } from '$lib/components/ui/toggle';
	import * as Popover from '$lib/components/ui/popover';
	import * as Drawer from '$lib/components/ui/drawer';
	import * as Command from '$lib/components/ui/command';
	import * as Tabs from '$lib/components/ui/tabs';
	import Check from '@lucide/svelte/icons/check';
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import ChevronLeft from '@lucide/svelte/icons/chevron-left';
	import FolderPlus from '@lucide/svelte/icons/folder-plus';
	import User from '@lucide/svelte/icons/user';
	import CollectionCreateDialog from '$lib/components/collection-create-dialog.svelte';
	import SaveToast from '$lib/components/save-toast.svelte';
	import { bunnyImageUrl } from '$lib/image-url';
	import { drawerScrollSwipe } from '$lib/drawer-scroll-swipe';
	import {
		exploreSaveSuggestions,
		queueExploreSaveSuggestion,
		recordExploreSaveDestination
	} from '$lib/stores/save-suggestions.svelte';
	import { needsImageRecommendation, resolveQuickSaveDestination } from '$lib/save-suggestion';
	import {
		orderCollectionSelectorEntries,
		orderCollectionSelectorSections
	} from '$lib/collection-selector-order';
	import { preferences, type LastSaveRemovalAction } from '$lib/stores/preferences.svelte';
	import { askLastSaveRemoval } from '$lib/stores/save-removal-dialog.svelte';
	import { removalAction, removeSaveRecord } from '$lib/save-removal';

	interface Props {
		item?: SaveView;
		feedPicker?: boolean;
		// `inline` renders only the collection list (no trigger/wrapper) — for embedding
		// in a context-menu submenu or a custom drawer.
		variant?: 'popover' | 'drawer' | 'inline' | 'quick';
		// Style of the popover trigger button. Defaults to the translucent `glass`
		// (good over imagery, e.g. card tiles); pass a solid variant on plain
		// backgrounds where glass would blend in (e.g. the save-detail sidebar).
		triggerVariant?: ButtonVariant;
		// Custom trigger, replacing the default button (+ Save toggle). Receives the
		// popover/drawer trigger props to spread onto a focusable element.
		trigger?: Snippet<[{ props: Record<string, unknown> }]>;
		onOpenChange?: (open: boolean) => void;
		onBusyChange?: (busy: boolean) => void;
		// Bindable so a host can present the picker without a trigger tap — the share
		// flow opens the drawer on arrival, since choosing a collection is the whole task.
		open?: boolean;
		// Picker mode has no implicit selection. Pass selectedUri to start with one.
		selectedUri?: string;
		// When false, skip last-used ordering and preference updates for this picker.
		rememberLastUsed?: boolean;
		onSelect?: (uri: string) => void;
		onSavesChange?: (saves: { collectionUri: string; saveUri: string }[]) => void;
		// Menu hosts keep the dialog mounted after their inline list closes.
		onCreateCollection?: (
			parent: CollectionView | null,
			onCreated: (collection: CollectionView) => void
		) => void;
	}

	let {
		item,
		feedPicker = false,
		variant = 'popover',
		triggerVariant = 'glass',
		trigger,
		onOpenChange,
		onBusyChange,
		open = $bindable(false),
		selectedUri,
		rememberLastUsed = true,
		onSelect,
		onSavesChange,
		onCreateCollection
	}: Props = $props();

	let pickerMode = $derived(!item);

	let localSaves = $state<{ collectionUri: string; saveUri: string }[]>(
		untrack(() => (item?.viewer?.saves ? [...item.viewer.saves] : []))
	);
	let syncedItemUri = $state<string | null>(null);

	let userSelectedUri = $state<string | null>(null);
	let rememberedCollectionUri = $derived(
		collections.items.some((collection) => collection.uri === collections.lastUsedUri)
			? collections.lastUsedUri
			: undefined
	);
	let recommendedCollectionUri = $derived.by(() => {
		if (!item) return undefined;
		const uri = exploreSaveSuggestions.bySaveUri.get(item.uri);
		return typeof uri === 'string' && collections.items.some((collection) => collection.uri === uri)
			? uri
			: undefined;
	});
	let sessionCollectionUri = $derived(
		exploreSaveSuggestions.sessionUri &&
			collections.items.some((collection) => collection.uri === exploreSaveSuggestions.sessionUri)
			? exploreSaveSuggestions.sessionUri
			: undefined
	);
	let quickSaveCollectionUri = $derived(
		resolveQuickSaveDestination({
			active: !!item && exploreSaveSuggestions.active,
			mode: exploreSaveSuggestions.mode,
			sessionUri: sessionCollectionUri,
			recommendedUri: recommendedCollectionUri,
			lastUsedUri: rememberedCollectionUri
		})
	);
	let anySaved = $derived(localSaves.length > 0);
	let savedCollectionUri = $derived(
		localSaves.find((save) => save.collectionUri === userSelectedUri)?.collectionUri ??
			localSaves.find((save) =>
				collections.items.some((collection) => collection.uri === save.collectionUri)
			)?.collectionUri ??
			localSaves[0]?.collectionUri
	);
	let selectedCollectionUri = $derived(
		pickerMode
			? selectedUri
			: (savedCollectionUri ?? userSelectedUri ?? quickSaveCollectionUri ?? '')
	);
	let recommendationPending = $derived(
		!!item &&
			!anySaved &&
			userSelectedUri === null &&
			needsImageRecommendation({
				active: exploreSaveSuggestions.active,
				mode: exploreSaveSuggestions.mode,
				sessionUri: sessionCollectionUri
			}) &&
			!exploreSaveSuggestions.bySaveUri.has(item.uri)
	);

	$effect(() => {
		if (item && recommendationPending) queueExploreSaveSuggestion(item.uri);
	});

	$effect(() => {
		if (!item) return;
		const nextItemUri = item.uri;
		localSaves = item.viewer?.saves ? [...item.viewer.saves] : [];
		if (syncedItemUri !== nextItemUri) {
			userSelectedUri = null;
		}
		syncedItemUri = nextItemUri;
	});

	let createOpen = $state(false);
	let createParent = $state<CollectionView | null>(null);
	// When set, the list shows this collection's sections instead of the roots.
	let drillParent = $state<CollectionView | null>(null);
	let searchText = $state('');
	let searchInput = $state<HTMLInputElement | null>(null);
	let rootSearch = '';
	let rootScroll = 0;
	let commandRoot = $state<HTMLDivElement | null>(null);
	let results = $state<HTMLDivElement>();
	let feedTab = $state('own');
	$effect(() => {
		onOpenChange?.(open);
		onBusyChange?.(open || createOpen || localSaves.some((s) => s.saveUri === OPTIMISTIC_URI));
	});
	// Always start back at the top level when the picker reopens.
	$effect(() => {
		if (!open) {
			drillParent = null;
			searchText = '';
		}
	});

	const OPTIMISTIC_URI = 'optimistic';
	// Saves with no collection ("unsorted") use the empty string as their collection
	// URI — matching the server's representation — so the same save/unsave machinery
	// keyed on collection URI works for the profile pseudo-destination.
	const UNSORTED_URI = '';

	function isSavedIn(uri: string): string | null {
		return localSaves.find((s) => s.collectionUri === uri)?.saveUri ?? null;
	}
	function showRowCheck(uri: string): boolean {
		return pickerMode ? selectedCollectionUri === uri : !!isSavedIn(uri);
	}

	let useFavourites = $derived(feedPicker && feedTab === 'favourites');
	let items = $derived(useFavourites ? favouriteCollections.tree : collections.items);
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
	let selectorLastUsedUri = $derived(
		rememberLastUsed && !feedPicker ? collections.lastUsedUri : ''
	);
	let topLevelEntries = $derived(
		useFavourites
			? items.filter((c) => !c.parentUri)
			: orderCollectionSelectorEntries(items, selectorLastUsedUri)
	);
	let drillSections = $derived(
		drillParent ? orderCollectionSelectorSections(items, drillParent.uri, selectorLastUsedUri) : []
	);

	// One literal pattern drives both filtering and the highlighted substrings.
	let query = $derived(searchText.trim());
	let match = $derived(
		query ? new RegExp('(' + query.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + ')', 'iu') : null
	);
	let visibleSections = $derived(match ? drillSections.filter(matchesSearch) : drillSections);
	function feedAuthor(col: CollectionView) {
		return useFavourites ? col.author?.displayName || col.author?.handle || '' : '';
	}
	function matchesSearch(col: CollectionView) {
		return !match || match.test(col.name) || match.test(feedAuthor(col));
	}

	function focusFeedSearch(event: Event) {
		if (!feedPicker) return;
		event.preventDefault();
		searchInput?.focus({ preventScroll: true });
	}

	function openParent(parent: CollectionView | null) {
		// Inline pickers borrow their host's scroller (upload, menus and quick actions).
		const scroller = variant === 'inline' ? commandRoot!.parentElement! : results!;
		if (parent) {
			rootSearch = searchText;
			rootScroll = scroller.scrollTop;
		}
		drillParent = parent;
		searchText = parent ? '' : rootSearch;
		// The command list scrolls its highlighted option into view after rendering.
		requestAnimationFrame(() => (scroller.scrollTop = parent ? 0 : rootScroll));
	}

	function sectionCount(uri: string): number {
		return childrenByParent.get(uri)?.length ?? 0;
	}

	function sectionSubtitle(section: CollectionView): string {
		const parent = items.find((collection) => collection.uri === section.parentUri);
		return parent ? `Section in ${parent.name}` : 'Section';
	}

	// A root is "saved" if the item is in it directly or in any of its sections.
	function isSavedInTree(root: CollectionView): boolean {
		if (isSavedIn(root.uri)) return true;
		return (childrenByParent.get(root.uri) ?? []).some((c) => !!isSavedIn(c.uri));
	}
	function showTreeCheck(root: CollectionView): boolean {
		if (!pickerMode) return isSavedInTree(root);
		if (selectedCollectionUri === root.uri) return true;
		return (childrenByParent.get(root.uri) ?? []).some(
			(section) => section.uri === selectedCollectionUri
		);
	}

	function openCreate(parent: CollectionView | null) {
		if (onCreateCollection) {
			onCreateCollection(parent, handleCreated);
			return;
		}
		createParent = parent;
		open = false;
		createOpen = true;
	}
	let selectedCollection = $derived(
		collections.items.find((collection) => collection.uri === selectedCollectionUri)
	);

	let selectedName = $derived(
		recommendationPending
			? 'Finding a collection…'
			: selectedCollectionUri === UNSORTED_URI
				? 'Profile (unsorted)'
				: (selectedCollection?.name ?? 'Select collection')
	);

	function isSavedInSelected() {
		return isSavedIn(selectedCollectionUri ?? '');
	}

	async function save(collectionUri: string) {
		if (!item) return;
		localSaves = [...localSaves, { collectionUri, saveUri: OPTIMISTIC_URI }];
		onSavesChange?.(localSaves);
		if (collectionUri !== UNSORTED_URI) setLastUsedCollection(collectionUri);
		try {
			const res = await resaveWithFallback(item.uri, collectionUri);
			if (!res.ok) {
				if (res.status === 401) {
					auth.user = null;
					promptLogin();
				} else if (res.status === 429) {
					toast.error(RATE_LIMIT_MESSAGE);
				}
				throw new Error(`save: ${res.status}`);
			}
			const data = await res.json();
			localSaves = localSaves.map((s) =>
				s.collectionUri === collectionUri && s.saveUri === OPTIMISTIC_URI
					? { collectionUri, saveUri: data.uri }
					: s
			);
			onSavesChange?.(localSaves);
			recordExploreSaveDestination(collectionUri);
			const collectionName =
				collectionUri === UNSORTED_URI
					? 'your profile'
					: (collections.items.find((c) => c.uri === collectionUri)?.name ?? 'collection');
			toast(SaveToast, {
				componentProps: {
					imageUrl: getImageContent(item)?.imageUrl,
					collectionName
				}
			});
		} catch (e) {
			console.error('save failed', e);
			localSaves = localSaves.filter(
				(s) => !(s.collectionUri === collectionUri && s.saveUri === OPTIMISTIC_URI)
			);
			onSavesChange?.(localSaves);
		}
	}

	async function unsave(saveUri: string, collectionUri: string) {
		let action = removalAction(
			localSaves,
			saveUri,
			collectionUri,
			preferences.lastSaveRemovalAction
		);
		if (action === 'ask') {
			const choice = await askLastSaveRemoval();
			if (!choice) return;
			action = choice;
		}

		const prev = localSaves;
		localSaves = [
			...localSaves.filter((s) => s.saveUri !== saveUri),
			...(action === 'move-to-profile'
				? [{ collectionUri: UNSORTED_URI, saveUri: OPTIMISTIC_URI }]
				: [])
		];
		onSavesChange?.(localSaves);
		try {
			const movedSaveUri = await removeSaveRecord(
				item?.uri ?? saveUri,
				saveUri,
				action as LastSaveRemovalAction
			);
			if (movedSaveUri) {
				localSaves = localSaves.map((save) =>
					save.saveUri === OPTIMISTIC_URI ? { ...save, saveUri: movedSaveUri } : save
				);
				onSavesChange?.(localSaves);
			}
			const collectionName =
				collectionUri === UNSORTED_URI
					? 'your profile'
					: (collections.items.find((c) => c.uri === collectionUri)?.name ?? 'collection');
			toast.success(
				action === 'move-to-profile' ? 'Moved to your profile' : `Removed from ${collectionName}`
			);
			// Let an open collection / unsorted grid drop this image without a refetch.
			emitSaveRemoved({ saveUri, collectionUri });
		} catch (e) {
			console.error('unsave failed', e);
			if (e instanceof Error && e.message.includes('401')) {
				auth.user = null;
				promptLogin();
			}
			localSaves = prev;
			onSavesChange?.(localSaves);
		}
	}

	function toggleCollection(uri: string) {
		if (pickerMode) {
			onSelect?.(uri);
			if (rememberLastUsed && !feedPicker && uri !== UNSORTED_URI) {
				setLastUsedCollection(uri);
			}
			open = false;
			return;
		}
		userSelectedUri = uri;
		const existing = isSavedIn(uri);
		if (existing) {
			unsave(existing, uri);
		} else {
			save(uri);
		}
		// Close on any pick, drawer included. Saving into several collections in one
		// opening is rare, the desktop popover has always closed, and a drawer that
		// stays put after a tap reads as "did that register?". (Inert for `inline`,
		// whose visibility its host owns — `open` is unbound there.)
		open = false;
	}

	function handleButtonClick() {
		// '' is a valid target (the profile / unsorted destination), so don't bail on it.
		const uri = selectedCollectionUri ?? '';
		const existing = isSavedIn(uri);
		if (existing) {
			unsave(existing, uri);
		} else {
			save(uri);
		}
	}

	function handleCreated(collection: CollectionView) {
		addCollection(collection);
		if (rememberLastUsed) setLastUsedCollection(collection.uri);
		if (pickerMode) {
			onSelect?.(collection.uri);
		} else {
			userSelectedUri = collection.uri;
			save(collection.uri);
		}
	}
</script>

{#snippet preview(col: CollectionView)}
	{#if col.previews?.[0]}
		<img
			src={bunnyImageUrl(col.previews[0].url, {
				aspectRatio: '1:1',
				width: 96,
				quality: 75
			})}
			alt=""
			loading="lazy"
			class="size-9 shrink-0 rounded-collection-preview object-cover"
		/>
	{:else}
		<div class="size-9 shrink-0 rounded-collection-preview bg-muted"></div>
	{/if}
{/snippet}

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

{#snippet highlighted(label: string)}
	{#if match}
		{#each label.split(match) as part, i (i)}{#if i % 2}<strong>{part}</strong
				>{:else}{part}{/if}{/each}
	{:else}
		{label}
	{/if}
{/snippet}

{#snippet sectionsHeading()}
	<span
		class="block px-2 pt-3 pb-1 text-[0.6875rem] font-semibold tracking-wider text-muted-foreground uppercase"
		>Sections</span
	>
{/snippet}

{#snippet collectionOption(col: CollectionView, detail = '', count = 0)}
	<Command.Item
		value={col.uri}
		aria-label={[col.name, detail].filter(Boolean).join(' ')}
		data-checked={count ? showTreeCheck(col) : showRowCheck(col.uri)}
		class="gap-2.5 rounded-2xl p-1.5 hover:bg-foreground/10 data-selected:bg-foreground/10"
		onSelect={() => (count ? openParent(col) : toggleCollection(col.uri))}
	>
		{@render preview(col)}
		<span class="flex min-w-0 flex-1 flex-col">
			<span class="truncate">{@render highlighted(col.name)}</span>
			{#if detail}<span class="truncate text-xs text-muted-foreground">{detail}</span>{/if}
		</span>
		{#if count}<ChevronRight class="order-last size-4 text-muted-foreground" />{/if}
	</Command.Item>
{/snippet}

{#snippet searchableList()}
	<Command.Root
		bind:ref={commandRoot}
		class="h-auto min-h-0 flex-1 gap-2 overflow-visible rounded-none bg-transparent {variant ===
			'drawer' && !feedPicker
			? 'max-h-[60vh] p-1.5'
			: 'p-0'}"
		disableInitialScroll
		shouldFilter={false}
	>
		<div
			class="{variant === 'inline'
				? 'sticky top-0 z-10 bg-popover'
				: ''} flex shrink-0 items-center [&_[data-slot=command-input-wrapper]]:min-w-0 [&_[data-slot=command-input-wrapper]]:flex-1 [&_[data-slot=command-input-wrapper]]:p-0 [&_[data-slot=input-group]]:border-border [&_[data-slot=input-group]]:bg-foreground/10"
		>
			<div
				inert={!drillParent}
				class="shrink-0 motion-safe:transition-[width,opacity,translate] motion-safe:duration-200 motion-safe:ease-out {drillParent
					? 'w-10.5 translate-x-0 opacity-100'
					: 'w-0 -translate-x-2 opacity-0'}"
			>
				<Button
					variant="ghost"
					size="icon"
					class="size-9 rounded-full"
					aria-label="All collections"
					onkeydown={(event) => {
						if (event.key === 'Enter') event.stopPropagation();
					}}
					onclick={() => openParent(null)}
				>
					<ChevronLeft class="size-5" />
				</Button>
			</div>
			<Command.Input
				bind:ref={searchInput}
				bind:value={searchText}
				aria-label="Search collections"
				placeholder="Search collections…"
				class="max-md:text-base"
			/>
			{#if !feedPicker}
				<Button
					type="button"
					size="icon"
					class="ml-1.5 size-9 rounded-full"
					aria-label={drillParent ? 'Create section' : 'Create new collection'}
					onkeydown={(event) => {
						if (event.key === 'Enter') event.stopPropagation();
					}}
					onclick={() => openCreate(drillParent)}
				>
					<FolderPlus class="size-5" />
				</Button>
			{/if}
		</div>
		{#if variant === 'inline'}
			{@render resultList()}
		{:else}
			<div
				bind:this={results}
				class="scrollbar-hide min-h-0 touch-auto overflow-y-auto overscroll-contain {variant ===
				'popover'
					? 'pb-1.5'
					: feedPicker
						? 'max-h-[65dvh]'
						: ''}"
				use:drawerScrollSwipe={() => (open = false)}
			>
				{@render resultList()}
			</div>
		{/if}
	</Command.Root>
{/snippet}

{#snippet resultList()}
	<Command.List class="max-h-none overflow-visible">
		<Command.Empty>No collections found.</Command.Empty>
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
							<div class="branch">
								{@render collectionOption(section, feedPicker ? '' : 'Public')}
							</div>
						{/each}
					</div>
				{/if}
			{/each}
		{/if}
	</Command.List>
{/snippet}

{#snippet feedCollectionTabs()}
	{@const tabStyle =
		'h-full hover:bg-foreground/8 data-active:bg-primary data-active:text-primary-foreground data-active:shadow-sm data-active:hover:bg-primary data-active:hover:text-primary-foreground dark:data-active:bg-primary dark:data-active:text-primary-foreground dark:data-active:hover:text-primary-foreground'}
	<Tabs.Root
		bind:value={feedTab}
		onValueChange={() => {
			drillParent = null;
			searchText = '';
		}}
		class="min-h-0 gap-2 p-1.5 {variant === 'popover' ? 'max-h-[70dvh] pb-0' : ''}"
	>
		<Tabs.List
			aria-label="Collection sources"
			class="w-full shrink-0 gap-1 border border-border bg-foreground/10"
		>
			<Tabs.Trigger value="own" class={tabStyle}>My collections</Tabs.Trigger>
			<Tabs.Trigger value="favourites" class={tabStyle}>Favourites</Tabs.Trigger>
		</Tabs.List>
		<Tabs.Content value="own" class="min-h-0 flex-col data-[state=active]:flex">
			{#if feedTab === 'own'}
				{@render searchableList()}
			{/if}
		</Tabs.Content>
		<Tabs.Content value="favourites" class="min-h-0 flex-col data-[state=active]:flex">
			{#if feedTab === 'favourites'}
				{@render searchableList()}
			{/if}
		</Tabs.Content>
	</Tabs.Root>
{/snippet}

{#snippet collectionList()}
	{#if feedPicker}
		{@render feedCollectionTabs()}
	{:else}
		{@render searchableList()}
	{/if}
{/snippet}

{#if variant === 'popover'}
	<div class="flex items-center gap-1.5" class:min-w-0={feedPicker}>
		<Popover.Root bind:open>
			<Popover.Trigger>
				{#snippet child({ props })}
					{#if trigger}
						{@render trigger({ props })}
					{:else}
						<Button
							{...props}
							variant={triggerVariant}
							size="default"
							class="min-w-0 flex-1 justify-between truncate"
						>
							<span class="truncate">{selectedName}</span>
							<ChevronDown class="ml-1 size-3 shrink-0" />
						</Button>
					{/if}
				{/snippet}
			</Popover.Trigger>
			<Popover.Content
				onOpenAutoFocus={focusFeedSearch}
				align="start"
				role={feedPicker ? 'dialog' : undefined}
				aria-label={feedPicker ? 'Choose a collection' : undefined}
				class="scrollbar-hide gap-0 rounded-collection-panel bg-popover/70 backdrop-blur-2xl backdrop-saturate-150 {feedPicker
					? 'overflow-hidden p-0'
					: 'max-h-[40vh] overflow-hidden p-1.5 pb-0'}"
			>
				{@render collectionList()}
			</Popover.Content>
		</Popover.Root>

		{#if !pickerMode && !trigger}
			<Button
				variant={isSavedInSelected() ? 'secondary' : 'default'}
				size="default"
				disabled={recommendationPending}
				aria-pressed={!!isSavedInSelected()}
				onclick={handleButtonClick}
			>
				{isSavedInSelected() ? 'Saved' : 'Save'}
			</Button>
		{/if}
	</div>
{:else if variant === 'quick'}
	<Toggle
		size="lg"
		disabled={recommendationPending}
		pressed={!!isSavedInSelected()}
		onPressedChange={handleButtonClick}
		aria-label={recommendationPending
			? 'Finding a Quick Save destination'
			: isSavedInSelected()
				? `Saved in ${selectedName}`
				: `Quick save to ${selectedName}`}
		class="h-auto min-h-14 w-full rounded-2xl border border-border bg-background px-4 py-2.5 text-foreground hover:bg-muted aria-pressed:bg-secondary aria-pressed:text-secondary-foreground aria-pressed:hover:bg-secondary/80"
	>
		<span class="flex min-w-0 items-center justify-center gap-2.5">
			{#if recommendationPending}
				<span class="size-9 shrink-0 rounded-collection-preview bg-muted"></span>
			{:else if selectedCollection}
				{@render preview(selectedCollection)}
			{:else if selectedCollectionUri === UNSORTED_URI}
				<span
					class="flex size-9 shrink-0 items-center justify-center rounded-collection-preview bg-muted"
				>
					<User class="size-4 text-muted-foreground" />
				</span>
			{:else}
				<span class="size-9 shrink-0 rounded-collection-preview bg-muted"></span>
			{/if}
			<span class="flex min-w-0 flex-col items-start text-left">
				<span class="max-w-full truncate text-sm font-medium">{selectedName}</span>
				<span class="text-xs text-muted-foreground"
					>{isSavedInSelected() ? 'Saved' : 'Quick save'}</span
				>
			</span>
		</span>
	</Toggle>
{:else if variant === 'inline'}
	{@render collectionList()}
{:else}
	<Drawer.Root bind:open>
		<Drawer.Trigger>
			{#snippet child({ props })}
				{#if trigger}
					{@render trigger({ props })}
				{:else if pickerMode}
					<Button {...props} variant="secondary" class="w-full justify-between">
						<span class="truncate">{selectedName}</span>
						<ChevronDown class="ml-1 size-3 shrink-0" />
					</Button>
				{:else}
					<Button
						{...props}
						variant={anySaved ? 'secondary' : 'default'}
						size="lg"
						class="w-full rounded-full"
					>
						{anySaved ? 'Saved' : 'Save'}
					</Button>
				{/if}
			{/snippet}
		</Drawer.Trigger>
		<Drawer.Content
			onOpenAutoFocus={focusFeedSearch}
			class={feedPicker
				? 'before:rounded-collection-drawer before:bg-popover/75 before:backdrop-blur-2xl before:backdrop-saturate-150 data-[vaul-drawer-direction=bottom]:max-h-[92dvh]'
				: 'before:rounded-collection-drawer'}
		>
			<Drawer.Header>
				<Drawer.Title>
					{#if drillParent}
						{drillParent.name}
					{:else if pickerMode}
						Pick a collection
					{:else}
						Save to collection
					{/if}
				</Drawer.Title>
				<Drawer.Description>
					{#if feedPicker}
						Choose a collection or section to tune this feed.
					{:else if drillParent}
						Choose a section, or save to the whole collection.
					{:else if pickerMode}
						Choose a collection for the uploads.
					{:else if anySaved}
						Saved in {selectedName}. Pick collections to update where this image is saved.
					{:else}
						Pick one or more collections.
					{/if}
				</Drawer.Description>
			</Drawer.Header>
			{@render collectionList()}
			<Drawer.Footer class="px-1.5 pb-1.5">
				<Drawer.Close>
					{#snippet child({ props })}
						<Button {...props} variant="outline">Done</Button>
					{/snippet}
				</Drawer.Close>
			</Drawer.Footer>
		</Drawer.Content>
	</Drawer.Root>
{/if}

{#if !feedPicker}
	<CollectionCreateDialog
		bind:open={createOpen}
		parent={createParent?.uri}
		parentName={createParent?.name}
		onCreated={handleCreated}
	/>
{/if}

<style>
	.branch {
		position: relative;
	}
	.branch::before,
	.branch:not(:last-child)::after {
		content: '';
		position: absolute;
		left: -1rem;
		border-color: color-mix(in srgb, var(--foreground) 25%, transparent);
		border-left-width: 1px;
	}
	.branch::before {
		top: 0;
		bottom: 50%;
		width: 1rem;
		border-bottom-width: 1px;
		border-bottom-left-radius: 12px;
	}
	.branch:not(:last-child)::after {
		top: calc(50% - 12px);
		bottom: 0;
	}
</style>
