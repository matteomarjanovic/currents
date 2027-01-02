<script lang="ts">
	import { onMount, type Snippet } from 'svelte';
	import { apiFetch } from '$lib/api';
	import { auth } from '$lib/stores/auth.svelte';
	import { preferences, setPostLinkApp } from '$lib/stores/preferences.svelte';
	import { sourceLinks, type SourcePreview } from '$lib/save-source';
	import type { SaveView } from '$lib/types';
	import { copyText } from '$lib/save-actions';
	import * as Menu from '$lib/components/ui/dropdown-menu';
	import { toast } from 'svelte-sonner';
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import ArrowUpRight from '@lucide/svelte/icons/arrow-up-right';
	import Copy from '@lucide/svelte/icons/copy';
	import Code from '@lucide/svelte/icons/code-xml';
	import Check from '@lucide/svelte/icons/check';
	import Link2 from '@lucide/svelte/icons/link-2';
	import BlueskyIcon from '$lib/assets/bluesky-icon.svelte';
	import GrainIcon from '$lib/assets/grain-icon.svelte';
	import StandardSiteIcon from '$lib/assets/standard-site-icon.svelte';
	import Newspaper from '@lucide/svelte/icons/newspaper';
	import { isNative } from '$lib/platform';

	let {
		saveUri,
		ref,
		web,
		active,
		details
	}: {
		saveUri: string;
		ref: NonNullable<SaveView['originAtprotoRef']>;
		web: URL | null;
		active: boolean;
		details?: Snippet;
	} = $props();

	let expanded = $state(false);
	let preview = $state<SourcePreview>();
	// Only explicit client choices set the default for app.bsky.feed.post.
	const guestKey = 'currents.openIn.app.bsky.feed.post';
	let guestApp = $state('');
	onMount(() => {
		try {
			guestApp = localStorage.getItem(guestKey) ?? '';
		} catch {
			/* Storage may be disabled. */
		}
	});
	const links = $derived(
		sourceLinks(ref.uri, web, auth.user ? preferences.postLinkApp : guestApp, preview?.handle)
	);
	const author = $derived(preview?.displayName || (preview?.handle ? '@' + preview.handle : ''));
	async function chooseApp(app: { host: string; href: string }) {
		void openLink(app.href);
		if (auth.user) {
			if (preferences.postLinkApp !== app.host && !(await setPostLinkApp(app.host)))
				toast.error('Could not remember this app.');
		} else {
			guestApp = app.host;
			try {
				localStorage.setItem(guestKey, app.host);
			} catch {
				/* Keep using it in this view. */
			}
		}
	}

	$effect(() => {
		if (!active || !auth.checked) return;
		const controller = new AbortController();
		const { uri, cid } = ref;
		apiFetch('/api/save-source?' + new URLSearchParams({ uri: saveUri }), {
			signal: controller.signal
		})
			.then(async (res) => {
				if (controller.signal.aborted) return;
				if (res.status === 403) {
					preview = { uri, cid, status: 'restricted' };
					return;
				}
				if (!res.ok) throw new Error();
				const data: SourcePreview = await res.json();
				if (data.uri !== uri || data.cid !== cid) throw new Error();
				if (!controller.signal.aborted) preview = data;
			})
			.catch(() => {
				if (!controller.signal.aborted) preview = { uri, cid, status: 'unavailable' };
			});
		return () => controller.abort();
	});

	async function openLink(href: string) {
		if (isNative()) {
			const { Browser } = await import('@capacitor/browser');
			await Browser.open({ url: href });
		} else window.open(href, '_blank', 'noopener,noreferrer');
	}
</script>

