<script lang="ts">
	import { organizeCollectionPath } from '$lib/organize-path';
	import { collectionMatch, highlighted } from '$lib/components/collection-match.svelte';
	import { goto } from '$app/navigation';
	import { SvelteSet } from 'svelte/reactivity';
	import { onBackButton } from '$lib/back-button';
	import { collections } from '$lib/stores/collections.svelte';
	import { favouriteCollections } from '$lib/stores/favourites.svelte';
	import { preferences, setOrganizeCollectionSort } from '$lib/stores/preferences.svelte';
	import { orderCollections, type OrganizeCollectionSort } from '$lib/organize-collections';
	import type { CollectionView } from '$lib/types';
	import * as Sidebar from '$lib/components/ui/sidebar';
	import * as Collapsible from '$lib/components/ui/collapsible';
	import * as DropdownMenu from '$lib/components/ui/dropdown-menu';
	import { Input } from '$lib/components/ui/input';
	import { Button } from '$lib/components/ui/button';
	import { Spinner } from '$lib/components/ui/spinner';
	import { trackOrganizeSidebar } from '$lib/mode-tabs.svelte';
	import CollectionActions from '$lib/components/collection-actions.svelte';
	import CollectionHoverCard from '$lib/components/collection-hover-card.svelte';
	import CollectionPinToggle from './collection-pin-toggle.svelte';
	import ListFilter from '@lucide/svelte/icons/list-filter';
	import ArrowDownUp from '@lucide/svelte/icons/arrow-down-up';
	import Folder from '@lucide/svelte/icons/folder';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import Star from '@lucide/svelte/icons/star';
	import UserIcon from '@lucide/svelte/icons/user';

	let { selectedUri = '', unsorted = false }: { selectedUri?: string; unsorted?: boolean } =
		$props();

	// Picking a collection navigates within /organize (no remount), so close the
	// mobile sheet, or the desktop sidebar when the viewer prefers it tucked away.
	const sidebar = Sidebar.useSidebar();
	function closeSidebar() {
		if (sidebar.isMobile) sidebar.setOpenMobile(false);
		else if (preferences.organizeSidebarAutoClose) sidebar.setOpen(false);
	}

	// Tapping outside the sheet closes it, and so should Android's back button —
	// otherwise back leaves organize mode with the sheet still covering the screen.
	$effect(() => {
		// Both conditions: `openMobile` can stay true after a resize past the mobile
		// breakpoint, and a dismisser that no-ops would swallow the press instead.
		if (!sidebar.isMobile || !sidebar.openMobile) return;
		return onBackButton(closeSidebar);
	});

	let query = $state('');
	let match = $derived(collectionMatch(query));
	let previewUri = $state('');
	function setPreview(uri: string, open: boolean) {
		if (open) previewUri = uri;
		else if (previewUri === uri) previewUri = '';
	}

	// Section headings collapse their whole group. Local UI preference.
	const groups = $state({ library: true, favourites: false });
	let results = $state({ library: true, favourites: true });
	let expanded = $derived(match ? results : groups);

	// A delete cascades to the collection's sections, so rather than comparing
	// URIs, check whether whatever is selected still exists once the store has
	// been pruned — that covers deleting the selected row and its parent alike.
	function onDeleted() {
		if (selectedUri && !collections.items.some((c) => c.uri === selectedUri)) goto('/organize');
	}

	// Sort once so filtering preserves the order of both roots and siblings.
	let library = $derived(orderCollections(collections.items, preferences.organizeCollectionSort));
	let favouriteItems = $derived(
		orderCollections(
			match ? favouriteCollections.tree : favouriteCollections.items,
			preferences.organizeCollectionSort
		)
	);

	function collectionTree(items: CollectionView[]) {
		const children = new Map<string, CollectionView[]>();
		for (const item of items) {
			if (!item.parentUri || (match && !match.test(item.name))) continue;
			const sections = children.get(item.parentUri) ?? [];
			sections.push(item);
			children.set(item.parentUri, sections);
		}
		return items
			.filter(
				(item) => !item.parentUri && (!match || match.test(item.name) || children.has(item.uri))
			)
			.map((root) => ({ root, sections: children.get(root.uri) ?? [] }));
	}

	let tree = $derived(collectionTree(library));
	let favourites = $derived(
		match ? collectionTree(favouriteItems) : favouriteItems.map((root) => ({ root, sections: [] }))
	);

	const openRoots = new SvelteSet<string>();
	const collapsedMatches = new SvelteSet<string>();

	// Auto-expand the root that holds the currently selected section (e.g. on a
	// deep link), so the active item is always visible in the tree.
	let selectedParentUri = $derived(
		collections.items.find((c) => c.uri === selectedUri)?.parentUri ?? null
	);
