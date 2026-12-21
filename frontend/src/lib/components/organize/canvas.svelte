<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { BalancedMasonryGrid, Frame } from '@masonry-grid/svelte';
	import { apiFetch } from '$lib/api';
	import { resaveWithFallback } from '$lib/resave';
	import { getImageContent, type CollectionView, type SaveView } from '$lib/types';
	import type { SvelteSet } from 'svelte/reactivity';
	import { selectedSaves, selectableUris, type BulkApi } from '$lib/organize-bulk';
	import { isCropped, tileRatio } from '$lib/image-ratio';
	import { Skeleton } from '$lib/components/ui/skeleton';
	import LabeledMedia from '$lib/components/labeled-media.svelte';
	import SaveImage from '$lib/components/save-image.svelte';
	import { shouldHide } from '$lib/stores/moderation-prefs.svelte';
	import { useInfiniteScroll } from '$lib/hooks/use-infinite-scroll.svelte';
	import { useSidebar } from '$lib/components/ui/sidebar';
	import * as ContextMenu from '$lib/components/ui/context-menu';
	import * as DropdownMenu from '$lib/components/ui/dropdown-menu';
	import * as Drawer from '$lib/components/ui/drawer';
	import { drawerScrollSwipe } from '$lib/drawer-scroll-swipe';
	import { Button } from '$lib/components/ui/button';
	import CollectionSelector from '$lib/components/collection-selector.svelte';
	import CollectionCreateDialog from '$lib/components/collection-create-dialog.svelte';
	import { emitSaveRemoved, onSaveRemoved } from '$lib/stores/save-events.svelte';
	import { auth } from '$lib/stores/auth.svelte';
	import { collections } from '$lib/stores/collections.svelte';
	import { favouriteCollections } from '$lib/stores/favourites.svelte';
	import { orderCollections } from '$lib/organize-collections';
	import SectionBar from './section-bar.svelte';
	import { requireSupporter } from '$lib/stores/supporter.svelte';
	import { copyLink, copyImage, downloadImage, shareLink, saveLink } from '$lib/save-actions';
	import { isNative } from '$lib/platform';
	import { toast } from 'svelte-sonner';
	import { preferences, type LastSaveRemovalAction } from '$lib/stores/preferences.svelte';
	import { askLastSaveRemoval } from '$lib/stores/save-removal-dialog.svelte';
	import {
		isLastCollectionSave,
		removalAction,
		removeSaveRecord,
		saveLocationsInScope
	} from '$lib/save-removal';
	import ImageOff from '@lucide/svelte/icons/image-off';
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
	import EllipsisVertical from '@lucide/svelte/icons/ellipsis-vertical';
	import Scan from '@lucide/svelte/icons/scan';
	import ExternalLink from '@lucide/svelte/icons/external-link';
	import Sparkles from '@lucide/svelte/icons/sparkles';
	import FolderPlus from '@lucide/svelte/icons/folder-plus';
	import FolderInput from '@lucide/svelte/icons/folder-input';
	import Copy from '@lucide/svelte/icons/copy';
	import LinkIcon from '@lucide/svelte/icons/link';
	import Share2 from '@lucide/svelte/icons/share-2';
	import Download from '@lucide/svelte/icons/download';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import SquareCheck from '@lucide/svelte/icons/square-check';
	import Check from '@lucide/svelte/icons/check';

	let {
		selectedUri = '',
		parentUri,
		unsorted = false,
		selectedSaveUri = null,
		rightSidebarWidth,
		rightSidebarResizing,
		onSelectSave,
		onOpenFullScreen,
		onFindSimilar,
		selectMode = $bindable(false),
		selected,
		bulk = $bindable(null),
		ownContext = true,
		search = null,
		similar = null,
		color = null
	}: {
		selectedUri?: string;
		parentUri?: string;
		unsorted?: boolean;
		selectedSaveUri?: string | null;
		rightSidebarWidth: number;
		rightSidebarResizing: boolean;
		onSelectSave: (save: SaveView, sequence: SaveView[]) => void;
		onOpenFullScreen: (save: SaveView) => void;
		onFindSimilar: (save: SaveView) => void;
		// Multi-select: the mode flag (owned by the page's header toggle) and the
		// shared set of selected save URIs.
		selectMode?: boolean;
		selected: SvelteSet<string>;
		// The bulk-action API, handed up so the page can render the action bar as a
		// sibling of the rounded panel rather than inside it. Everything it needs is
		// derived from the feed, which lives here.
		bulk?: BulkApi | null;
		// False only in a favourited (someone else's) collection — gates the actions
		// that write to the viewer's own records (move/label/attribution).
		ownContext?: boolean;
		search?: { query: string; collections: string[] } | null;
		similar?: { uri: string; collections: string[] } | null;
		color?: { hex: string; collections: string[] } | null;
	} = $props();

	// The tile menu is shared between the right-click context menu and the options
	// button's dropdown. bits-ui's ContextMenu and DropdownMenu expose the same
	// Item/Sub/Separator API, so one snippet renders into either — passed the matching
	// namespace so each item wires up to its own parent menu.
	const dropdownMenu = DropdownMenu as unknown as typeof ContextMenu;
	const native = isNative();

	// Non-OK responses throw (status attached) so real failures surface as an
	// error state instead of a fake empty grid — a paid search answering "no
	// results" because the backend hiccupped would just look broken.
	async function fetchSavesPage(path: string): Promise<{ items: SaveView[]; cursor?: string }> {
		const res = await apiFetch(path);
		if (!res.ok) {
			const err = new Error(`request failed: ${res.status}`) as Error & { status?: number };
			err.status = res.status;
			throw err;
		}
		const data = await res.json();
		return { items: data.saves ?? [], cursor: data.cursor };
	}

	const feed = useInfiniteScroll<SaveView>(async (cursor) => {
		if (color) {
			const params = new URLSearchParams({ color: color.hex, library: 'true', limit: '50' });
			// With a text query too it's a hybrid search: the color filters, the text orders.
			if (search) params.set('q', search.query);
			for (const uri of color.collections) params.append('collections', uri);
			if (cursor) params.set('cursor', cursor);
			return fetchSavesPage(`/xrpc/is.currents.feed.searchSavesByColor?${params}`);
		}
		if (similar) {
			const params = new URLSearchParams({ uri: similar.uri, limit: '50' });
			for (const uri of similar.collections) params.append('collections', uri);
			if (cursor) params.set('cursor', cursor);
			return fetchSavesPage(`/xrpc/is.currents.feed.findSimilarInLibrary?${params}`);
		}
		if (search) {
			const params = new URLSearchParams({ q: search.query, limit: '50' });
			for (const uri of search.collections) params.append('collections', uri);
			if (cursor) params.set('cursor', cursor);
			return fetchSavesPage(`/xrpc/is.currents.feed.searchLibrarySaves?${params}`);
		}
		if (unsorted) {
			const params = new URLSearchParams({ actor: auth.user!.did, limit: '50' });
			if (cursor) params.set('cursor', cursor);
			return fetchSavesPage(`/xrpc/is.currents.feed.getUnsortedSaves?${params}`);
		}
		if (selectedUri) {
			const params = new URLSearchParams({ collection: selectedUri, limit: '50' });
			if (cursor) params.set('cursor', cursor);
			return fetchSavesPage(`/xrpc/is.currents.feed.getCollectionSaves?${params}`);
		}
		// No collection selected: the whole library — every saved image, deduplicated.
		const params = new URLSearchParams({ limit: '50' });
		if (cursor) params.set('cursor', cursor);
		return fetchSavesPage(`/xrpc/is.currents.feed.getLibrarySaves?${params}`);
	});

	let errorStatus = $derived((feed.error as { status?: number } | null)?.status);

	// Reload whenever the collection / search / find-similar source changes; there's
	// always something to load now (similar / search / collection / library).
	$effect(() => {
		void selectedUri;
		void unsorted;
		void search;
		void similar;
		void color;
		untrack(() => {
			feed.reset();
			feed.loadMore();
		});
	});

	let sections = $derived(
		selectedUri && !search && !color && !similar
			? orderCollections(
					(ownContext ? collections.items : favouriteCollections.tree).filter(
						(c) => c.parentUri === (parentUri || selectedUri)
					),
					preferences.organizeCollectionSort
				)
			: []
	);
	let visible = $derived(
		feed.items.filter((i) => !shouldHide(i.labels, i.viewer?.suspectedCategories))
	);
	// Search, color, hybrid, and find-similar all expose the same collection filter
	// shape. null means a regular collection/library view; [] means search across the
	// whole library.
	let resultCollectionScope = $derived(
		search?.collections ?? color?.collections ?? similar?.collections ?? null
	);
	let inSearchResults = $derived(resultCollectionScope !== null);
	let removalScope = $derived(
		resultCollectionScope ?? (unsorted ? [''] : selectedUri ? [selectedUri] : ([] as string[]))
	);
	// Moving needs one unambiguous source, and that source must be the viewer's own
	// collection (search filters may also contain favourited collections).
	let singleSourceUri = $derived.by<string | null>(() => {
		if (!inSearchResults) {
			if (unsorted) return '';
			return ownContext && selectedUri ? selectedUri : null;
		}
		if (removalScope.length !== 1) return null;
		return collections.items.some((collection) => collection.uri === removalScope[0])
			? removalScope[0]
			: null;
	});

	// ── Multi-select ──────────────────────────────────────────────────────────
	// The mode flag and the selected URI set are owned by the page (its header
	// toggle flips the mode); the canvas resolves them against the live feed and
	// runs the bulk actions that touch the feed (copy/move). The others live in
	// the action bar.
	let selectedList = $derived(selectedSaves(feed.items, selected));
	let selectableCount = $derived(selectableUris(visible).length);
	let canMove = $derived(singleSourceUri !== null);
	let canRemove = $derived(
		singleSourceUri !== null &&
			selectedList.some((item) =>
				removableSaves(item).some((save) => save.collectionUri === singleSourceUri)
			)
	);
	let removeLabel = $derived(
		singleSourceUri === '' ? 'Remove from Profile' : 'Remove from collection'
	);

	function toggleSelect(item: SaveView) {
		if (!getImageContent(item)) return; // unsupported content isn't selectable
		if (selected.has(item.uri)) selected.delete(item.uri);
		else selected.add(item.uri);
	}

	function dragToSelect(canvas: HTMLElement) {
		let drag: {
			pointerId: number;
			uri: string;
			x: number;
			y: number;
			selecting: boolean;
			moved: boolean;
		} | null = null;
		let suppressClick = false;
		const listeners = new AbortController();
		const { signal } = listeners;
		const panel = canvas.closest('main[data-slot="sidebar-inset"]');
		let scrollFrame = 0;
		let scrollDirection = 0;
		let scrollStartedAt = 0;
		let lastScrollFrame = 0;
		let scrollRemainder = 0;

		function tileUri(target: EventTarget | null) {
			const tile =
				target instanceof Element ? target.closest<HTMLElement>('button[data-uri]:enabled') : null;
			if (tile && canvas.contains(tile)) return tile.dataset.uri;
		}

		function updateSelection(uri: string | undefined, selecting: boolean) {
			if (!uri) return;
			if (selecting) selected.add(uri);
			else selected.delete(uri);
		}

		function stopAutoScroll() {
			cancelAnimationFrame(scrollFrame);
			scrollFrame = 0;
			scrollDirection = 0;
			scrollRemainder = 0;
		}

		function autoScroll(now: number) {
			scrollFrame = 0;
			if (!drag?.moved) return stopAutoScroll();

			const grid = canvas.getBoundingClientRect();
			if (
				drag.x < grid.left ||
				drag.x >= grid.right ||
				drag.y < 0 ||
				drag.y >= window.innerHeight ||
				(drag.y >= grid.top && drag.y < grid.bottom)
			) {
				return stopAutoScroll();
			}

			const direction = drag.y < grid.top ? -1 : 1;
			const bar = panel
				?.querySelector(direction === 1 ? '[data-bulk-action-bar]' : '[data-organize-header]')
				?.getBoundingClientRect();
			if (!bar?.height) return stopAutoScroll();
			const depth = (direction === 1 ? drag.y - bar.top : bar.bottom - drag.y) / bar.height;
			if (depth < 0) return stopAutoScroll();
			if (direction !== scrollDirection) {
				scrollDirection = direction;
				scrollStartedAt = lastScrollFrame = now;
				scrollRemainder = 0;
			}

			// Ease in immediately; the space beyond each bar stays at the capped speed.
			const ramp = Math.min(1, (now - scrollStartedAt) / 200);
			const speed = 36 + 384 * Math.min(1, depth) ** 2;
			scrollRemainder += (direction * speed * ramp * Math.min(now - lastScrollFrame, 32)) / 1000;
			lastScrollFrame = now;
			const pixels = Math.trunc(scrollRemainder);
			if (pixels) {
				scrollRemainder -= pixels;
				const before = canvas.scrollTop;
				canvas.scrollTop += pixels;
				if (canvas.scrollTop !== before) {
					// Keep applying the drag to the tiles entering this column under the bar.
					const y = direction === 1 ? grid.bottom - 1 : grid.top + 1;
					updateSelection(tileUri(document.elementFromPoint(drag.x, y)), drag.selecting);
				}
			}
			scrollFrame = requestAnimationFrame(autoScroll);
		}

		function stopDrag() {
			drag = null;
			stopAutoScroll();
		}

		canvas.addEventListener(
			'pointerdown',
			(event) => {
				suppressClick = false;
				if (event.pointerType !== 'mouse' || event.button !== 0) return;
				const uri = tileUri(event.target);
				drag = uri
					? {
							pointerId: event.pointerId,
							uri,
							x: event.clientX,
							y: event.clientY,
							selecting: !selected.has(uri),
							moved: false
						}
					: null;
			},
			{ signal }
		);

		window.addEventListener(
			'pointermove',
			(event) => {
				if (!drag || event.pointerId !== drag.pointerId) return;
				if (!(event.buttons & 1)) return stopDrag();
				const dx = event.clientX - drag.x;
				const dy = event.clientY - drag.y;
				const distance = Math.hypot(dx, dy);
				if (!drag.moved) {
					if (distance < 5) return; // Leave a stationary press to the tile's click handler.
					drag.moved = true;
					suppressClick = true;
					updateSelection(drag.uri, drag.selecting);
				}
				// A fast pointer can cross a whole tile between events.
				const steps = Math.max(1, Math.ceil(distance / 16));
				for (let step = 1; step <= steps; step++) {
					const target = document.elementFromPoint(
						drag.x + (dx * step) / steps,
						drag.y + (dy * step) / steps
					);
					updateSelection(tileUri(target), drag.selecting);
				}
				drag.x = event.clientX;
				drag.y = event.clientY;
				if (!scrollFrame) scrollFrame = requestAnimationFrame(autoScroll);
			},
			{ signal }
		);

		function endDrag(event: PointerEvent) {
			if (drag?.pointerId === event.pointerId) stopDrag();
		}
		window.addEventListener('pointerup', endDrag, { signal });
		window.addEventListener('pointercancel', endDrag, { signal });
		window.addEventListener('blur', stopDrag, { signal });
		document.documentElement.addEventListener('pointerleave', endDrag, { signal });
		canvas.addEventListener(
			'dragstart',
			(event) => {
				if (tileUri(event.target)) event.preventDefault();
			},
			{ signal }
		);
		canvas.addEventListener(
			'click',
			(event) => {
				if (!suppressClick || event.detail === 0) return;
				suppressClick = false;
				event.preventDefault();
				event.stopPropagation();
			},
			{ capture: true, signal }
		);

		return () => {
			stopDrag();
			listeners.abort();
		};
	}

	function selectAllLoaded() {
		for (const uri of selectableUris(visible)) selected.add(uri);
	}
	function enterSelectWith(item: SaveView) {
		selectMode = true;
		selected.clear();
		toggleSelect(item);
	}
	function exitSelect() {
		selected.clear();
		selectMode = false;
	}

	// Run an async op over `items` with at most `limit` in flight — copy/move each
	// do a PDS write per item, so a modest cap keeps the write budget in check.
	async function runBounded<T>(items: T[], limit: number, fn: (t: T) => Promise<void>) {
		const queue = [...items];
		const worker = async () => {
			for (;;) {
				const it = queue.shift();
				if (it === undefined) return;
				await fn(it);
			}
		};
		await Promise.all(Array.from({ length: Math.min(limit, queue.length) }, worker));
	}

	async function bulkCopy(dest: string) {
		const targets = selectedList;
		let ok = 0;
		let failed = 0;
		await runBounded(targets, 4, async (item) => {
			try {
				const res = await resaveWithFallback(item.uri, dest);
				if (!res.ok) throw new Error(`${res.status}`);
				ok++;
			} catch {
				failed++;
			}
		});
		if (ok > 0) toast.success(`Copied ${ok}${failed ? ` · ${failed} failed` : ''}`);
		else toast.error('Could not copy');
		exitSelect();
	}

	async function bulkMove(dest: string) {
		const sourceCollectionUri = singleSourceUri;
		if (sourceCollectionUri === null || dest === sourceCollectionUri) {
			exitSelect();
			return;
		}
		const targets = selectedList;
		let ok = 0;
		let failed = 0;
		await runBounded(targets, 4, async (item) => {
			const source = removableSaves(item).find(
				(save) => save.collectionUri === sourceCollectionUri
			);
			if (!source) {
				failed++;
				return;
			}
			const rkey = source.saveUri.split('/').pop();
			const alreadyInDest = item.viewer?.saves?.some((s) => s.collectionUri === dest);
			try {
				if (!alreadyInDest) {
					const res = await resaveWithFallback(source.saveUri, dest);
					if (!res.ok) throw new Error(`resave: ${res.status}`);
				}
				const del = await apiFetch(`/api/save/${rkey}`, { method: 'DELETE' });
				if (!del.ok) throw new Error(`delete: ${del.status}`);
				feed.removeItem(source.saveUri);
				emitSaveRemoved({ saveUri: source.saveUri, collectionUri: sourceCollectionUri });
				ok++;
			} catch {
				failed++;
			}
		});
		if (ok > 0) toast.success(`Moved ${ok}${failed ? ` · ${failed} failed` : ''}`);
		else toast.error('Could not move');
		exitSelect();
	}

	async function bulkRemove() {
		const sourceCollectionUri = singleSourceUri;
		if (sourceCollectionUri === null) return;
		const targets = selectedList;
		const lastSaveCount = targets.filter((item) => {
			const save = removableSaves(item).find(
				(candidate) => candidate.collectionUri === sourceCollectionUri
			);
			return (
				!!save && isLastCollectionSave(item.viewer?.saves ?? [], save.saveUri, sourceCollectionUri)
			);
		}).length;
		let lastSaveAction = preferences.lastSaveRemovalAction;
		if (lastSaveCount > 0 && lastSaveAction === 'ask') {
			const choice = await askLastSaveRemoval(lastSaveCount);
			if (!choice) return;
			lastSaveAction = choice;
		}
		let ok = 0;
		let failed = 0;
		let moved = 0;
		await runBounded(targets, 4, async (item) => {
			const save = removableSaves(item).find(
				(candidate) => candidate.collectionUri === sourceCollectionUri
			);
			if (!save) {
				failed++;
				return;
			}
			try {
				const action = removalAction(
					item.viewer?.saves ?? [],
					save.saveUri,
					sourceCollectionUri,
					lastSaveAction
				) as LastSaveRemovalAction;
				await removeSaveRecord(save.saveUri, save.saveUri, action);
				feed.removeItem(save.saveUri);
				emitSaveRemoved({ saveUri: save.saveUri, collectionUri: sourceCollectionUri });
				if (action === 'move-to-profile') moved++;
				ok++;
			} catch {
				failed++;
			}
		});
		if (ok > 0) {
			toast.success(
				`Removed ${ok}${moved ? ` · ${moved} kept in Profile` : ''}${failed ? ` · ${failed} failed` : ''}`
			);
		} else toast.error('Could not remove from collection');
		if (failed) {
			feed.reset();
			feed.loadMore();
		}
		exitSelect();
	}

	// Hand the bulk API up once, as getters — the values behind them are $derived,
	// so the object stays live without an effect re-assigning it.
	bulk = {
		get saves() {
			return selectedList;
		},
		get selectableCount() {
			return selectableCount;
		},
		get canMove() {
			return canMove;
		},
		get canRemove() {
			return canRemove;
		},
		get removeLabel() {
			return removeLabel;
		},
		onSelectAll: selectAllLoaded,
		onClear: () => selected.clear(),
		onExit: exitSelect,
		onCopy: bulkCopy,
		onMove: bulkMove,
		onRemove: bulkRemove
	};

	// ── Context-menu actions ──────────────────────────────────────────────────
	// Mobile "Copy/Move to collection" opens a shared drawer (desktop uses an inline
	// submenu). Copy shows the multi-select membership list; move shows a destination
	// picker.
	let drawerTarget = $state<SaveView | null>(null);
	let drawerOpen = $state(false);
	let drawerMode = $state<'copy' | 'move'>('copy');
	let createCollectionOpen = $state(false);
	let createCollectionParent = $state<CollectionView | null>(null);
	let collectionCreated = $state<((collection: CollectionView) => void) | null>(null);
	let contextMenuUri = $state<string | null>(null);
	let dropdownMenuUri = $state<string | null>(null);
	async function openCreateCollection(
		parent: CollectionView | null,
		onCreated: (collection: CollectionView) => void
	) {
		createCollectionParent = parent;
		collectionCreated = onCreated;
		contextMenuUri = null;
		dropdownMenuUri = null;
		await tick();
		createCollectionOpen = true;
	}
	function openCopyDrawer(item: SaveView) {
		drawerTarget = item;
		drawerMode = 'copy';
		drawerOpen = true;
	}
	function openMoveDrawer(item: SaveView) {
		drawerTarget = item;
		drawerMode = 'move';
		drawerOpen = true;
	}
	function onItemSavesChange(item: SaveView, saves: { collectionUri: string; saveUri: string }[]) {
		item.viewer = { ...(item.viewer ?? {}), saves };
	}

	function collectionName(uri: string) {
		if (uri === '') return 'Profile (unsorted)';
		return collections.items.find((c) => c.uri === uri)?.name ?? 'collection';
	}

	function removableSaves(item: SaveView) {
		const saves = item.viewer?.saves ?? [];
		if (inSearchResults) return saveLocationsInScope(saves, removalScope);
		if (unsorted) {
			const save = saves.find((candidate) => candidate.collectionUri === '');
			return save ? [save] : [];
		}
		if (selectedUri) {
			const save = saves.find((candidate) => candidate.collectionUri === selectedUri);
			return save ? [save] : [];
		}
		return saves;
	}

	function canMoveItem(item: SaveView) {
		return (
			singleSourceUri !== null &&
			removableSaves(item).some((save) => save.collectionUri === singleSourceUri)
		);
	}

	async function removeFromCollection(item: SaveView, collectionUri = selectedUri) {
		const save = removableSaves(item).find((s) => s.collectionUri === collectionUri);
		if (!save) return;
		const saves = item.viewer?.saves ?? [];
		let action = removalAction(
			saves,
			save.saveUri,
			collectionUri,
			preferences.lastSaveRemovalAction
		);
		if (action === 'ask') {
			const choice = await askLastSaveRemoval();
			if (!choice) return;
			action = choice;
		}
		try {
			const movedSaveUri = await removeSaveRecord(
				save.saveUri,
				save.saveUri,
				action as LastSaveRemovalAction
			);
			const remaining = [
				...saves.filter((candidate) => candidate.saveUri !== save.saveUri),
				...(movedSaveUri ? [{ collectionUri: '', saveUri: movedSaveUri }] : [])
			];
			if (inSearchResults) {
				// Search rows are save records rather than deduplicated images. Remove only
				// the chosen source row; another selected membership remains as its own row.
				feed.removeItem(save.saveUri);
				item.viewer = { ...(item.viewer ?? {}), saves: remaining };
			} else if (unsorted || selectedUri || remaining.length === 0) {
				feed.removeItem(item.uri);
			} else {
				// My library is deduplicated: another membership keeps the tile visible.
				item.viewer = { ...(item.viewer ?? {}), saves: remaining };
			}
			emitSaveRemoved({ saveUri: save.saveUri, collectionUri });
			toast.success(
				action === 'move-to-profile'
					? 'Moved to your profile'
					: `Removed from ${collectionName(collectionUri)}`
			);
		} catch {
			toast.error('Could not remove from collection');
			feed.reset();
			feed.loadMore();
		}
	}

	// Move relocates this save's record to another collection ('' = unsorted/profile).
	// It resaves into the destination first — so CreateResave inherits the original
	// createdAt from the still-present source — then deletes the source. If the image
	// is already in the destination, a resave would duplicate it, so just drop the
	// source instead.
	async function moveToCollection(item: SaveView, collectionUri: string) {
		const sourceCollectionUri = singleSourceUri;
		if (sourceCollectionUri === null || collectionUri === sourceCollectionUri) return;
		const source = removableSaves(item).find((save) => save.collectionUri === sourceCollectionUri);
		if (!source) return;
		const rkey = source.saveUri.split('/').pop();
		const alreadyInDest = item.viewer?.saves?.some((s) => s.collectionUri === collectionUri);
		feed.removeItem(source.saveUri); // optimistic: leaves the source collection/search row
		try {
			if (!alreadyInDest) {
				const res = await resaveWithFallback(source.saveUri, collectionUri);
				if (!res.ok) throw new Error(`resave: ${res.status}`);
			}
			const del = await apiFetch(`/api/save/${rkey}`, { method: 'DELETE' });
			if (!del.ok) throw new Error(`delete: ${del.status}`);
			emitSaveRemoved({ saveUri: source.saveUri, collectionUri: sourceCollectionUri });
			toast.success('Moved');
		} catch {
			toast.error('Could not move');
			feed.reset();
			feed.loadMore();
		}
	}

	// Drop a tile when its save is removed elsewhere (the detail sidebar's selector, or
	// this menu's inline "Copy to collection" toggling the current collection off).
	$effect(() =>
		onSaveRemoved((e) => {
			if (
				(inSearchResults &&
					(removalScope.length === 0 || removalScope.includes(e.collectionUri))) ||
				(!inSearchResults &&
					((unsorted && e.collectionUri === '') ||
						(selectedUri && e.collectionUri === selectedUri)))
			) {
				feed.removeItem(e.saveUri);
			}
		})
	);

	// Preload at the sentinel; scrolling also advances pages if the observer misses it.
	let scrollEl = $state<HTMLDivElement>();
	let sentinel = $state<HTMLDivElement>();
	function loadNearBottom() {
		if (scrollEl && scrollEl.scrollHeight - scrollEl.scrollTop - scrollEl.clientHeight <= 1200) {
			void feed.loadMore();
		}
	}
	$effect(() => {
		if (!sentinel || !scrollEl) return;
		const observer = new IntersectionObserver(
			(entries) => {
				if (entries[0].isIntersecting) feed.loadMore();
			},
			{ root: scrollEl, rootMargin: '1200px 0px' }
		);
		observer.observe(sentinel);
		return () => observer.disconnect();
	});

	let containerWidth = $state<number>();
	const gap = 12;
	let frameWidth = $derived(
		containerWidth !== undefined && containerWidth < 560
			? Math.max(120, Math.floor((containerWidth - gap - 2) / 2))
			: 200
	);

	const skeletonShapes: Array<[number, number]> = [
		[3, 4],
		[2, 3],
		[4, 5],
		[1, 1],
		[3, 5],
		[4, 3],
		[3, 4],
		[5, 7],
		[2, 3],
		[4, 5],
		[1, 1],
		[3, 4]
	];

	// ── Scroll anchoring across reflows ───────────────────────────────────────
	// Opening/closing a sidebar changes the grid width, so the masonry reflows
	// (the column count changes) and the same scroll offset would show different
	// images. We pin a reference tile to its pre-reflow viewport offset for the
	// duration of the animation: the clicked image when the detail panel opens,
	// otherwise the top-left image that's visible from its top edge.
	const sidebar = useSidebar();
	let anchorRaf: number | undefined;

	function tileTop(el: HTMLElement, sc: HTMLElement): number {
		return el.getBoundingClientRect().top - sc.getBoundingClientRect().top;
	}
	function tileByUri(uri: string): HTMLElement | null {
		if (!scrollEl) return null;
		for (const el of scrollEl.querySelectorAll<HTMLElement>('[data-uri]')) {
			if (el.dataset.uri === uri) return el;
		}
		return null;
	}
	function topLeftVisibleUri(): string | null {
		if (!scrollEl) return null;
		const { top, bottom } = scrollEl.getBoundingClientRect();
		let best: { uri: string; top: number; left: number } | null = null;
		for (const el of scrollEl.querySelectorAll<HTMLElement>('[data-uri]')) {
			const r = el.getBoundingClientRect();
			if (r.top < top - 1 || r.top >= bottom) continue;
			if (!best || r.top < best.top - 1 || (r.top <= best.top + 1 && r.left < best.left)) {
				best = { uri: el.dataset.uri ?? '', top: r.top, left: r.left };
			}
		}
		return best?.uri || null;
	}
	// Pin a tile's top to `recorded` (its pre-reflow viewport offset) every frame
	// for a fixed window covering the width animation plus the masonry reflow that
	// can land just after it — no early exit, since the column-count change can
	// happen late in the animation.
	function startPin(el: HTMLElement, sc: HTMLElement, recorded: number) {
		if (anchorRaf) cancelAnimationFrame(anchorRaf);
		const start = performance.now();
		let stable = 0;
		const tick = () => {
			if (!el.isConnected) {
				anchorRaf = undefined;
				return;
			}
			const delta = tileTop(el, sc) - recorded;
			if (Math.abs(delta) >= 0.5) {
				sc.scrollTop += delta;
				stable = 0;
			} else {
				stable++;
			}
			// Run at least through the animation (so we don't stop before the
			// column-count reflow lands), then keep going until the layout has held
			// for a few frames; capped so we never run away.
			const elapsed = performance.now() - start;
			const done = elapsed >= 900 || (elapsed >= 300 && stable >= 5);
			anchorRaf = done ? undefined : requestAnimationFrame(tick);
		};
		anchorRaf = requestAnimationFrame(tick);
	}
	function captureTopLeft() {
		const sc = scrollEl;
		const uri = topLeftVisibleUri();
		const el = uri ? tileByUri(uri) : null;
		return el && sc ? { el, sc, top: tileTop(el, sc) } : null;
	}
	function pinTopLeft(anchor = captureTopLeft()) {
		if (anchor) startPin(anchor.el, anchor.sc, anchor.top);
	}

	let previousWidth: number | undefined;
	let resizeAnchor: ReturnType<typeof captureTopLeft> = null;
	$effect.pre(() => {
		const width = rightSidebarWidth;
		const resizing = rightSidebarResizing;
		untrack(() => {
			if (!resizing) resizeAnchor = null;
			const changed = previousWidth !== undefined && width !== previousWidth;
			previousWidth = width;
			if (!changed) return;
			// Capture before the new width changes the layout. Keep that same tile
			// across drag events, even when the user pauses with the grip held.
			if (resizing) resizeAnchor ??= captureTopLeft();
			pinTopLeft(resizing ? resizeAnchor : captureTopLeft());
		});
	});
	// Open: capture the clicked tile's offset BEFORE opening — mounting the panel
	// reflows the grid immediately, so the post-open layout is already wrong.
	function selectTile(event: MouseEvent, item: SaveView) {
		// The click generated when a long-press ends belongs to the menu gesture.
		if (contextMenuUri !== null) {
			event.preventDefault();
			event.stopPropagation();
			return;
		}
		if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0)
			return;
		event.preventDefault();
		const el = scrollEl ? tileByUri(item.uri) : null;
		const recorded = el && scrollEl ? tileTop(el, scrollEl) : null;
		onSelectSave(item, visible.slice());
		if (el && scrollEl && recorded !== null) startPin(el, scrollEl, recorded);
	}

	// Closing and left-sidebar toggles are caught here; opening is handled in
	// selectTile (it needs the pre-open offset).
	let prevSelected: string | null = null;
	let prevSidebarState = sidebar.state;
	$effect(() => {
		const cur = selectedSaveUri ?? null;
		const state = sidebar.state;
		untrack(() => {
			if (cur !== prevSelected) {
				if (!cur && prevSelected) pinTopLeft();
				else if (cur && prevSelected) {
					if (anchorRaf) cancelAnimationFrame(anchorRaf);
					anchorRaf = undefined;
					tileByUri(cur)?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
				}
				prevSelected = cur;
			}
			if (state !== prevSidebarState) {
				pinTopLeft();
				prevSidebarState = state;
			}
		});
	});
	$effect(() => () => {
		if (anchorRaf) cancelAnimationFrame(anchorRaf);
	});
