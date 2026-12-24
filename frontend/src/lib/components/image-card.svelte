<script lang="ts">
	import { observeImpression, recordInteraction } from '$lib/experiment';
	import { pushState } from '$app/navigation';
	import { page } from '$app/state';
	import { getImageContent, type SaveView } from '$lib/types';
	import { isCropped, tileRatio } from '$lib/image-ratio';
	import { longpress } from '$lib/long-press';
	import { isImageNavigationBlocked } from '$lib/image-navigation-guard';
	import { isNative } from '$lib/platform';
	import { auth } from '$lib/stores/auth.svelte';
	import { collections } from '$lib/stores/collections.svelte';
	import { promptLogin } from '$lib/stores/login-prompt.svelte';
	import { Button } from '$lib/components/ui/button';
	import CollectionSelector from '$lib/components/collection-selector.svelte';
	import LabeledMedia from '$lib/components/labeled-media.svelte';
	import SaveImage from '$lib/components/save-image.svelte';
	import MobileQuickActionsDrawer from '$lib/components/mobile-quick-actions-drawer.svelte';
	import ImageActionMenu from '$lib/components/image-action-menu.svelte';

	interface Props {
		item: SaveView;
		imageLoading?: 'lazy' | 'eager';
		// When false, the image isn't a link to the detail view (clicking does nothing);
		// the hover overlay / collection selector still work. Defaults to true.
		linkToDetail?: boolean;
		// The hover overlay needs a pointer; opt into an always-visible Save button
		// (bottom-right, opens the collection drawer) on mobile viewports.
		mobileSave?: boolean;
		// Opt into touch actions: holding the tile opens Quick actions, whose save
		// controls include Quick Save and the full collection picker.
		longPressSave?: boolean;
		discoveryFeed?: boolean;
		mobile?: boolean;
		onBusyChange?: (busy: boolean) => void;
		// Called just before the detail view opens, so the grid can record the run of
		// images this tile came from (see $lib/save-sequence).
		onOpen?: (depth: number) => void;
		onViewFullScreen?: (save: SaveView) => void;
		onSelectSave?: (save: SaveView) => void;
	}

	let {
		item,
		imageLoading = 'lazy',
		linkToDetail = true,
		mobileSave = false,
		longPressSave = false,
		discoveryFeed = false,
		mobile = false,
		onOpen,
		onBusyChange,
		onViewFullScreen,
		onSelectSave
	}: Props = $props();

	let selectorOpen = $state(false);
	let actionsOpen = $state(false);
	let dropdownOpen = $derived(selectorOpen || actionsOpen);
	// Pointer clicks leave focus behind; only keyboard focus should keep the overlay visible.
	let desktopControlsMounted = $state(false);
	let contextBusy = $state(false);
	let actionsBusy = $state(false);
	let selectorBusy = $state(false);
	let quickActionsBusy = $state(false);
	$effect(() => onBusyChange?.(contextBusy || actionsBusy || selectorBusy || quickActionsBusy));
	let quickActionsOpen = $state(false);
	let quickActionsMounted = $state(false);
	let suppressNextClick = false;
	const native = isNative();
	let mobileActions = $derived(mobile || native);
	let href = $derived.by(() => {
		const rkey = item.uri.split('/').pop() ?? '';
		return `/profile/${item.author.handle}/save/${rkey}`;
	});
	let image = $derived(getImageContent(item));
	// A very tall image renders as a top crop at the clamped ratio; the <img> keeps
	// its own dimensions but is covered into the shorter box (see $lib/image-ratio).
	let ratio = $derived(tileRatio(image?.width, image?.height));
	let cropped = $derived(isCropped(image?.width, image?.height));
	// The tile's own box, so it stands in its dominant color at the right size while
	// <LabeledMedia> holds a labeled image back (see prefsPending) — the height would
	// otherwise come from the <img> alone and collapse to nothing. Same ratio the
	// image renders at, and only where the image carries dimensions, so a tile with
	// unknown ones keeps sizing itself rather than being cropped to a guessed 3:4.
	let tileStyle = $derived(
		[
			image?.dominantColor ? `background-color: ${image.dominantColor}` : '',
			image?.width && image?.height ? `aspect-ratio: ${ratio.width} / ${ratio.height}` : ''
		]
			.filter(Boolean)
			.join('; ') || undefined
	);

	function handleLongPress() {
		if (!auth.user) {
			promptLogin();
			return;
		}
		if (!collections.loaded) return;
		suppressNextClick = true;
		quickActionsMounted = true;
		quickActionsOpen = true;
	}

	function handleClick(e: MouseEvent) {
		if (isImageNavigationBlocked()) {
			e.preventDefault();
			return;
		}
		if (suppressNextClick) {
			suppressNextClick = false;
			e.preventDefault();
			return;
		}
		// Let the browser handle modified clicks (open in new tab, etc.)
		if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
		e.preventDefault();
		if (onSelectSave) {
			onSelectSave(item);
			return;
		}
		const stack = page.state.saveStack ?? (page.state.save ? [page.state.save] : []);
		const next = $state.snapshot(item);
		onOpen?.(stack.length);
		pushState(href, { save: next, saveStack: [...stack, next] });
		recordInteraction(next.recommendation, 'open');
	}

	function handleFocusClick() {
		if (suppressNextClick) {
			suppressNextClick = false;
			return;
		}
		if (!isImageNavigationBlocked()) onViewFullScreen?.(item);
	}

	function prepareDesktopControls(node: HTMLElement) {
		function onPointerEnter(event: PointerEvent) {
			if (event.pointerType === 'mouse' && !mobileActions) desktopControlsMounted = true;
		}
		function onFocusIn() {
			if (!mobileActions) desktopControlsMounted = true;
		}
		node.addEventListener('pointerenter', onPointerEnter);
		node.addEventListener('focusin', onFocusIn);
		return {
			destroy() {
				node.removeEventListener('pointerenter', onPointerEnter);
				node.removeEventListener('focusin', onFocusIn);
			}
		};
	}

	// Keep viewer save state on the item in sync so the snapshot pushed to the
	// detail view reflects saves made here (drives the "Add attribution" button).
	function handleSavesChange(saves: { collectionUri: string; saveUri: string }[]) {
		item.viewer = { ...(item.viewer ?? {}), saves };
	}

	let anySaved = $derived((item.viewer?.saves ?? []).length > 0);
