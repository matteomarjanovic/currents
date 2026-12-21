<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { apiFetch } from '$lib/api';
	import { getImageContent, type SaveView } from '$lib/types';
	import { Button } from '$lib/components/ui/button';
	import { Search, ArrowLeft, Expand, RefreshCw } from '@lucide/svelte';
	import { comparePDQ, PDQ_THRESHOLD, type Candidate, type Comparison } from '$lib/pdq-preview';

	type Source = 'Discover' | 'For you' | 'Search' | 'Related' | 'Reviewed pairs';
	type Review = {
		id: number;
		left: string;
		right: string;
		pdq: number;
		linked: boolean;
		verdict: string;
	};
	type Run = {
		source: Source;
		query: string;
		seed?: Candidate;
		items: Candidate[];
		comparison: Comparison;
		cursor?: string;
	};
	const sources: Source[] = ['Discover', 'For you', 'Search', 'Reviewed pairs'];
	const views = ['Current', 'PDQ', 'Changes'] as const;
	function emptyRun(source: Source, query = '', seed?: Candidate): Run {
		return { source, query, seed, items: [], comparison: { images: [], hashes: {} } };
	}
	let run = $state<Run>(emptyRun('Discover'));
	let history = $state<Run[]>([]);
	let query = $state('');
	let view = $state<(typeof views)[number]>('PDQ');
	let threshold = $state<number>(PDQ_THRESHOLD);
	let reviews = $state<Review[]>([]);
	let loading = $state(false);
	let error = $state('');
	let retryMore = $state(false);
	let controller: AbortController | undefined;
	let checked = $derived(run.items.filter((i) => run.comparison.hashes[i.cid]).length);
	let result = $derived(comparePDQ(run.items, run.comparison, threshold));
	let grid = $derived(view === 'Current' ? run.items : result.ordered);
	let changes = $derived(
		run.source === 'Reviewed pairs'
			? reviews
					.filter((r) => (r.linked ? r.pdq > threshold : r.pdq <= threshold))
					.map((r) => ({
						left: r.left,
						right: r.right,
						distance: r.pdq,
						kind: r.linked ? 'Restored' : 'Hidden',
						verdict: r.verdict
					}))
			: result.changes.map((c) => ({
					left: url(c.first),
					right: url(c.second),
					distance: c.distance,
					kind: c.kind,
					verdict: ''
				}))
	);
	let hidden = $derived(changes.filter((c) => c.kind === 'Hidden').length);

	function url(item: Candidate) {
		return '/img/' + encodeURIComponent(item.did) + '/' + encodeURIComponent(item.cid);
	}

	async function read(path: string, signal: AbortSignal, body?: string[]) {
		const res = await apiFetch(path, {
			signal,
			...(body
				? {
						method: 'POST',
						headers: { 'Content-Type': 'application/json' },
						body: JSON.stringify(body)
					}
				: {})
		});
		if (!res.ok) throw new Error('Request failed');
		return res.json();
	}

	async function load(more = false) {
		controller?.abort();
		controller = new AbortController();
		const { signal } = controller;
		let fetchingPage = more;
		loading = true;
		error = '';
		try {
			if (run.source === 'Reviewed pairs') {
				const data: Review[] = await read('/api/admin/dedup?comparison=pdq', signal);
				if (!signal.aborted) reviews = data.filter((r) => r.pdq != null);
				return;
			}
			let pending = run.items.filter((item) => !run.comparison.hashes[item.cid]);
			if (more || !pending.length) {
				const params = new URLSearchParams({ limit: '50' });
				let method = 'getFeed';
				if (run.seed) {
					method = 'getRelatedSaves';
					params.set('uri', run.seed.uri);
				} else {
					params.set('excludeSaved', 'true');
					if (run.source === 'Search') {
						method = 'searchSaves';
						params.set('q', run.query);
					} else params.set('personalized', run.source === 'For you' ? '1' : '0');
				}
				if (more && run.cursor) params.set('cursor', run.cursor);
				const data = await read('/xrpc/is.currents.feed.' + method + '?' + params, signal);
				if (signal.aborted) return;
				fetchingPage = false;
				const saves: SaveView[] = data.saves ?? data.feed;
				pending = [];
				for (const save of saves) {
					const image = getImageContent(save);
					if (!image || save.labels?.length || run.items.some((i) => i.uri === save.uri)) continue;
					const item = {
						source: save.uri,
						uri: save.uri,
						did: save.author.did,
						cid: image.blobCid
					};
					pending.push(item);
					run.items.push(item);
				}
				run.cursor = data.cursor;
			}
			for (let i = 0; i < pending.length; i += 10) {
				const batch = pending.slice(i, i + 10);
				const data: Comparison = await read(
					'/api/admin/pdq',
					signal,
					batch.map((p) => p.uri)
				);
				if (signal.aborted) return;
				const refreshed = batch.map((p) => p.uri);
				run.comparison.images = run.comparison.images
					.filter((p) => !refreshed.includes(p.source))
					.concat(data.images);
				Object.assign(run.comparison.hashes, data.hashes);
			}
		} catch {
			if (!signal.aborted) {
				retryMore = fetchingPage;
				error = 'Could not finish loading this comparison.';
			}
		} finally {
			if (!signal.aborted) loading = false;
		}
	}

	function start(source: Source, seed?: Candidate) {
		if (source === 'Related') {
			history.push(run);
		} else history = [];
		run = emptyRun(source, query.trim(), seed);
		view = 'PDQ';
		if (source === 'Search' && !run.query) {
			controller?.abort();
			loading = false;
			error = '';
			return;
		}
		void load();
	}
	function back() {
		const previous = history.pop();
		if (!previous) return;
		controller?.abort();
		run = previous;
		query = run.query;
		loading = false;
		error = '';
		if (checked < run.items.length) void load();
	}
	onMount(() => {
		query = page.url.searchParams.get('q') ?? '';
		start(
			page.url.searchParams.has('review') ? 'Reviewed pairs' : query.trim() ? 'Search' : 'Discover'
		);
		return () => controller?.abort();
	});