</script>

{#snippet menuItems(Menu: typeof ContextMenu, item: SaveView)}
	<Menu.Item onSelect={() => enterSelectWith(item)}>
		<SquareCheck />
		Select
	</Menu.Item>
	<Menu.Item disabled={!getImageContent(item)} onSelect={() => onOpenFullScreen(item)}>
		<Scan />
		View full screen
	</Menu.Item>
	{#if !native}
		<Menu.Item onSelect={() => window.open(saveLink(item), '_blank', 'noopener,noreferrer')}>
			<ExternalLink />
			Open in new tab
		</Menu.Item>
	{/if}
	<Menu.Item onSelect={() => onFindSimilar(item)}>
		<Sparkles />
		Find similar in library
	</Menu.Item>
	<Menu.Separator />
	{#if sidebar.isMobile}
		<Menu.Item onSelect={() => openCopyDrawer(item)}>
			<FolderPlus />
			Copy to collection…
		</Menu.Item>
	{:else}
		<Menu.Sub>
			<Menu.SubTrigger class="gap-2.5">
				<FolderPlus />
				Copy to collection
			</Menu.SubTrigger>
			<!-- Scroll on an inner div so the SubContent's frosted background (tint +
			     backdrop-blur) stays fixed and covers every row; scrolling the panel
			     itself drags the blur layer away, leaving revealed rows see-through. -->
			<Menu.SubContent class="w-64 overflow-hidden rounded-collection-panel p-0">
				<div class="scrollbar-hide max-h-[50vh] overflow-y-auto p-1.5">
					<CollectionSelector
						{item}
						variant="inline"
						onCreateCollection={openCreateCollection}
						onSavesChange={(saves) => onItemSavesChange(item, saves)}
					/>
				</div>
			</Menu.SubContent>
		</Menu.Sub>
	{/if}
	<!-- Move needs one owned source collection: a collection view, or a search
	     filtered to exactly one of the viewer's collections. -->
	{#if canMoveItem(item)}
		{#if sidebar.isMobile}
			<Menu.Item onSelect={() => openMoveDrawer(item)}>
				<FolderInput />
				Move to collection…
			</Menu.Item>
		{:else}
			<Menu.Sub>
				<Menu.SubTrigger class="gap-2.5">
					<FolderInput />
					Move to collection
				</Menu.SubTrigger>
				<Menu.SubContent class="w-64 overflow-hidden rounded-collection-panel p-0">
					<div class="scrollbar-hide max-h-[50vh] overflow-y-auto p-1.5">
						<CollectionSelector
							variant="inline"
							onCreateCollection={openCreateCollection}
							onSelect={(uri) => moveToCollection(item, uri)}
						/>
					</div>
				</Menu.SubContent>
			</Menu.Sub>
		{/if}
	{/if}
	<Menu.Item onSelect={() => copyImage(item)}>
		<Copy />
		Copy image
	</Menu.Item>
	{#if native}
		<Menu.Item onSelect={() => shareLink(item)}>
			<Share2 />
			Share
		</Menu.Item>
	{:else}
		<Menu.Item onSelect={() => copyLink(item)}>
			<LinkIcon />
			Copy link
		</Menu.Item>
	{/if}
	<Menu.Item onSelect={() => downloadImage(item)}>
		<Download />
		Download
	</Menu.Item>
	{#if removableSaves(item).length > 0}
		<Menu.Separator />
		{#if removableSaves(item).length === 1}
			<Menu.Item
				variant="destructive"
				onSelect={() => removeFromCollection(item, removableSaves(item)[0].collectionUri)}
			>
				<Trash2 />
				Remove from {collectionName(removableSaves(item)[0].collectionUri)}
			</Menu.Item>
		{:else if sidebar.isMobile}
			{#each removableSaves(item) as saved (saved.saveUri)}
				<Menu.Item
					variant="destructive"
					onSelect={() => removeFromCollection(item, saved.collectionUri)}
				>
					<Trash2 />
					Remove from {collectionName(saved.collectionUri)}
				</Menu.Item>
			{/each}
		{:else}
			<Menu.Sub>
				<Menu.SubTrigger class="gap-2.5 text-destructive focus:text-destructive">
					<Trash2 />
					Remove from…
				</Menu.SubTrigger>
				<Menu.SubContent class="w-56">
					{#each removableSaves(item) as saved (saved.saveUri)}
						<Menu.Item
							variant="destructive"
							onSelect={() => removeFromCollection(item, saved.collectionUri)}
						>
							<Trash2 />
							{collectionName(saved.collectionUri)}
						</Menu.Item>
					{/each}
				</Menu.SubContent>
			</Menu.Sub>
		{/if}
	{/if}
{/snippet}

{#snippet tileMedia(
	item: SaveView,
	image: ReturnType<typeof getImageContent>,
	ratio: { width: number; height: number }
)}
	<LabeledMedia labels={item.labels} categories={item.viewer?.suspectedCategories}>
		{#if image}
			<SaveImage
				{image}
				variant="grid"
				alt={image.alt ?? item.text ?? ''}
				class="w-full {isCropped(image.width, image.height) ? 'object-cover object-top' : ''}"
				wrapperClass="block w-full"
				overlayFit={isCropped(image.width, image.height)
					? 'object-cover object-top'
					: 'object-contain'}
				style={image.width && image.height
					? `aspect-ratio: ${ratio.width} / ${ratio.height}`
					: undefined}
			/>
		{:else}
			<div
				class="flex items-center justify-center bg-muted text-xs text-muted-foreground"
				style="aspect-ratio: 3 / 4;"
			>
				Unsupported content
			</div>
		{/if}
	</LabeledMedia>
{/snippet}

{#if sections.length}
	<!-- The section panel expands over the grid without resizing its scrollport. -->
	<div class="h-0 shrink-0">
		{#key parentUri || selectedUri}
			<SectionBar
				{sections}
				selectedUri={parentUri ? selectedUri : ''}
				empty={!feed.loading && !feed.error && !visible.length}
			/>
		{/key}
	</div>
{/if}

<!-- overflow-anchor:none disables the browser's native scroll anchoring, which
     misfires on the masonry's transform-based layout; we anchor manually instead. -->
<div
	bind:this={scrollEl}
	{@attach selectMode ? dragToSelect : null}
	data-organize-scroll
	onscroll={loadNearBottom}
	class="min-h-0 flex-1 overflow-y-auto px-4 pb-[calc(env(safe-area-inset-bottom)+5.5rem)] [overflow-anchor:none] md:pb-4 {sections.length
		? 'scroll-pt-22 [mask-image:linear-gradient(to_bottom,rgba(0,0,0,0.12),black_3.5rem)] pt-22'
		: 'pt-4'}"
>
	{#if feed.error && visible.length === 0}
		<div
			class="flex h-full flex-col items-center justify-center gap-2 text-center text-sm text-muted-foreground"
		>
			<TriangleAlert class="size-6" />
			{#if errorStatus === 401}
				<p>Your session has expired.</p>
				<Button href="/login" variant="outline" size="sm" class="mt-1">Log in again</Button>
			{:else if errorStatus === 403}
				<!-- Reachable by revisiting a `?color=` URL after the free trial colors
				     are spent — the gate runs before navigating, not on a cold load. -->
				<p>
					{#if color}
						You’ve used your free color searches.
					{:else}
						This is a supporter feature.
					{/if}
				</p>
				<Button
					variant="outline"
					size="sm"
					class="mt-1"
					onclick={() =>
						void requireSupporter(
							color ? 'color_search' : similar ? 'similar_library' : 'library_search'
						)}
				>
					Become a supporter
				</Button>
			{:else}
				<p>
					{#if search || color}
						Couldn't run the search.
					{:else if similar}
						Couldn't load similar images.
					{:else}
						Couldn't load your images.
					{/if}
				</p>
				<Button variant="outline" size="sm" class="mt-1" onclick={() => feed.retry()}>
					Try again
				</Button>
			{/if}
		</div>
	{:else if visible.length === 0 && !feed.loading}
		<div
			class="flex h-full flex-col items-center justify-center gap-2 text-center text-sm text-muted-foreground"
		>
			<ImageOff class="size-6" />
			<p>
				{#if color && search}
					No “{search.query}” images in this color. Try a broader color or drop the text.
				{:else if color}
					No images matching this color in your library.
				{:else if similar}
					No similar images in your library.
				{:else if search}
					No results for “{search.query}”.
				{:else if unsorted}
					No unsorted saves yet.
				{:else if parentUri}
					No images in this section yet.
				{:else if sections.length}
					No images saved directly here. Open a section above to see its images.
				{:else if selectedUri}
					No images in this collection yet.
				{:else}
					You haven't saved any images yet.
				{/if}
			</p>
			{#if !similar && !search && !color && !selectedUri && !unsorted}
				<Button href="/explore" variant="outline" size="sm" class="mt-1">Go to explore mode</Button>
			{/if}
		</div>
	{:else}
		<div bind:clientWidth={containerWidth}>
			<!-- Leave room for selection and keyboard focus outlines on edge tiles. -->
			<BalancedMasonryGrid {frameWidth} {gap} style="overflow: visible;">
				{#each visible as item (item.uri)}
					{@const image = getImageContent(item)}
					{@const ratio = tileRatio(image?.width, image?.height)}
					<Frame width={ratio.width} height={ratio.height}>
						<div class="group relative h-full w-full">
							{#if selectMode}
								{@const isSel = selected.has(item.uri)}
								{@const ok = !!image}
								<button
									type="button"
									data-uri={item.uri}
									disabled={!ok}
									aria-pressed={isSel}
									onclick={() => toggleSelect(item)}
									class="relative block h-full w-full overflow-hidden rounded-3xl select-none {ok
										? 'cursor-pointer'
										: 'cursor-not-allowed'}"
									style={image?.dominantColor
										? `background-color: ${image.dominantColor}`
										: undefined}
								>
									{@render tileMedia(item, image, ratio)}
									{#if ok}
										<div
											class="absolute inset-0 rounded-3xl transition-colors {isSel
												? 'bg-primary/20 ring-2 ring-primary ring-inset'
												: 'group-hover:bg-black/10'}"
										></div>
										<div
											class="absolute top-2 left-2 flex size-6 items-center justify-center rounded-full border-2 transition-colors {isSel
												? 'border-primary bg-primary text-primary-foreground'
												: 'border-white/90 bg-black/30'}"
										>
											{#if isSel}<Check class="size-4" />{/if}
										</div>
									{/if}
								</button>
							{:else}
								<ContextMenu.Root
									open={contextMenuUri === item.uri}
									onOpenChange={(open) => (contextMenuUri = open ? item.uri : null)}
								>
									<ContextMenu.Trigger>
										{#snippet child({ props })}
											<a
												{...props}
												href="/profile/{item.author.handle}/save/{item.uri.split('/').pop()}"
												draggable="false"
												data-uri={item.uri}
												aria-current={selectedSaveUri === item.uri ? 'true' : undefined}
												onclick={(event) => selectTile(event, item)}
												class="relative block h-full w-full cursor-pointer overflow-hidden rounded-3xl ring-primary transition-shadow select-none [-webkit-touch-callout:none] aria-[current=true]:ring-2"
												style={image?.dominantColor
													? `background-color: ${image.dominantColor}`
													: undefined}
											>
												{@render tileMedia(item, image, ratio)}
												<span
													aria-hidden="true"
													class="pointer-events-none absolute inset-0 bg-black/20 opacity-0 transition-opacity duration-300 group-hover:opacity-100 group-has-[:focus-visible]:opacity-100"
												></span>
											</a>
										{/snippet}
									</ContextMenu.Trigger>
									<!-- overflow-*-visible so the collection submenus (which render
									     inside the content and open to the side) aren't clipped by the
									     menu's default overflow-x-hidden/overflow-y-auto. -->
									<ContextMenu.Content class="w-56 overflow-x-visible overflow-y-visible">
										{@render menuItems(ContextMenu, item)}
									</ContextMenu.Content>
								</ContextMenu.Root>
								<!-- Options button: opens the same menu as right-click, anchored to the button.
								     Always visible on touch (no hover), revealed on hover on desktop, and kept
								     visible while its menu is open. -->
								<DropdownMenu.Root
									open={dropdownMenuUri === item.uri}
									onOpenChange={(open) => (dropdownMenuUri = open ? item.uri : null)}
								>
									<DropdownMenu.Trigger>
										{#snippet child({ props })}
											<Button
												{...props}
												variant="secondary"
												size="icon-sm"
												aria-label="Options"
												class="absolute right-2 bottom-2 aria-expanded:opacity-100 md:opacity-0 md:group-hover:opacity-100"
											>
												<EllipsisVertical />
											</Button>
										{/snippet}
									</DropdownMenu.Trigger>
									<DropdownMenu.Content
										align="end"
										class="w-56 overflow-x-visible overflow-y-visible"
									>
										{@render menuItems(dropdownMenu, item)}
									</DropdownMenu.Content>
								</DropdownMenu.Root>
							{/if}
						</div>
					</Frame>
				{/each}
				{#if feed.loading}
					{#each skeletonShapes as [w, h], i (i)}
						<Frame width={w} height={h}>
							<Skeleton class="h-full w-full rounded-3xl" />
						</Frame>
					{/each}
				{/if}
			</BalancedMasonryGrid>
		</div>
		{#if feed.error}
			<!-- A later page failed while earlier results are showing. -->
			<div class="flex items-center justify-center gap-3 py-6 text-sm text-muted-foreground">
				<span>Couldn't load more.</span>
				<Button variant="outline" size="sm" onclick={() => feed.retry()}>Try again</Button>
			</div>
		{:else if feed.hasMore}
			<div bind:this={sentinel} class="flex justify-center py-6">
				<Button variant="outline" size="sm" onclick={feed.loadMore} disabled={feed.loading}>
					{feed.loading ? 'Loading…' : 'Load more'}
				</Button>
			</div>
		{/if}
	{/if}
</div>

<CollectionCreateDialog
	bind:open={createCollectionOpen}
	parent={createCollectionParent?.uri}
	parentName={createCollectionParent?.name}
	onCreated={(collection) => collectionCreated?.(collection)}
/>

<!-- Mobile "Copy/Move to collection": a shared bottom drawer (desktop uses the inline submenu). -->
<Drawer.Root bind:open={drawerOpen}>
	<Drawer.Content class="before:rounded-collection-drawer">
		<Drawer.Header>
			<Drawer.Title
				>{drawerMode === 'move' ? 'Move to collection' : 'Copy to collection'}</Drawer.Title
			>
			<Drawer.Description>
				{drawerMode === 'move' ? 'Pick a destination collection.' : 'Pick one or more collections.'}
			</Drawer.Description>
		</Drawer.Header>
		<div
			class="max-h-[60vh] touch-auto overflow-y-auto overscroll-contain p-1.5"
			use:drawerScrollSwipe={() => (drawerOpen = false)}
		>
			{#if drawerTarget}
				{#if drawerMode === 'move'}
					<CollectionSelector
						variant="inline"
						onSelect={(uri) => {
							if (drawerTarget) moveToCollection(drawerTarget, uri);
							drawerOpen = false;
						}}
					/>
				{:else}
					<CollectionSelector
						item={drawerTarget}
						variant="inline"
						onSavesChange={(saves) => drawerTarget && onItemSavesChange(drawerTarget, saves)}
					/>
				{/if}
			{/if}
		</div>
		<Drawer.Footer class="px-1.5 pb-1.5">
			<Drawer.Close>
				{#snippet child({ props })}
					<Button {...props} variant="outline">Done</Button>
				{/snippet}
			</Drawer.Close>
		</Drawer.Footer>
	</Drawer.Content>
</Drawer.Root>
