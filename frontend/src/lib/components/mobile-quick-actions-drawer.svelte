<script lang="ts">
	import { Button } from '$lib/components/ui/button';
	import * as Drawer from '$lib/components/ui/drawer';
	import CollectionSelector from '$lib/components/collection-selector.svelte';
	import ImageActionGrid from '$lib/components/image-action-grid.svelte';
	import ReportDialog from '$lib/components/report-dialog.svelte';
	import { drawerScrollSwipe } from '$lib/drawer-scroll-swipe';
	import type { SaveView } from '$lib/types';
	import ChevronLeft from '@lucide/svelte/icons/chevron-left';

	let {
		item,
		open = $bindable(false),
		onSavesChange,
		onBusyChange
	}: {
		item: SaveView;
		open?: boolean;
		onBusyChange?: (busy: boolean) => void;
		onSavesChange?: (saves: { collectionUri: string; saveUri: string }[]) => void;
	} = $props();

	let view = $state<'actions' | 'collections'>('actions');
	let reportOpen = $state(false);
	let selectorBusy = $state(false);
	$effect(() => onBusyChange?.(open || reportOpen || selectorBusy));

	$effect(() => {
		if (!open) view = 'actions';
	});

	function handleSavesChange(saves: { collectionUri: string; saveUri: string }[]) {
		onSavesChange?.(saves);
		open = false;
	}
</script>

<Drawer.Root bind:open>
	<Drawer.Content class={view === 'collections' ? 'before:rounded-collection-drawer' : undefined}>
		{#if view === 'actions'}
			<Drawer.Header>
				<Drawer.Title>Quick actions</Drawer.Title>
				<Drawer.Description>Save, share, hide, or report this image.</Drawer.Description>
			</Drawer.Header>
			<div class="px-4">
				<ImageActionGrid
					{item}
					onAction={() => (open = false)}
					onReport={() => (reportOpen = true)}
				/>
			</div>
			<div
				class="mt-4 flex flex-col gap-2 border-t border-border px-4 pt-4"
				style="padding-bottom: calc(env(safe-area-inset-bottom) + 1rem)"
			>
				<CollectionSelector
					onBusyChange={(busy) => (selectorBusy = busy)}
					{item}
					variant="quick"
					onSavesChange={handleSavesChange}
				/>
				<Button class="h-11 w-full" onclick={() => (view = 'collections')}
					>Save somewhere else</Button
				>
			</div>
		{:else}
			<Drawer.Header class="relative">
				<Button
					variant="ghost"
					size="icon-sm"
					class="absolute top-3 left-4"
					onclick={() => (view = 'actions')}
					aria-label="Back to quick actions"
				>
					<ChevronLeft />
				</Button>
				<Drawer.Title>Save somewhere else</Drawer.Title>
				<Drawer.Description>Choose a collection, section, or your profile.</Drawer.Description>
			</Drawer.Header>
			<div
				class="max-h-[60vh] touch-auto overflow-y-auto overscroll-contain px-1.5"
				style="padding-bottom: calc(env(safe-area-inset-bottom) + 0.375rem)"
				use:drawerScrollSwipe={() => (open = false)}
			>
				<CollectionSelector
					onBusyChange={(busy) => (selectorBusy = busy)}
					{item}
					variant="inline"
					onSavesChange={handleSavesChange}
				/>
			</div>
		{/if}
	</Drawer.Content>
</Drawer.Root>

<ReportDialog bind:open={reportOpen} save={item} />