</script>

<Sidebar.Root
	collapsible="offcanvas"
	variant="inset"
	side="left"
	class="data-mobile:duration-[220ms] data-mobile:ease-[cubic-bezier(0.33333,1,0.66667,1)] motion-reduce:animate-none! motion-reduce:transition-none!"
>
	<Sidebar.Header class="gap-3 pt-[calc(env(safe-area-inset-top)+0.5rem)] pb-1">
		<div
			use:trackOrganizeSidebar
			class="hidden h-[46px] w-56 shrink-0 md:block"
			aria-hidden="true"
		></div>
		<div class="flex items-center gap-2">
			<div class="relative flex-1">
				<ListFilter
					class="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground"
				/>
				<Input
					bind:value={query}
					oninput={() => {
						collapsedMatches.clear();
						results = { library: true, favourites: true };
					}}
					placeholder="Filter collections…"
					class="h-9 border-border bg-background pl-8"
					autocorrect="off"
					autocapitalize="off"
					spellcheck={false}
				/>
			</div>
			<DropdownMenu.Root>
				<DropdownMenu.Trigger>
					{#snippet child({ props })}
						<Button
							{...props}
							variant="ghost"
							size="icon"
							class="shrink-0"
							aria-label="Sort collections"
						>
							<ArrowDownUp />
						</Button>
					{/snippet}
				</DropdownMenu.Trigger>
				<DropdownMenu.Content align="end" class="w-44">
					<DropdownMenu.Label class="py-1.5">Sort by</DropdownMenu.Label>
					<DropdownMenu.RadioGroup
						value={preferences.organizeCollectionSort}
						onValueChange={(v) => setOrganizeCollectionSort(v as OrganizeCollectionSort)}
					>
						<DropdownMenu.RadioItem value="name">Alphabetical</DropdownMenu.RadioItem>
						<DropdownMenu.RadioItem value="recent">Recent activity</DropdownMenu.RadioItem>
					</DropdownMenu.RadioGroup>
				</DropdownMenu.Content>
			</DropdownMenu.Root>
		</div>
	</Sidebar.Header>

	<Sidebar.Content>
		<Collapsible.Root bind:open={expanded.library} class="group/section">
			<Sidebar.Group class="pt-0">
				<Sidebar.GroupLabel
					class="sticky top-0 z-10 cursor-pointer rounded-none bg-sidebar hover:text-foreground"
				>
					{#snippet child({ props })}
						<Collapsible.Trigger {...props}>
							My library
							<ChevronRight
								class="ml-auto size-4 shrink-0 transition-transform group-data-[state=open]/section:rotate-90"
							/>
						</Collapsible.Trigger>
					{/snippet}
				</Sidebar.GroupLabel>
				<Collapsible.Content>
					<Sidebar.GroupContent>
						<Sidebar.Menu>
							{#if !match}
								<Sidebar.MenuItem>
									<Sidebar.MenuButton isActive={unsorted} class="h-8">
										{#snippet child({ props })}
											<a href="/organize/unsorted" {...props} onclick={closeSidebar}>
												<UserIcon />
												<span>Profile (Unsorted)</span>
											</a>
										{/snippet}
									</Sidebar.MenuButton>
								</Sidebar.MenuItem>
							{/if}
							{#each tree as node, i (node.root.uri)}
								{@const hasSections = node.sections.length > 0}
								{#if i === 0 ? !match : tree[i - 1].root.viewer?.pinned && !node.root.viewer?.pinned}
									<li aria-hidden="true" class="py-1">
										<Sidebar.Separator class="data-[orientation=horizontal]:w-auto" />
									</li>
								{/if}
								<Collapsible.Root
									class="group/collapsible"
									open={match
										? !collapsedMatches.has(node.root.uri)
										: openRoots.has(node.root.uri) || node.root.uri === selectedParentUri}
									onOpenChange={(o) => {
										const overrides = match ? collapsedMatches : openRoots;
										if (match ? !o : o) overrides.add(node.root.uri);
										else overrides.delete(node.root.uri);
									}}
								>
									<Sidebar.MenuItem>
										<CollectionHoverCard
											collection={node.root}
											disabled={sidebar.isMobile}
											open={previewUri === node.root.uri}
											onOpenChange={(open) => setPreview(node.root.uri, open)}
										>
											{#snippet child({ props: { onpointerenter, onpointerleave, ...hoverProps } })}
												<div class="group/pin-row relative" {...{ onpointerenter, onpointerleave }}>
													<!-- Right-click/long-press actions on the row; the opened collection's
										     header breadcrumb also exposes them through its "…" button. -->
													<CollectionActions collection={node.root} variant="context" {onDeleted}>
														<Sidebar.MenuButton
															{...hoverProps}
															isActive={selectedUri === node.root.uri}
															class={[
																'h-8 group-hover/pin-row:bg-sidebar-accent group-hover/pin-row:text-sidebar-accent-foreground',
																hasSections && 'pr-15!'
															]}
														>
															{#snippet child({ props })}
																<a
																	aria-label={node.root.name}
																	href={organizeCollectionPath(node.root.uri)}
																	{...props}
																	draggable="false"
																	onclick={closeSidebar}
																>
																	<Folder />
																	<span class="min-w-0 flex-1 truncate"
																		>{@render highlighted(node.root.name, match)}</span
																	>
																</a>
															{/snippet}
														</Sidebar.MenuButton></CollectionActions
													>
													<CollectionPinToggle collection={node.root} {hasSections} />
													{#if hasSections}
														<Collapsible.Trigger
															data-sidebar="menu-action"
															class="absolute top-0 right-1 flex h-8 w-7 items-center justify-center text-sidebar-foreground/60 transition-colors hover:text-sidebar-accent-foreground focus-visible:text-sidebar-accent-foreground"
														>
															<ChevronRight
																class="size-4 transition-transform group-data-[state=open]/collapsible:rotate-90"
															/>
															<span class="sr-only">Toggle sections</span>
														</Collapsible.Trigger>
													{/if}
												</div>
											{/snippet}
										</CollectionHoverCard>
										{#if hasSections}
											<Collapsible.Content>
												<Sidebar.MenuSub class="mx-0 translate-x-0 gap-0 border-0 p-0 pl-9">
													{#each node.sections as section (section.uri)}
														<Sidebar.MenuSubItem class="collection-branch group/pin-row">
															<CollectionActions collection={section} variant="context" {onDeleted}>
																<CollectionHoverCard
																	collection={section}
																	disabled={sidebar.isMobile}
																	open={previewUri === section.uri}
																	onOpenChange={(open) => setPreview(section.uri, open)}
																>
																	{#snippet child({ props })}
																		<Sidebar.MenuSubButton
																			{...props}
																			aria-label={section.name}
																			href={organizeCollectionPath(section.uri)}
																			draggable="false"
																			isActive={selectedUri === section.uri}
																			onclick={closeSidebar}
																			class="h-8 translate-x-0 pr-8"
																		>
																			<span>{@render highlighted(section.name, match)}</span>
																		</Sidebar.MenuSubButton>
																	{/snippet}
																</CollectionHoverCard>
															</CollectionActions>
															<CollectionPinToggle collection={section} />
														</Sidebar.MenuSubItem>
													{/each}
												</Sidebar.MenuSub>
											</Collapsible.Content>
										{/if}
									</Sidebar.MenuItem>
								</Collapsible.Root>
							{/each}
							{#if tree.length === 0}
								{#if !collections.loaded}
									<div class="flex items-center gap-2 px-2 py-1.5 text-xs text-muted-foreground">
										<Spinner class="size-3.5" />
										Loading…
									</div>
								{:else}
									<p class="px-2 py-1.5 text-xs text-muted-foreground">
										{match ? 'No collections match.' : 'No collections yet.'}
									</p>
								{/if}
							{/if}
						</Sidebar.Menu>
					</Sidebar.GroupContent>
				</Collapsible.Content>
			</Sidebar.Group>
		</Collapsible.Root>

		{#if !favouriteCollections.loaded || favourites.length > 0}
			<Collapsible.Root
				bind:open={expanded.favourites}
				class={['group/section mt-auto border-t bg-sidebar', !match && 'sticky bottom-0 z-10']}
			>
				<Sidebar.Group>
					<Sidebar.GroupLabel class="cursor-pointer rounded-none hover:text-foreground">
						{#snippet child({ props })}
							<Collapsible.Trigger {...props}>
								Favourites from others
								<ChevronRight
									class="ml-auto size-4 shrink-0 transition-transform group-data-[state=open]/section:rotate-90"
								/>
							</Collapsible.Trigger>
						{/snippet}
					</Sidebar.GroupLabel>
					<Collapsible.Content>
						<Sidebar.GroupContent>
							<Sidebar.Menu>
								{#each favourites as { root: fav, sections } (fav.uri)}
									<Sidebar.MenuItem>
										<CollectionHoverCard
											collection={fav}
											disabled={sidebar.isMobile}
											open={previewUri === fav.uri}
											onOpenChange={(open) => setPreview(fav.uri, open)}
										>
											{#snippet child({ props: hoverProps })}
												<Sidebar.MenuButton
													{...hoverProps}
													isActive={selectedUri === fav.uri}
													class="h-8"
												>
													{#snippet child({ props })}
														<a
															aria-label={fav.name}
															href={organizeCollectionPath(fav.uri)}
															{...props}
															onclick={closeSidebar}
														>
															<Star />
															<span>{@render highlighted(fav.name, match)}</span>
														</a>
													{/snippet}
												</Sidebar.MenuButton>
											{/snippet}
										</CollectionHoverCard>
										{#if sections.length}
											<Sidebar.MenuSub class="mx-0 translate-x-0 gap-0 border-0 p-0 pl-9">
												{#each sections as section (section.uri)}
													<Sidebar.MenuSubItem class="collection-branch">
														<Sidebar.MenuSubButton
															aria-label={section.name}
															href={organizeCollectionPath(section.uri)}
															onclick={closeSidebar}
															isActive={selectedUri === section.uri}
															class="h-8 translate-x-0"
														>
															<span>{@render highlighted(section.name, match)}</span>
														</Sidebar.MenuSubButton>
													</Sidebar.MenuSubItem>
												{/each}
											</Sidebar.MenuSub>
										{/if}
									</Sidebar.MenuItem>
								{/each}
								{#if favourites.length === 0 && !favouriteCollections.loaded}
									<div class="flex items-center gap-2 px-2 py-1.5 text-xs text-muted-foreground">
										<Spinner class="size-3.5" />
										Loading…
									</div>
								{/if}
							</Sidebar.Menu>
						</Sidebar.GroupContent>
					</Collapsible.Content>
				</Sidebar.Group>
			</Collapsible.Root>
		{/if}
	</Sidebar.Content>
</Sidebar.Root>
