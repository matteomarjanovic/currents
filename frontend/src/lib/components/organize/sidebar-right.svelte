<script lang="ts">
	import { organizeCollectionPath } from '$lib/organize-path';
	import type { TransitionConfig } from 'svelte/transition';
	import { cubicOut } from 'svelte/easing';
	import { prefersReducedMotion } from 'svelte/motion';
	import { onDestroy, tick, untrack } from 'svelte';
	import * as Sidebar from '$lib/components/ui/sidebar';
	import * as Tabs from '$lib/components/ui/tabs';
	import { Badge, badgeVariants } from '$lib/components/ui/badge';
	import { Button } from '$lib/components/ui/button';
	import { Input } from '$lib/components/ui/input';
	import { Skeleton } from '$lib/components/ui/skeleton';
	import { cn } from '$lib/utils.js';
	import LabeledMedia from '$lib/components/labeled-media.svelte';
	import SaveSourceCard from '$lib/components/save-source-card.svelte';
	import SaveImage from '$lib/components/save-image.svelte';
	import SimilarPanel from '$lib/components/organize/similar-panel.svelte';
	import ImageSwipeStage from './image-swipe-stage.svelte';
	import CollectionSelector from '$lib/components/collection-selector.svelte';
	import CollectionHoverCard from '$lib/components/collection-hover-card.svelte';
	import { apiFetch } from '$lib/api';
	import { useInfiniteScroll } from '$lib/hooks/use-infinite-scroll.svelte';
	import ColorMenu from '$lib/components/color-menu.svelte';
	import SaveAltDialog from '$lib/components/save-alt-dialog.svelte';
	import SaveAttributionDialog from '$lib/components/save-attribution-dialog.svelte';
	import OriginAtprotoRefDialog from './origin-atproto-ref-dialog.svelte';
	import ContentLabelDialog from '$lib/components/content-label-dialog.svelte';
	import ReportDialog from '$lib/components/report-dialog.svelte';
	import { collections } from '$lib/stores/collections.svelte';
	import { favouriteCollections } from '$lib/stores/favourites.svelte';
	import { auth } from '$lib/stores/auth.svelte';
	import { promptLogin } from '$lib/stores/login-prompt.svelte';
	import { preferences, type LastSaveRemovalAction } from '$lib/stores/preferences.svelte';
	import { askLastSaveRemoval } from '$lib/stores/save-removal-dialog.svelte';
	import { removalAction, removeSaveRecord } from '$lib/save-removal';
	import { emitSaveRemoved } from '$lib/stores/save-events.svelte';
	import { toast } from 'svelte-sonner';
	import {
		getImageContent,
		type CollectionView,
		type SaveAttribution,
		type SaveView
	} from '$lib/types';
	import { copyLink, copyImage, downloadImage, shareLink } from '$lib/save-actions';
	import { isNative } from '$lib/platform';
	import { neighbourOf } from '$lib/save-sequence';
	import { effectiveVisibility, shouldHide } from '$lib/stores/moderation-prefs.svelte';
	import X from '@lucide/svelte/icons/x';
	import ExternalLink from '@lucide/svelte/icons/external-link';
	import Plus from '@lucide/svelte/icons/plus';
	import Sparkles from '@lucide/svelte/icons/sparkles';
	import Copy from '@lucide/svelte/icons/copy';
	import LinkIcon from '@lucide/svelte/icons/link';
	import Share2 from '@lucide/svelte/icons/share-2';
	import Download from '@lucide/svelte/icons/download';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import Palette from '@lucide/svelte/icons/palette';
	import Folder from '@lucide/svelte/icons/folder';
	import Folders from '@lucide/svelte/icons/folders';
	import StickyNote from '@lucide/svelte/icons/sticky-note';
	import Network from '@lucide/svelte/icons/network';
	import BadgeInfo from '@lucide/svelte/icons/badge-info';
	import ShieldCheck from '@lucide/svelte/icons/shield-check';
	import Info from '@lucide/svelte/icons/info';
	import Text from '@lucide/svelte/icons/text';
	import GripVertical from '@lucide/svelte/icons/grip-vertical';

	let {
		save,
		initialSequence = [],
		width = $bindable(352),
		resizing = $bindable(false),
		onClose,
		onSelectSave,
		onSavesChange,
		onOriginUrlChange,
		onOriginAtprotoRefChange,
		onOpenFullScreen,
		onContinueFullScreenPinch,
		onFindSimilar,
		onColorSearch
	}: {
		save: SaveView;
		initialSequence?: SaveView[];
		width?: number;
		resizing?: boolean;
		onClose: () => void;
		onSelectSave: (save: SaveView) => void;
		onSavesChange?: (saves: { collectionUri: string; saveUri: string }[]) => void;
		onOriginUrlChange: (url: string | null) => void;
		onOriginAtprotoRefChange: (ref: SaveView['originAtprotoRef'] | null) => void;
		onOpenFullScreen: (save: SaveView) => void;
		onContinueFullScreenPinch: (
			save: SaveView,
			pointers: { id: number; x: number; y: number }[]
		) => void;
		onFindSimilar: (save: SaveView) => void;
		onColorSearch?: (hex: string, where: 'explore' | 'library') => void;
	} = $props();

	const sidebar = Sidebar.useSidebar();
	const native = isNative();

	const panelId = $props.id();
	const minWidth = 352;
	let maxWidth = $state(minWidth);
	let panelWidth = $derived(Math.min(width, maxWidth));
	let drag = $state<{ id: number; x: number; width: number } | null>(null);

	function observeAvailableWidth(node: HTMLElement) {
		const canvas = node.previousElementSibling as HTMLElement;
		const observer = new ResizeObserver(() => {
			if (sidebar.isMobile) return;
			// Leave room for the canvas, including when the left sidebar opens or the window shrinks.
			maxWidth = Math.max(
				minWidth,
				Math.floor(node.getBoundingClientRect().width + canvas.getBoundingClientRect().width - 320)
			);
		});
		observer.observe(canvas);
		return () => observer.disconnect();
	}

	function resizeTo(next: number) {
		width = Math.max(minWidth, Math.min(maxWidth, next));
	}

	function startResize(event: PointerEvent) {
		if (event.button !== 0) return;
		event.preventDefault();
		(event.currentTarget as HTMLElement).setPointerCapture(event.pointerId);
		drag = { id: event.pointerId, x: event.clientX, width: panelWidth };
		resizing = true;
	}

	function resize(event: PointerEvent) {
		if (drag?.id === event.pointerId) resizeTo(drag.width + drag.x - event.clientX);
	}

	function endResize() {
		drag = null;
		resizing = false;
	}
	onDestroy(() => {
		if (drag) endResize();
	});

	function resizeWithKeyboard(event: KeyboardEvent) {
		const next = {
			ArrowLeft: panelWidth + 16,
			ArrowRight: panelWidth - 16,
			Home: minWidth,
			End: maxWidth
		}[event.key];
		if (next === undefined) return;
		event.preventDefault();
		resizeTo(next);
	}

	let mainSequence = $derived(
		initialSequence.filter((item) => !shouldHide(item.labels, item.viewer?.suspectedCategories))
	);
	let mainPrevious = $derived(neighbourOf(mainSequence, save.uri, -1));
	let mainNext = $derived(neighbourOf(mainSequence, save.uri, 1));
	function navigateMainImage(direction: -1 | 1): boolean {
		const target = direction === -1 ? mainPrevious : mainNext;
		if (!target) return false;
		onSelectSave(target);
		return true;
	}
	let relatedBrowser = $state<{ handleImageArrow: (direction: -1 | 1) => boolean }>();
	function onKeydown(event: KeyboardEvent) {
		if (
			event.defaultPrevented ||
			event.altKey ||
			event.ctrlKey ||
			event.metaKey ||
			event.shiftKey ||
			(event.key !== 'ArrowLeft' && event.key !== 'ArrowRight')
		)
			return;
		const target = event.target;
		if (
			(target instanceof HTMLElement &&
				(target.isContentEditable ||
					target.closest(
						'input, textarea, select, [role="separator"], [role="slider"], [role="tablist"]'
					))) ||
			document.querySelector(
				'[role="dialog"], [role="alertdialog"], [role="menu"], [role="listbox"], [data-slot="popover-content"]'
			)
		)
			return;
		const direction = event.key === 'ArrowLeft' ? -1 : 1;
		if (tab === 'similar' && relatedBrowser?.handleImageArrow(direction)) {
			event.preventDefault();
			return;
		}
		if (navigateMainImage(direction)) event.preventDefault();
	}

	let tab = $state('details');
	let relatedMounted = $state(false);
	$effect(() => {
		if (tab === 'similar') relatedMounted = true;
	});
	let image = $derived(getImageContent(save));
	let palette = $derived(image?.palette ?? (image?.dominantColor ? [image.dominantColor] : []));
	let loadedImageUrl = $state('');
	let imageLoading = $derived(!!image && loadedImageUrl !== image.imageUrl);

	let thumbnailPreview = $state<{ uri: string; src: string } | null>(null);
	let previewSrc = $derived(
		imageLoading && thumbnailPreview?.uri === save.uri ? thumbnailPreview.src : null
	);
	$effect(() => {
		const uri = save.uri;
		// Use the exact responsive rendition already decoded by the Organize canvas.
		const thumbnail = document.querySelector<HTMLImageElement>(
			`[data-uri="${CSS.escape(uri)}"] img`
		);
		thumbnailPreview =
			thumbnail?.complete && thumbnail.naturalWidth ? { uri, src: thumbnail.currentSrc } : null;
	});

	function markImageLoaded() {
		loadedImageUrl = image?.imageUrl ?? '';
	}

	let sourceLink = $derived.by(() => {
		const u = save.originUrl;
		if (!u) return null;
		try {
			const p = new URL(u);
			return p.protocol === 'http:' || p.protocol === 'https:' ? p : null;
		} catch {
			return null;
		}
	});

	// ── Detail editing ───────────────────────────────────────────────────────
	// Labels are owner-only and refused on resaves. Alt text and attribution
	// belong to the viewer's own record, including their copy of a resave.
	let isOwnSave = $derived(auth.user?.did === save.author.did);
	let isResave = $derived(!!save.resaveOf);
	let canEditAlt = $derived(isOwnSave && !!image);
	let canAttribute = $derived(!!auth.user && (save.viewer?.saves?.length ?? 0) > 0);
	let canEditLabels = $derived(isOwnSave && !isResave && !!image);

	let altDialogOpen = $state(false);
	let attributionDialogOpen = $state(false);
	let labelDialogOpen = $state(false);
	let reportDialogOpen = $state(false);

	function reportImage() {
		if (!auth.user) {
			promptLogin();
			return;
		}
		reportDialogOpen = true;
	}
	let sourceInput = $state<HTMLInputElement | null>(null);
	let sourceDraft = $state<string | null>(null);
	let sourceError = $state('');
	let savingSource = $state(false);

	async function editSource() {
		sourceDraft = save.originUrl ?? '';
		sourceError = '';
		await tick();
		sourceInput?.focus();
	}

	async function submitSource(event: SubmitEvent) {
		event.preventDefault();
		const uri = save.uri;
		const url = sourceDraft?.trim() || null;
		if (url && !/^https?:\/\//i.test(url)) {
			sourceError = 'Enter a URL starting with http:// or https://.';
			return;
		}
		savingSource = true;
		sourceError = '';
		try {
			const res = await apiFetch(`/api/save/${uri.split('/').pop()}/origin-url`, {
				method: 'PUT',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ originUrl: url })
			});
			if (!res.ok) {
				const message = res.status === 400 ? await res.text() : '';
				throw new Error(message.trim() || 'Could not update the source URL. Please try again.');
			}
			const result = await res.json();
			if (save.uri === uri) {
				onOriginUrlChange(result.originUrl);
				sourceDraft = null;
			}
			toast.success(url ? 'Source URL updated' : 'Source URL removed');
		} catch (error) {
			if (save.uri === uri)
				sourceError = error instanceof Error ? error.message : 'Could not update the source URL.';
		} finally {
			savingSource = false;
		}
	}

	let originRefDialogOpen = $state(false);

	let altOverride = $state<string | null>(null);
	let attributionOverride = $state<SaveAttribution | null>(null);
	let addedLabels = $state<string[]>([]);
	// Selecting a different image reuses this component, so clear the overlay.
	let overlaidUri = $state('');
	$effect(() => {
		if (save.uri === overlaidUri) return;
		overlaidUri = save.uri;
		altOverride = null;
		attributionOverride = null;
		addedLabels = [];
		sourceDraft = null;
		originRefDialogOpen = false;
		reportDialogOpen = false;
	});

	let alt = $derived(altOverride ?? image?.alt ?? '');
	let attribution = $derived(
		attributionOverride ?? save.viewer?.attribution ?? image?.attribution ?? null
	);
	let hasAttribution = $derived(
		!!attribution && (!!attribution.credit || !!attribution.license || !!attribution.url)
	);
	const showAtmosphereSource = $derived(
		!!save.originAtprotoRef &&
			effectiveVisibility(save.labels, save.viewer?.suspectedCategories) === 'show'
	);
	let labelVals = $derived([...(save.labels ?? []).map((l) => l.val), ...addedLabels]);

	let savedIn = $derived.by(() => {
		const known = [...collections.items, ...favouriteCollections.items];
		return (save.viewer?.saves ?? []).map((s) => {
			if (s.collectionUri === '')
				return { uri: '', name: 'Unsorted', saveUri: s.saveUri, collection: undefined };
			const c = known.find((x) => x.uri === s.collectionUri);
			return {
				uri: s.collectionUri,
				name: c?.name ?? 'Untitled collection',
				collection: c,
				saveUri: s.saveUri
			};
		});
	});

	let previewUri = $state('');
	function setPreview(uri: string, open: boolean) {
		if (open) previewUri = uri;
		else if (previewUri === uri) previewUri = '';
	}
	const imageCollections = useInfiniteScroll<CollectionView>(async (cursor) => {
		const params = new URLSearchParams({ uri: save.uri, limit: '50' });
		if (cursor) params.set('cursor', cursor);
		const response = await apiFetch(`/xrpc/is.currents.feed.getImageCollections?${params}`);
		if (!response.ok) throw new Error('Could not load collections');
		const data = await response.json();
		return { items: data.collections ?? [], cursor: data.cursor };
	});
	let otherCollections = $derived(
		imageCollections.items.filter(
			(collection) => (collection.author?.did ?? collection.uri.split('/')[2]) !== auth.user?.did
		)
	);
	$effect(() => {
		void save.uri;
		untrack(() => {
			previewUri = '';
			imageCollections.reset();
			void imageCollections.loadMore();
		});
	});

	let removingSaveUri = $state<string | null>(null);
	async function removeFrom(entry: { uri: string; name: string; saveUri: string }) {
		if (removingSaveUri) return;
		const saves = save.viewer?.saves ?? [];
		let action = removalAction(saves, entry.saveUri, entry.uri, preferences.lastSaveRemovalAction);
		if (action === 'ask') {
			const choice = await askLastSaveRemoval();
			if (!choice) return;
			action = choice;
		}
		removingSaveUri = entry.saveUri;
		try {
			const movedSaveUri = await removeSaveRecord(
				entry.saveUri,
				entry.saveUri,
				action as LastSaveRemovalAction
			);
			const remaining = [
				...saves.filter((candidate) => candidate.saveUri !== entry.saveUri),
				...(movedSaveUri ? [{ collectionUri: '', saveUri: movedSaveUri }] : [])
			];
			onSavesChange?.(remaining);
			emitSaveRemoved({ saveUri: entry.saveUri, collectionUri: entry.uri });
			toast.success(
				action === 'move-to-profile'
					? 'Moved to your profile'
					: `Removed from ${entry.uri === '' ? 'your profile' : entry.name}`
			);
		} catch {
			toast.error(`Could not remove from ${entry.uri === '' ? 'your profile' : entry.name}`);
		} finally {
			removingSaveUri = null;
		}
	}

	let createdAt = $derived.by(() => {
		try {
			return new Date(save.createdAt).toLocaleDateString(undefined, {
				year: 'numeric',
				month: 'short',
				day: 'numeric'
			});
		} catch {
			return '';
		}
	});

	// Animate the wrapper only. The inner panel keeps its final width, including
	// when the resize observer restores a custom width during the opening frame.
	const slidePanel: (node: HTMLElement) => TransitionConfig = () => {
		if (prefersReducedMotion.current) return { duration: 0 };
		if (sidebar.isMobile) {
			return {
				duration: 220,
				easing: cubicOut,
				css: (t: number, u: number) => `opacity: ${t}; transform: translateX(${u * 2.5}rem)`
			};
		}
		return {
			duration: 260,
			easing: cubicOut,
			css: (t: number) => `width: calc(var(--panel-width) * ${t})`
		};
	};
