<script module lang="ts">
	const previewGrid =
		'grid aspect-square grid-cols-2 grid-rows-2 gap-0.5 overflow-hidden rounded-3xl';
	export { collectionSkeleton };
</script>

<script lang="ts">
	import type { CollectionView } from '$lib/types';
	import { previewVisibility } from '$lib/stores/moderation-prefs.svelte';
	import { bunnyImageUrl } from '$lib/image-url';

	let { collection, sectionCount = 0 }: { collection: CollectionView; sectionCount?: number } =
		$props();

	// Apply the viewer's moderation prefs to previews, mirroring save tiles: drop
	// hidden ones, keep the rest (blurred where the pref says so).
	const visiblePreviews = $derived(
		(collection.previews ?? [])
			.map((p) => ({ url: p.url, vis: previewVisibility(p) }))
			.filter((p) => p.vis !== 'hide')
			.slice(0, 4)
	);
	const cells = $derived([0, 1, 2, 3].map((i) => visiblePreviews[i]));
	const href = $derived.by(() => {
		const rkey = collection.uri.split('/').pop() ?? '';
		const handle = collection.author?.handle ?? collection.uri.split('/')[2];
		return `/profile/${handle}/collection/${rkey}`;
	});
</script>

<a {href} class="group block">
	<div class="relative bg-muted {previewGrid}">
		{#each cells as cell, i (i)}
			{#if cell}
				<img
					src={bunnyImageUrl(cell.url, { aspectRatio: '1:1', width: 384, quality: 78 })}
					alt=""
					loading="lazy"
					class="h-full w-full object-cover {cell.vis === 'blur' ? 'blur-md' : ''}"
				/>
			{:else}
				<div class="h-full w-full bg-muted"></div>
			{/if}
		{/each}
		{#if sectionCount > 0}
			<div
				class="absolute top-3 right-3 rounded-full bg-black/60 px-2 py-0.5 text-xs font-medium text-white"
			>
				{sectionCount}
				{sectionCount === 1 ? 'section' : 'sections'}
			</div>
		{/if}
	</div>
	<div class="mt-2 px-1">
		<div class="truncate text-sm font-medium text-foreground">{collection.name}</div>
		{#if collection.saveCount != null}
			<div class="text-xs text-muted-foreground">
				{collection.saveCount}
				{collection.saveCount === 1 ? 'save' : 'saves'}
			</div>
		{/if}
	</div>
</a>

{#snippet collectionSkeleton()}
	<div aria-hidden="true" data-slot="collection-skeleton" class="motion-safe:animate-pulse">
		<div class={previewGrid}>
			{#each [0, 1, 2, 3] as i (i)}
				<div class="bg-muted"></div>
			{/each}
		</div>
		<div class="mt-2 flex h-9 flex-col justify-center gap-1.5 px-1">
			<div class="h-3.5 w-2/3 rounded-full bg-muted"></div>
			<div class="h-3 w-1/3 rounded-full bg-muted"></div>
		</div>
	</div>
{/snippet}
