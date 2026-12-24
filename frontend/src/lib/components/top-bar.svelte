<script lang="ts">
	import { goto } from '$app/navigation';
	import { toast } from 'svelte-sonner';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { scrollY } from 'svelte/reactivity/window';
	import { IsMobile } from '$lib/hooks/is-mobile.svelte';
	import { apiFetch, logoutUrl } from '$lib/api';
	import { clearAuthToken } from '$lib/auth-storage';
	import { isNative, isAndroid, isIos, isMobileWeb, isStandalonePwa } from '$lib/platform';
	import { shouldOpenExternally, openExternal } from '$lib/external';
	import { pwaInstall, promptInstall } from '$lib/stores/pwa-install.svelte';
	import { Button } from '$lib/components/ui/button';
	import * as DropdownMenu from '$lib/components/ui/dropdown-menu';
	import * as Avatar from '$lib/components/ui/avatar';
	import { setMode, userPrefersMode } from 'mode-watcher';
	import { fade, fly } from 'svelte/transition';
	import { cubicOut } from 'svelte/easing';
	import LogOut from '@lucide/svelte/icons/log-out';
	import UserIcon from '@lucide/svelte/icons/user';
	import Download from '@lucide/svelte/icons/download';
	import Sun from '@lucide/svelte/icons/sun';
	import Moon from '@lucide/svelte/icons/moon';
	import Monitor from '@lucide/svelte/icons/monitor';
	import ArrowLeft from '@lucide/svelte/icons/arrow-left';
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import Check from '@lucide/svelte/icons/check';
	import Images from '@lucide/svelte/icons/images';
	import Folder from '@lucide/svelte/icons/folder';
	import Plus from '@lucide/svelte/icons/plus';
	import FolderPlus from '@lucide/svelte/icons/folder-plus';
	import ImagePlus from '@lucide/svelte/icons/image-plus';
	import Puzzle from '@lucide/svelte/icons/puzzle';
	import Smartphone from '@lucide/svelte/icons/smartphone';
	import Newspaper from '@lucide/svelte/icons/newspaper';
	import MessageSquare from '@lucide/svelte/icons/message-square';
	import CircleHelp from '@lucide/svelte/icons/circle-question-mark';
	import Settings from '@lucide/svelte/icons/settings';
	import Bell from '@lucide/svelte/icons/bell';
	import Heart from '@lucide/svelte/icons/heart';
	import CurrentsLogoPill from '$lib/components/currents-logo-pill.svelte';
	import SearchLensIcon from '$lib/components/search-lens-icon.svelte';
	import ThemeToggle from '$lib/components/theme-toggle.svelte';
	import { Badge } from '$lib/components/ui/badge/index.js';
	import CollectionCreateDialog from '$lib/components/collection-create-dialog.svelte';
	import BrowserExtensionDialog from '$lib/components/browser-extension-dialog.svelte';
	import InstallAppDialog from '$lib/components/install-app-dialog.svelte';
	import NotificationsDialog from '$lib/components/notifications-dialog.svelte';
	import ModeSwitcher from '$lib/components/mode-switcher.svelte';
	import ExploreFeedNav from '$lib/components/explore-feed-nav.svelte';
	import { measureSearch, searchPill, type SearchOrigin } from './search-panel.svelte';
	import SearchCommand from '$lib/components/search-command.svelte';
	import { addCollection } from '$lib/stores/collections.svelte';
	import { notifications, refreshNotifications } from '$lib/stores/notifications.svelte';
	import { social, refreshSocial } from '$lib/stores/social.svelte';
	import {
		features,
		loadSeenFeatures,
		markFeatureSeen,
		isFeatureSeen,
		FEATURE_PINTEREST_IMPORT,
		FEATURE_BLUESKY_IMPORT,
		FEATURE_BECOME_SUPPORTER,
		FEATURE_COLOR_SEARCH
	} from '$lib/stores/features.svelte';
	import { supporter, loadSupporterStatus } from '$lib/stores/supporter.svelte';
	import { openSettings } from '$lib/stores/settings.svelte';
	import { detectBrowser } from '$lib/browser';
	import type { CollectionView } from '$lib/types';
	import { mobileBottomBarState } from '$lib/mode-tabs.svelte';

	let {
		user,
		landing = false,
		fadeContent = false,
		site,
		authPending = false,
		actionsOnly = false,
		inlineActions = false,
		mobileTitle,
		scrollbarInset = 0
	}: {
		user: { did: string; handle: string; displayName?: string; avatar?: string } | null;
		landing?: boolean;
		fadeContent?: boolean;
		site?: boolean;
		authPending?: boolean;
		actionsOnly?: boolean;
		inlineActions?: boolean;
		mobileTitle?: string;
		scrollbarInset?: number;
	} = $props();

	// Android and web need the raised mobile bar; iOS keeps extra room for its native layout.
	const raisedMobileBar = isAndroid() || !isNative();
	let routeMode = $derived<'organize' | 'explore'>(
		page.url.pathname.startsWith('/organize') ? 'organize' : 'explore'
	);

	let searchCommandOpen = $state(false);
	let desktopActionsEl = $state<HTMLDivElement>();
	let searchOrigin = $state<SearchOrigin>();

	function openSearch(
		button: HTMLElement | null | undefined = desktopActionsEl?.querySelector('button')
	) {
		searchOrigin = measureSearch(button?.closest<HTMLElement>('[data-search-pill]') ?? button);
		searchCommandOpen = true;
	}
	let createCollectionOpen = $state(false);
	let browserExtensionDialogOpen = $state(false);
	let installAppDialogOpen = $state(false);
	let notificationsOpen = $state(false);
	let moderationConsent = $derived(page.url.searchParams.get('bluesky-moderation') ?? undefined);

	$effect(() => {
		if (user && moderationConsent) notificationsOpen = true;
	});
	const mobile = new IsMobile();
	const themes = [
		{ value: 'light', label: 'Light', icon: Sun },
		{ value: 'dark', label: 'Dark', icon: Moon },
		{ value: 'system', label: 'System', icon: Monitor }
	] as const;

	// Which cluster menu is open, if any. Opening one closes the rest: a touch tap
	// on a second trigger never reaches bits-ui's interact-outside handler, so
	// without this the first menu stays open behind the second one on phones
	// (mouse clicks close it fine, which is why this only shows up on touch).
	// Ids are per instance — the desktop and mobile clusters are both in the DOM.
	let openMenu = $state<string | null>(null);
	function toggleMenu(id: string, open: boolean) {
		if (open) openMenu = id;
		// Ignore the close that fires on the menu we just superseded.
		else if (openMenu === id) openMenu = null;
	}
	// The mobile bottom bar; its menus anchor to it (centered) instead of to their buttons.
	let bottomBarEl = $state<HTMLElement | undefined>();
	let isExploreFeed = $derived(page.route.id === '/(with-navbar)/explore/[...level]');
	const guestExplore = $derived(
		!actionsOnly &&
			!isNative() &&
			!user &&
			(isExploreFeed || page.route.id === '/(with-navbar)/explore')
	);

	// Only items the user hasn't acted on yet count toward the unread indicator —
	// disputes are waiting on a moderator, not on the author.
	let pendingCount = $derived(notifications.items.filter((i) => !i.disputed).length);
	// Combined unread = pending moderation items + unseen followers (Activity tab).
	let unreadCount = $derived(pendingCount + social.unseenCount);

	// One-time "new feature" indicators (server-backed). Gate on `loaded` so we
	// never flash a dot before knowing what the user has already seen.
	let showPinterestNew = $derived(features.loaded && !isFeatureSeen(FEATURE_PINTEREST_IMPORT));
	let showBlueskyImportNew = $derived(features.loaded && !isFeatureSeen(FEATURE_BLUESKY_IMPORT));
	// Color search lives behind the palette toggle inside the search command, so
	// the dot on the search button is what leads there; the toggle carries its
	// own dot and clears the flag once the panel opens.
	let showColorSearchNew = $derived(
		!!user && features.loaded && !isFeatureSeen(FEATURE_COLOR_SEARCH)
	);

	// The supporter item in the avatar menu — a "Become a supporter" CTA for
	// non-supporters, or a "You're a supporter" badge for existing ones.
	// The one-time "new" indicator only makes sense for the CTA, not existing supporters.
	let showSupporterNew = $derived(
		features.loaded && !supporter.subscribed && !isFeatureSeen(FEATURE_BECOME_SUPPORTER)
	);

	let avatarDot = $derived(unreadCount > 0 || showBlueskyImportNew || showSupporterNew);

	// What's currently being searched, surfaced next to the search button so the
	// query stays visible after the command dialog closes. Color searches carry the
	// hex (and paint the lens); hybrid searches carry both text and hex.
	let activeSearch = $derived.by(() => {
		if (page.route.id !== '/(with-navbar)/search/[type]/[query]') return null;
		const param = page.params.query ?? '';
		if (page.params.type === 'color') {
			return { text: page.url.searchParams.get('q') ?? '', color: '#' + param };
		}
		return param ? { text: param, color: '' } : null;
	});

	const resultTypes = [
		{ type: 'saves', label: 'Images', icon: Images },
		{ type: 'users', label: 'Profiles', icon: UserIcon },
		{ type: 'collections', label: 'Collections', icon: Folder }
	] as const;

	let resultType = $derived(resultTypes.find((t) => t.type === page.params.type));

	// Mobile keeps a floating back button on every page except the explore home.
	let showBack = $derived(
		!landing && page.url.pathname !== '/' && !page.url.pathname.startsWith('/explore')
	);
	function goBack() {
		// Back means browser Back, including returning to the external page that opened Currents.
		// Only use the Explore fallback when this tab truly has no previous history entry.
		if (history.length > 1) history.back();
		else goto(resolve('explore'));
	}

	function openPinterestImport() {
		markFeatureSeen(FEATURE_PINTEREST_IMPORT);
		goto(resolve('import/pinterest'));
	}

	// Public pages render before the browser auth refresh finishes, so `user` can become known
	// after this component mounts. Load the account state once that happens.
	let loadedForDid: string | null = null;
	$effect(() => {
		if (!user || loadedForDid === user.did) return;
		loadedForDid = user.did;
		void refreshNotifications();
		void refreshSocial();
		if (!features.loaded) void loadSeenFeatures();
		if (!supporter.loaded) void loadSupporterStatus();
	});

	function handleCollectionCreated(collection: CollectionView) {
		addCollection(collection);
		toast.success(`Collection "${collection.name}" created`);
	}

	const native = isNative();
	const desktopWordmark = $derived(site || (!user && !native));
	// On mobile web, offer "Install app" (PWA) instead of the browser-extension item, which is
	// desktop-only. Hide both inside the native shell and once running as an installed PWA.
	const mobileWeb = !native && isMobileWeb();
	const standalone = isStandalonePwa();
	const showExtension = !native && !mobileWeb;
	let showInstall = $derived(mobileWeb && !standalone && !pwaInstall.installed);

	async function handleLogout() {
		if (native) {
			try {
				await apiFetch('/oauth/logout');
			} catch {
				// best effort; even if the server call fails we still clear local state
			}
			await clearAuthToken();
			// Full reload of the local bundle wipes every store (and the layout's own `user`
			// state), mirroring the web full-reload logout — a plain goto leaves stale state
			// that keeps the app looking logged in.
			window.location.href = '/';
		} else {
			window.location.href = logoutUrl();
		}
	}

	async function handleInstallApp() {
		// Chromium gives us a deferred prompt to fire directly; otherwise (iOS, or no prompt
		// captured yet) fall back to platform instructions.
		if (pwaInstall.canPrompt) {
			await promptInstall();
		} else {
			installAppDialogOpen = true;
		}
	}

	function handleBrowserExtension() {
		const browser = detectBrowser();
		if (browser === 'firefox') {
			window.open(
				'https://addons.mozilla.org/en-US/firefox/addon/save-to-currents/',
				'_blank',
				'noopener'
			);
		} else if (browser === 'safari') {
			browserExtensionDialogOpen = true;
		} else {
			window.open(
				'https://chromewebstore.google.com/detail/save-to-currents/kdifjldjjhopgdhppjpknloichglmmdi',
				'_blank',
				'noopener'
			);
		}
	}

	// The blog is prerendered outside the SPA — open it in the system browser from the native
	// app / PWA, otherwise navigate in-app.
	function openBlog() {
		if (shouldOpenExternally()) openExternal('/blog');
		else goto(resolve('blog'));
	}

	async function openFeedback() {
		if (native) {
			const { Browser } = await import('@capacitor/browser');
			await Browser.open({ url: 'https://currents.is/feedback' });
		} else {
			window.open('https://currents.is/feedback', '_blank', 'noopener');
		}
	}

	// /support-us (external Polar checkout) is hidden from the native apps for App Store
	// compliance — it redirects to / on native. Google Play permits linking out, so on Android
	// open the page in the system browser where the checkout works; iOS can't sell in-app at
	// all, so it opens the settings Subscription section (perks + manage-subscription) instead.
	function openSupportUs() {
		if (!supporter.subscribed) markFeatureSeen(FEATURE_BECOME_SUPPORTER);
		if (isAndroid()) openExternal('/support-us');
		else if (isIos()) openSettings('subscription');
		else goto(resolve('support-us'));
	}

	const actionMenu =
		'max-h-(--bits-floating-available-height) w-68 max-w-[calc(100vw-1rem)] rounded-[calc(var(--radius-2xl)+--spacing(1.5))] max-md:**:data-[slot=dropdown-menu-item]:min-h-11';
	// Shared shell for the floating button clusters (add display per instance).
	const glassGroup =
		'pointer-events-auto shrink-0 items-center gap-0.5 rounded-full border bg-primary-foreground/80 bg-clip-padding p-1 backdrop-blur-sm';
	const floatingTheme =
		'pointer-events-auto hidden size-10 shrink-0 rounded-full border-border bg-primary-foreground/80 text-foreground shadow-md shadow-black/15 backdrop-blur-sm hover:bg-primary-foreground aria-expanded:bg-primary-foreground md:inline-flex';
