<script lang="ts">
	import { toast } from 'svelte-sonner';
	import { Toggle } from '$lib/components/ui/toggle';
	import { setCollectionPinned } from '$lib/stores/collections.svelte';
	import type { CollectionView } from '$lib/types';
	import Pin from '@lucide/svelte/icons/pin';

	let { collection, hasSections = false }: { collection: CollectionView; hasSections?: boolean } =
		$props();
	let loading = $state(false);
	let pinned = $derived(!!collection.viewer?.pinned);

	async function setPinned(next: boolean) {
		if (loading || next === pinned) return;
		loading = true;
		if (!(await setCollectionPinned(collection.uri, next))) {
			toast.error(`Couldn't ${next ? 'pin' : 'unpin'} '${collection.name}'`);
		}
		loading = false;
	}
</script>

<Toggle
	pressed={pinned}
	onPressedChange={setPinned}
	disabled={loading}
	aria-label={pinned ? `Unpin ${collection.name}` : `Pin ${collection.name}`}
	title={pinned ? 'Unpin' : 'Pin'}
	data-sidebar="menu-action"
	size="sm"
	class="pointer-events-none absolute top-1 size-6 min-w-0 bg-transparent p-0 opacity-0 group-focus-within/pin-row:pointer-events-auto group-focus-within/pin-row:opacity-100 group-hover/pin-row:pointer-events-auto group-hover/pin-row:opacity-100 hover:bg-transparent aria-pressed:bg-transparent data-[state=on]:pointer-events-auto data-[state=on]:opacity-100 {hasSections
		? 'right-8'
		: 'right-1'}"
>
	<Pin class="size-3.5 group-hover/toggle:fill-current {pinned ? 'fill-current' : ''}" />
</Toggle>
