<script lang="ts">
	import { apiFetch } from '$lib/api';
	import { uploadBlobDirect, DirectUploadError } from '$lib/blob-upload';
	import { onDestroy, tick, untrack } from 'svelte';
	import { Button } from '$lib/components/ui/button';
	import { Progress } from '$lib/components/ui/progress';
	import { Textarea } from '$lib/components/ui/textarea';
	import { Input } from '$lib/components/ui/input';
	import { Label } from '$lib/components/ui/label';
	import { Badge } from '$lib/components/ui/badge';
	import CollectionSelector from '$lib/components/collection-selector.svelte';
	import ImageFocusDialog from '$lib/components/image-focus-dialog.svelte';
	import { auth } from '$lib/stores/auth.svelte';
	import { collections } from '$lib/stores/collections.svelte';
	import { promptLogin } from '$lib/stores/login-prompt.svelte';
	import ImagePlus from '@lucide/svelte/icons/image-plus';
	import Link2 from '@lucide/svelte/icons/link-2';
	import ArrowRight from '@lucide/svelte/icons/arrow-right';
	import ChevronLeft from '@lucide/svelte/icons/chevron-left';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import ZoomIn from '@lucide/svelte/icons/zoom-in';
	import Camera from '@lucide/svelte/icons/camera';
	import Images from '@lucide/svelte/icons/images';
	import Check from '@lucide/svelte/icons/check';
	import TriangleAlert from '@lucide/svelte/icons/alert-triangle';
	import { toast } from 'svelte-sonner';
	import { RATE_LIMIT_MESSAGE } from '$lib/rate-limit';
	import { blobCidFromBytes } from '$lib/blob-cid';
	import { isNative } from '$lib/platform';
	import { share } from '$lib/stores/share.svelte';
	import { longpress } from '$lib/long-press';
	import { scrollFade } from '$lib/scroll-fade';
	import type { ImageContentView } from '$lib/types';

	type StagedStatus = 'pending' | 'uploading' | 'done' | 'error';
	type UploadStep = 'source' | 'selection' | 'alt' | 'labels' | 'collection';
	type UploadSource = 'device' | 'url';
	type Staged = {
		id: string;
		url: string; // preview src: object URL for local files, remote URL for pasted images
		status: StagedStatus;
		error?: string;
		alt?: string;
		altSuggested?: boolean;
		altEdited?: boolean;
		labels: string[];
		file?: File; // present for local uploads
		imageUrl?: string; // paste-from-URL: the appview downloads this server-side
		pageUrl?: string; // source page, saved as the record's originUrl
		selected: boolean;
		width?: number;
		height?: number;
	};

	const STEP_NAMES: Record<UploadStep, string> = {
		source: 'Image source',
		selection: 'Image selection',
		alt: 'Alt text',
		labels: 'Moderation labels',
		collection: 'Collection'
	};
	const STEP_HEADINGS: Record<UploadStep, string> = {
		source: 'Where are your images?',
		selection: 'Select images',
		alt: 'Add alt text',
		labels: 'Do these images need moderation labels?',
		collection: 'Choose a collection'
	};

	let staged = $state<Staged[]>([]);
	let source = $state<UploadSource>();
	let step = $state<UploadStep>('source');
	let stepHeading: HTMLHeadingElement | undefined = $state();
	let focusedImage = $state<ImageContentView>();
	let imagePreviewOpen = $state(false);
	let suppressSelectionClick = false;
	let describedImageId = $state<string>();
	// undefined = nothing chosen yet; '' = the profile (unsorted, no collection).
	let pickedCollectionUri = $state<string | undefined>(undefined);
	let rememberedCollectionUri = $derived(
		collections.items.some((collection) => collection.uri === collections.lastUsedUri)
			? collections.lastUsedUri
			: undefined
	);
	let selectedCollectionUri = $derived(pickedCollectionUri ?? rememberedCollectionUri);
	let selectedCollectionName = $derived(
		selectedCollectionUri === ''
			? 'Profile'
			: collections.items.find((collection) => collection.uri === selectedCollectionUri)?.name
	);
	let activeLabel = $state<string>();
	let uploading = $state(false);
	let completed = $state(false);
	let rateLimited = $state(false);
	let uploadedTo = $state('');
	let dragActive = $state(false);
	let dragDepth = 0;
	let fileInputEl: HTMLInputElement | undefined = $state();
	let sourceUrl = $state('');
	let fetching = $state(false);
	let readingFiles = $state(false);

	const SELF_LABEL_OPTIONS: { val: string; label: string }[] = [
		{ val: 'porn', label: 'Porn' },
		{ val: 'sexual', label: 'Sexual' },
		{ val: 'nudity', label: 'Nudity' },
		{ val: 'graphic-media', label: 'Graphic' },
		{ val: 'currents-ai-generated', label: 'AI-generated' }
	];

	function setLabel(item: Staged, label: string, enabled: boolean) {
		if (item.status === 'done' || item.labels.includes(label) === enabled) return;
		item.labels = enabled ? [...item.labels, label] : item.labels.filter((val) => val !== label);
	}

	function setLabelForAll(enabled: boolean) {
		if (!activeLabel) return;
		for (const item of selected) setLabel(item, activeLabel, enabled);
	}

	const native = isNative();
	let steps: UploadStep[] = $derived(
		source === 'url'
			? ['source', 'selection', 'alt', 'labels', 'collection']
			: ['source', 'alt', 'labels', 'collection']
	);
	let stepIndex = $derived(steps.indexOf(step));
	let deviceImages = $derived(staged.filter((s) => s.file));
	let webImages = $derived(staged.filter((s) => s.imageUrl));
	let images = $derived(source === 'url' ? webImages : deviceImages);
	let selected = $derived(images.filter((s) => s.selected));
	let total = $derived(selected.length);
	let describedCount = $derived(selected.filter((s) => s.alt?.trim()).length);
	let labelledCount = $derived(selected.filter((s) => s.labels.length).length);
	let describedIndex = $derived(
		Math.max(
			0,
			selected.findIndex((s) => s.id === describedImageId)
		)
	);
	let describedImage = $derived(selected[describedIndex]);
	let activeLabelName = $derived(SELF_LABEL_OPTIONS.find((opt) => opt.val === activeLabel)?.label);
	let editableCount = $derived(selected.filter((s) => s.status !== 'done').length);
	let activeLabelCount = $derived(
		selected.filter((s) => s.status !== 'done' && activeLabel && s.labels.includes(activeLabel))
			.length
	);
	let doneCount = $derived(selected.filter((s) => s.status === 'done').length);
	let errorCount = $derived(selected.filter((s) => s.status === 'error').length);
	let processed = $derived(doneCount + errorCount);
	let progressValue = $derived(total === 0 ? 0 : (processed / total) * 100);
	let canSave = $derived(!uploading && editableCount > 0 && selectedCollectionUri !== undefined);
	let allUploaded = $derived(completed && total > 0 && doneCount === total);
	let busySelecting = $derived(fetching || readingFiles);
	let stepSummaries = $derived({
		source: source === 'url' ? 'From the web' : 'From your device',
		selection: `${total} selected`,
		alt: `${describedCount} of ${total} described`,
		labels: labelledCount > 0 ? `${labelledCount} labelled` : 'None added'
	});

	async function goTo(next: UploadStep) {
		if (uploading || step === next) return;
		if (step === 'collection') {
			completed = false;
			rateLimited = false;
		}
		step = next;
		await tick();
		stepHeading?.focus();
	}

	function openImagePreview(item: Staged, index: number) {
		focusedImage = {
			$type: 'is.currents.content.defs#imageView',
			blobCid: '',
			imageUrl: item.url,
			width: item.width,
			height: item.height,
			alt: item.alt?.trim() || `Image ${index + 1}`
		};
		imagePreviewOpen = true;
	}

	function toggleImageSelection(item: Staged, event: MouseEvent) {
		if (!imagePreviewOpen && (!suppressSelectionClick || event.detail === 0)) {
			item.selected = !item.selected;
		}
		suppressSelectionClick = false;
	}

	function startAnotherUpload() {
		for (const item of images) if (item.file) URL.revokeObjectURL(item.url);
		staged = staged.filter((item) => (source === 'url' ? item.file : item.imageUrl));
		if (source === 'url') sourceUrl = '';
		pickedCollectionUri = undefined;
		describedImageId = undefined;
		activeLabel = undefined;
		completed = false;
		rateLimited = false;
		source = undefined;
		void goTo('source');
	}

	function addFiles(files: FileList | File[]) {
		if (uploading) return;
		const imgs = Array.from(files).filter((f) => f.type.startsWith('image/'));
		if (imgs.length === 0) return;
		const mapped: Staged[] = imgs.map((file) => ({
			id: `${file.name}-${file.size}-${file.lastModified}-${Math.random()}`,
			file,
			url: URL.createObjectURL(file),
			status: 'pending',
			labels: [],
			selected: true
		}));
		staged = [...staged, ...mapped];
		for (const item of mapped) if (item.file) void prefillAlt(item.id, item.file);
		source = 'device';
		void goTo('alt');
	}

	// On Android the web <input type="file"> hands back a content:// File the WebView can't
	// preview or upload, so native uses the Camera plugin's picker, which returns a webPath we
	// fetch into a real File.
	async function pickFromNative(source: 'camera' | 'gallery') {
		const {
			Camera: NativeCamera,
			CameraResultType,
			CameraSource
		} = await import('@capacitor/camera');
		try {
			const photo = await NativeCamera.getPhoto({
				resultType: CameraResultType.Uri,
				source: source === 'camera' ? CameraSource.Camera : CameraSource.Photos,
				quality: 90,
				correctOrientation: true,
				allowEditing: false
			});
			if (!photo.webPath) return;
			const blob = await (await fetch(photo.webPath)).blob();
			const ext = (photo.format ?? 'jpeg').toLowerCase();
			const file = new File([blob], `capture-${Date.now()}.${ext}`, {
				type: blob.type || `image/${ext}`,
				lastModified: Date.now()
			});
			addFiles([file]);
		} catch (err) {
			// Cancellation is expected; other errors should be visible instead of making the
			// buttons appear inert (for example, camera requests are unavailable in Simulator).
			console.warn('native picker', err);
			const message = err instanceof Error ? err.message : String(err);
			if (!/cancel/i.test(message)) toast.error(message || 'Could not open the picker.');
		}
	}

	// If this exact image already has alt text somewhere in the network, pre-fill
	// the field with it as a suggestion (best-effort; never overwrites typed text).
	async function prefillAlt(id: string, file: File) {
		try {
			const cid = await blobCidFromBytes(await file.arrayBuffer());
			const res = await apiFetch(`/api/blob/alt?cid=${encodeURIComponent(cid)}`);
			if (!res.ok) return;
			const data: { alt?: string } = await res.json();
			const item = staged.find((s) => s.id === id);
			if (item?.status === 'pending' && data.alt && !item.altEdited && !item.alt?.trim()) {
				item.alt = data.alt;
				item.altSuggested = true;
			}
		} catch {
			// Best-effort; ignore (e.g. CID mismatch after an oversized image is downscaled).
		}
	}

	// Paste-from-URL: ask the appview to scrape a page (it fetches server-side to
	// avoid CORS), then stage the images directly, as if uploaded from disk.
	async function fetchFromUrl() {
		const u = sourceUrl.trim();
		if (!u || busySelecting || uploading) return;
		// Client-side check is UX only — the appview re-validates the scheme and
		// blocks internal addresses, since a direct caller can bypass this.
		try {
			const proto = new URL(u).protocol;
			if (proto !== 'http:' && proto !== 'https:') throw new Error();
		} catch {
			toast.error('Enter a valid http(s) URL (including https://).');
			return;
		}
		source = 'url';
		if (webImages.some((item) => item.pageUrl === u)) {
			void goTo('selection');
			return;
		}
		fetching = true;
		try {
			const res = await apiFetch(`/api/extract-images`, {
				method: 'POST',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ url: u })
			});
			if (res.status === 401) {
				auth.user = null;
				promptLogin();
				return;
			}
			if (!res.ok) {
				toast.error('Could not fetch images from that URL.');
				return;
			}
			const data: { images?: string[] } = await res.json();
			const imgs = data.images ?? [];
			if (imgs.length === 0) {
				toast.error('No images found at that URL.');
				return;
			}
			const mapped: Staged[] = imgs.map((imageUrl) => ({
				id: `url-${imageUrl}-${Math.random()}`,
				url: imageUrl,
				imageUrl,
				pageUrl: u,
				status: 'pending',
				labels: [],
				selected: imgs.length === 1
			}));
			staged = [...staged, ...mapped];
			void goTo('selection');
		} catch {
			toast.error('Could not fetch images from that URL.');
		} finally {
			fetching = false;
		}
	}

	function removeStaged(id: string) {
		const item = staged.find((s) => s.id === id);
		if (item?.file) URL.revokeObjectURL(item.url);
		staged = staged.filter((s) => s.id !== id);
		if (source === 'device' && deviceImages.length === 0) void goTo('source');
	}

	// Copy each pick into an in-memory File before resetting the input. On Android Chrome a File
	// from a file input is backed by a content:// reference that's released the moment the input's
	// selection is cleared, so the lazy reads behind the preview's object URL (and the upload)
	// raced input.value='' and randomly came back broken. Read sequentially while the input still
	// holds the selection; in-memory copies are stable.
	async function onFilePick(e: Event) {
		const input = e.currentTarget as HTMLInputElement;
		const picked = input.files
			? Array.from(input.files).filter((f) => f.type.startsWith('image/'))
			: [];
		readingFiles = true;
		const copies: File[] = [];
		for (const f of picked) {
			try {
				copies.push(
					new File([await f.arrayBuffer()], f.name, {
						type: f.type,
						lastModified: f.lastModified
					})
				);
			} catch {
				// Unreadable pick (e.g. a cloud file that never finished downloading) — skip it.
			}
		}
		input.value = '';
		readingFiles = false;
		addFiles(copies);
	}

	// Consume a share the installed web PWA received from the OS share sheet
	// (consumeWebShare in src/lib/share-target.ts forwards it here). The native app takes a
	// different path — its share sheet routes to /share, which is native-only — so this only
	// fires on the web now, but the store shape is shared so both stay in step.
	$effect(() => {
		const p = share.pending;
		if (!p || uploading || busySelecting) return;
		share.pending = null;
		untrack(() => {
			if (p.type === 'image') {
				addFiles(p.files);
			} else {
				sourceUrl = p.url;
				void goTo('source');
				void fetchFromUrl();
			}
		});
	});

	function onDragEnter(e: DragEvent) {
		if (uploading || imagePreviewOpen || busySelecting || !e.dataTransfer?.types.includes('Files'))
			return;
		dragDepth++;
		dragActive = true;
	}
	function onDragOver(e: DragEvent) {
		if (!e.dataTransfer?.types.includes('Files')) return;
		e.preventDefault();
	}
	function onDragLeave() {
		dragDepth = Math.max(0, dragDepth - 1);
		if (dragDepth === 0) dragActive = false;
	}
	function onDrop(e: DragEvent) {
		e.preventDefault();
		dragDepth = 0;
		dragActive = false;
		if (!uploading && !imagePreviewOpen && !busySelecting && e.dataTransfer?.files.length) {
			addFiles(e.dataTransfer.files);
		}
	}

	async function uploadOne(
		item: Staged,
		destination: string
	): Promise<'ok' | 'unauthorized' | 'rate-limited'> {
		item.status = 'uploading';
		try {
			const form = new FormData();
			if (item.file) {
				// Upload straight to the user's PDS (own IP → own rate-limit bucket). No
				// server-side fallback: a dead session (401) re-auths; a missing rpc: scope
				// (403) already fired the reconnect prompt in uploadBlobDirect and fails the
				// item so the user reconnects rather than silently draining the shared bucket.
				try {
					form.append('blob', JSON.stringify(await uploadBlobDirect(item.file)));
				} catch (e) {
					if (e instanceof DirectUploadError && e.phase === 'token' && e.status === 401) {
						item.status = 'pending';
						return 'unauthorized';
					}
					item.status = 'error';
					item.error =
						e instanceof DirectUploadError && e.status === 403
							? 'Reconnect your account to upload'
							: e instanceof Error
								? e.message
								: String(e);
					return 'ok';
				}
			} else if (item.imageUrl) {
				form.append('imageUrl', item.imageUrl);
				if (item.pageUrl) form.append('url', item.pageUrl);
			}
			form.append('collection', destination);
			if (item.alt?.trim()) {
				form.append('alt', item.alt.trim());
			}
			if (item.labels.length > 0) {
				form.append('labels', item.labels.join(','));
			}
			const res = await apiFetch(`/api/save`, {
				method: 'POST',
				body: form,
				headers: { Accept: 'application/json' }
			});
			if (!res.ok) {
				if (res.status === 401) {
					item.status = 'pending';
					return 'unauthorized';
				}
				// Rate-limited by the PDS: leave the item pending so a retry picks it
				// back up, and let the caller stop launching new uploads.
				if (res.status === 429) {
					item.status = 'pending';
					return 'rate-limited';
				}
				item.status = 'error';
				item.error = (await res.text()).trim() || `HTTP ${res.status}`;
				return 'ok';
			}
			item.status = 'done';
		} catch (e) {
			item.status = 'error';
			item.error = String(e);
		}
		return 'ok';
	}

	async function startUpload() {
		const destination = selectedCollectionUri;
		if (!canSave || destination === undefined) return;
		uploadedTo = destination;
		uploading = true;
		completed = false;
		rateLimited = false;

		const queue = selected.filter((s) => s.status !== 'done');
		let cursor = 0;
		let unauthorized = false;
		let hitRateLimit = false;

		const worker = async () => {
			while (!unauthorized && !hitRateLimit) {
				const i = cursor++;
				if (i >= queue.length) return;
				const result = await uploadOne(queue[i], destination);
				if (result === 'unauthorized') unauthorized = true;
				else if (result === 'rate-limited') hitRateLimit = true;
			}
		};

		const concurrency = Math.min(5, queue.length);
		await Promise.all(Array.from({ length: concurrency }, worker));

		uploading = false;
		if (unauthorized) {
			auth.user = null;
			promptLogin();
			return;
		}
		// Stop on the first rate-limit instead of turning the whole batch red:
		// remaining items stay pending so "Retry remaining" can resume them.
		if (hitRateLimit) {
			rateLimited = true;
			toast.error(RATE_LIMIT_MESSAGE);
			return;
		}
		completed = true;
		if (allUploaded) {
			await tick();
			stepHeading?.focus();
		}
	}

	onDestroy(() => {
		for (const s of staged) if (s.file) URL.revokeObjectURL(s.url);
	});