{#if links && preview?.status !== 'restricted'}
	<section
		data-save-source
		aria-label="Image source"
		class="flex min-w-0 shrink-0 flex-col gap-3 text-sm {details
			? 'rounded-xl border border-border/70 bg-card p-3.5 text-card-foreground'
			: 'rounded-3xl bg-foreground/5 p-4'}"
	>
		<div
			class="flex flex-wrap items-center justify-between gap-x-2 gap-y-1 text-xs text-muted-foreground"
		>
			<div class="inline-flex shrink-0 items-center gap-1.5 font-medium">
				<Link2 class="size-4" />Image source
			</div>
			<div class="flex min-w-0 items-center gap-1.5">
				{#if links.standardSite}
					<StandardSiteIcon />standard.site article
				{:else if links.kind === 'Post' && (!links.original || links.original === 'Bluesky')}
					<BlueskyIcon />Bluesky post
				{:else if links.kind === 'Photo'}
					<GrainIcon />Grain photo
				{:else}
					{#if links.kind === 'Article'}<Newspaper class="size-3.5 shrink-0" />{/if}
					<span class="truncate">{links.original ?? links.kind}</span>
				{/if}
			</div>
		</div>
		{#if links.kind === 'Article' && preview?.text}
			<div class="space-y-1.5">
				<h3 class="text-lg leading-snug font-semibold tracking-tight text-balance break-words">
					{preview.text}
				</h3>
				{#if author}<p class="truncate text-sm text-muted-foreground">By {author}</p>{/if}
			</div>
		{:else}
			{#if author}
				<div class="flex items-center gap-2.5">
					{#if preview?.avatar}
						<img
							src={preview.avatar}
							referrerpolicy="no-referrer"
							alt=""
							class="size-9 shrink-0 rounded-full object-cover"
						/>
					{/if}
					<div class="min-w-0">
						<div class="truncate font-medium">{author}</div>
						{#if preview?.displayName && preview.handle}
							<div class="truncate text-xs text-muted-foreground">@{preview.handle}</div>
						{/if}
					</div>
				</div>
			{/if}
			{#if preview?.text}
				<p class="line-clamp-3 break-words whitespace-pre-line">{preview.text}</p>
			{:else if preview?.status === 'changed'}
				<p class="text-muted-foreground">Edited since it was saved</p>
			{:else if preview?.status === 'unavailable'}
				<p class="text-muted-foreground">Preview unavailable</p>
			{/if}
		{/if}
		<div class="flex flex-wrap items-center justify-end gap-2">
			{#if details}
				<button
					type="button"
					class="mr-auto inline-flex min-h-10 items-center gap-1 text-xs font-medium text-muted-foreground hover:text-foreground"
					aria-label="Source details"
					aria-expanded={expanded}
					onclick={() => (expanded = !expanded)}
				>
					Details <ChevronDown class={expanded ? 'size-3.5 rotate-180' : 'size-3.5'} />
				</button>
			{/if}
			<div
				class="flex max-w-full items-stretch rounded-full {details ? 'bg-muted' : 'bg-background'}"
			>
				<a
					class="flex min-w-0 flex-1 items-center justify-center rounded-l-full px-3 py-2 text-xs font-medium hover:bg-foreground/5"
					href={links.primary.href}
					target="_blank"
					rel="noopener noreferrer"
					onclick={(event) => {
						if (isNative()) {
							event.preventDefault();
							void openLink(links.primary.href);
						}
					}}
				>
					<span class="truncate">Open in {links.primary.label}</span>
				</a>
				<Menu.Root>
					<Menu.Trigger
						aria-label="Source options"
						class="grid min-h-10 w-9 shrink-0 place-items-center rounded-r-full border-l border-border hover:bg-foreground/5"
					>
						<ChevronDown class="size-4" />
					</Menu.Trigger>
					<Menu.Content
						align="end"
						class="max-h-[min(70dvh,var(--bits-dropdown-menu-content-available-height))] w-56 overflow-y-auto"
					>
						<Menu.Item onSelect={() => openLink(links.record.href)}><Code />View in PDSls</Menu.Item
						>
						<Menu.Item
							onSelect={async () => {
								if (await copyText(ref.uri)) toast.success('AT URI copied');
								else toast.error('Could not copy the AT URI.');
							}}><Copy />Copy AT URI</Menu.Item
						>
						{#if links.apps.length}
							<Menu.Separator />
							{#each links.apps as app (app.host)}
								<Menu.Item onSelect={() => chooseApp(app)}>
									{app.label}
									{#if app.href === links.primary.href}<Check class="ml-auto" />{/if}
								</Menu.Item>
							{/each}
						{/if}
						{#if links.extra}
							{@const website = links.extra}
							<Menu.Separator />
							<Menu.Item onSelect={() => openLink(website.href)}
								><ArrowUpRight /><span class="truncate">{website.hostname}</span></Menu.Item
							>
						{/if}
					</Menu.Content>
				</Menu.Root>
			</div>
		</div>
		{#if expanded && details}
			<div class="flex flex-col gap-3 border-t border-border/70 pt-3">
				{@render details()}
			</div>
		{/if}
	</section>
{:else if details && auth.user?.did === saveUri.split('/')[2]}
	<section
		class="flex shrink-0 flex-col gap-3 rounded-xl border border-border/70 bg-card p-3.5 text-card-foreground"
	>
		{@render details()}
	</section>
{/if}
