<script lang="ts">
	import { untrack } from 'svelte';
	import SearchCollection from './search-collection.svelte';
	import SearchPanel, { type SearchOrigin } from './search-panel.svelte';
	import { apiFetch } from '$lib/api';
	import type { ActorProfileView, CollectionView } from '$lib/types';
	import * as Avatar from '$lib/components/ui/avatar';
	import { toast } from 'svelte-sonner';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import * as Command from '$lib/components/ui/command';
	import { Button } from '$lib/components/ui/button';
	import { requireColorSearch } from '$lib/stores/supporter.svelte';
	import SearchLensIcon from './search-lens-icon.svelte';
	import { Spinner } from '$lib/components/ui/spinner';
	import Clock from '@lucide/svelte/icons/clock-3';
	import User from '@lucide/svelte/icons/user';
	import X from '@lucide/svelte/icons/x';
	import CornerDownLeft from '@lucide/svelte/icons/corner-down-left';

	let {
		open = $bindable(false),
		origin,
		viewer
	}: {
		open?: boolean;
		origin?: SearchOrigin;
		viewer?: string;
	} = $props();

	let query = $state('');
	let trimmed = $derived(query.trim());

	let colorMode = $state(false);
	let color = $state('#e63946');

	// Reseed from the current search page each time the dialog opens: refining an
	// active text search starts from its query, and opening on a color-search page
	// starts already in color mode on that color (with any hybrid text restored).
	let prevOpen = false;
	$effect(() => {
		const isOpen = open;
		untrack(() => {
			if (isOpen && !prevOpen) {
				if (page.params.type === 'color') {
					colorMode = true;
					if (page.params.query) color = '#' + page.params.query;
					query = page.url.searchParams.get('q') ?? '';
				} else {
					colorMode = false;
					query = page.params.query ?? '';
				}
			}
			prevOpen = isOpen;
		});
	});

	type RecentSearch = { q: string; color?: string };
	let recent = $state<RecentSearch[]>([]);
	let historyStatus = $state('');
	let writes = Promise.resolve();
	let displayHistory = $derived(
		trimmed
			? recent
					.filter(
						({ q, color }) =>
							q.toLowerCase().includes(trimmed.toLowerCase()) ||
							color?.includes(trimmed.toLowerCase())
					)
					.slice(0, 5)
			: recent
	);
	$effect(() => {
		recent = [];
		historyStatus = '';
		if (!open || !viewer) return;
		const controller = new AbortController();
		const { signal } = controller;
		historyStatus = 'Loading recent searches…';
		writes
			.then(async () => {
				const res = await apiFetch('/api/recent-searches', { signal });
				if (!res.ok) throw new Error();
				const data = await res.json();
				if (!signal.aborted) {
					recent = data.entries ?? [];
					historyStatus = '';
				}
			})
			.catch(() => {
				if (!signal.aborted) historyStatus = 'Could not load recent searches.';
			});
		return () => controller.abort();
	});

	// Order writes so reopening immediately after a search sees the submitted query.
	function updateHistory(entry?: RecentSearch, remove = false) {
		const did = viewer;
		if (!did) return;
		writes = writes
			.then(async () => {
				if (did !== viewer) return;
				const result = await apiFetch(
					'/api/recent-searches' + (remove ? '/remove' : ''),
					entry
						? {
								method: 'POST',
								headers: { 'Content-Type': 'application/json' },
								body: JSON.stringify(entry)
							}
						: { method: 'DELETE' }
				);
				if (!result.ok) throw new Error();
				if (did === viewer && (remove || !entry))
					recent = entry
						? recent.filter((item) => item.q !== entry.q || item.color !== entry.color)
						: [];
			})
			.catch(() => {
				toast.error('Could not update recent searches.');
			});
	}

	// Each section is pending (null) until its own request settles.
	let actors = $state<ActorProfileView[] | null>(null);
	let collections = $state<CollectionView[] | null>(null);
	$effect(() => {
		actors = null;
		collections = null;
		if (!open || colorMode || !trimmed) return;
		const params = new URLSearchParams({ q: trimmed, limit: '3' });
		const controller = new AbortController();
		const { signal } = controller;
		async function lookup(path: string, extra = '') {
			const res = await apiFetch('/xrpc/is.currents.' + path + '?' + params + extra, { signal });
			if (res.ok) return res.json();
		}
		const timer = setTimeout(() => {
			void lookup('actor.searchActors')
				.catch(() => null)
				.then((data) => {
					if (!signal.aborted) actors = data?.actors ?? [];
				});
			void lookup('feed.searchCollections', '&autocomplete=true')
				.catch(() => null)
				.then((data) => {
					if (!signal.aborted) collections = data?.collections ?? [];
				});
		}, 150);
		return () => {
			clearTimeout(timer);
			controller.abort();
		};
	});

	function visit(url: string) {
		open = false;
		void goto(url);
	}
	function submit(type: 'saves' | 'users' | 'collections', text = trimmed) {
		if (!text) return;
		updateHistory({ q: text });
		visit(
			resolve('/(with-navbar)/search/[type]/[query]', { type, query: encodeURIComponent(text) })
		);
	}

	// Color mode: color alone → color search; color + text → hybrid (color filters,
	// text orders), carried as ?q on the color route.
	async function submitColor(selected = color, text = trimmed) {
		const hex = selected.replace('#', '').toLowerCase();
		let target = resolve('/(with-navbar)/search/[type]/[query]', { type: 'color', query: hex });
		if (text) target += '?q=' + encodeURIComponent(text);
		const go = () => {
			updateHistory({ q: text, color: '#' + hex });
			return goto(target);
		};
		open = false;
		// Gate before navigating; on a completed checkout the paywall resumes `go`.
		if (await requireColorSearch(go)) go();
	}