</script>

<svelte:head>
	<title>Upload · Currents</title>
</svelte:head>

<svelte:window
	ondragenter={onDragEnter}
	ondragover={onDragOver}
	ondragleave={onDragLeave}
	ondrop={onDrop}
/>

{#snippet preview(item: Staged, className: string, removeOnError = false)}
	<img
		src={item.url}
		alt=""
		draggable={false}
		loading="lazy"
		decoding="async"
		class={className}
		onload={(event) => {
			const image = event.currentTarget as HTMLImageElement;
			item.width = image.naturalWidth;
			item.height = image.naturalHeight;
		}}
		onerror={removeOnError ? () => removeStaged(item.id) : undefined}
	/>
{/snippet}

{#snippet imageSize(item: Staged)}
	{#if item.width && item.height}
		<span
			class="pointer-events-none absolute right-2 bottom-2 rounded bg-black/70 px-1.5 py-0.5 text-[10px] font-medium text-white tabular-nums"
		>
			{item.width}×{item.height}
		</span>
	{/if}
{/snippet}

<input
	bind:this={fileInputEl}
	type="file"
	accept="image/*"
	multiple
	class="hidden"
	onchange={onFilePick}
/>

<div class="mx-auto w-full max-w-6xl max-md:h-full md:pb-24">
	<h1 class="mb-7 hidden text-3xl font-semibold tracking-tight md:block">Upload images</h1>
	<div
		class="grid items-start gap-5 max-md:h-full max-md:grid-rows-[minmax(0,1fr)] lg:grid-cols-[13rem_minmax(0,1fr)]"
	>
		<nav aria-label="Upload steps" class="hidden lg:block">
			<ol class="space-y-1.5">
				{#each steps as key, index (key)}
					<li>
						{#if index < stepIndex && key !== 'collection'}
							<button
								type="button"
								class="flex w-full items-center gap-3 rounded-xl px-3 py-2.5 text-left hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-60"
								onclick={() => goTo(key)}
								aria-label={`Edit ${STEP_NAMES[key].toLowerCase()}`}
								disabled={uploading || allUploaded}
							>
								<span
									class="grid size-7 shrink-0 place-items-center rounded-full bg-muted text-foreground"
								>
									<Check class="size-3.5" />
								</span>
								<span class="flex min-w-0 flex-col">
									<span class="text-sm font-medium">{STEP_NAMES[key]}</span>
									<span class="text-xs text-muted-foreground">{stepSummaries[key]}</span>
								</span>
							</button>
						{:else}
							<div
								aria-current={index === stepIndex ? 'step' : undefined}
								class="flex items-center gap-3 rounded-xl px-3 py-2.5 text-sm {index === stepIndex
									? 'bg-muted font-semibold text-foreground'
									: 'text-muted-foreground'}"
							>
								<span
									class="grid size-7 shrink-0 place-items-center rounded-full border text-xs tabular-nums"
								>
									{index + 1}
								</span>
								{STEP_NAMES[key]}
							</div>
						{/if}
					</li>
				{/each}
			</ol>
		</nav>

		<section
			aria-labelledby="upload-step-heading"
			class="min-w-0 text-card-foreground max-md:flex max-md:h-full max-md:min-h-0 max-md:flex-col max-md:gap-2 md:rounded-2xl md:border md:bg-card"
		>
			<div
				data-upload-step-scroll
				class="min-h-0 overflow-y-auto overscroll-contain rounded-2xl border bg-card md:contents"
			>
				<header class="border-b px-4 py-4 sm:px-6 sm:py-5">
					{#if source}
						<p class="mb-1 text-xs text-muted-foreground lg:hidden">
							Step {stepIndex + 1} of {steps.length}
						</p>
					{/if}
					<h2
						id="upload-step-heading"
						bind:this={stepHeading}
						tabindex="-1"
						class="text-xl font-semibold tracking-tight outline-none md:scroll-mt-24"
					>
						{allUploaded ? 'Upload complete' : STEP_HEADINGS[step]}
					</h2>
					{#if step === 'selection'}
						<p class="mt-1 text-sm text-muted-foreground" aria-live="polite">
							{total} of {images.length}
							{images.length === 1 ? 'image' : 'images'} selected
						</p>
					{:else if step === 'alt'}
						<p class="mt-1 text-sm text-muted-foreground">
							{describedCount} of {total} images have alt text
						</p>
					{:else if step === 'labels'}
						<p class="mt-1 text-sm text-muted-foreground">
							Choose a label, then select the images it applies to. Uploaded labels apply to every
							copy of the image.
						</p>
					{:else if step === 'collection' && !allUploaded}
						<p class="mt-1 text-sm text-muted-foreground">Collections and saves are public.</p>
					{/if}
				</header>

				<div class="space-y-5 p-4 sm:p-6">
					{#if step === 'source'}
						<div class="grid gap-3 sm:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)]">
							<div class="rounded-xl border bg-background p-4 sm:p-5">
								<ImagePlus class="mb-3 size-5 text-muted-foreground" />
								<h3 class="font-medium">From your device</h3>
								<p class="mt-1 text-sm text-muted-foreground">
									{native
										? 'Choose images from your gallery or take a photo.'
										: 'Browse for images or drag them onto this page.'}
								</p>
								<div class="mt-4 flex flex-wrap items-center gap-2">
									{#if native}
										<Button
											variant="outline"
											onclick={() => pickFromNative('gallery')}
											disabled={busySelecting}
										>
											<Images class="size-4" /> Choose from gallery
										</Button>
										<Button
											variant="ghost"
											onclick={() => pickFromNative('camera')}
											disabled={busySelecting}
										>
											<Camera class="size-4" /> Take photo
										</Button>
									{:else}
										<Button
											variant="outline"
											onclick={() => fileInputEl?.click()}
											disabled={busySelecting}
										>
											{readingFiles ? 'Reading images…' : 'Browse files'}
										</Button>
									{/if}
									{#if deviceImages.length > 0}
										<Button
											variant="ghost"
											disabled={busySelecting}
											onclick={() => {
												source = 'device';
												void goTo('alt');
											}}
										>
											Continue with {deviceImages.length}
											{deviceImages.length === 1 ? 'image' : 'images'}
										</Button>
									{/if}
								</div>
							</div>
							<div class="flex items-center gap-2 sm:flex-col sm:py-2">
								<span class="h-px flex-1 bg-border sm:h-auto sm:w-px"></span>
								<span class="text-sm text-muted-foreground">or</span>
								<span class="h-px flex-1 bg-border sm:h-auto sm:w-px"></span>
							</div>
							<form
								class="min-w-0 rounded-xl border bg-background p-4 sm:p-5"
								onsubmit={(event) => {
									event.preventDefault();
									void fetchFromUrl();
								}}
							>
								<Link2 class="mb-3 size-5 text-muted-foreground" />
								<h3 class="font-medium">From the web</h3>
								<Label for="upload-url" class="mt-2 text-muted-foreground">Page or image URL</Label>
								<div class="mt-2 flex flex-wrap items-start gap-2">
									<Input
										id="upload-url"
										type="url"
										placeholder="https://example.com/gallery"
										bind:value={sourceUrl}
										disabled={busySelecting}
										class="min-w-0 flex-[1_1_10rem]"
									/>
									<Button type="submit" disabled={!sourceUrl.trim() || busySelecting}>
										{fetching ? 'Finding images…' : 'Find images'}
									</Button>
								</div>
							</form>
						</div>
					{:else if step === 'selection'}
						{#if images.length > 0}
							<div
								use:scrollFade
								class="grid max-h-[min(55dvh,38rem)] grid-cols-2 gap-3 overflow-y-auto p-0.5 sm:grid-cols-3 xl:grid-cols-4"
								role="group"
								aria-label="Images found at this URL"
							>
								{#each images as item, index (item.id)}
									<div class="relative aspect-square">
										<button
											type="button"
											class="relative block size-full overflow-hidden rounded-xl border-2 bg-muted select-none [-webkit-touch-callout:none] focus-visible:ring-2 focus-visible:ring-ring {item.selected
												? 'border-primary'
												: 'border-transparent'}"
											aria-pressed={item.selected}
											aria-label={`Image ${index + 1}${item.width && item.height ? `, ${item.width} by ${item.height} pixels` : ''}`}
											disabled={item.status === 'done'}
											onpointerdown={() => (suppressSelectionClick = false)}
											onclick={(event) => toggleImageSelection(item, event)}
											use:longpress={{
												enabled: true,
												onLongPress: () => {
													suppressSelectionClick = true;
													openImagePreview(item, index);
												}
											}}
										>
											{@render preview(
												item,
												`size-full object-cover ${item.selected ? '' : 'opacity-65'}`,
												true
											)}
											{#if item.selected}
												<span
													class="absolute top-2 left-2 grid size-6 place-items-center rounded-full bg-primary text-primary-foreground"
												>
													<Check class="size-4" />
												</span>
											{/if}
											{@render imageSize(item)}
										</button>
										<button
											type="button"
											class="absolute top-2 right-2 grid size-9 place-items-center rounded-full bg-black/70 text-white hover:bg-black/90 focus-visible:ring-2 focus-visible:ring-ring"
											aria-label={`Preview image ${index + 1}`}
											onclick={() => openImagePreview(item, index)}
										>
											<ZoomIn class="size-4" />
										</button>
									</div>
								{/each}
							</div>
						{:else}
							<p class="text-sm text-muted-foreground">
								The images found at this URL could not be loaded.
							</p>
						{/if}
					{:else if step === 'alt' && describedImage}
						{@const item = describedImage}
						<div class="grid min-w-0 gap-4 md:grid-cols-[minmax(0,1.15fr)_minmax(0,1fr)]">
							<div class="min-w-0 space-y-3">
								<div
									class="relative grid h-40 min-w-0 place-items-center overflow-hidden rounded-xl bg-muted sm:h-64"
								>
									{@render preview(item, 'size-full min-h-0 object-contain')}
									{@render imageSize(item)}
								</div>
								{#if total > 1}
									<div
										use:scrollFade={'x'}
										class="flex gap-2 overflow-x-auto p-0.5"
										role="group"
										aria-label="Images to describe"
									>
										{#each selected as entry, index (entry.id)}
											<button
												type="button"
												class="relative size-12 shrink-0 overflow-hidden rounded-lg border-2 bg-muted focus-visible:ring-2 focus-visible:ring-ring sm:size-14 {entry.id ===
												item.id
													? 'border-primary'
													: 'border-transparent'}"
												aria-label={`Edit alt text for image ${index + 1}${entry.alt?.trim() ? ', described' : ''}`}
												aria-pressed={entry.id === item.id}
												onclick={() => (describedImageId = entry.id)}
											>
												{@render preview(entry, 'size-full object-cover')}
												{#if entry.alt?.trim()}
													<span
														class="absolute right-0.5 bottom-0.5 grid size-4 place-items-center rounded-full bg-primary text-primary-foreground"
													>
														<Check class="size-3" />
													</span>
												{/if}
											</button>
										{/each}
									</div>
								{/if}
							</div>
							<div class="flex min-w-0 flex-col gap-3">
								<div class="flex items-center justify-between gap-2">
									<span class="min-w-0 truncate text-sm font-medium" title={item.file?.name}>
										{item.file?.name ?? `Image ${describedIndex + 1}`}
									</span>
									{#if item.file && item.status !== 'done'}
										<Button variant="ghost" size="sm" onclick={() => removeStaged(item.id)}>
											Remove image
										</Button>
									{/if}
								</div>
								<div class="space-y-2">
									<Label for="upload-alt-text"
										>Alt text <span class="font-normal text-muted-foreground">Optional</span></Label
									>
									<Textarea
										id="upload-alt-text"
										bind:value={item.alt}
										oninput={() => {
											item.altEdited = true;
											item.altSuggested = false;
										}}
										disabled={item.status === 'done'}
										maxlength={2000}
										rows={5}
										placeholder="Describe what’s in this image."
									/>
									{#if item.altSuggested}
										<p class="text-xs text-muted-foreground">
											Suggested from another save of this image.
										</p>
									{/if}
								</div>
								{#if total > 1}
									<div class="mt-auto flex items-center justify-between gap-2">
										<span class="text-xs text-muted-foreground"
											>Image {describedIndex + 1} of {total}</span
										>
										<div class="flex gap-1">
											<Button
												variant="outline"
												size="icon-sm"
												aria-label="Previous image"
												disabled={describedIndex === 0}
												onclick={() => (describedImageId = selected[describedIndex - 1]?.id)}
												><ChevronLeft class="size-4" /></Button
											>
											<Button
												variant="outline"
												size="icon-sm"
												aria-label="Next image"
												disabled={describedIndex === total - 1}
												onclick={() => (describedImageId = selected[describedIndex + 1]?.id)}
												><ChevronRight class="size-4" /></Button
											>
										</div>
									</div>
								{/if}
							</div>
						</div>
					{:else if step === 'labels'}
						<div class="flex flex-wrap gap-2" role="group" aria-label="Moderation labels">
							{#each SELF_LABEL_OPTIONS as opt (opt.val)}
								<Button
									variant={activeLabel === opt.val ? 'default' : 'outline'}
									size="sm"
									aria-pressed={activeLabel === opt.val}
									onclick={() => (activeLabel = opt.val)}
								>
									{opt.label}
								</Button>
							{/each}
						</div>
						{#if activeLabel}
							<div class="flex flex-wrap items-center justify-between gap-2">
								<span class="text-sm text-muted-foreground" aria-live="polite">
									{activeLabelName} applied to {activeLabelCount} of {editableCount}
								</span>
								<div class="flex flex-wrap gap-1">
									<Button
										variant="outline"
										size="sm"
										onclick={() => setLabelForAll(true)}
										disabled={activeLabelCount === editableCount}
									>
										Add to all
									</Button>
									<Button
										variant="ghost"
										size="sm"
										onclick={() => setLabelForAll(false)}
										disabled={activeLabelCount === 0}
									>
										Remove from all
									</Button>
								</div>
							</div>
						{/if}
						<div
							use:scrollFade
							class="grid max-h-[min(55dvh,38rem)] grid-cols-3 gap-3 overflow-y-auto p-0.5 sm:grid-cols-4 xl:grid-cols-5"
							role="group"
							aria-label="Images to label"
						>
							{#each selected as item, index (item.id)}
								{@const applied = activeLabel ? item.labels.includes(activeLabel) : false}
								{@const appliedLabelsId = `upload-image-labels-${index}`}
								<button
									type="button"
									class="relative aspect-square overflow-hidden rounded-xl border-2 bg-muted focus-visible:ring-2 focus-visible:ring-ring {applied
										? 'border-primary'
										: 'border-transparent'}"
									aria-label={activeLabelName
										? `Apply ${activeLabelName} to image ${index + 1}`
										: `Image ${index + 1}`}
									aria-pressed={activeLabel ? applied : undefined}
									aria-describedby={item.labels.length > 0 ? appliedLabelsId : undefined}
									disabled={!activeLabel || item.status === 'done'}
									onclick={() => activeLabel && setLabel(item, activeLabel, !applied)}
								>
									{@render preview(item, 'size-full object-cover')}
									{#if applied}
										<span
											class="absolute top-2 left-2 grid size-6 place-items-center rounded-full bg-primary text-primary-foreground"
										>
											<Check class="size-4" />
										</span>
									{/if}
									{#if item.labels.length > 0}
										<span
											id={appliedLabelsId}
											class="pointer-events-none absolute inset-x-1.5 bottom-1.5 flex flex-wrap gap-0.5"
										>
											{#each SELF_LABEL_OPTIONS.filter( (opt) => item.labels.includes(opt.val) ) as opt (opt.val)}
												<Badge
													class="h-auto min-h-4 max-w-full border-white/10 bg-black/80 px-1.5 text-[10px] leading-tight text-white sm:text-xs"
												>
													{opt.label}
												</Badge>
											{/each}
										</span>
									{/if}
								</button>
							{/each}
						</div>
					{:else if step === 'collection'}
						{#if !allUploaded}
							<div class="grid items-start gap-4 md:grid-cols-[minmax(0,1fr)_15rem]">
								<div
									class="flex max-h-[min(42dvh,26rem)] flex-col overflow-hidden rounded-[calc(var(--radius-2xl)+var(--collection-inset)+1px)] border bg-background p-(--collection-inset) [--collection-inset:--spacing(1.5)]"
									style:max-height="round(down, min(42dvh, 26rem), 1px)"
									inert={uploading}
								>
									<div
										use:scrollFade
										class="scrollbar-hide min-h-0 overflow-y-auto rounded-2xl"
										role="group"
										aria-label="Available collections"
									>
										<CollectionSelector
											variant="inline"
											selectedUri={selectedCollectionUri}
											onSelect={(uri) => (pickedCollectionUri = uri)}
										/>
									</div>
								</div>
								<div class="space-y-2 rounded-xl bg-muted/50 p-4 text-sm">
									{#if selectedCollectionName}
										<p class="border-b pb-2 text-muted-foreground" aria-live="polite">
											Saving to <strong class="font-medium text-foreground"
												>{selectedCollectionName}</strong
											>
										</p>
									{/if}
									<p class="font-medium">{total} {total === 1 ? 'image' : 'images'}</p>
									<p class="text-muted-foreground">{describedCount} with alt text</p>
									<p class="text-muted-foreground">{labelledCount} with moderation labels</p>
								</div>
							</div>
						{/if}
						{#if uploading}
							<div class="space-y-2" role="status">
								<p class="text-sm font-medium">Uploading {processed} of {total}</p>
								<Progress value={progressValue} />
							</div>
						{:else if completed || rateLimited}
							<div class="space-y-2" role="status">
								{#if rateLimited}
									<div class="flex items-start gap-2 text-sm text-destructive">
										<TriangleAlert class="size-4 shrink-0" />
										<p>{RATE_LIMIT_MESSAGE}</p>
									</div>
								{/if}
								<p class="text-sm font-medium">
									{doneCount} uploaded{errorCount > 0 ? ` · ${errorCount} failed` : ''}
								</p>
							</div>
						{/if}
						{#if errorCount > 0 && !uploading}
							<ul use:scrollFade class="max-h-60 space-y-2 overflow-y-auto">
								{#each selected as item, index (item.id)}
									{#if item.status === 'error'}
										<li class="flex items-center gap-3 rounded-lg border px-3 py-2">
											{@render preview(item, 'size-9 shrink-0 rounded object-cover bg-muted')}
											<div class="min-w-0">
												<p class="truncate text-sm font-medium">
													{item.file?.name ?? `Image ${index + 1}`}
												</p>
												<p class="text-xs text-destructive" role="alert">
													{item.error || 'Upload failed'}
												</p>
											</div>
										</li>
									{/if}
								{/each}
							</ul>
						{/if}
					{/if}
				</div>
			</div>

			{#if step !== 'source'}
				<div class="relative isolate z-10 shrink-0 max-md:mt-auto md:sticky md:bottom-0">
					<div
						data-upload-actions-backing
						aria-hidden="true"
						class="pointer-events-none absolute top-0 -bottom-(--mobile-bottom-bar-clearance) left-1/2 -z-10 w-screen -translate-x-1/2 app-page-background md:hidden"
					></div>
					<footer
						class="flex flex-wrap items-center justify-between gap-2 rounded-2xl border bg-card/95 p-4 backdrop-blur-md sm:px-6 md:rounded-t-none md:border-x-0 md:border-b-0"
					>
						{#if allUploaded}
							<Button variant="outline" onclick={startAnotherUpload}>Upload more images</Button>
							<Button
								href={uploadedTo
									? `/profile/${auth.user?.handle}/collection/${uploadedTo.split('/').pop()}`
									: `/profile/${auth.user?.handle}`}
							>
								{uploadedTo ? 'Go to collection' : 'Go to profile'}
							</Button>
						{:else}
							<Button
								variant="ghost"
								onclick={() => goTo(steps[stepIndex - 1])}
								disabled={uploading}
							>
								<ChevronLeft class="size-4" /> Back
							</Button>
							{#if step === 'collection'}
								<Button onclick={startUpload} disabled={!canSave}>
									{uploading
										? 'Uploading…'
										: completed || rateLimited
											? 'Retry remaining'
											: 'Start upload'}
								</Button>
							{:else}
								<Button onclick={() => goTo(steps[stepIndex + 1])} disabled={total === 0}>
									{step === 'labels' && labelledCount === 0
										? 'Continue without labels'
										: 'Continue'}
									<ArrowRight class="size-4" />
								</Button>
							{/if}
						{/if}
					</footer>
				</div>
			{/if}
		</section>
	</div>
</div>

{#if focusedImage}
	<ImageFocusDialog
		bind:open={imagePreviewOpen}
		image={focusedImage}
		alt={focusedImage.alt ?? ''}
	/>
{/if}

{#if dragActive}
	<div
		class="pointer-events-none fixed inset-0 z-50 grid place-items-center bg-background/80 backdrop-blur-sm"
	>
		<div
			class="rounded-2xl border-2 border-dashed border-foreground/40 px-8 py-6 text-lg font-medium"
		>
			Drop images to upload
		</div>
	</div>
{/if}