</script>

{#snippet media()}
	{#if image}
		<SaveImage
			{image}
			loading={imageLoading}
			variant="grid"
			alt={image.alt ?? item.text ?? ''}
			class="w-full {cropped ? 'object-cover object-top' : ''}"
			wrapperClass="block w-full"
			overlayFit={cropped ? 'object-cover object-top' : 'object-contain'}
			style={image.width && image.height
				? `aspect-ratio: ${ratio.width} / ${ratio.height}`
				: undefined}
		/>
	{:else}
		<div
			class="flex items-center justify-center bg-muted text-sm text-muted-foreground"
			style="aspect-ratio: 3 / 4;"
		>
			Unsupported content
		</div>
	{/if}
{/snippet}

<div
	class="group relative overflow-hidden rounded-3xl"
	style={tileStyle}
	use:longpress={{ enabled: longPressSave && mobileActions, onLongPress: handleLongPress }}
	use:prepareDesktopControls
>
	<!-- Mobile web and Capacitor use the drawer; desktop uses the context menu. -->
	<ImageActionMenu
		onBusyChange={(busy) => (contextBusy = busy)}
		{item}
		variant="context"
		contextDisabled={mobileActions}
		{onViewFullScreen}
	>
		<LabeledMedia
			onVisible={item.recommendation && !page.state.save
				? (node) => observeImpression(node, item.recommendation!)
				: undefined}
			badgeLeft={discoveryFeed && !mobileActions}
			labels={item.labels}
			categories={item.viewer?.suspectedCategories}
		>
			{#if linkToDetail || onSelectSave}
				<a {href} class="block" draggable={false} onclick={handleClick}>
					{@render media()}
				</a>
			{:else if onViewFullScreen && mobileActions}
				<button
					type="button"
					class="block w-full cursor-zoom-in"
					aria-label="View image full screen"
					onclick={handleFocusClick}
				>
					{@render media()}
				</button>
			{:else}
				<div class="block">{@render media()}</div>
			{/if}
			{#snippet overlay()}
				{#if desktopControlsMounted && !mobileActions}
					<div
						class="desktop-save-overlay pointer-events-none absolute inset-0 hidden flex-col justify-end bg-black/20 p-2 transition-opacity duration-300 motion-reduce:transition-none md:flex {dropdownOpen
							? 'opacity-100'
							: 'opacity-0 group-hover:opacity-100 group-has-[:focus-visible]:opacity-100'}"
					>
						<div
							class="desktop-save-actions flex justify-end transition-transform duration-300 motion-reduce:transition-none {dropdownOpen
								? 'pointer-events-auto translate-y-0'
								: 'pointer-events-none translate-y-2 group-hover:pointer-events-auto group-hover:translate-y-0 group-has-[:focus-visible]:pointer-events-auto group-has-[:focus-visible]:translate-y-0'}"
						>
							{#if auth.user && collections.loaded}
								<div class="min-w-0 flex-1">
									<CollectionSelector
										onBusyChange={(busy) => (selectorBusy = busy)}
										{item}
										variant="popover"
										onOpenChange={(o) => (selectorOpen = o)}
										onSavesChange={handleSavesChange}
									/>
								</div>
							{:else if auth.checked && !auth.user}
								<Button size="sm" variant="default" onclick={promptLogin}>Save</Button>
							{/if}
						</div>
						{#if discoveryFeed}
							<div
								class="absolute top-2 right-2 group-hover:pointer-events-auto group-has-[:focus-visible]:pointer-events-auto"
							>
								<ImageActionMenu
									{item}
									variant="dropdown"
									buttonVariant="glass"
									{onViewFullScreen}
									onOpenChange={(o) => (actionsOpen = o)}
									onBusyChange={(busy) => (actionsBusy = busy)}
								/>
							</div>
						{/if}
					</div>
				{/if}
			{/snippet}
		</LabeledMedia>
	</ImageActionMenu>
	{#if longPressSave && mobileActions && auth.user && collections.loaded && quickActionsMounted}
		<MobileQuickActionsDrawer
			onBusyChange={(busy) => (quickActionsBusy = busy)}
			{item}
			bind:open={quickActionsOpen}
			onSavesChange={handleSavesChange}
		/>
	{/if}
	{#if mobileSave && auth.user && collections.loaded}
		<div class="absolute right-1.5 bottom-1.5 md:hidden">
			<CollectionSelector
				onBusyChange={(busy) => (selectorBusy = busy)}
				{item}
				variant="drawer"
				onSavesChange={handleSavesChange}
			>
				{#snippet trigger({ props })}
					<Button
						{...props}
						variant={anySaved ? 'secondary' : 'default'}
						size="sm"
						class="rounded-full shadow-md"
					>
						{anySaved ? 'Saved' : 'Save'}
					</Button>
				{/snippet}
			</CollectionSelector>
		</div>
	{/if}
</div>

<style>
	/* First hover mounts the controls in their revealed state. Start the same transition as re-entry. */
	@starting-style {
		.desktop-save-overlay {
			opacity: 0;
		}
		.desktop-save-actions {
			translate: 0 0.5rem;
		}
	}
</style>
