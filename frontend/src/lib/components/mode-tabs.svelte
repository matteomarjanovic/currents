<script lang="ts">
	import type { Snippet } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { MediaQuery } from 'svelte/reactivity';
	import * as Popover from '$lib/components/ui/popover';
	import { prefersReducedMotion } from 'svelte/motion';
	import { MotionDiv } from '@humanspeak/svelte-motion';
	import * as Tabs from '$lib/components/ui/animated-tabs';
	import Compass from '@lucide/svelte/icons/compass';
	import Folders from '@lucide/svelte/icons/folders';
	import LogoIcon from '$lib/assets/logo-icon.svelte';
	import { modeTabsState } from '$lib/mode-tabs.svelte';
	import { auth } from '$lib/stores/auth.svelte';
	import { isNative } from '$lib/platform';
	import {
		features,
		isFeatureSeen,
		markFeatureSeen,
		FEATURE_ORGANIZE_MODE
	} from '$lib/stores/features.svelte';

	type AppMode = 'explore' | 'organize';

	let {
		detail = false,
		viewTransitionName,
		trail
	}: { detail?: boolean; viewTransitionName?: string; trail?: Snippet } = $props();

	const compact = new MediaQuery('(48rem <= width < 64rem)');
	let hint = $state<HTMLButtonElement | null>(null);
	const modes = [
		{ value: 'explore', label: 'Explore', icon: Compass },
		{ value: 'organize', label: 'Organize', icon: Folders }
	] as const;
	const tabClass =
		'h-full w-full gap-1 rounded-full px-0 text-[0.8125rem] transition-colors lg:justify-start lg:pl-[5px] data-[state=active]:border-transparent! data-[state=active]:bg-transparent! data-[state=active]:shadow-none!';
	let value = $state<AppMode>('explore');
	const widths = $state({ explore: 0, organize: 0 });

	let routeMode = $derived<AppMode>(
		page.url.pathname.startsWith('/organize') ? 'organize' : 'explore'
	);
	let supportedRoute = $derived(
		page.url.pathname.startsWith('/organize') ||
			(page.route.id?.startsWith('/(with-navbar)') && page.route.id !== '/(with-navbar)')
	);
	let detailOpen = $derived(!!page.state.save || (page.state.saveStack?.length ?? 0) > 0);
	const native = isNative();
	let viewer = $derived(
		auth.checked || detail || routeMode === 'organize' ? auth.user : page.data.viewer
	);
	let showAppTabs = $derived(supportedRoute && (native || routeMode === 'organize' || !!viewer));
	let visible = $derived(
		detail ||
			(showAppTabs &&
				!detailOpen &&
				(routeMode !== 'organize' || modeTabsState.organizeSidebarOpen))
	);
	let showOrganizeNew = $derived(features.loaded && !isFeatureSeen(FEATURE_ORGANIZE_MODE));

	async function switchMode(next: string) {
		if (next !== 'explore' && next !== 'organize') return;
		value = next;
		if (next === 'organize') void markFeatureSeen(FEATURE_ORGANIZE_MODE);
		if (next === routeMode) return;
		await goto(next === 'organize' ? resolve('organize') : resolve('explore'));
	}

	function openExplore() {
		if (routeMode === 'explore') void goto(resolve('explore'));
	}

	$effect(() => {
		value = routeMode;
		if (routeMode === 'organize' && auth.user) void markFeatureSeen(FEATURE_ORGANIZE_MODE);
	});
</script>

<div
	aria-hidden={!visible}
	inert={!visible}
	class={[
		'fixed left-4 z-30 hidden h-[46px] items-center gap-2 transition-opacity duration-150 motion-reduce:transition-none md:flex',
		visible ? 'opacity-100' : 'pointer-events-none opacity-0',
		!detail && !showAppTabs && 'invisible'
	]}
	style="top: calc(env(safe-area-inset-top) + 0.75rem)"
	data-mode-tabs
	style:--mode-transition-name={viewTransitionName}
>
	<a
		href={routeMode === 'organize' ? resolve('organize') : resolve('')}
		class="flex size-[46px] shrink-0 items-center justify-center rounded-full border border-border bg-primary-foreground/80 bg-clip-padding text-foreground shadow-md shadow-black/15 backdrop-blur-sm"
		aria-label="Currents"
	>
		<span class="flex size-[34px] items-center justify-center"><LogoIcon /></span>
	</a>

	{#if viewer}
		<Tabs.Root {value} onValueChange={switchMode} animated={false} class="gap-0">
			<Tabs.List
				aria-label="Currents mode"
				class="relative h-[35px]! w-22 rounded-full border border-border bg-primary-foreground/80 bg-clip-padding shadow-md shadow-black/10 backdrop-blur-sm lg:w-[180px]"
			>
				{#if widths[value]}
					<MotionDiv
						data-mode-indicator
						aria-hidden="true"
						initial={false}
						animate={{ x: value === 'organize' ? widths.explore : 0, width: widths[value] }}
						transition={prefersReducedMotion.current
							? { duration: 0 }
							: { type: 'spring', stiffness: 500, damping: 30 }}
						class="pointer-events-none absolute inset-y-[3px] left-[3px] rounded-full border border-border bg-background shadow-[0_1px_3px_rgb(0_0_0/0.16)] dark:border-input dark:bg-input/30 dark:shadow-black/40"
					/>
				{/if}
				{#each modes as mode (mode.value)}
					<div class="h-full flex-auto" bind:offsetWidth={widths[mode.value]}>
						<Tabs.Trigger
							value={mode.value}
							class={tabClass}
							aria-label={mode.label}
							onpointerenter={(event) => {
								if (compact.current && event.pointerType !== 'touch') hint = event.currentTarget;
							}}
							onpointerleave={() => (hint = null)}
							onpointerdown={() => (hint = null)}
							onfocus={(event) => {
								if (compact.current && event.currentTarget.matches(':focus-visible'))
									hint = event.currentTarget;
							}}
							onblur={() => (hint = null)}
							onclick={mode.value === 'explore' ? openExplore : undefined}
						>
							<mode.icon class="size-4 lg:size-[15px]" aria-hidden="true" />
							<span class="hidden lg:inline">{mode.label}</span>
							{#if mode.value === 'organize' && showOrganizeNew && routeMode === 'explore'}
								<span
									class="absolute -top-1 right-0 size-2 rounded-full bg-red-500 ring-2 ring-background"
									aria-label="New feature available"
								></span>
							{/if}
						</Tabs.Trigger>
					</div>
				{/each}
			</Tabs.List>
		</Tabs.Root>
		{#if hint && compact.current && visible}
			<Popover.Root open onOpenChange={() => (hint = null)}>
				<Popover.Content
					role="tooltip"
					customAnchor={hint}
					trapFocus={false}
					onOpenAutoFocus={(event) => event.preventDefault()}
					onCloseAutoFocus={(event) => event.preventDefault()}
					sideOffset={10}
					class="pointer-events-none! z-60 w-auto rounded-full bg-popover/90 px-3 py-1.5 text-xs font-medium backdrop-blur-xl"
				>
					{hint.ariaLabel}
				</Popover.Content>
			</Popover.Root>
		{/if}
	{/if}
	{#if detail && routeMode === 'explore'}
		{@render trail?.()}
	{/if}
</div>
