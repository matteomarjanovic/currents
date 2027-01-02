<script module lang="ts">
	import {
		getImageContent,
		type PreviewItem,
		type SaveView,
		type CollectionView
	} from '$lib/types';

	export interface CoverPick extends PreviewItem {
		uri: string;
		blobCid: string;
		alt?: string;
	}

	function pick(save: SaveView): CoverPick | undefined {
		const image = getImageContent(save);
		if (!image) return;
		return {
			uri: save.uri,
			blobCid: image.blobCid,
			url: image.imageUrl,
			alt: image.alt,
			externalLabels: save.labels,
			suspectedCategories: save.viewer?.suspectedCategories
		};
	}
</script>

<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import { apiFetch } from '$lib/api';
	import { useInfiniteScroll } from '$lib/hooks/use-infinite-scroll.svelte';
	import { collections } from '$lib/stores/collections.svelte';
	import { previewVisibility } from '$lib/stores/moderation-prefs.svelte';
	import { Button } from '$lib/components/ui/button';
	import * as Dialog from '$lib/components/ui/dialog';
	import CollectionCover, { coverThumbnail } from './collection-cover.svelte';
	import Grid from '@lucide/svelte/icons/grid-2x2';

	let {
		collection,
		draft,
		onDone,
		onCancel
	}: {
		collection: CollectionView;
		draft?: CoverPick[];
		onDone: (picks: CoverPick[]) => void;
		onCancel: () => void;
	} = $props();

	const savePrefix = $derived(`at://${collection.uri.split('/')[2]}/is.currents.feed.save/`);
	const sections = $derived(collections.items.filter((c) => c.parentUri === collection.uri));
	let source = $state(untrack(() => collection.uri));
	// The collection view already includes picks from other sections and later pages.
	const initial = untrack(
		() =>
			draft ??
			(collection.previews ?? []).flatMap((p) =>
				p.saveUri && p.blobCid && previewVisibility(p) !== 'hide'
					? [{ ...p, uri: p.saveUri, blobCid: p.blobCid }]
					: []
			)
	);
	let selected = $state<CoverPick[]>(initial);
	let unavailable = $state(
		untrack(() =>
			draft
				? 0
				: (collection.unavailableCoverCount ?? 0) +
					(collection.customCover ? (collection.previews?.length ?? 0) - initial.length : 0)
		)
	);
	let changed = $state(false);

	const page = useInfiniteScroll(async (cursor) => {
		const params = new URLSearchParams({ collection: source, limit: '48' });
		if (cursor) params.set('cursor', cursor);
		const res = await apiFetch(`/xrpc/is.currents.feed.getCollectionSaves?${params}`);
		if (!res.ok) throw new Error();
		const data = await res.json();
		return { items: data.saves ?? [], cursor: data.cursor };
	});
	const images = $derived(
		page.items.flatMap((save) => {
			const item = pick(save);
			return item && previewVisibility(item) !== 'hide' && save.uri.startsWith(savePrefix)
				? [item]
				: [];
		})
	);

	onMount(() => {
		void page.loadMore();
	});

	function changeSource(uri: string) {
		source = uri;
		page.reset();
		void page.loadMore();
	}

	function choose(next: CoverPick[]) {
		selected = next;
		changed = true;
	}
</script>

<div class="self-center">
	{#if selected.length || !collection.customCover}
		<CollectionCover
			editor
			class="size-36 rounded-3xl"
			previews={selected.length ? selected : collection.previews}
			customCover={!!selected.length}
			onPromote={selected.length
				? (i) => choose([selected[i], ...selected.filter((_, idx) => idx !== i)])
				: undefined}
			onRemove={selected.length ? (i) => choose(selected.filter((_, idx) => idx !== i)) : undefined}
		/>
	{:else}
		<div class="grid size-36 place-items-center rounded-3xl bg-muted text-muted-foreground">
			<Grid />
		</div>
	{/if}
</div>
{#if unavailable}
	<div class="flex items-center justify-between gap-2 text-sm" role="status">
		{unavailable}
		{unavailable === 1 ? 'image is' : 'images are'} unavailable.
		<Button
			variant="outline"
			onclick={() => {
				unavailable = 0;
				changed = true;
			}}>Remove unavailable</Button
		>
	</div>
{/if}
<div class="flex min-h-32 flex-1 flex-col gap-3">
	<div class="flex items-center justify-center gap-3">
		{#if sections.length}
			<select
				aria-label="Image source"
				value={source}
				onchange={(e) => changeSource(e.currentTarget.value)}
				class="min-w-0 flex-1 truncate rounded-xl border bg-background px-2 py-1.5 text-base sm:text-sm"
			>
				<option value={collection.uri}>{collection.name}</option>
				{#each sections as section (section.uri)}
					<option value={section.uri}>{section.name}</option>
				{/each}
			</select>
		{/if}
		<span aria-live="polite" class="shrink-0 text-xs text-muted-foreground tabular-nums">
			{selected.length} / 4<span class="sr-only"> selected</span>
		</span>
	</div>
	{#key source}
		<div class="min-h-0 flex-1 overflow-y-auto overscroll-contain">
			<div class="grid grid-cols-3 gap-1.5 sm:grid-cols-4">
				{#each images as image, i (image.uri)}
					{@const index = selected.findIndex((p) => p.uri === image.uri)}
					<button
						type="button"
						aria-pressed={index >= 0}
						aria-label={image.alt || `Image ${i + 1}`}
						disabled={index < 0 &&
							(selected.length + unavailable >= 4 ||
								selected.some((p) => p.blobCid === image.blobCid))}
						onclick={() =>
							choose(
								index < 0 ? [...selected, image] : selected.filter((p) => p.uri !== image.uri)
							)}
						class="relative aspect-square overflow-hidden rounded-2xl bg-muted focus-visible:-outline-offset-2 disabled:opacity-40 aria-pressed:p-1 aria-pressed:ring-2 aria-pressed:ring-foreground aria-pressed:ring-inset"
					>
						<img
							alt=""
							loading="lazy"
							src={coverThumbnail(image.url)}
							class={[
								'size-full object-cover',
								{ 'rounded-xl': index >= 0, 'blur-md': previewVisibility(image) === 'blur' }
							]}
						/>
						{#if index >= 0}<span
								class="absolute top-2 right-2 grid size-6 place-items-center rounded-full bg-foreground text-xs text-background"
								>{index + 1}</span
							>{/if}
					</button>
				{/each}
			</div>
			{#if page.error}
				<p role="alert">
					Couldn’t load images. <Button variant="link" onclick={page.retry}>Retry</Button>
				</p>
			{:else if page.loading}
				<p class="py-4 text-center text-muted-foreground" role="status">Loading images…</p>
			{:else if page.hasMore}
				<Button class="mt-2 w-full" variant="secondary" onclick={() => page.loadMore()}
					>Load more</Button
				>
			{:else if !images.length}
				<p class="py-4 text-center text-muted-foreground">No images available here.</p>
			{/if}
		</div>
	{/key}
</div>
<Dialog.Footer class="flex-row flex-wrap items-center">
	{#if selected.length || unavailable}
		<Button
			class="mr-auto px-1"
			variant="ghost"
			onclick={() => {
				unavailable = 0;
				choose([]);
			}}>Use automatic</Button
		>
	{/if}
	<Button variant="outline" onclick={onCancel}>Cancel</Button>
	<Button disabled={!!unavailable} onclick={() => (changed ? onDone(selected) : onCancel())}
		>Done</Button
	>
</Dialog.Footer>