</script>

<SearchPanel
	bind:open
	bind:query
	bind:color
	bind:colorMode
	{origin}
	{submitColor}
	title="Search"
	description="Search images, collections, users, or by color."
	placeholder="Search…"
>
	<Command.List class="mt-1.5 max-h-[min(70dvh,38rem)] overflow-y-auto overscroll-contain pb-1.5">
		{#if trimmed}
			<Command.Item
				value="saves"
				class="h-10 gap-2.5 rounded-2xl px-3"
				onSelect={() => submit('saves')}
			>
				<SearchLensIcon class="size-4" />
				<span class="min-w-0 flex-1 truncate">Search images for “{trimmed}”</span>
				<CornerDownLeft class="size-4 text-muted-foreground" />
			</Command.Item>
		{/if}
		{#if displayHistory.length}
			<div
				class="flex items-center justify-between px-3 py-2 text-xs font-medium text-muted-foreground"
			>
				Recent searches
				{#if !trimmed}<button class="hover:text-foreground" onclick={() => updateHistory()}
						>Clear all</button
					>{/if}
			</div>
			{#each displayHistory as entry ((entry.color ?? '') + ':' + entry.q)}
				{@const hex = entry.color?.toUpperCase()}
				{@const label = [entry.q, hex].filter(Boolean).join(' ')}
				<div class="relative">
					<Command.Item
						value={'recent:' + (entry.color ?? '') + ':' + entry.q}
						aria-label={label}
						class="h-10 gap-2.5 rounded-2xl pr-10 pl-3"
						onSelect={() =>
							entry.color ? submitColor(entry.color, entry.q) : submit('saves', entry.q)}
					>
						{#if entry.color}
							<span
								class="size-4 shrink-0 rounded-full ring-1 ring-foreground/15 ring-inset"
								style:background-color={entry.color}
								title={hex}
							></span>
						{:else}
							<Clock class="text-muted-foreground" />
						{/if}
						<span class="truncate">{entry.q || hex}</span>
					</Command.Item>
					<Button
						size="icon-sm"
						variant="ghost"
						class="absolute top-1 right-1 text-muted-foreground"
						aria-label={'Remove ' + label}
						onclick={() => updateHistory(entry, true)}><X /></Button
					>
				</div>
			{/each}
		{:else if !trimmed}
			<p class="px-3 py-5 text-center text-sm text-muted-foreground">
				{historyStatus ||
					(viewer ? 'No recent searches' : 'Search images, profiles and collections')}
			</p>
		{/if}
		{#if trimmed}
			{@render heading('Profiles', 'users', actors === null)}
			{#each actors ?? [] as actor (actor.did)}
				<Command.Item
					value={actor.did}
					class="gap-3 rounded-2xl p-1.5"
					onSelect={() =>
						visit(
							resolve('/(with-navbar)/profile/[handle]', {
								handle: actor.handle || actor.did
							})
						)}
				>
					<Avatar.Root class="size-9">
						{#if actor.avatar}<Avatar.Image src={actor.avatar} alt="" />{/if}
						<Avatar.Fallback><User /></Avatar.Fallback>
					</Avatar.Root>
					<span class="min-w-0"
						><span class="block truncate font-medium">{actor.displayName || actor.handle}</span
						><span class="block truncate text-xs text-muted-foreground">@{actor.handle}</span></span
					>
				</Command.Item>
			{/each}
			{@render heading('Collections', 'collections', collections === null)}
			{#each collections ?? [] as col (col.uri)}
				{@const handle = col.author?.handle || col.uri.split('/')[2]}
				<Command.Item
					value={col.uri}
					class="gap-3 rounded-2xl p-1.5"
					onSelect={() =>
						visit(
							resolve('/(with-navbar)/profile/[handle]/collection/[rkey]', {
								handle,
								rkey: col.uri.split('/').pop()!
							})
						)}
				>
					<SearchCollection collection={col} context={'@' + handle} />
				</Command.Item>
			{/each}
		{/if}
	</Command.List>
</SearchPanel>

{#snippet heading(label: string, type: 'users' | 'collections', pending: boolean)}
	<div class="mt-1 flex h-9 items-center justify-between pr-1 pl-3">
		<h3 class="flex items-center gap-2 text-xs font-medium text-muted-foreground">
			{label}
			{#if pending}
				<Spinner class="size-3.5" aria-label={`Searching ${label.toLowerCase()}`} />
			{/if}
		</h3>
		<Button
			variant="link"
			size="sm"
			class="px-2 text-xs"
			aria-label={`See all ${label.toLowerCase()}`}
			onclick={() => submit(type)}>See all</Button
		>
	</div>
{/snippet}
