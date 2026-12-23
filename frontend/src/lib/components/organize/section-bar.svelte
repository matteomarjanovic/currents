<script lang="ts">
	import { organizeCollectionPath } from '$lib/organize-path';
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import Folder from '@lucide/svelte/icons/folder';
	import CollectionHoverCard from '$lib/components/collection-hover-card.svelte';
	import { useSidebar } from '$lib/components/ui/sidebar';
	import { bunnyImageUrl } from '$lib/image-url';
	import { previewVisibility } from '$lib/stores/moderation-prefs.svelte';
	import type { CollectionView } from '$lib/types';

	let {
		sections,
		selectedUri,
		empty
	}: { sections: CollectionView[]; selectedUri: string; empty: boolean } = $props();
	let expanded = $derived(!selectedUri && empty);
	let toggleWidth = $state(0);
	let strip = $state<HTMLDivElement>();
	let before = $state(false);
	let after = $state(false);

	function updateEdges() {
		if (!strip) return;
		const offset = expanded ? strip.scrollTop : strip.scrollLeft;
		const range = expanded
			? strip.scrollHeight - strip.clientHeight
			: strip.scrollWidth - strip.clientWidth;
		before = offset > 1;
		after = range - offset > 1;
	}

	$effect(() => {
		if (!strip) return;
		const observer = new ResizeObserver(updateEdges);
		observer.observe(strip);
		observer.observe(strip.firstElementChild!);
		return () => observer.disconnect();
	});

	$effect(() => {
		if (!strip) return;
		if (!expanded && selectedUri && strip.scrollWidth > strip.clientWidth) {
			strip.querySelector('[aria-current="page"]')?.scrollIntoView({
				behavior: 'instant',
				block: 'nearest',
				inline: 'center'
			});
		}
		updateEdges();
	});
	const sidebar = useSidebar();
	let previewUri = $state('');
</script>

<nav
	aria-label="Collection sections"
	style:--half-toggle={toggleWidth / 2 + 'px'}
	class="relative z-10 mx-auto mt-2 max-w-[calc(100%-2rem)] min-w-32 shrink-0 rounded-[var(--bar-radius)] border border-border bg-primary-foreground/90 bg-clip-padding p-[5px] text-sm shadow-md shadow-black/15 backdrop-blur-xl {expanded
		? 'w-full [--bar-radius:var(--radius-3xl)]'
		: 'w-fit [--bar-radius:var(--radius-2xl)]'}"
>
	<button
		type="button"
		bind:offsetWidth={toggleWidth}
		aria-expanded={expanded}
		aria-controls="organize-sections"
		class="absolute -bottom-6 left-1/2 z-10 flex h-7 -translate-x-1/2 items-center gap-1 rounded-full border border-border bg-primary-foreground px-3 text-sm font-medium shadow-sm shadow-black/15 hover:bg-muted"
		onclick={() => (expanded = !expanded)}
	>
		Sections
		<span class="text-[0.8125rem] text-muted-foreground">{sections.length}</span>
		<ChevronDown class="size-4 {expanded ? 'rotate-180' : ''}" />
	</button>
	<div
		bind:this={strip}
		id="organize-sections"
		onscroll={updateEdges}
		style:mask-image={before || after
			? `linear-gradient(to ${expanded ? 'bottom' : 'right'}, ${before ? 'transparent, black 2rem' : 'black'}, ${after ? 'black calc(100% - 2rem), transparent' : 'black'})`
			: undefined}
		class="scrollbar-hide overscroll-contain rounded-[calc(var(--bar-radius)-6px)] {expanded
			? 'max-h-[32dvh] overflow-y-auto'
			: 'overflow-x-auto'}"
	>
		<div
			class={expanded
				? 'grid grid-cols-[repeat(auto-fill,minmax(min(100%,12rem),1fr))] gap-2'
				: 'flex w-max gap-1'}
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
						{@const active = section.uri === selectedUri}
						<a
							{...props}
							aria-current={active ? 'page' : undefined}
							onclick={() => {
								if (active) expanded = false;
							}}
							href={organizeCollectionPath(section.uri)}
							class="flex min-w-0 items-center gap-2 p-1 pr-3 {active
								? 'bg-primary text-primary-foreground'
								: 'bg-muted/60 hover:bg-foreground/10'} rounded-[calc(var(--bar-radius)-6px)] focus-visible:outline-offset-[-2px] {expanded
								? ''
								: 'max-w-56 shrink-0'}"
						>
							<span
								class="flex shrink-0 items-center justify-center overflow-hidden rounded-[calc(var(--bar-radius)-10px)] bg-muted text-muted-foreground {expanded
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
									<span class="block text-xs {active ? 'opacity-80' : 'text-muted-foreground'}">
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
	</div>
</nav>

<style>
	/* Extend the bar's outline around the toggle, leaving its hit area unchanged. */
	@supports (border-shape: polygon(round 1px, 0 0, 100% 0, 50% 100%)) {
		nav {
			min-width: calc(2 * var(--half-toggle) + 4rem);
			border-color: transparent;
			background: transparent;
			box-shadow: none;
			backdrop-filter: none;
		}

		nav::before {
			content: '';
			position: absolute;
			inset: -1px -1px calc(-1.5rem - 1px);
			z-index: -1;
			pointer-events: none;
			background: var(--primary-foreground);
			border: 1px solid var(--border);
			box-shadow: 0 3px 6px rgb(0 0 0 / 15%);
			--base: calc(100% - 1.5rem);
			--shoulder: calc(var(--half-toggle) + 0.75rem);
			border-shape: polygon(
				round var(--bar-radius),
				0 0,
				100% 0,
				100% var(--base),
				calc(50% + var(--shoulder)) var(--base),
				calc(50% + var(--half-toggle)) 100%,
				calc(50% - var(--half-toggle)) 100%,
				calc(50% - var(--shoulder)) var(--base),
				0 var(--base)
			);
		}

		button {
			background: transparent;
			border-color: transparent;
			box-shadow: none;
		}

		button:hover {
			color: var(--muted-foreground);
		}
	}
</style>
