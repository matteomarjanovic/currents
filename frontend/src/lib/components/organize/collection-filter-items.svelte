<script lang="ts">
	import type { SvelteSet } from 'svelte/reactivity';
	import * as Command from '$lib/components/ui/command';
	import type { CollectionView } from '$lib/types';
	import Folder from '@lucide/svelte/icons/folder';
	import Star from '@lucide/svelte/icons/star';
	import Check from '@lucide/svelte/icons/check';

	// Compact checkboxes for the results header's filter popovers.
	let {
		collections,
		favourites,
		selected,
		onToggle
	}: {
		collections: CollectionView[];
		favourites: CollectionView[];
		selected: SvelteSet<string>;
		onToggle: (uri: string) => void;
	} = $props();
	const byName = (a: CollectionView, b: CollectionView) =>
		a.name.localeCompare(b.name, undefined, { sensitivity: 'base' });
	let ownSorted = $derived([...collections].sort(byName));
	let favSorted = $derived([...favourites].sort(byName));
</script>

{#snippet checkbox(uri: string)}
	<span
		class="flex size-4 shrink-0 items-center justify-center rounded-[4px] border {selected.has(uri)
			? 'border-primary bg-primary text-primary-foreground'
			: 'border-input'}"
	>
		{#if selected.has(uri)}<Check class="size-3.5" />{/if}
	</span>
{/snippet}

{#snippet group(items: CollectionView[], heading: string, favourite: boolean)}
	{#if items.length}
		<Command.Group {heading}>
			{#each items as c (c.uri)}
				<Command.Item
					value={c.uri}
					onSelect={() => onToggle(c.uri)}
					aria-checked={selected.has(c.uri)}
				>
					{@render checkbox(c.uri)}
					{#if favourite}<Star class="text-muted-foreground" />{:else}<Folder
							class="text-muted-foreground"
						/>{/if}
					<span class="truncate">{c.name}</span>
				</Command.Item>
			{/each}
		</Command.Group>
	{/if}
{/snippet}

{@render group(ownSorted, 'Filter by collection', false)}
{@render group(favSorted, 'Favourites from others', true)}
