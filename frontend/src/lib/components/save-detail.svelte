<script lang="ts">
	import { recordInteraction } from '$lib/experiment';
	import AccountSafety from './account-safety.svelte';
	let safetyAction = $state('');
	import { untrack } from 'svelte';
	import { SvelteMap } from 'svelte/reactivity';
	import { goto, replaceState } from '$app/navigation';
	import { page } from '$app/state';
	import { fade, fly } from 'svelte/transition';
	import { prefersReducedMotion } from 'svelte/motion';
	import { cubicOut } from 'svelte/easing';
	import { apiFetch } from '$lib/api';
	import { detailNavigation } from '$lib/save-detail-navigation.svelte';
	import ModeTabs from '$lib/components/mode-tabs.svelte';
	import TopBar from '$lib/components/top-bar.svelte';
	import { Button } from '$lib/components/ui/button';
	import * as Drawer from '$lib/components/ui/drawer';
	import * as Accordion from '$lib/components/ui/accordion';
	import * as Item from '$lib/components/ui/item';
	import { Badge } from '$lib/components/ui/badge';
	import { Spinner } from '$lib/components/ui/spinner';
	import FavouriteToggle from '$lib/components/favourite-toggle.svelte';
	import CollectionHoverCard from '$lib/components/collection-hover-card.svelte';
	import SupporterBadge from '$lib/components/supporter-badge.svelte';
	import { auth } from '$lib/stores/auth.svelte';
	import { collections } from '$lib/stores/collections.svelte';
	import { promptLogin } from '$lib/stores/login-prompt.svelte';
	import CollectionSelector from '$lib/components/collection-selector.svelte';
	import LabeledMedia from '$lib/components/labeled-media.svelte';
	import SaveImage from '$lib/components/save-image.svelte';
	import ImageFocusDialog from '$lib/components/image-focus-dialog.svelte';
	import ImageActionGrid from '$lib/components/image-action-grid.svelte';
	import ImageActionMenu from '$lib/components/image-action-menu.svelte';
	import MasonryGrid from '$lib/components/masonry-grid.svelte';
	import ReportDialog from '$lib/components/report-dialog.svelte';
	import SaveAttributionDialog from '$lib/components/save-attribution-dialog.svelte';
	import ContentLabelDialog from '$lib/components/content-label-dialog.svelte';
	import { shouldHide, previewVisibility } from '$lib/stores/moderation-prefs.svelte';
	import { openSettings } from '$lib/stores/settings.svelte';
	import { useInfiniteScroll } from '$lib/hooks/use-infinite-scroll.svelte';
	import { IsMobile } from '$lib/hooks/is-mobile.svelte';
	import { isLongImage } from '$lib/image-ratio';
	import { extendSaveSequence, neighbourSave, savesAfter } from '$lib/save-sequence.svelte';
	import { swipe } from '$lib/swipe';
	import { bunnyImageUrl } from '$lib/image-url';
	import { isNative } from '$lib/platform';
	import ArrowLeft from '@lucide/svelte/icons/arrow-left';
	import ArrowDown from '@lucide/svelte/icons/arrow-down';
	import ChevronUp from '@lucide/svelte/icons/chevron-up';
	import ExternalLink from '@lucide/svelte/icons/external-link';
	import EyeOff from '@lucide/svelte/icons/eye-off';
	import EllipsisVertical from '@lucide/svelte/icons/ellipsis-vertical';
	import Tag from '@lucide/svelte/icons/tag';
	import Star from '@lucide/svelte/icons/star';
	import {
		getImageContent,
		type CollectionView,
		type ImageContentView,
		type SaveAttribution,
		type SaveView
	} from '$lib/types';

	interface Props {
		save: SaveView;
		onClose?: () => void;
		scrollRoot?: HTMLElement;
		active?: boolean;
		rendered?: boolean;
	}

	let { save, onClose, scrollRoot, active = true, rendered = true }: Props = $props();
	let hydratedSave = $state<SaveView | null>(null);
	// Guarded on the uri rather than cleared when `save` changes: an effect runs *after*
	// the DOM has been updated, so clearing it there left one frame in which `save` was
	// already the new image while `hydratedSave` still held the previous one. On a swipe
	// that painted the old picture back at the centre of the stage the moment the swap
	// landed — the image looking like it hadn't changed — and pointed prev/next at the
	// old image's neighbours while it lasted.
	let currentSave = $derived(hydratedSave?.uri === save.uri ? hydratedSave : save);
	// Effects that only care about *which* save is open key off this, not off
	// `currentSave` itself: hydration swaps in a new object with the same uri, and keying
	// on the object re-ran everything below (a second related-saves fetch per image).
	let currentUri = $derived(currentSave.uri);
	let image = $derived(getImageContent(currentSave));
	// Past a few multiples of its width, fitting an image by height leaves an
	// unreadable sliver — those render at full width and scroll instead.
	let long = $derived(isLongImage(image?.width, image?.height));
	// Match the pane padding, info column and contain height below. The browser
	// applies device pixel density to this CSS width when choosing a CDN variant.
	function detailSizes(image: ImageContentView, mobile: boolean) {
		const pane = mobile ? 'calc(100vw - 1rem)' : 'calc(100vw - min(100vw / 3, 400px) - 2rem)';
		const { width, height } = image;
		if (!width || !height || isLongImage(width, height)) return pane;
		const maxHeight = mobile ? '65dvh' : '(100vh - 2rem)';
		return `min(${pane}, ${width}px, calc(${maxHeight} * ${width / height}))`;
	}

	let hiddenByPrefs = $derived(
		shouldHide(currentSave.labels, currentSave.viewer?.suspectedCategories)
	);
	// Render the source only as an http(s) link — guards a "javascript:"/"data:"
	// originUrl (defense in depth; the appview validates the scheme on write).
	let sourceLink = $derived.by(() => {
		const u = currentSave.originUrl;
		if (!u) return null;
		try {
			const p = new URL(u);
			return p.protocol === 'http:' || p.protocol === 'https:' ? p : null;
		} catch {
			return null;
		}
	});
	let attributionDialogOpen = $state(false);
	let reportDialogOpen = $state(false);
	let imageFocusOpen = $state(false);
	let actionDrawerOpen = $state(false);
	const native = isNative();
	type FocusPointer = { id: number; x: number; y: number };
	let imageFocusDialog: { continuePinch: (pointers: FocusPointer[]) => void } | undefined =
		$state();
	const imagePointers = new SvelteMap<number, FocusPointer>();

	function onImagePointerDown(e: PointerEvent) {
		if (!native || e.pointerType !== 'touch') return;
		imagePointers.set(e.pointerId, { id: e.pointerId, x: e.clientX, y: e.clientY });
		if (imagePointers.size !== 2) return;
		const imageButton = e.currentTarget as HTMLButtonElement;
		for (const id of imagePointers.keys()) imageButton.setPointerCapture(id);
		cancelSwipe();
		imageFocusDialog?.continuePinch([...imagePointers.values()]);
	}

	function onImagePointerMove(e: PointerEvent) {
		if (!imagePointers.has(e.pointerId)) return;
		imagePointers.set(e.pointerId, { id: e.pointerId, x: e.clientX, y: e.clientY });
	}

	function onImagePointerEnd(e: PointerEvent) {
		imagePointers.delete(e.pointerId);
	}

	let viewerAttr = $derived(currentSave.viewer?.attribution);
	let originalAttr = $derived(image?.attribution);
	let anySaved = $derived((currentSave.viewer?.saves?.length ?? 0) > 0);
	let canAttribute = $derived(!!auth.user && anySaved);
	let isOwnSave = $derived(auth.user?.did === currentSave.author.did);
	let hasViewerAttr = $derived(
		!!viewerAttr && (!!viewerAttr.credit || !!viewerAttr.license || !!viewerAttr.url)
	);
	let hasOriginalAttr = $derived(
		!!originalAttr && (!!originalAttr.credit || !!originalAttr.license || !!originalAttr.url)
	);
	let attrsDiffer = $derived(
		hasViewerAttr &&
			hasOriginalAttr &&
			(viewerAttr!.credit !== originalAttr!.credit ||
				viewerAttr!.license !== originalAttr!.license ||
				viewerAttr!.url !== originalAttr!.url)
	);
	let showDual = $derived(!isOwnSave && hasOriginalAttr && hasViewerAttr && attrsDiffer);

	$effect(() => {
		const uri = save.uri;
		if (!active || !auth.checked || !auth.user || currentSave.viewer?.saves !== undefined) return;

		let cancelled = false;
		void (async () => {
			try {
				const params = new URLSearchParams({ uris: uri });
				const res = await apiFetch(`/xrpc/is.currents.feed.getSaves?${params}`);
				if (!res.ok) return;
				const data = (await res.json()) as { saves?: SaveView[] };
				const fetchedSave = data.saves?.[0];
				if (!cancelled && fetchedSave?.uri === uri) {
					hydratedSave = { ...fetchedSave, recommendation: save.recommendation };
				}
			} catch (error) {
				console.error('hydrate save failed', error);
			}
		})();

		return () => {
			cancelled = true;
		};
	});

	// When the save arrived here mid-resave (an "optimistic" placeholder created
	// elsewhere, e.g. saving from the masonry grid), poll until the real save
	// record is indexed so the attribution dialog can stop "Waiting for save…".
	$effect(() => {
		const uri = save.uri;
		const pending = currentSave.viewer?.saves?.some((s) => s.saveUri === 'optimistic') ?? false;
		if (!active || !auth.user || !pending) return;

		let cancelled = false;
		void (async () => {
			for (let i = 0; i < 15 && !cancelled; i++) {
				await new Promise((r) => setTimeout(r, 1000));
				if (cancelled) return;
				try {
					const params = new URLSearchParams({ uris: uri });
					const res = await apiFetch(`/xrpc/is.currents.feed.getSaves?${params}`);
					if (!res.ok) continue;
					const data = (await res.json()) as { saves?: SaveView[] };
					const fetched = data.saves?.[0];
					const resolved =
						fetched?.uri === uri &&
						(fetched.viewer?.saves?.length ?? 0) > 0 &&
						!fetched.viewer?.saves?.some((s) => s.saveUri === 'optimistic');
					if (resolved) {
						if (!cancelled) hydratedSave = { ...fetched, recommendation: save.recommendation };
						return;
					}
				} catch (error) {
					console.error('resolve pending save failed', error);
				}
			}
		})();

		return () => {
			cancelled = true;
		};
	});

	// ── Long-image scroll affordance ─────────────────────────────────────────
	// Nothing about a width-fitted long image says "this scrolls", so the pane
	// carries a bottom fade until it's scrolled out. `long` guarantees the image
	// overflows the pane many times over, so "not at the end" is the right initial
	// state — no measuring needed before the first scroll.
	let imagePane: HTMLDivElement | undefined = $state();
	let imagePaneAtEnd = $state(false);
	let imagePaneScrollTop = 0;

	function onImagePaneScroll(e: Event) {
		const el = e.currentTarget as HTMLDivElement;
		imagePaneScrollTop = el.scrollTop;
		imagePaneAtEnd = el.scrollTop + el.clientHeight >= el.scrollHeight - 1;
	}

	// A new save reuses the pane, so send it back to the top of the image.
	$effect(() => {
		void currentUri;
		imagePaneScrollTop = 0;
		untrack(() => imagePane?.scrollTo({ top: 0 }));
		imagePaneAtEnd = false;
		imageFocusOpen = false;
		actionDrawerOpen = false;
		imagePointers.clear();
	});

	function goBack() {
		if (onClose) {
			onClose();
			return;
		}
		if (typeof history !== 'undefined' && history.length > 1) {
			history.back();
		} else {
			goto('/');
		}
	}

	// ── Swipe to the next / previous image ───────────────────────────────────
	// The grid this view was opened from is still mounted underneath (opening a tile
	// is a pushState overlay, not a navigation), so the neighbours are already loaded
	// and a swipe only re-points the view at one of them. Null either side of the run
	// — and everywhere the view wasn't reached from a grid at all, where the gesture
	// is simply inert.
	let prevSave = $derived(active ? neighbourSave(currentUri, -1) : null);
	let nextSave = $derived(active ? neighbourSave(currentUri, 1) : null);

	// Keep the run stocked ahead of the viewer, so swiping doesn't dead-end at whatever
	// the grid happened to have loaded when the tile was tapped. The grid's own sentinel
	// can't do this — it's underneath a full-screen overlay and never comes into view —
	// so the ask has to come from here. Grids that handed over no loader (the related
	// rail below) simply run out, which is the intended end of those runs.
	const SEQUENCE_LOOKAHEAD = 5;
	$effect(() => {
		if (!active) return;
		const left = savesAfter(currentUri);
		if (left >= 0 && left <= SEQUENCE_LOOKAHEAD) void extendSaveSequence();
	});

	// The neighbours are rendered either side of the stage rather than merely warmed in
	// the cache, so a drag actually reveals them — and being in the DOM is what loads
	// them (they carry loading="eager"; lazy would hold them back until they were
	// already sliding in). Only at mobile widths: on desktop the whole stage is
	// display:none, and an eager <img> in a hidden subtree still downloads.
	const isMobile = new IsMobile();
	let desktopPreview = $state<{ uri: string; src: string; ready: boolean } | null>(null);
	let preview = $derived(desktopPreview?.uri === currentUri ? desktopPreview : null);
	$effect(() => {
		const uri = currentUri;
		if (isMobile.current || imagePane?.querySelector<HTMLImageElement>('img')?.complete) return;
		// Reuse the exact responsive candidate already decoded by the mounted grid.
		const thumbnail = document.querySelector<HTMLImageElement>(
			`[data-save-uri="${CSS.escape(uri)}"] img`
		);
		desktopPreview =
			thumbnail?.complete && thumbnail.naturalWidth
				? { uri, src: thumbnail.currentSrc, ready: false }
				: null;
	});

	async function revealDetail(event: Event) {
		const element = event.currentTarget as HTMLImageElement;
		const pending = preview;
		if (!pending) return;
		try {
			await element.decode();
		} catch {
			// A responsive source change can interrupt decoding. Wait for its load.
			if (!element.complete || !element.naturalWidth) return;
		}
		if (preview !== pending || !element.isConnected) return;
		pending.ready = true;
		// Give the decoded image a paint with the thumbnail still behind it.
		requestAnimationFrame(() =>
			requestAnimationFrame(() => {
				if (preview === pending) desktopPreview = null;
			})
		);
	}
	let neighbours = $derived(
		isMobile.current
			? ([
					{ save: prevSave, dir: -1 as const },
					{ save: nextSave, dir: 1 as const }
				].filter((n) => n.save) as { save: SaveView; dir: -1 | 1 }[])
			: []
	);

	// Keep in step with `duration-200` below.
	const SWIPE_MS = 200;
	// Breathing room between panes, so a neighbour reads as the next image rather than
	// as more of the current one.
	const SWIPE_GAP_PX = 24;
	let stageWidth = $state(0);
	let swipeX = $state(0);
	let swipeEased = $state(false);
	let swiping = $state(false);
	let swipeStep = $derived(stageWidth + SWIPE_GAP_PX);

	function onSwipeMove(dx: number) {
		if (swiping) return;
		// Resist where there's nothing to go to, so the end of the run is felt rather
		// than met with a dead gesture.
		swipeEased = false;
		swipeX = (dx < 0 ? nextSave : prevSave) ? dx : dx * 0.2;
	}

	function cancelSwipe() {
		if (swiping) return;
		swipeEased = true;
		swipeX = 0;
	}

	async function onSwipe(direction: 1 | -1) {
		const target = direction === 1 ? nextSave : prevSave;
		if (!target || swiping) return cancelSwipe();
		swiping = true;
		// Carry the track the rest of the way, landing the neighbour the finger was
		// already pulling in exactly where the current image sits…
		swipeEased = true;
		swipeX = -direction * swipeStep;
		await new Promise((r) => setTimeout(r, SWIPE_MS));
		// …then swap and drop the track back to centre untransitioned. The pane that
		// just slid in becomes the one in flow at the same place and the same size, so
		// there is nothing to see in the swap itself.
		swipeEased = false;
		openSave(target);
		swipeX = 0;
		await new Promise((r) => requestAnimationFrame(r));
		swiping = false;
	}

	function openSave(target: SaveView) {
		// replaceState, not pushState: swiping through twenty images shouldn't cost
		// twenty back presses. Back returns to the layer this one was opened from.
		const rkey = target.uri.split('/').pop() ?? '';
		const next = $state.snapshot(target);
		const stack = page.state.saveStack ?? (page.state.save ? [page.state.save] : []);
		replaceState(`/profile/${target.author.handle}/save/${rkey}`, {
			save: next,
			saveStack: stack.length ? [...stack.slice(0, -1), next] : [next]
		});
		recordInteraction(next.recommendation, 'open');
	}

	function onKeydown(event: KeyboardEvent) {
		if (
			!active ||
			isMobile.current ||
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
					target.closest('input, textarea, select, [role="slider"], [role="spinbutton"]'))) ||
			document.querySelector(
				'[role="dialog"], [role="alertdialog"], [role="menu"], [role="listbox"]'
			)
		)
			return;
		const neighbour = event.key === 'ArrowRight' ? nextSave : prevSave;
		if (!neighbour) return;
		event.preventDefault();
		openSave(neighbour);
	}

	// ── Floating controls ────────────────────────────────────────────────────
	// The back / scroll-to-top buttons appear once the primary view has scrolled
	// out of sight: the in-flow top bar on mobile, the full-height hero on
	// desktop. Each ref is only laid out on its own breakpoint — the other is
	// `display:none`, so it reads as not-visible and the AND falls through to the
	// active one. Initialising to `true` avoids a flash before the observers run.
	// Viewport-relative, so this works for both the full-page route and the
	// `fixed inset-0` masonry overlay.
	let topControls: HTMLDivElement | undefined = $state();
	let desktopHero: HTMLDivElement | undefined = $state();
	let mobileTopVisible = $state(true);
	let desktopHeroVisible = $state(true);
	let imageAboveViewport = $state(false);
	$effect(() => {
		if (!active || !scrollRoot) return;
		detailNavigation.uri = currentUri;
		detailNavigation.imageAboveViewport = imageAboveViewport;
		detailNavigation.scrollRoot = scrollRoot;
	});
	function observeTrailImage(node: HTMLElement) {
		if (!active) return;
		const target = node.querySelector('img') ?? node;
		const observer = new IntersectionObserver(
			([entry]) => {
				imageAboveViewport =
					!entry.isIntersecting && entry.boundingClientRect.bottom <= (entry.rootBounds?.top ?? 0);
			},
			{ root: scrollRoot ?? null }
		);
		observer.observe(target);
		return () => observer.disconnect();
	}
	let scrolledPastTop = $derived(!mobileTopVisible && !desktopHeroVisible);

	// The mobile scroll-to-top button is fixed (viewport-anchored) but should align with
	// the content's right edge, which sits a classic-scrollbar width further in on
	// platforms that render one (Windows). Measure the scroll container's scrollbar
	// and add it to the offset; with overlay scrollbars this is 0.
	let toTopEl: HTMLDivElement | undefined = $state();
	let scrollbarInset = $state(0);
	function measureScrollbarInset() {
		let p = scrollRoot ?? toTopEl?.parentElement ?? null;
		let w = null;
		while (p) {
			const o = getComputedStyle(p).overflowY;
			if (o === 'auto' || o === 'scroll') {
				w = p.offsetWidth - p.clientWidth;
				break;
			}
			p = p.parentElement;
		}
		w ??= window.innerWidth - document.documentElement.clientWidth;
		// Ratchet: a scroll lock (dialog/drawer) reports 0 while it hides the
		// scrollbar; don't let a resize during that window zero the offset.
		if (w > 0) scrollbarInset = w;
	}
	$effect(() => {
		if (!active || (!scrollRoot && !toTopEl)) return;
		measureScrollbarInset();
		const observer = new ResizeObserver(measureScrollbarInset);
		if (scrollRoot) observer.observe(scrollRoot);
		window.addEventListener('resize', measureScrollbarInset);
		return () => {
			observer.disconnect();
			window.removeEventListener('resize', measureScrollbarInset);
		};
	});

	$effect(() => {
		if (!active || !topControls) return;
		const observer = new IntersectionObserver(([entry]) => {
			mobileTopVisible = entry.isIntersecting;
		});
		observer.observe(topControls);
		return () => observer.disconnect();
	});

	$effect(() => {
		if (!active || !desktopHero) return;
		const observer = new IntersectionObserver(([entry]) => {
			desktopHeroVisible = entry.isIntersecting;
		});
		observer.observe(desktopHero);
		return () => observer.disconnect();
	});

	function scrollToTop() {
		// Scroll the actual container to position 0 (the overlay's `overflow-y-auto`
		// div, or the window for the full-page route). `scrollIntoView` would stop at
		// topControls and skip the container's top padding, landing just short of the top.
		let el: HTMLElement | null = topControls ?? null;
		while (el) {
			const oy = getComputedStyle(el).overflowY;
			if ((oy === 'auto' || oy === 'scroll') && el.scrollHeight > el.clientHeight) {
				el.scrollTo({ top: 0, behavior: prefersReducedMotion.current ? 'instant' : 'smooth' });
				return;
			}
			el = el.parentElement;
		}
		window.scrollTo({ top: 0, behavior: prefersReducedMotion.current ? 'instant' : 'smooth' });
	}

	// A small first page, full pages thereafter. Every swipe resets this list, so the
	// opening fetch is paid once per image looked at — asking for 50 images that are
	// all below the fold competes with the one the viewer is actually looking at (and
	// with the neighbours being warmed for the next swipe). The sentinel sits under a
	// viewport-tall stage, so a short first page doesn't immediately page itself in.
	const RELATED_FIRST_PAGE = 20;
	const RELATED_PAGE = 50;
	const RELATED_LOAD_AHEAD = 1200;
	let relatedScrollStarted = $state(false);
	let relatedPrefetchRequested = $state(false);
	let showScrolledActions = $state(false);

	const related = useInfiniteScroll(async (cursor) => {
		const params = new URLSearchParams({
			uri: currentSave.uri,
			limit: String(cursor ? RELATED_PAGE : RELATED_FIRST_PAGE)
		});
		if (cursor) params.set('cursor', cursor);
		const res = await apiFetch(`/xrpc/is.currents.feed.getRelatedSaves?${params}`);
		const data = await res.json();
		return { items: data.saves ?? [], cursor: data.cursor };
	});

	$effect(() => {
		void currentUri;
		untrack(() => {
			related.reset();
			relatedScrollStarted = false;
			relatedPrefetchRequested = false;
			related.loadMore();
		});
	});

	// A detail overlay owns its scroll container, so the window does not tell the
	// related rail that the viewer has started moving. The first real scroll asks
	// for the next page immediately; later pages use the sentinel's larger lead.
	$effect(() => {
		if (!active) return;
		const target = scrollRoot ?? window;
		const onScroll = () => {
			relatedScrollStarted = true;
			showScrolledActions = (scrollRoot?.scrollTop ?? window.scrollY) > 10;
		};
		target.addEventListener('scroll', onScroll, { passive: true });
		showScrolledActions = (scrollRoot?.scrollTop ?? window.scrollY) > 10;
		return () => {
			target.removeEventListener('scroll', onScroll);
		};
	});

	$effect(() => {
		if (!active || !relatedScrollStarted || relatedPrefetchRequested || related.items.length === 0)
			return;
		relatedPrefetchRequested = true;
		void related.loadMore();
	});

	let sentinel: HTMLDivElement | undefined = $state();

	$effect(() => {
		if (!active || !sentinel) return;
		const observer = new IntersectionObserver(
			(entries) => {
				if (relatedPrefetchRequested && entries[0].isIntersecting) related.loadMore();
			},
			{ root: scrollRoot ?? null, rootMargin: `${RELATED_LOAD_AHEAD}px 0px` }
		);
		observer.observe(sentinel);
		return () => observer.disconnect();
	});

	// A masonry reflow can move the sentinel without producing another intersection
	// update. Re-check after each page lands so deep scrolling keeps paginating.
	$effect(() => {
		void related.items.length;
		if (!active || !relatedPrefetchRequested || !sentinel) return;
		const target = sentinel;
		const frame = requestAnimationFrame(() => {
			const rootBottom = scrollRoot?.getBoundingClientRect().bottom ?? window.innerHeight;
			if (target.getBoundingClientRect().top <= rootBottom + RELATED_LOAD_AHEAD) {
				void related.loadMore();
			}
		});
		return () => cancelAnimationFrame(frame);
	});

	// ── "In other collections" accordion ─────────────────────────────────────
	// The public collections (any user's) that hold the same image, by exact blob
	// CID, ordered by favourite count. Loaded lazily the first time the accordion
	// is opened; "Show more" paginates (an image is rarely in many collections).
	const imageCollections = useInfiniteScroll<CollectionView>(async (cursor) => {
		const params = new URLSearchParams({ uri: currentSave.uri, limit: '50' });
		if (cursor) params.set('cursor', cursor);
		const res = await apiFetch(`/xrpc/is.currents.feed.getImageCollections?${params}`);
		if (!res.ok) return { items: [], cursor: undefined };
		const data = await res.json();
		return { items: data.collections ?? [], cursor: data.cursor };
	});
	let collectionsAccordionValue = $state('');
	let collectionPreviewUri = $state('');
	function setCollectionPreview(uri: string, open: boolean) {
		if (open) collectionPreviewUri = uri;
		else if (collectionPreviewUri === uri) collectionPreviewUri = '';
	}

	$effect(() => {
		void currentUri;
		untrack(() => {
			imageCollections.reset();
			collectionsAccordionValue = '';
			collectionPreviewUri = '';
		});
	});

	$effect(() => {
		if (
			active &&
			collectionsAccordionValue === 'collections' &&
			imageCollections.items.length === 0 &&
			imageCollections.hasMore
		) {
			imageCollections.loadMore();
		}
	});

	function collectionHref(c: CollectionView) {
		const rkey = c.uri.split('/').pop() ?? '';
		const handle = c.author?.handle ?? c.uri.split('/')[2];
		return `/profile/${handle}/collection/${rkey}`;
	}

	// First collection preview the viewer is allowed to see, with blur applied per
	// their moderation prefs (mirrors collection-card). null when none are visible.
	function collectionPreview(c: CollectionView) {
		for (const p of c.previews ?? []) {
			const vis = previewVisibility(p);
			if (vis !== 'hide') return { url: p.url, blur: vis === 'blur' };
		}
		return null;
	}

	function handleSavesChange(saves: { collectionUri: string; saveUri: string }[]) {
		const base = currentSave;
		hydratedSave = {
			...base,
			viewer: { ...(base.viewer ?? {}), saves }
		};
	}

	// ── Owner self-label editor (add-only) ───────────────────────────────────
	// Lets the originator add content-warning / AI labels to an already-uploaded
	// save via <ContentLabelDialog>. Owner + non-resave gated; the dialog PUTs the
	// record's `labels` and TAP propagates the change to every copy.
	let isResave = $derived(!!currentSave.resaveOf);
	let canEditLabels = $derived(isOwnSave && !isResave && !!image);
	let labelDialogOpen = $state(false);
