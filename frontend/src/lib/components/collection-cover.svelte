<script module lang="ts">
	import { bunnyImageUrl } from '$lib/image-url';

	// Keep the editor and its grid on the same cached thumbnail.
	export function coverThumbnail(url: string, width = 224) {
		return bunnyImageUrl(url, { aspectRatio: '1:1', width, quality: 78 });
	}
</script>

<script lang="ts">
	import X from '@lucide/svelte/icons/x';
	import { previewVisibility } from '$lib/stores/moderation-prefs.svelte';
	import type { PreviewItem } from '$lib/types';

	let {
		previews = [],
		customCover = false,
		class: className,
		hideEmpty = false,
		editor = false,
		onRemove,
		onPromote
	}: {
		previews?: PreviewItem[];
		customCover?: boolean;
		class: string;
		hideEmpty?: boolean;
		editor?: boolean;
		onPromote?: (index: number) => void;
		onRemove?: (index: number) => void;
	} = $props();

	const visible = $derived(
		previews
			.map((p, index) => ({ url: p.url, index, visibility: previewVisibility(p) }))
			.filter((p) => p.visibility !== 'hide')
	);
	// Automatic cards always keep four cells, even for sparse collections.
	const count = $derived(customCover ? visible.length : 4);
</script>

{#if visible.length || !hideEmpty}
	<div
		class="grid gap-0.5 overflow-hidden bg-muted {count === 1
			? 'grid-cols-1'
			: 'grid-cols-2'} {count <= 2 ? 'grid-rows-1' : 'grid-rows-2'} {className}"
	>
		{#each Array.from({ length: count }, (_, i) => visible[i]) as item, i (i)}
			<div
				class={[
					'min-h-0 min-w-0 overflow-hidden',
					{ relative: !!onRemove, 'row-span-2': count === 3 && i === 0 }
				]}
			>
				{#if item}
					{#snippet image()}
						{#key item.url}
							<img
								src={editor
									? coverThumbnail(item.url)
									: coverThumbnail(item.url, count === 4 ? 384 : 640)}
								alt=""
								loading={editor ? 'eager' : 'lazy'}
								class={['h-full w-full object-cover', { 'blur-md': item.visibility === 'blur' }]}
							/>
						{/key}
					{/snippet}
					{#if onPromote && i > 0}
						<button
							type="button"
							class="block size-full focus-visible:ring-2 focus-visible:ring-inset"
							title="Make first"
							aria-label="Make image {i + 1} first"
							onclick={() => onPromote?.(item.index)}>{@render image()}</button
						>
					{:else}
						{@render image()}
					{/if}
					{#if onRemove}
						<button
							type="button"
							class="absolute top-0 right-0 grid size-9 place-items-center rounded-full focus-visible:ring-2 focus-visible:ring-inset"
							aria-label="Remove image {i + 1}"
							onclick={() => onRemove?.(item.index)}
						>
							<X class="size-5 rounded-full bg-black/55 p-1 text-white backdrop-blur-sm" />
						</button>
					{/if}
				{/if}
			</div>
		{/each}
	</div>
{/if}
