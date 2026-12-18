<script lang="ts">
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import Folder from '@lucide/svelte/icons/folder';
	import CollectionHoverCard from '$lib/components/collection-hover-card.svelte';
	import { useSidebar } from '$lib/components/ui/sidebar';
	import { bunnyImageUrl } from '$lib/image-url';
	import { previewVisibility } from '$lib/stores/moderation-prefs.svelte';
	import type { CollectionView } from '$lib/types';

	let { sections, empty }: { sections: CollectionView[]; empty: boolean } = $props();
	let expanded = $derived(empty);
	const sidebar = useSidebar();
	let previewUri = $state('');
</script>

<nav
	aria-label="Collection sections"
	class="flex shrink-0 items-start gap-3 border-b px-4 py-2 text-sm"
>
	<button
		type="button"
		aria-expanded={expanded}
		aria-controls="organize-sections"
		class="flex h-9 shrink-0 items-center gap-1 rounded-md font-medium hover:text-muted-foreground"
		onclick={() => (expanded = !expanded)}
	>
		Sections
		<span class="text-xs text-muted-foreground">{sections.length}</span>
		<ChevronDown class="size-4 {expanded ? 'rotate-180' : ''}" />
	</button>
	<div
		id="organize-sections"
		class="min-w-0 flex-1 gap-2 overscroll-contain {expanded
			? 'grid max-h-[32dvh] grid-cols-[repeat(auto-fill,minmax(min(100%,12rem),1fr))] overflow-y-auto'
			: 'scrollbar-hide flex overflow-x-auto'}"
	>
		{#each sections as section (section.uri)}
			{@const preview = section.previews?.find((p) => previewVisibility(p) === 'show')}
			<CollectionHoverCard
				collection={section}
				disabled={sidebar.isMobile}
				side="bottom"
				align="center"
				open={previewUri === section.uri}
				onOpenChange={(open) => {
					if (open) previewUri = section.uri;
					else if (previewUri === section.uri) previewUri = '';
				}}
			>
				{#snippet child({ props })}
					<a
						{...props}
						href={`/organize?c=${encodeURIComponent(section.uri)}`}
						class="flex min-w-0 items-center gap-2 rounded-xl bg-muted/60 p-1 pr-3 hover:bg-foreground/10 focus-visible:outline-offset-[-2px] {expanded
							? ''
							: 'max-w-56 shrink-0'}"
					>
						<span
							class="flex shrink-0 items-center justify-center overflow-hidden rounded-lg bg-muted text-muted-foreground {expanded
								? 'size-12'
								: 'size-7'}"
						>
							{#if preview}
								<img
									src={bunnyImageUrl(preview.url, { aspectRatio: '1:1', width: 96, quality: 75 })}
									alt=""
									loading="lazy"
									class="size-full object-cover"
								/>
							{:else}
								<Folder class="size-4" />
							{/if}
						</span>
						<span class="min-w-0">
							<span class="block truncate">{section.name}</span>
							{#if expanded}
								<span class="block text-xs text-muted-foreground">
									{section.saveCount ?? 0}
									{section.saveCount === 1 ? 'save' : 'saves'}
								</span>
							{/if}
						</span>
					</a>
				{/snippet}
			</CollectionHoverCard>
		{/each}
	</div>
</nav>