</script>

{#snippet sourceFields()}
	{#if sourceLink || isOwnSave}
		<section class="flex min-w-0 flex-col gap-1.5">
			<div class="flex items-center justify-between gap-2">
				<h3 class="flex items-center gap-2 text-sm font-medium">
					<LinkIcon class="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
					Source URL
				</h3>
				{#if isOwnSave && sourceDraft === null}
					<Button
						variant="ghost"
						size="sm"
						class="-mr-2 h-7 text-xs"
						aria-label={sourceLink ? 'Edit source URL' : 'Add source URL'}
						onclick={editSource}
					>
						{sourceLink ? 'Edit' : 'Add'}
					</Button>
				{/if}
			</div>
			{#if isOwnSave && sourceDraft !== null}
				<form aria-label="Edit source URL" class="space-y-2" onsubmit={submitSource}>
					<Input
						type="url"
						aria-label="Source URL"
						placeholder="https://example.com"
						maxlength={2000}
						bind:ref={sourceInput}
						bind:value={sourceDraft}
						disabled={savingSource}
						onkeydown={(e) => {
							if (e.key === 'Escape') {
								e.stopPropagation();
								sourceDraft = null;
							}
						}}
					/>
					{#if sourceError}
						<p role="alert" class="text-xs text-destructive">{sourceError}</p>
					{:else}
						<p class="text-xs text-muted-foreground">
							Applies only to this save.{sourceLink ? ' Leave blank to remove the link.' : ''}
						</p>
					{/if}
					<div class="flex justify-end gap-2">
						<Button
							variant="ghost"
							size="sm"
							disabled={savingSource}
							onclick={() => (sourceDraft = null)}>Cancel</Button
						>
						<Button
							type="submit"
							size="sm"
							disabled={savingSource || sourceDraft.trim() === (save.originUrl ?? '')}
						>
							{savingSource ? 'Saving…' : sourceLink && !sourceDraft.trim() ? 'Remove' : 'Save'}
						</Button>
					</div>
				</form>
			{:else if sourceLink}
				<a
					href={sourceLink.href}
					target="_blank"
					rel="noopener noreferrer"
					class="inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
				>
					<span class="truncate">{sourceLink.hostname}</span>
					<ExternalLink class="size-3.5 shrink-0" />
				</a>
			{:else}
				<p class="text-sm text-muted-foreground">No source URL recorded.</p>
			{/if}
		</section>
	{/if}

	{#if save.originAtprotoRef || isOwnSave}
		<section class="flex min-w-0 flex-col gap-1.5">
			<div class="flex items-center justify-between gap-2">
				<h3 class="flex items-center gap-2 text-sm font-medium">
					<Network class="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
					AT Protocol source
				</h3>
				{#if isOwnSave}
					<Button
						variant="ghost"
						size="sm"
						class="-mr-2 h-7 text-xs"
						aria-label={save.originAtprotoRef
							? 'Edit AT Protocol source'
							: 'Add AT Protocol source'}
						onclick={() => (originRefDialogOpen = true)}
					>
						{save.originAtprotoRef ? 'Edit' : 'Add'}
					</Button>
				{/if}
			</div>
			{#if save.originAtprotoRef}
				<dl class="space-y-1 text-xs text-muted-foreground [&_dd]:font-mono [&_dt]:font-medium">
					<dt>Record URI</dt>
					<dd class="break-all select-text">{save.originAtprotoRef.uri}</dd>
					<dt>Record CID</dt>
					<dd class="break-all select-text">{save.originAtprotoRef.cid}</dd>
				</dl>
			{:else}
				<p class="text-sm text-muted-foreground">No AT Protocol source recorded.</p>
			{/if}
		</section>
	{/if}
{/snippet}

<svelte:window onkeydown={onKeydown} />

<!-- On mobile the panel overlays the content full-screen (fixed, out of flow) so the
     grid keeps its width; on desktop it's an in-flow flex sibling that pushes the grid. -->
<div
	{@attach observeAvailableWidth}
	class={sidebar.isMobile
		? 'fixed inset-y-0 right-0 z-50 w-full overflow-hidden'
		: 'relative h-full w-(--panel-width) shrink-0 overflow-hidden'}
	style:--panel-width={`${panelWidth}px`}
	transition:slidePanel
>
	{#if !sidebar.isMobile}
		<!-- A focusable separator is the WAI-ARIA window splitter widget. -->
		<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
		<div
			role="separator"
			tabindex="0"
			aria-label="Resize details sidebar"
			aria-orientation="vertical"
			aria-controls={panelId}
			aria-valuemin={minWidth}
			aria-valuemax={maxWidth}
			aria-valuenow={panelWidth}
			aria-valuetext={`${Math.round(panelWidth)} pixels`}
			title="Drag or use arrow keys to resize"
			class="group/resize absolute inset-y-0 left-0 z-20 flex w-3 cursor-col-resize touch-none items-center justify-center outline-none"
			onpointerdown={startResize}
			onpointermove={resize}
			onpointerup={endResize}
			onpointercancel={endResize}
			onlostpointercapture={endResize}
			onkeydown={resizeWithKeyboard}
		>
			<span
				class="relative flex h-6 w-3 items-center justify-center rounded-sm border bg-background text-muted-foreground group-hover/resize:text-foreground group-focus-visible/resize:ring-2 group-focus-visible/resize:ring-ring"
				aria-hidden="true"
			>
				<GripVertical class="size-2.5" />
			</span>
		</div>
	{/if}
	<Sidebar.Root
		side="right"
		collapsible="none"
		id={panelId}
		class="h-full w-full"
		style={sidebar.isMobile ? undefined : 'width: var(--panel-width)'}
	>
		<Tabs.Root bind:value={tab} class="flex min-h-0 flex-1 flex-col">
			<div
				class="flex items-center justify-between gap-2 p-3 pt-[calc(env(safe-area-inset-top)+0.75rem)]"
			>
				<Tabs.List class="h-[35px]!">
					<Tabs.Trigger value="details" class="h-full">Details</Tabs.Trigger>
					<Tabs.Trigger value="similar" class="h-full">Related</Tabs.Trigger>
				</Tabs.List>
				<Button variant="ghost" size="icon-sm" onclick={onClose} aria-label="Close details">
					<X class="size-4" />
				</Button>
			</div>

			<Tabs.Content
				value="details"
				class="mt-0 flex min-h-0 flex-col gap-3 overflow-y-auto px-4 pt-1 pb-6"
			>
				{#if image}
					<ImageSwipeStage
						{save}
						previous={mainPrevious}
						next={mainNext}
						enabled={sidebar.isMobile && tab === 'details'}
						onNavigate={navigateMainImage}
						onContinuePinch={(pointers) => onContinueFullScreenPinch(save, pointers)}
					>
						<LabeledMedia
							labels={save.labels}
							categories={save.viewer?.suspectedCategories}
							class="flex w-full shrink-0 justify-center"
						>
							<button
								type="button"
								class="flex w-full max-w-full cursor-zoom-in flex-col items-center {native
									? 'touch-pan-y'
									: ''}"
								onclick={() => onOpenFullScreen(save)}
								data-swipe-image
								aria-label="View image full screen"
							>
								<div
									data-detail-preview={previewSrc ? '' : undefined}
									class="relative flex max-w-full justify-center overflow-hidden md:max-w-80"
									style={`${image.width && image.height ? `width: min(100%, calc(45vh * ${image.width / image.height})); aspect-ratio: ${image.width} / ${image.height};` : ''}${previewSrc ? ` background-image: url(${JSON.stringify(previewSrc)}); background-size: contain; background-position: center; background-repeat: no-repeat;` : ''}`}
								>
									{#if imageLoading && !previewSrc}
										<Skeleton aria-hidden="true" class="absolute inset-0 h-full min-h-20 w-full" />
									{/if}
									<SaveImage
										{image}
										alt={image.alt ?? save.text ?? ''}
										sizes="22rem"
										loading="eager"
										class="max-h-[45vh] w-full object-contain {imageLoading ? 'opacity-0' : ''}"
										wrapperClass="w-full"
										style={`${image.width && image.height ? `aspect-ratio: ${image.width} / ${image.height};` : ''}${image.dominantColor ? ` background-color: ${image.dominantColor};` : ''}`}
										onLoad={markImageLoaded}
									/>
								</div>
							</button>
						</LabeledMedia>
					</ImageSwipeStage>
				{/if}

				<div class="flex w-full items-center gap-2 self-center md:max-w-80">
					<Button variant="secondary" size="sm" class="flex-1" onclick={() => onFindSimilar(save)}>
						<Sparkles class="size-4" />
						Find similar in library
					</Button>
					{#if image}
						<Button
							variant="outline"
							size="icon-sm"
							aria-label="Copy image"
							title="Copy image"
							onclick={() => copyImage(save)}
						>
							<Copy class="size-4" />
						</Button>
					{/if}
					{#if native}
						<Button
							variant="outline"
							size="icon-sm"
							aria-label="Share link"
							title="Share"
							onclick={() => shareLink(save)}
						>
							<Share2 class="size-4" />
						</Button>
					{:else}
						<Button
							variant="outline"
							size="icon-sm"
							aria-label="Copy link"
							title="Copy link"
							onclick={() => copyLink(save)}
						>
							<LinkIcon class="size-4" />
						</Button>
					{/if}
					{#if image}
						<Button
							variant="outline"
							size="icon-sm"
							aria-label="Download image"
							title="Download"
							onclick={() => downloadImage(save)}
						>
							<Download class="size-4" />
						</Button>
					{/if}
				</div>

				{#if showAtmosphereSource && save.originAtprotoRef}
					{#key save.uri + '|' + save.originAtprotoRef.uri + '|' + save.originAtprotoRef.cid}
						<SaveSourceCard
							saveUri={save.uri}
							ref={save.originAtprotoRef}
							web={sourceLink}
							active={tab === 'details'}
							details={sourceFields}
						/>
					{/key}
				{/if}

				{#if palette.length > 0}
					<section
						class="flex flex-col gap-3 rounded-xl border border-border/70 bg-card p-3.5 text-card-foreground"
					>
						<h3 class="flex items-center gap-2 text-sm font-medium">
							<Palette class="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
							Palette
						</h3>
						<div class="flex h-9 overflow-hidden rounded-md ring-1 ring-border">
							{#each palette as hex (hex)}
								<ColorMenu
									{hex}
									class="h-full flex-1 cursor-pointer transition-[filter] hover:brightness-95 dark:hover:brightness-110"
									onExplore={(h) => onColorSearch?.(h, 'explore')}
									onLibrary={(h) => onColorSearch?.(h, 'library')}
								/>
							{/each}
						</div>
					</section>
				{/if}

				<section
					class="flex flex-col gap-3 rounded-xl border border-border/70 bg-card p-3.5 text-card-foreground"
				>
					<h3 class="flex items-center gap-2 text-sm font-medium">
						<Folder class="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
						In your collections
					</h3>
					<div class="flex flex-wrap items-center gap-1.5">
						{#each savedIn as c (c.saveUri)}
							<Badge variant="secondary" class="h-7 max-w-full gap-0 p-0 text-[13px] font-normal">
								<CollectionHoverCard
									collection={c.collection ?? { uri: c.uri, name: c.name }}
									href={c.uri ? organizeCollectionPath(c.uri) : '/organize/unsorted'}
									disabled={sidebar.isMobile || !c.collection}
									side="top"
									align="center"
									open={previewUri === c.uri && !!c.uri}
									onOpenChange={(open) => setPreview(c.uri, open)}
								>
									{#snippet child({ props })}
										<a
											{...props}
											href={c.uri ? organizeCollectionPath(c.uri) : '/organize/unsorted'}
											class="flex h-full min-w-0 items-center px-2.5 transition-colors hover:bg-muted focus-visible:bg-muted focus-visible:outline-none"
										>
											<span class="truncate">{c.name}</span>
										</a>
									{/snippet}
								</CollectionHoverCard>
								<button
									type="button"
									disabled={removingSaveUri !== null}
									onclick={() => removeFrom(c)}
									aria-label="Remove from {c.name}"
									title="Remove from {c.name}"
									class="self-stretch border-l border-border px-1.75 text-muted-foreground transition-colors hover:bg-background hover:text-destructive focus-visible:bg-background focus-visible:text-destructive focus-visible:outline-none disabled:opacity-50"
								>
									<Trash2 class="size-[13px] -translate-x-px" />
								</button>
							</Badge>
						{/each}
						<CollectionSelector
							item={save}
							variant={sidebar.isMobile ? 'drawer' : 'popover'}
							{onSavesChange}
						>
							{#snippet trigger({ props })}
								<button
									{...props}
									type="button"
									class={cn(
										badgeVariants({ variant: 'outline' }),
										'h-7 cursor-pointer gap-1 border-dashed px-2.5 py-0 text-[13px] font-normal text-muted-foreground hover:bg-muted hover:text-foreground'
									)}
								>
									<Plus />
									Save to new collection
								</button>
							{/snippet}
						</CollectionSelector>
					</div>
				</section>

				<section
					class="flex flex-col gap-3 rounded-xl border border-border/70 bg-card p-3.5 text-card-foreground"
					data-other-collections
				>
					<h3 class="flex items-center gap-2 text-sm font-medium">
						<Folders class="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
						In other collections
					</h3>
					<div class="flex flex-wrap items-center gap-1.5">
						{#each otherCollections as collection (collection.uri)}
							<CollectionHoverCard
								{collection}
								disabled={sidebar.isMobile}
								side="top"
								align="center"
								showFavourite
								href={`/profile/${collection.author?.handle ?? collection.uri.split('/')[2]}/collection/${collection.uri.split('/').pop()}`}
								onFavouriteChange={(_, favouriteUri) => {
									collection.viewer = { ...collection.viewer, favourite: favouriteUri };
								}}
								open={previewUri === collection.uri}
								onOpenChange={(open) => setPreview(collection.uri, open)}
							>
								{#snippet child({ props })}
									<Badge
										{...props}
										href={`/profile/${collection.author?.handle ?? collection.uri.split('/')[2]}/collection/${collection.uri.split('/').pop()}`}
										variant="secondary"
										class="h-7 max-w-full px-2.5 text-[13px] font-normal"
									>
										<span class="truncate">{collection.name}</span>
									</Badge>
								{/snippet}
							</CollectionHoverCard>
						{/each}
					</div>
					{#if imageCollections.loading}
						<p class="text-sm text-muted-foreground">Loading collections…</p>
					{:else if imageCollections.error}
						<Button variant="ghost" size="sm" class="w-fit" onclick={imageCollections.retry}
							>Retry loading collections</Button
						>
					{:else if otherCollections.length === 0}
						<p class="text-sm text-muted-foreground">No other collections yet.</p>
					{/if}
					{#if imageCollections.hasMore && !imageCollections.error}
						<Button
							variant="ghost"
							size="sm"
							class="w-fit"
							disabled={imageCollections.loading}
							onclick={() => imageCollections.loadMore()}>Show more</Button
						>
					{/if}
				</section>

				{#if save.text}
					<section
						class="flex flex-col gap-3 rounded-xl border border-border/70 bg-card p-3.5 text-card-foreground"
					>
						<h3 class="flex items-center gap-2 text-sm font-medium">
							<StickyNote class="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
							Notes
						</h3>
						<p class="text-sm leading-relaxed break-words whitespace-pre-wrap">{save.text}</p>
					</section>
				{/if}

				{#if !showAtmosphereSource && (sourceLink || isOwnSave)}
					<section
						class="flex shrink-0 flex-col gap-3 rounded-xl border border-border/70 bg-card p-3.5 text-card-foreground"
					>
						{@render sourceFields()}
					</section>
				{/if}
				{#if hasAttribution || canAttribute}
					<section
						class="flex flex-col gap-3 rounded-xl border border-border/70 bg-card p-3.5 text-card-foreground"
					>
						<div class="flex items-center justify-between gap-2">
							<h3 class="flex items-center gap-2 text-sm font-medium">
								<BadgeInfo class="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
								Attribution
							</h3>
							{#if canAttribute}
								<Button
									variant="ghost"
									size="sm"
									class="-mr-2 h-7 text-xs"
									onclick={() => (attributionDialogOpen = true)}
								>
									{hasAttribution ? 'Edit' : 'Add'}
								</Button>
							{/if}
						</div>
						{#if !hasAttribution}
							<p class="text-sm text-muted-foreground">
								Credit the source. Applies to every collection of yours holding this image.
							</p>
						{/if}
						{#if attribution}
							<div class="flex flex-col gap-1 text-sm text-muted-foreground">
								{#if attribution.credit}<span>Credit: {attribution.credit}</span>{/if}
								{#if attribution.license}<span>License: {attribution.license}</span>{/if}
								{#if attribution.url}
									<a
										href={attribution.url}
										target="_blank"
										rel="noopener noreferrer"
										class="inline-flex items-center gap-1 hover:text-foreground"
									>
										<span class="truncate">Attribution link</span>
										<ExternalLink class="size-3 shrink-0" />
									</a>
								{/if}
							</div>
						{/if}
					</section>
				{/if}

				{#if image || labelVals.length > 0}
					<section
						class="flex flex-col gap-3 rounded-xl border border-border/70 bg-card p-3.5 text-card-foreground"
					>
						<div class="flex items-center justify-between gap-2">
							<h3 class="flex items-center gap-2 text-sm font-medium">
								<ShieldCheck class="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
								Moderation
							</h3>
							{#if canEditLabels}
								<Button
									variant="ghost"
									size="sm"
									class="-mr-2 h-7 text-xs"
									onclick={() => (labelDialogOpen = true)}
								>
									Add labels
								</Button>
							{:else}
								<Button variant="ghost" size="sm" class="-mr-2 h-7 text-xs" onclick={reportImage}>
									Report image
								</Button>
							{/if}
						</div>
						{#if labelVals.length > 0}
							<div class="flex flex-wrap gap-1">
								{#each labelVals as val (val)}
									<Badge variant="secondary" class="text-xs">{val}</Badge>
								{/each}
							</div>
						{:else}
							<p class="text-sm text-muted-foreground">
								{#if canEditLabels}
									Flag sensitive or AI-generated content. Labels can be added, not removed.
								{:else}
									Report sensitive, harmful, or AI-generated content for review.
								{/if}
							</p>
						{/if}
					</section>
				{/if}

				<section
					class="flex flex-col gap-3 rounded-xl border border-border/70 bg-card p-3.5 text-card-foreground"
				>
					<h3 class="flex items-center gap-2 text-sm font-medium">
						<Info class="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
						Info
					</h3>
					<dl class="flex flex-col gap-2 text-sm">
						{#if image?.width && image?.height}
							<div class="flex justify-between gap-2">
								<dt class="text-muted-foreground">Dimensions</dt>
								<dd>{image.width} × {image.height}</dd>
							</div>
						{/if}
						<div class="flex justify-between gap-2">
							<dt class="text-muted-foreground">Saved by</dt>
							<dd class="truncate">@{save.author.handle}</dd>
						</div>
						{#if createdAt}
							<div class="flex justify-between gap-2">
								<dt class="text-muted-foreground">Saved on</dt>
								<dd>{createdAt}</dd>
							</div>
						{/if}
					</dl>
				</section>

				{#if canEditAlt || alt}
					<section
						class="flex flex-col gap-3 rounded-xl border border-border/70 bg-card p-3.5 text-card-foreground"
					>
						<div class="flex items-center justify-between gap-2">
							<h3 class="flex items-center gap-2 text-sm font-medium">
								<Text class="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
								Alt text
							</h3>
							{#if canEditAlt}
								<Button
									variant="ghost"
									size="sm"
									class="-mr-2 h-7 text-xs"
									onclick={() => (altDialogOpen = true)}
								>
									{alt ? 'Edit' : 'Add'}
								</Button>
							{/if}
						</div>
						<p class="text-sm leading-relaxed break-words {alt ? '' : 'text-muted-foreground'}">
							{alt || 'Describe the image for people using a screen reader.'}
						</p>
					</section>
				{/if}
			</Tabs.Content>

			<Tabs.Content value="similar" class="mt-0 min-h-0 flex-1">
				<!-- Keep the browser's history/data across tab switches; only its active markup mounts. -->
				{#if relatedMounted}
					<SimilarPanel
						bind:this={relatedBrowser}
						{save}
						active={tab === 'similar'}
						onViewFullScreen={onOpenFullScreen}
						{mainPrevious}
						{mainNext}
						onMainNavigate={navigateMainImage}
						{onContinueFullScreenPinch}
						{onSavesChange}
					/>
				{/if}
			</Tabs.Content>
		</Tabs.Root>
	</Sidebar.Root>
</div>

{#if canEditAlt}
	<SaveAltDialog bind:open={altDialogOpen} {save} onSaved={(next) => (altOverride = next)} />
{/if}

{#if isOwnSave}
	<OriginAtprotoRefDialog
		bind:open={originRefDialogOpen}
		{save}
		onSaved={onOriginAtprotoRefChange}
	/>
{/if}

{#if canAttribute}
	<SaveAttributionDialog
		bind:open={attributionDialogOpen}
		{save}
		onSaved={(attr) => (attributionOverride = attr)}
	/>
{/if}

{#if canEditLabels}
	<ContentLabelDialog
		bind:open={labelDialogOpen}
		{save}
		onSaved={(added) => (addedLabels = [...addedLabels, ...added])}
	/>
{/if}

{#if reportDialogOpen}
	<ReportDialog bind:open={reportDialogOpen} {save} />
{/if}