</script>

<svelte:head><title>PDQ comparison · Currents</title></svelte:head>
<div class="mb-5 flex flex-wrap items-start justify-between gap-4">
	<div>
		<h1 class="text-2xl font-semibold tracking-tight">PDQ comparison</h1>
		<p class="mt-1 text-sm text-muted-foreground">
			Compare the same results at different matching distances. Larger distances group more images.
		</p>
	</div>
	<label class="flex items-center gap-2 text-sm font-medium"
		>Distance
		<select class="rounded-lg border bg-background px-3 py-2" bind:value={threshold}>
			{#each [30, 48, 64] as value (value)}<option {value}>{value}</option>{/each}
		</select>
	</label>
</div>
<div class="mb-4 flex flex-wrap items-center gap-2">
	{#each sources as source (source)}
		<Button
			size="sm"
			variant={run.source === source ? 'default' : 'outline'}
			aria-pressed={run.source === source}
			onclick={() => start(source)}>{source}</Button
		>
	{/each}
	<form
		class="flex grow items-center gap-2 sm:ml-auto sm:max-w-sm"
		onsubmit={(e) => {
			e.preventDefault();
			start('Search');
		}}
	>
		<input
			class="h-9 w-full min-w-0 rounded-full border bg-background px-4 text-sm"
			aria-label="Search images"
			placeholder="Search images"
			bind:value={query}
		/>
		<Button size="icon" aria-label="Run search" type="submit" disabled={!query.trim()}
			><Search /></Button
		>
	</form>
</div>
{#if run.seed}
	<div class="mb-4 flex items-center gap-3">
		<Button variant="outline" onclick={back}><ArrowLeft /> Back</Button>
		<img
			class="size-12 rounded-lg object-cover"
			src={url(run.seed)}
			alt="Selected reference"
		/>Related images
	</div>
{/if}
<div class="mb-4 flex flex-wrap items-center justify-between gap-3 border-y py-3">
	{#if run.source !== 'Reviewed pairs'}
		<div class="flex gap-1 rounded-full bg-muted p-1">
			{#each views as tab (tab)}
				<Button
					size="sm"
					variant={view === tab ? 'default' : 'ghost'}
					aria-pressed={view === tab}
					onclick={() => (view = tab)}
				>
					{tab}
					{tab === 'Current'
						? run.items.length
						: tab === 'PDQ'
							? result.ordered.length
							: changes.length}
				</Button>
			{/each}
		</div>
	{:else}
		<span class="text-sm">{changes.length} changes across {reviews.length} reviewed pairs</span>
	{/if}
	<div
		role="status"
		class="flex flex-wrap items-center gap-2 text-sm text-muted-foreground tabular-nums"
	>
		{#if loading}<RefreshCw class="size-3 animate-spin" />{/if}
		{#if run.source !== 'Reviewed pairs'}
			{checked}/{run.items.length} checked ·
		{/if}
		{hidden} hidden · {changes.length - hidden} restored
	</div>
</div>
{#if error}
	<p class="mb-4 text-sm text-destructive" role="alert">
		{error}
		<Button variant="outline" onclick={() => load(retryMore)}>Retry</Button>
	</p>
{/if}
{#if run.source === 'Reviewed pairs' || view === 'Changes'}
	<p class="mb-4 text-sm text-muted-foreground">
		Hidden means PDQ groups two images Currents shows separately. Restored means PDQ separates a
		pair Currents groups together.
	</p>
	{#if !changes.length && !loading && !error}<p class="py-12 text-center">
			No changes at this distance.
		</p>{/if}
	<div class="grid gap-5 md:grid-cols-2">
		{#each changes as change (change.left + '|' + change.right)}
			<article class="rounded-xl border p-3">
				<div class="mb-2 flex justify-between gap-2 text-sm">
					<strong>{change.kind} · {change.distance} bits</strong>
					{#if change.verdict}<span>Your decision · {change.verdict}</span>{/if}
				</div>
				<div class="grid grid-cols-2 gap-2">
					{#each [change.left, change.right] as src, i (src)}
						<a
							href={src}
							target="_blank"
							rel="noopener noreferrer"
							class="block text-center text-xs"
						>
							<img
								{src}
								class="mb-2 h-52 w-full rounded-lg bg-muted object-contain"
								loading="lazy"
								alt={i ? 'Second version' : 'First version'}
							/>
							{run.source === 'Reviewed pairs' ? 'Open original' : i ? change.kind : 'Reference'}
						</a>
					{/each}
				</div>
			</article>
		{/each}
	</div>
{:else}
	<p class="mb-4 text-sm text-muted-foreground">
		Select an image to browse related results. The preview checks unlabeled saves and up to two
		alternate files per result. Unchecked originals stay visible.
	</p>
	{#if !loading && !grid.length && !error}<p class="py-12 text-center">
			{run.source === 'Search' && !run.query ? 'Enter a search above.' : 'No eligible images.'}
		</p>{/if}
	<div class="columns-2 gap-3 sm:columns-3 md:columns-4 lg:columns-5">
		{#each grid as item (item.uri)}
			<div class="group relative mb-3 break-inside-avoid overflow-hidden rounded-xl bg-muted">
				<button
					class="block w-full cursor-pointer"
					aria-label="Browse related images"
					onclick={() => {
						start('Related', item);
						window.scrollTo(0, 0);
					}}
				>
					<img src={url(item)} alt="" class="min-h-24 w-full object-contain" loading="lazy" />
				</button>
				{#if item.uri !== item.source}<span
						class="pointer-events-none absolute top-2 left-2 rounded-full bg-background px-2 py-1 text-xs"
						>Restored</span
					>{/if}
				<a
					href={url(item)}
					class="absolute right-2 bottom-2 rounded-full bg-background/90 p-2 shadow-sm group-hover:opacity-100 focus:opacity-100 md:opacity-0"
					target="_blank"
					rel="noopener noreferrer"
					aria-label="Open original"><Expand class="size-4" /></a
				>
			</div>
		{/each}
	</div>
{/if}
{#if run.source !== 'Reviewed pairs'}
	<div class="mt-5 flex justify-center gap-3">
		{#if !loading && checked < run.items.length && !error}<Button
				variant="outline"
				onclick={() => load()}>Retry unchecked</Button
			>{/if}
		{#if run.cursor}<Button disabled={loading} onclick={() => load(true)}>Load more</Button>{/if}
	</div>
{/if}