</script>

{#snippet searchQuery()}
	{#if activeSearch?.text}
		<span class="min-w-0 truncate">{activeSearch.text}</span>
	{/if}
	{#if activeSearch?.color}
		<span class="shrink-0 font-mono text-xs text-muted-foreground uppercase">
			{activeSearch.color}
		</span>
	{/if}
{/snippet}

{#snippet resultPill(mobile: boolean)}
	<div
		data-search-pill
		class="pointer-events-auto flex h-10 items-center rounded-full border border-border bg-primary-foreground/80 bg-clip-padding pr-1 text-sm font-medium shadow-md shadow-black/15 backdrop-blur-sm {mobile
			? 'max-w-[calc(100vw-2rem)]'
			: 'max-w-80 md:max-lg:max-w-[calc(100vw-36rem)]'}"
	>
		<button
			type="button"
			aria-label={mobile ? activeSearch?.text : 'Search'}
			class="flex h-full min-w-0 items-center gap-2 rounded-full pr-2.5 pl-[10px] hover:text-muted-foreground"
			onclick={(e) => openSearch(e.currentTarget)}
		>
			{#if !mobile}<SearchLensIcon class="size-[18px] shrink-0" />{/if}
			{@render searchQuery()}
		</button>
		<DropdownMenu.Root>
			<DropdownMenu.Trigger
				aria-label="Search type: {resultType?.label}"
				class="flex h-[30px] shrink-0 items-center gap-1 rounded-full border border-border bg-background pr-2 pl-3 text-[13px] font-medium shadow-[0_1px_3px_rgb(0_0_0/0.16)] hover:bg-muted dark:border-input dark:bg-muted dark:shadow-black/40"
			>
				{resultType?.label}<ChevronDown class="size-3.5" />
			</DropdownMenu.Trigger>
			<DropdownMenu.Content side={mobile ? 'top' : 'bottom'} align="end" class="w-40">
				{#each resultTypes as item (item.type)}
					<DropdownMenu.Item
						aria-current={page.params.type === item.type ? 'page' : undefined}
						class="aria-[current=page]:bg-muted"
						onSelect={() => {
							if (page.params.type !== item.type)
								void goto(
									resolve('/(with-navbar)/search/[type]/[query]', {
										type: item.type,
										query: encodeURIComponent(page.params.query!)
									})
								);
						}}
					>
						<item.icon />{item.label}
						{#if page.params.type === item.type}<Check class="ml-auto" />{/if}
					</DropdownMenu.Item>
				{/each}
			</DropdownMenu.Content>
		</DropdownMenu.Root>
	</div>
{/snippet}

{#snippet searchButton(variant: 'ghost' | 'glass', extraClass = '')}
	{#if variant === 'glass' && activeSearch && resultType}
		{@render resultPill(false)}
	{:else}
		<Button
			{variant}
			size="icon"
			class="relative rounded-full {variant === 'glass' ? searchPill : ''} {activeSearch?.color
				? 'md:max-lg:max-w-[calc(100vw-36rem)]'
				: ''} {extraClass}"
			type="button"
			aria-label="Search"
			onclick={(event) => openSearch(event.currentTarget)}
		>
			<SearchLensIcon class="size-4 md:size-[18px]" color={activeSearch?.color} />
			{#if variant === 'glass'}
				<span class="hidden min-w-0 items-baseline gap-1.5 md:flex">
					{#if activeSearch}
						{@render searchQuery()}
					{:else}
						Search
					{/if}
				</span>
			{/if}
			{#if showColorSearchNew}
				<span
					class="absolute top-0 right-0 inline-flex h-2.5 w-2.5 rounded-full bg-red-500 ring-2 ring-background"
					aria-label="New feature available"
				></span>
			{/if}
		</Button>
	{/if}
{/snippet}

{#snippet loginButton(size: 'default' | 'lg', extraClass = '')}
	<Button
		href={resolve('login')}
		{size}
		class="pointer-events-auto shrink-0 rounded-full px-5 {extraClass}"
	>
		Log in
	</Button>
{/snippet}

{#snippet guestActions(showTheme: boolean)}
	<div class="pointer-events-auto flex h-12 shrink-0 items-center gap-2 max-[360px]:gap-1 sm:h-13">
		{#if showTheme}<ThemeToggle class={floatingTheme} />{/if}
		{@render searchButton('glass', 'size-10')}
		{@render loginButton(
			'lg',
			`border-border shadow-md shadow-black/15 max-[360px]:px-3 ${authPending ? 'invisible' : ''}`
		)}
	</div>
{/snippet}

{#snippet plusMenu(
	id: string,
	side: 'top' | 'bottom',
	align: 'center' | 'end',
	anchor?: HTMLElement
)}
	<DropdownMenu.Root bind:open={() => openMenu === id, (v) => toggleMenu(id, v)}>
		<DropdownMenu.Trigger class="shrink-0 outline-none">
			{#snippet child({ props })}
				<Button
					{...props}
					variant={anchor ? 'ghost' : 'glass'}
					size="icon"
					class="relative rounded-full md:size-10"
					type="button"
					aria-label="Add"
				>
					<Plus
						class="size-5 transition-transform duration-200 motion-reduce:transition-none {openMenu ===
						id
							? 'rotate-45'
							: ''}"
					/>
					{#if showPinterestNew}
						<span
							class="absolute top-0 right-0 size-2.5 rounded-full bg-red-500 ring-2 ring-background"
							aria-label="New feature available"
						></span>
					{/if}
				</Button>
			{/snippet}
		</DropdownMenu.Trigger>
		<DropdownMenu.Content
			{side}
			{align}
			customAnchor={anchor ?? null}
			class="{actionMenu} md:w-max"
		>
			<DropdownMenu.Item onclick={() => (createCollectionOpen = true)}>
				<FolderPlus class="size-4" />
				Create collection
			</DropdownMenu.Item>
			<DropdownMenu.Item onclick={() => goto(resolve('upload'))}>
				<ImagePlus class="size-4" />
				Upload images
			</DropdownMenu.Item>
			<DropdownMenu.Item onclick={openPinterestImport}>
				<Download class="size-4" />
				Import from Pinterest
				{#if showPinterestNew}
					<Badge class="ml-auto bg-red-500/15 text-red-700 dark:text-red-300">New</Badge>
				{/if}
			</DropdownMenu.Item>
		</DropdownMenu.Content>
	</DropdownMenu.Root>
{/snippet}

{#snippet avatarMenu(
	id: string,
	side: 'top' | 'bottom',
	align: 'center' | 'end',
	anchor?: HTMLElement
)}
	{#if user}
		<DropdownMenu.Root bind:open={() => openMenu === id, (v) => toggleMenu(id, v)}>
			<DropdownMenu.Trigger
				aria-label="Profile menu"
				class="relative flex size-9 shrink-0 items-center justify-center rounded-full outline-none focus-visible:ring-2 focus-visible:ring-ring md:size-10 md:border md:bg-primary-foreground/80 md:bg-clip-padding md:shadow-md md:shadow-black/15 md:backdrop-blur-sm md:hover:bg-primary-foreground md:aria-expanded:bg-primary-foreground"
			>
				<Avatar.Root class="md:size-full md:after:border-0">
					{#if user.avatar}
						<Avatar.Image src={user.avatar} alt={user.displayName ?? user.handle} />
					{/if}
					<Avatar.Fallback>
						<UserIcon class="size-4" />
					</Avatar.Fallback>
				</Avatar.Root>
				{#if avatarDot}
					<span
						class="absolute top-0 right-0 inline-flex h-2.5 w-2.5 rounded-full bg-red-500 ring-2 ring-background"
						aria-label={unreadCount > 0 ? `${unreadCount} unread` : 'New feature available'}
					></span>
				{/if}
			</DropdownMenu.Trigger>
			<DropdownMenu.Content
				{side}
				{align}
				customAnchor={anchor ?? null}
				class="{actionMenu} rounded-b-[1.75rem]"
			>
				<DropdownMenu.Label>
					{#if user.displayName}
						<div class="truncate text-base text-primary">{user.displayName}</div>
					{/if}
					<div class="truncate font-normal text-muted-foreground">@{user.handle}</div>
				</DropdownMenu.Label>
				<DropdownMenu.Separator />
				<DropdownMenu.Item
					onclick={() => goto(resolve('/(with-navbar)/profile/[handle]', { handle: user.handle }))}
				>
					<UserIcon class="size-4" />
					Go to profile
					{#if showBlueskyImportNew}
						<Badge class="ml-auto bg-red-500/15 text-red-700 dark:text-red-300">New</Badge>
					{/if}
				</DropdownMenu.Item>
				<DropdownMenu.Item onclick={() => (notificationsOpen = true)}>
					<Bell class="size-4" />
					<span>Notifications</span>
					{#if unreadCount > 0}
						<Badge class="ml-auto bg-red-500/15 text-red-700 dark:text-red-300">
							{unreadCount}
						</Badge>
					{/if}
				</DropdownMenu.Item>
				<DropdownMenu.Item onclick={() => openSettings()}>
					<Settings />
					Settings
				</DropdownMenu.Item>
				<DropdownMenu.Separator />
				<DropdownMenu.Item onclick={openSupportUs}>
					<Heart class="size-4 fill-pink-500 stroke-pink-500" />
					{supporter.subscribed ? "You're a supporter" : 'Become a supporter'}
					{#if showSupporterNew}
						<Badge class="ml-auto bg-red-500/15 text-red-700 dark:text-red-300">New</Badge>
					{/if}
				</DropdownMenu.Item>
				<DropdownMenu.Sub>
					<DropdownMenu.SubTrigger class="gap-2.5 max-md:min-h-11">
						<CircleHelp />
						Help &amp; Resources
					</DropdownMenu.SubTrigger>
					<DropdownMenu.Portal>
						<DropdownMenu.SubContent
							side={mobile.current ? 'top' : 'right'}
							align={mobile.current ? 'center' : 'start'}
							sideOffset={6}
							collisionPadding={8}
							class="z-60 w-60 rounded-[calc(var(--radius-2xl)+--spacing(1.5))] max-md:**:data-[slot=dropdown-menu-item]:min-h-11"
						>
							{#if showInstall}
								<DropdownMenu.Item onclick={handleInstallApp}>
									<Smartphone class="size-4" />
									Install app
								</DropdownMenu.Item>
							{:else if showExtension}
								<DropdownMenu.Item onclick={handleBrowserExtension}>
									<Puzzle class="size-4" />
									Get browser extension
								</DropdownMenu.Item>
							{/if}
							<DropdownMenu.Item onclick={openBlog}>
								<Newspaper class="size-4" />
								Blog
							</DropdownMenu.Item>
							<DropdownMenu.Item onclick={openFeedback}>
								<MessageSquare class="size-4" />
								Leave feedback
							</DropdownMenu.Item>
						</DropdownMenu.SubContent>
					</DropdownMenu.Portal>
				</DropdownMenu.Sub>
				<DropdownMenu.Separator />
				<DropdownMenu.Item onclick={handleLogout}>
					<LogOut class="size-4" />
					Log out
				</DropdownMenu.Item>
				<DropdownMenu.Separator />
				<DropdownMenu.RadioGroup
					aria-label="Theme"
					value={userPrefersMode.current}
					class="flex rounded-full bg-foreground/5 p-1"
				>
					{#each themes as theme (theme.value)}
						<DropdownMenu.RadioItem
							value={theme.value}
							closeOnSelect={false}
							onSelect={() => setMode(theme.value)}
							class="h-9 flex-1 justify-center gap-1.5 rounded-full p-0 text-xs text-muted-foreground aria-checked:bg-background aria-checked:text-foreground aria-checked:shadow-sm [&>[data-slot=dropdown-menu-radio-item-indicator]]:hidden"
						>
							<theme.icon class="size-4" />
							{theme.label}
						</DropdownMenu.RadioItem>
					{/each}
				</DropdownMenu.RadioGroup>
			</DropdownMenu.Content>
		</DropdownMenu.Root>
	{/if}
{/snippet}

{#snippet accountActions()}
	{@render plusMenu('plus-desktop', 'bottom', 'end')}
	{@render avatarMenu('avatar-desktop', 'bottom', 'end')}
{/snippet}

{#snippet desktopActions()}
	<div
		bind:this={desktopActionsEl}
		data-desktop-actions
		in:fade={{ duration: 250, easing: cubicOut }}
		class="pointer-events-auto hidden shrink-0 items-center gap-2 md:flex"
	>
		{@render searchButton('glass')}
		{@render accountActions()}
	</div>
{/snippet}

{#if inlineActions}
	<div class="hidden items-center gap-2 md:flex">{@render accountActions()}</div>
{:else if actionsOnly}
	<header
		class="pointer-events-none fixed inset-x-0 top-0 z-50 flex min-h-[calc(3.75rem+env(safe-area-inset-top))] items-center px-4 pt-[calc(env(safe-area-inset-top)+0.75rem)] pb-3"
		style:right="{scrollbarInset}px"
	>
		<div class="flex-1"></div>
		{#if user}{@render desktopActions()}{/if}
	</header>
{:else if landing}
	<header
		class="explore-top-bar landing-top-bar pointer-events-none fixed inset-x-0 top-0 z-20 flex items-center justify-between gap-2 px-3 pt-[calc(env(safe-area-inset-top)+0.75rem)] pb-3 md:px-6"
	>
		<CurrentsLogoPill label="Currents home" />
		{@render guestActions(false)}
	</header>
{:else if !actionsOnly}
	<header
		data-scrolled={fadeContent && (scrollY.current ?? 0) > 10 ? '' : undefined}
		data-guest-explore={guestExplore ? '' : undefined}
		class={[
			'sticky top-0 z-10 min-h-[calc(3.75rem+env(safe-area-inset-top))] w-full items-center gap-2 bg-transparent pt-[calc(env(safe-area-inset-top)+0.75rem)] pb-3',
			isExploreFeed || activeSearch ? 'pointer-events-auto' : 'pointer-events-none',
			fadeContent && 'explore-top-bar',
			'flex max-[360px]:gap-1',
			isExploreFeed && 'max-md:flex-wrap max-md:gap-y-0',
			activeSearch && !user && 'md:max-lg:flex-wrap',
			user && !site && 'md:min-h-[calc(4.5rem+env(safe-area-inset-top))]',
			site || guestExplore ? 'px-3' : 'px-2',
			desktopWordmark ? 'md:px-6' : 'md:px-4'
		]}
	>
		{#if desktopWordmark}
			<div class={site ? 'shrink-0' : 'hidden shrink-0 md:block'}>
				<CurrentsLogoPill
					destination={site && user ? 'explore' : ''}
					label={site && user ? 'Go to Explore' : 'Go to home'}
				/>
			</div>
		{:else}
			<div class="hidden shrink-0 md:block">
				<div class="h-[46px] {user ? 'w-[142px] lg:w-56' : 'w-[46px]'}" aria-hidden="true"></div>
			</div>
		{/if}
		{#if showBack && !site}
			<!-- The positioning translate lives on a wrapper: on the button itself the
			     pressed-state translate-y-px would override it and jump the button down. -->
			<div
				class="pointer-events-none fixed left-2 flex max-w-[calc(100%-1rem)] -translate-y-1/2 items-center gap-2 md:hidden"
				style="top: calc(env(safe-area-inset-top) + 2rem)"
			>
				<Button
					variant="glass"
					size="icon-lg"
					class="pointer-events-auto size-11 rounded-full"
					onclick={goBack}
					aria-label="Go back"
				>
					<ArrowLeft class="size-5" />
				</Button>
				{#if mobileTitle}
					<h1 class="min-w-0 truncate text-xl font-semibold tracking-tight">{mobileTitle}</h1>
				{/if}
			</div>
		{/if}
		{#if activeSearch}
			<div
				class="min-w-0 flex-1 max-md:pl-12 {!user
					? 'md:max-lg:order-last md:max-lg:basis-full'
					: ''}"
			>
				<ExploreFeedNav />
			</div>
		{:else}
			<div class={['flex-1', isExploreFeed && user && 'max-md:hidden']}></div>
		{/if}
		{#if user}
			{@render desktopActions()}
			{#if site}
				<div class={`${glassGroup} flex shadow-md shadow-black/15 md:hidden`}>
					{@render searchButton('ghost')}
					{@render avatarMenu('avatar-site', 'bottom', 'end')}
				</div>
			{/if}
		{:else if site || guestExplore}
			{@render guestActions(true)}
		{:else if desktopWordmark}
			<div class="ml-auto hidden shrink-0 md:block">
				{@render guestActions(true)}
			</div>
		{:else}
			<div class="hidden shrink-0 items-center gap-2 md:flex">
				{@render searchButton('glass', 'pointer-events-auto size-10 shrink-0')}
				<ThemeToggle class={floatingTheme} />
				{@render loginButton('lg')}
			</div>
		{/if}
		{#if isExploreFeed}
			<ExploreFeedNav />
		{/if}
	</header>
{/if}

{#if !landing && !site && !mobileBottomBarState.hidden && !guestExplore}
	{#if activeSearch}
		<div
			class="fixed left-1/2 z-10 w-max max-w-[calc(100vw-2rem)] -translate-x-1/2 md:hidden"
			style="bottom: calc(env(safe-area-inset-bottom) + 4.25rem)"
		>
			{#if resultType}
				{@render resultPill(true)}
			{:else}
				<button
					type="button"
					onclick={() => openSearch()}
					class="flex max-w-full items-baseline gap-1.5 rounded-full border border-border bg-primary-foreground/80 bg-clip-padding px-3 py-1.5 text-sm text-foreground shadow-md shadow-black/15 backdrop-blur-sm"
				>
					{@render searchQuery()}
				</button>
			{/if}
		</div>
	{/if}
	<div
		transition:fly={{ y: 16, duration: 180, easing: cubicOut }}
		data-mobile-bottom-bar
		class="fixed left-1/2 z-10 -translate-x-1/2 md:hidden"
		style="bottom: calc(env(safe-area-inset-bottom) - {raisedMobileBar ? -0.5 : 1}rem)"
	>
		<div
			bind:this={bottomBarEl}
			class="{glassGroup} flex border-border p-1.5 shadow-md shadow-black/15 {user
				? '[&_[data-slot=avatar]]:size-10 [&_button]:size-11 [&_svg]:size-[1.375rem]'
				: ''}"
		>
			{#if user}
				{@render avatarMenu('avatar-mobile', 'top', 'center', bottomBarEl)}
				{@render plusMenu('plus-mobile', 'top', 'center', bottomBarEl)}
				<ModeSwitcher
					mode={routeMode}
					variant="icon"
					side="top"
					anchor={bottomBarEl}
					bind:open={() => openMenu === 'mode-mobile', (v) => toggleMenu('mode-mobile', v)}
				/>
			{:else}
				{@render loginButton('default')}
			{/if}
			{@render searchButton('ghost')}
		</div>
	</div>
{/if}

<!-- ⌘K / Ctrl+K opens the search command from anywhere. -->
<svelte:window
	onkeydown={(e) => {
		if (actionsOnly) return;
		if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
			e.preventDefault();
			openSearch();
		}
	}}
/>

<SearchCommand bind:open={searchCommandOpen} origin={searchOrigin} viewer={user?.did} />

{#if user}
	<CollectionCreateDialog bind:open={createCollectionOpen} onCreated={handleCollectionCreated} />
	<BrowserExtensionDialog bind:open={browserExtensionDialogOpen} />
	<InstallAppDialog bind:open={installAppDialogOpen} />
	<NotificationsDialog bind:open={notificationsOpen} consentOutcome={moderationConsent} />
{/if}

<style>
	.explore-top-bar::after {
		content: '';
		position: absolute;
		inset: 0 0 -1rem;
		pointer-events: none;
		z-index: -1;
	}
</style>
