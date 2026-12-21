<script module lang="ts">
	import type { CollectionView } from '$lib/types';
	import { bunnyImageUrl } from '$lib/image-url';
	import { previewVisibility } from '$lib/stores/moderation-prefs.svelte';
	export { preview };
</script>

{#snippet preview(col: CollectionView)}
	{@const image = col.previews?.find((p) => previewVisibility(p) === 'show')}
	{#if image}
		<img
			src={bunnyImageUrl(image.url, {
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