</script>

<svelte:window onkeydown={active ? onKeydown : undefined} />

{#if rendered}
	{#snippet attributionFields(attr: SaveAttribution)}
		{#if attr.credit}
			<span>Credit: {attr.credit}</span>
		{/if}
		{#if attr.license}
			<span>License: {attr.license}</span>
		{/if}
		{#if attr.url}
			<a
				href={attr.url}
				target="_blank"
				rel="noopener noreferrer"
				class="inline-flex items-center gap-1 hover:text-foreground"
			>
				<ExternalLink class="size-3" />
				<span class="truncate">Attribution link</span>
			</a>
		{/if}
	{/snippet}

	{#snippet info()}
		{#if currentSave.text}
			<p class="text-sm whitespace-pre-wrap">{currentSave.text}</p>
		{/if}

		<div class="flex min-w-0 items-center justify-between gap-3 text-sm text-muted-foreground">
			{#if sourceLink}
				<div class="inline-flex min-w-0 items-center gap-1">
					<span>Source:</span>
					<a
						href={sourceLink.href}
						target="_blank"
						rel="noopener noreferrer"
						class="inline-flex min-w-0 items-center gap-1 hover:text-foreground"
					>
						<span class="truncate">{sourceLink.hostname}</span>
						<ExternalLink class="size-3.5 shrink-0" />
					</a>
				</div>
			{/if}
			{#if isMobile.current}
				<Button
					variant="outline"
					size="icon-sm"
					class="ml-auto shrink-0"
					onclick={() => (actionDrawerOpen = true)}
					aria-label="Image actions"
				>
					<EllipsisVertical class="size-4" />
				</Button>
			{:else}
				<div class="ml-auto">
					<ImageActionMenu
						item={currentSave}
						variant="dropdown"
						onReport={() => (reportDialogOpen = true)}
					/>
				</div>
			{/if}
		</div>

		{#if showDual}
			<div class="flex flex-col gap-1 text-xs text-muted-foreground">
				<span class="font-medium text-foreground/80">Original attribution</span>
				{@render attributionFields(originalAttr!)}
			</div>
			<div class="flex flex-col gap-1 text-xs text-muted-foreground">
				<span class="font-medium text-foreground/80">Your attribution</span>
				{@render attributionFields(viewerAttr!)}
			</div>
		{:else if hasViewerAttr}
			<div class="flex flex-col gap-1 text-xs text-muted-foreground">
				{@render attributionFields(viewerAttr!)}
			</div>
		{:else if hasOriginalAttr}
			<div class="flex flex-col gap-1 text-xs text-muted-foreground">
				{@render attributionFields(originalAttr!)}
			</div>
		{/if}

		{#if canAttribute}
			<Button
				variant="link"
				size="sm"
				class="self-start px-0 text-xs text-muted-foreground hover:text-foreground"
				onclick={() => (attributionDialogOpen = true)}
			>
				{hasViewerAttr ? 'Edit attribution' : '+ Add attribution'}
			</Button>
		{/if}

		{#if canEditLabels}
			<Button
				variant="link"
				size="sm"
				class="gap-1 self-start px-0 text-xs text-muted-foreground hover:text-foreground"
				onclick={() => (labelDialogOpen = true)}
			>
				<Tag class="size-3" />
				Add content labels
			</Button>
		{/if}
	{/snippet}

	{#snippet imageCollectionsSection(desktop: boolean)}
		<Accordion.Root type="single" bind:value={collectionsAccordionValue}>
			<Accordion.Item value="collections" class="[&_[data-slot=accordion-content]]:px-3">
				<Accordion.Trigger>In other collections</Accordion.Trigger>
				<Accordion.Content class="pb-3">
					{#if imageCollections.loading && imageCollections.items.length === 0}
						<div class="flex justify-center py-3"><Spinner /></div>
					{:else if imageCollections.items.length === 0}
						<p class="px-1 py-1 text-sm text-muted-foreground">Not in any collections yet.</p>
					{:else}
						<div class="max-h-72 overflow-y-auto">
							<Item.Group class="gap-1">
								{#each imageCollections.items as c (c.uri)}
									{@const isOwn = !!auth.user && auth.user.did === c.author?.did}
									{@const preview = collectionPreview(c)}
									<CollectionHoverCard
										collection={c}
										href={collectionHref(c)}
										side="right"
										disabled={!desktop || isMobile.current}
										open={desktop && collectionPreviewUri === c.uri}
										onOpenChange={(open) => setCollectionPreview(c.uri, open)}
									>
										{#snippet child({ props })}
											<Item.Root
												{...props}
												role="listitem"
												variant="outline"
												size="sm"
												class="relative min-h-18 flex-nowrap gap-2 rounded-xl app-muted-wash"
											>
												<!-- Stretched link: a click anywhere on the row that isn't the username
								     link or the favourite toggle (both lifted with z-10) opens the collection. -->
												<a href={collectionHref(c)} class="absolute inset-0">
													<span class="sr-only">{c.name}</span>
												</a>
												<div
													data-collection-thumbnail
													class="relative mr-2 size-11 shrink-0 overflow-hidden rounded-xl bg-muted"
												>
													{#if preview}
														<img
															src={bunnyImageUrl(preview.url, {
																aspectRatio: '1:1',
																width: 96,
																quality: 75
															})}
															alt=""
															class="absolute inset-0 size-full object-cover {preview.blur
																? 'blur-md'
																: ''}"
														/>
													{/if}
												</div>
												<Item.Content class="min-w-0">
													<Item.Title class="w-full truncate">{c.name}</Item.Title>
													<Item.Description class="flex items-center gap-1">
														<a
															href={`/profile/${c.author?.handle}`}
															class="relative z-10 min-w-0 truncate no-underline!"
														>
															{c.author?.displayName || c.author?.handle}
														</a>
														{#if c.author?.supporter}
															<SupporterBadge class="size-3.5 shrink-0" />
														{/if}
														{#if (c.favouriteCount ?? 0) > 0}
															<span aria-hidden="true">·</span>
															<Star class="size-3 shrink-0 fill-current" />
															<span>{c.favouriteCount}</span>
														{/if}
													</Item.Description>
												</Item.Content>
												<Item.Actions class="shrink-0">
													{#if isOwn}
														<Badge variant="secondary">Yours</Badge>
													{:else if auth.user}
														<div class="relative z-10">
															<FavouriteToggle collection={c} labelFrom="never" />
														</div>
													{/if}
												</Item.Actions>
											</Item.Root>
										{/snippet}
									</CollectionHoverCard>
								{/each}
							</Item.Group>
						</div>
						{#if imageCollections.hasMore}
							<div class="mt-2 flex justify-center">
								<Button
									variant="ghost"
									size="sm"
									onclick={() => imageCollections.loadMore()}
									disabled={imageCollections.loading}
								>
									{#if imageCollections.loading}<Spinner />{:else}Show more{/if}
								</Button>
							</div>
						{/if}
					{/if}
				</Accordion.Content>
			</Accordion.Item>
		</Accordion.Root>
	{/snippet}

	{#snippet saveControl()}
		{#if auth.user && collections.loaded}
			<CollectionSelector
				item={currentSave}
				variant="popover"
				triggerVariant="secondary"
				onSavesChange={handleSavesChange}
			/>
		{:else if auth.checked}
			<Button variant="default" onclick={promptLogin} class="w-full">Save</Button>
		{/if}
	{/snippet}

	<!-- Mobile Save: a content-width pill rather than the drawer trigger's default
     full-width bar, so the floating back / scroll-to-top buttons sit beside it in
     the same row instead of on top of it. Solid by design — it floats over the
     image, so nothing glassy. -->
	{#snippet mobileSaveControl()}
		{#if auth.user && collections.loaded}
			<CollectionSelector item={currentSave} variant="drawer" onSavesChange={handleSavesChange}>
				{#snippet trigger({ props })}
					<Button
						{...props}
						variant={anySaved ? 'secondary' : 'default'}
						size="lg"
						class="rounded-full px-6 shadow-md"
					>
						{anySaved ? 'Saved' : 'Save'}
					</Button>
				{/snippet}
			</CollectionSelector>
		{:else if auth.checked}
			<Button variant="default" size="lg" class="rounded-full px-6 shadow-md" onclick={promptLogin}>
				Save
			</Button>
		{/if}
	{/snippet}

	{#snippet hiddenState()}
		<div
			class="flex flex-col items-center justify-center gap-3 rounded-lg bg-muted p-8 text-center text-sm text-muted-foreground"
		>
			<EyeOff class="size-6" />
			{#if auth.user}
				<p class="font-medium text-foreground">Hidden by your settings</p>
				<p class="max-w-sm text-xs">
					This image carries a label you've chosen not to see. Adjust your moderation preferences to
					change what's shown.
				</p>
				<button
					type="button"
					onclick={() => openSettings('moderation')}
					class="text-xs font-medium text-foreground underline-offset-2 hover:underline"
				>
					Open settings
				</button>
			{:else}
				<p class="font-medium text-foreground">Hidden content</p>
				<p class="max-w-sm text-xs">
					This image is hidden for logged-out visitors. Log in to manage what you see.
				</p>
				<Button
					variant="link"
					size="sm"
					class="h-auto p-0 text-xs font-medium text-foreground"
					onclick={promptLogin}
				>
					Log in
				</Button>
			{/if}
		</div>
	{/snippet}

	<!-- One pane of the mobile swipe track. Takes the save rather than reading the
     current one, because the neighbours either side render through here too — which
     is also why it recomputes its own image state instead of using the deriveds. -->
	{#snippet stagePane(s: SaveView, loading: 'lazy' | 'eager', focusable = false)}
		{@const paneImage = getImageContent(s)}
		{@const paneLong = isLongImage(paneImage?.width, paneImage?.height)}
		{#if shouldHide(s.labels, s.viewer?.suspectedCategories)}
			{@render hiddenState()}
		{:else if paneImage}
			<LabeledMedia
				labels={s.labels}
				categories={s.viewer?.suspectedCategories}
				class="flex justify-center"
			>
				<button
					type="button"
					class="flex max-w-full justify-center {paneLong ? 'w-full' : ''} {focusable
						? 'cursor-zoom-in'
						: 'pointer-events-none'} {focusable && native ? 'touch-pan-y' : ''}"
					disabled={!focusable}
					onclick={() => (imageFocusOpen = true)}
					onpointerdown={focusable ? onImagePointerDown : undefined}
					onpointermove={focusable ? onImagePointerMove : undefined}
					onpointerup={focusable ? onImagePointerEnd : undefined}
					onpointercancel={focusable ? onImagePointerEnd : undefined}
					aria-label={focusable ? 'View image full screen' : undefined}
					tabindex={focusable ? 0 : -1}
				>
					<SaveImage
						image={paneImage}
						sizes={detailSizes(paneImage, true)}
						alt={paneImage.alt ?? s.text ?? ''}
						{loading}
						class={paneLong ? 'w-full' : 'max-h-[65dvh] w-auto max-w-full object-contain'}
						style={`${paneImage.width && paneImage.height ? `aspect-ratio: ${paneImage.width} / ${paneImage.height};` : ''}${paneImage.dominantColor ? ` background-color: ${paneImage.dominantColor};` : ''}`}
					/>
				</button>
			</LabeledMedia>
		{:else}
			<div
				class="mx-auto flex max-h-[65dvh] w-full items-center justify-center bg-muted text-sm text-muted-foreground"
				style="aspect-ratio: 3 / 4;"
			>
				Unsupported content
			</div>
		{/if}
	{/snippet}

	<div bind:this={desktopHero} class="hidden h-screen md:flex">
		<div
			class="flex w-1/3 max-w-[400px] shrink-0 flex-col gap-5 overflow-y-auto border-r border-border p-4 pt-20"
		>
			<Button
				variant="outline"
				size="sm"
				class="w-fit rounded-full"
				onclick={goBack}
				aria-label="Go back"
			>
				<ArrowLeft class="size-4" />
				Back
			</Button>
			{@render saveControl()}
			{@render info()}
			{@render imageCollectionsSection(true)}
			<div
				class="text-md mt-auto flex flex-col items-center gap-2 text-center text-muted-foreground"
			>
				<p>Scroll down to view related images</p>
				<ArrowDown class="size-4" />
			</div>
		</div>
		<!-- Long images fill the pane's width and scroll it; everything else is
	     contained and centred as before. The wrapper is the positioning context for
	     the "more below" fade, which has to sit outside the scrolling element. -->
		<div class="relative min-w-0 flex-1">
			<!-- The fade is a mask on the pane, not a colored gradient on top of it: this
		     view renders both as a route (page background) and as the pushState overlay
		     (app-muted-wash), and a mask doesn't need to know which. -->
			<div
				bind:this={imagePane}
				{@attach (node) => {
					node.scrollTop = imagePaneScrollTop;
				}}
				onscroll={onImagePaneScroll}
				class="flex h-full justify-center p-4 {long
					? 'items-start overflow-y-auto'
					: 'items-center'} {long && !imagePaneAtEnd ? 'mask-b-from-88% mask-b-to-100%' : ''}"
			>
				{#if hiddenByPrefs}
					{@render hiddenState()}
				{:else if image}
					<LabeledMedia
						labels={currentSave.labels}
						categories={currentSave.viewer?.suspectedCategories}
						class={long ? 'w-full' : 'flex h-full w-full items-center justify-center'}
					>
						<div
							{@attach (node) => {
								void currentUri;
								return observeTrailImage(node);
							}}
							data-detail-preview={preview ? '' : undefined}
							class={long ? 'w-full' : 'flex h-full w-full items-center justify-center'}
							style={preview
								? `background-image: url(${JSON.stringify(preview.src)}); background-repeat: no-repeat; background-size: ${long ? '100% auto' : 'contain'}; background-position: ${long ? 'top' : 'center'};${image.width && image.height ? (long ? ` aspect-ratio: ${image.width} / ${image.height};` : ` max-width: ${image.width}px; max-height: ${image.height}px;`) : ''}`
								: undefined}
						>
							<SaveImage
								{image}
								alt={image.alt ?? currentSave.text ?? ''}
								sizes={detailSizes(image, false)}
								class={`${long ? 'w-full' : 'max-h-full max-w-full object-contain'} ${preview && !preview.ready ? 'opacity-0' : ''}`}
								wrapperClass={long
									? 'block w-full'
									: 'flex h-full w-full items-center justify-center'}
								style={image.dominantColor ? `background-color: ${image.dominantColor}` : undefined}
								onLoad={revealDetail}
							/>
						</div>
					</LabeledMedia>
				{:else}
					<div
						class="flex h-full w-full items-center justify-center rounded-lg bg-muted text-sm text-muted-foreground"
					>
						Unsupported content
					</div>
				{/if}
			</div>
			{#if long && !hiddenByPrefs && image}
				<!-- Says out loud what the fade implies. Both clear together once there's
			     nothing left to scroll to. -->
				<div
					class="pointer-events-none absolute inset-x-0 bottom-6 flex justify-center transition-opacity duration-200 {imagePaneAtEnd
						? 'opacity-0'
						: 'opacity-100'}"
				>
					<span
						class="flex items-center gap-1.5 rounded-full bg-primary-foreground/80 px-3 py-1.5 text-xs text-foreground shadow-sm backdrop-blur-sm"
					>
						<ArrowDown class="size-3" />
						Scroll to see the whole image
					</span>
				</div>
			{/if}
		</div>
	</div>

	<div class="md:hidden">
		<!-- One viewport-tall stage: the image takes whatever height is left over and is
	     centred in it, so a short image sits mid-screen and a long one simply makes
	     the stage taller. `flex-1` grows into free space but never squashes the image
	     (flex items keep min-height:auto), which is what makes both cases work. -->
		<div
			class="flex min-h-dvh flex-col gap-4 p-2"
			style="padding-top: calc(env(safe-area-inset-top) + 1rem)"
		>
			<div bind:this={topControls} class="flex items-center gap-2">
				<Button variant="glass" size="icon-sm" onclick={goBack} aria-label="Go back">
					<ArrowLeft class="size-4" />
				</Button>
			</div>
			<!-- The image stage is also the swipe surface: dragging it sideways moves to the
		     next/previous image of the grid this view was opened from. Scoped to here
		     rather than the whole view so the vertical scroll down to the related images
		     is untouched. The current image is in flow and gives the stage its height;
		     the neighbours are absolutely positioned a step out on either side, so they
		     ride along with the drag without ever affecting that height. -->
			<div
				data-swipe-stage
				data-swiping={swiping}
				class="relative flex flex-1 items-center justify-center overflow-hidden"
				bind:clientWidth={stageWidth}
				use:swipe={{
					enabled: !!(prevSave || nextSave),
					onMove: onSwipeMove,
					onSwipe,
					onCancel: cancelSwipe
				}}
			>
				<div
					class="flex w-full items-center justify-center {swipeEased
						? 'transition-transform duration-200 ease-out'
						: ''}"
					style="transform: translate3d({swipeX}px, 0, 0)"
				>
					{@render stagePane(currentSave, 'lazy', true)}
				</div>
				{#each neighbours as n (n.dir)}
					<div
						aria-hidden="true"
						class="pointer-events-none absolute inset-y-0 left-0 flex w-full items-center justify-center {swipeEased
							? 'transition-transform duration-200 ease-out'
							: ''}"
						style="transform: translate3d({swipeX + n.dir * swipeStep}px, 0, 0)"
					>
						{@render stagePane(n.save, 'eager')}
					</div>
				{/each}
			</div>
			<div class="flex flex-col gap-4">
				{@render info()}
				{@render imageCollectionsSection(false)}
			</div>
			<!-- Pinned to the bottom of the stage — the bottom of the viewport until the
		     image and its details run out, then it lands under them. The button's own
		     bottom edge keeps the floating back / scroll-to-top offset so the three
		     read as one row. Plain sticky semantics: no scroll listener.
		     `-mt-4` cancels the stage's gap so the landed pill sits closer to the
		     accordion; the padding above it is the scrim's fade, not spacing. -->
			<div
				class="pointer-events-none sticky bottom-0 z-10 -mx-2 -mt-4 flex justify-center pt-8"
				style="padding-bottom: calc(env(safe-area-inset-bottom) + 1rem)"
			>
				<!-- Scrim, so the pill stays legible over whatever it floats above. Painted
			     in the page's own wash and masked out towards the top, which keeps it
			     exact in both themes and in both contexts this view renders in (route
			     background and pushState overlay are the same mix). -->
				<div class="absolute inset-0 app-muted-wash mask-t-from-0% mask-t-to-100%"></div>
				<div class="pointer-events-auto relative">
					{@render mobileSaveControl()}
				</div>
			</div>
		</div>
	</div>

	{#if isMobile.current}
		<Drawer.Root bind:open={actionDrawerOpen}>
			<Drawer.Content>
				<Drawer.Header>
					<Drawer.Title>Image actions</Drawer.Title>
					<Drawer.Description>Save, share, hide, or report this image.</Drawer.Description>
				</Drawer.Header>
				<div class="px-4" style="padding-bottom: calc(env(safe-area-inset-bottom) + 1rem)">
					{#if auth.user && !isOwnSave}
						<Button
							variant="destructive"
							onclick={() => {
								actionDrawerOpen = false;
								safetyAction = 'block';
							}}>Block @{currentSave.author.handle}</Button
						>
					{/if}
					<ImageActionGrid
						item={currentSave}
						onAction={() => (actionDrawerOpen = false)}
						onReport={() => (reportDialogOpen = true)}
					/>
				</div>
			</Drawer.Content>
		</Drawer.Root>
	{/if}

	{#if image && !hiddenByPrefs}
		<ImageFocusDialog
			bind:this={imageFocusDialog}
			bind:open={imageFocusOpen}
			{image}
			alt={image.alt ?? currentSave.text ?? ''}
		/>
	{/if}

	{#if active && !page.url.pathname.startsWith('/organize')}
		<div
			aria-hidden="true"
			data-save-detail-top-fade
			data-scrolled={showScrolledActions ? '' : undefined}
			class="save-detail-top-fade pointer-events-none fixed top-0 left-0 z-20 h-[calc(5.375rem+env(safe-area-inset-top))]"
			style:right="{scrollbarInset}px"
		></div>
	{/if}

	{#if !scrollRoot}
		<ModeTabs detail={active} />
	{/if}

	<!-- Keep the scroll fade local: deactivating an overlay removes its bar immediately. -->
	{#if active && !isMobile.current}
		{#if showScrolledActions}
			<div class="pointer-events-none" transition:fade={{ duration: 200, easing: cubicOut }}>
				<TopBar user={auth.user} actionsOnly scrollbarInset={scrollRoot ? scrollbarInset : 0} />
			</div>
		{/if}
	{/if}

	<!-- Floating actions: revealed once the primary view scrolls out of sight. -->
	{#if scrolledPastTop}
		<div
			class="fixed left-2 z-50 md:hidden"
			style="bottom: calc(env(safe-area-inset-bottom) + 1rem)"
			transition:fly={{ y: 24, duration: 200, easing: cubicOut }}
		>
			<Button
				variant="glass"
				size="lg"
				class="rounded-full md:hidden"
				onclick={goBack}
				aria-label="Go back"
			>
				<ArrowLeft />
				Back
			</Button>
		</div>
		<!-- Mobile aligns with the grid's right border: content padding plus
	     the scroll container's measured scrollbar width. The `100% - 100vw` term
	     cancels root-viewport changes when a scroll lock hides the scrollbar.
	     Desktop centers the larger button in the viewport. -->
		<div
			bind:this={toTopEl}
			class="fixed right-[calc(0.5rem+var(--sb)+100%-100vw)] z-50 md:right-auto md:left-1/2 md:-translate-x-1/2"
			style="bottom: calc(env(safe-area-inset-bottom) + 1rem); --sb: {scrollbarInset}px"
			transition:fly={{ y: 24, duration: 200, easing: cubicOut }}
		>
			<Button
				variant="glass"
				size="icon-lg"
				class="rounded-full md:hidden"
				onclick={scrollToTop}
				aria-label="Scroll to top"
			>
				<ChevronUp class="size-4" />
			</Button>
			<Button
				variant="glass"
				size="lg"
				class="hidden h-11 rounded-full px-5 md:inline-flex"
				onclick={scrollToTop}
				aria-label="Go to top"
			>
				<ChevronUp class="size-4" />
				Go to top
			</Button>
		</div>
	{/if}

	{#if related.items.length > 0 || related.loading}
		<section class="flex flex-col gap-4 p-2 md:p-4">
			<h2 class="text-lg font-medium">Related</h2>
			<MasonryGrid
				items={related.items}
				pdq={active && currentSave}
				loading={related.loading}
				imageLoading="eager"
				longPressSave
			/>
			{#if related.hasMore}
				<div bind:this={sentinel} class="h-1"></div>
			{/if}
		</section>
	{/if}

	{#if canAttribute}
		<SaveAttributionDialog
			bind:open={attributionDialogOpen}
			save={currentSave}
			onSaved={(attr) => {
				const base = currentSave;
				hydratedSave = {
					...base,
					viewer: { ...(base.viewer ?? {}), attribution: attr }
				};
			}}
		/>
	{/if}

	{#if canEditLabels}
		<ContentLabelDialog
			bind:open={labelDialogOpen}
			save={currentSave}
			onSaved={(added) => {
				const base = currentSave;
				const now = new Date().toISOString();
				hydratedSave = {
					...base,
					labels: [...(base.labels ?? []), ...added.map((v) => ({ src: '', val: v, cts: now }))]
				};
			}}
		/>
	{/if}

	{#if safetyAction}
		<AccountSafety
			did={currentSave.author.did}
			handle={currentSave.author.handle}
			bind:action={safetyAction}
		/>
	{/if}
	<ReportDialog bind:open={reportDialogOpen} save={currentSave} />
{/if}
