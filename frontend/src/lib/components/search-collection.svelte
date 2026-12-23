<script lang="ts">
	import type { CollectionView } from '$lib/types';
	import { previewVisibility } from '$lib/stores/moderation-prefs.svelte';
	import { bunnyImageUrl } from '$lib/image-url';
	import Folder from '@lucide/svelte/icons/folder';
	let { collection: col, context }: { collection: CollectionView; context?: string } = $props();
	let preview = $derived(col.previews?.find((p) => previewVisibility(p) === 'show'));
</script>

{#if preview}
	<img
		src={bunnyImageUrl(preview.url, {
			aspectRatio: '1:1',
			width: 96,
			quality: 75
		})}
		class="size-9 shrink-0 rounded-collection-preview object-cover"
		loading="lazy"
		alt=""
	/>
{:else}
	<span class="grid size-9 shrink-0 place-items-center rounded-collection-preview bg-muted"
		><Folder /></span
	>
{/if}
<span class="min-w-0">
	<span class="block truncate font-medium">{col.name}</span>
	<span class="block truncate text-xs text-muted-foreground">
		{context ? `${context} · ` : ''}{col.saveCount ?? 0}
		{col.saveCount === 1 ? 'save' : 'saves'}
	</span>
</span>
