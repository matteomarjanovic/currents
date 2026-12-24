<script module lang="ts">
	export type SearchOrigin = { top: number; right: number; offset: number; width: number };
	// Center the 18px icon in the round end. On the text side replace the area
	// lost to the curve (radius × (1 − π/4)). Both insets include the 1px border.
	export const searchPill =
		'md:[--pill:1.25rem] md:h-[calc(2*var(--pill))] md:w-auto md:max-w-72 md:gap-2 md:pl-[calc(var(--pill)-9px-1px)] md:pr-[calc(1rem+var(--pill)*(1-pi/4)-1px)]';

	export function measureSearch(button?: HTMLElement | null): SearchOrigin | undefined {
		const rect = button?.closest('[data-mobile-bottom-bar]')
			? undefined
			: button?.getBoundingClientRect();
		const right =
			button?.closest('[data-desktop-actions]')?.getBoundingClientRect().right ?? rect?.right;
		return rect?.width && right
			? {
					top: rect.top,
					right: document.documentElement.clientWidth - right,
					offset: right - rect.right,
					width: rect.width
				}
			: undefined;
	}
</script>

<script lang="ts">
	import type { Snippet } from 'svelte';
	import { Command as CommandPrimitive, Dialog } from 'bits-ui';
	import * as Command from '$lib/components/ui/command';
	import { Button } from '$lib/components/ui/button';
	import X from '@lucide/svelte/icons/x';
	import PaletteIcon from '@lucide/svelte/icons/palette';
	import { ColorPicker } from '$lib/components/ui/color-picker';
	import ColorPaletteIcon from '$lib/components/color-palette-icon.svelte';
	import ColorTrialNote from '$lib/components/color-trial-note.svelte';
	import {
		features,
		isFeatureSeen,
		markFeatureSeen,
		FEATURE_COLOR_SEARCH
	} from '$lib/stores/features.svelte';
	import SearchLensIcon from './search-lens-icon.svelte';

	let {
		open = $bindable(),
		query = $bindable(),
		color = $bindable(),
		colorMode = $bindable(),
		origin,
		title,
		description,
		placeholder,
		submitColor,
		submitText,
		children
	}: {
		open: boolean;
		query: string;
		color: string;
		colorMode: boolean;
		origin?: SearchOrigin;
		title: string;
		description: string;
		placeholder: string;
		submitColor: () => void;
		submitText?: () => void;
		children: Snippet;
	} = $props();

	let trimmed = $derived(query.trim());
	// A curated spread across the hue wheel plus neutrals, for one-tap picking.
	const PRESETS = [
		'#e63946',
		'#f4a261',
		'#e9c46a',
		'#2a9d8f',
		'#457b9d',
		'#7b2cbf',
		'#ff70a6',
		'#111111',
		'#8d99ae',
		'#f8f9fa'
	];

	let input = $state<HTMLInputElement | null>(null);
	// One-time "new" dot on the color-search toggle, cleared the moment the
	// color panel opens — by the toggle, or by reopening on a color search.
	let showColorNew = $derived(features.loaded && !isFeatureSeen(FEATURE_COLOR_SEARCH));
	$effect(() => {
		if (colorMode) void markFeatureSeen(FEATURE_COLOR_SEARCH);
	});

	// Enter searches the library even when a collection filter is highlighted.
	// Explore delegates text searches to the highlighted suggestion.
	function onDialogKeydown(e: KeyboardEvent) {
		if (e.key !== 'Enter' || e.isComposing || e.keyCode === 229) return;
		if (e.target instanceof HTMLButtonElement) {
			e.preventDefault();
			e.target.click();
		} else if (colorMode) {
			e.preventDefault();
			submitColor();
		} else if (submitText && e.target === input && trimmed) {
			e.preventDefault();
			submitText();
		}
	}
</script>

<Dialog.Root bind:open>
	<Dialog.Portal>
		<Dialog.Overlay
			class="fixed inset-0 z-50 bg-black/20 duration-150 motion-reduce:animate-none data-open:animate-in data-open:fade-in-0 data-closed:animate-out data-closed:fade-out-0"
		/>
		<Dialog.Content
			data-search-panel
			class="fixed z-50 overflow-hidden rounded-[26px] bg-popover/95 text-popover-foreground shadow-xl ring-1 ring-foreground/10 backdrop-blur-2xl outline-none"
			style={origin
				? `--start:${origin.width}px;--offset:${origin.offset}px;--top:${origin.top}px;--right:${origin.right}px`
				: ''}
		>
			<Dialog.Title class="sr-only">{title}</Dialog.Title>
			<Dialog.Description class="sr-only">{description}</Dialog.Description>
			<Command.Root
				shouldFilter={false}
				onkeydown={onDialogKeydown}
				class="h-auto rounded-none bg-transparent p-0 text-sm [&_.cn-command-item-indicator]:hidden"
			>
				<div
					class="relative flex h-10 shrink-0 items-center gap-2 rounded-full bg-foreground/5 pr-1 pl-[11px] ring-1 ring-foreground/10 ring-inset"
				>
					<SearchLensIcon class="size-[18px] shrink-0" color={colorMode ? color : undefined} />
					<CommandPrimitive.Input
						bind:ref={input}
						bind:value={query}
						aria-label={title}
						class="min-w-0 flex-1 bg-transparent text-base outline-none placeholder:text-muted-foreground md:text-sm"
						placeholder={colorMode ? 'Describe it too (optional)…' : placeholder}
					/>
					<div class="search-tools flex shrink-0 items-center gap-1">
						{#if query}
							<Button
								variant="ghost"
								size="icon-sm"
								aria-label="Clear search"
								onclick={() => {
									query = '';
									input?.focus();
								}}><X /></Button
							>
						{/if}
						<Button
							variant="ghost"
							size="icon-sm"
							class="relative aria-pressed:bg-background"
							aria-label="Search by color"
							aria-pressed={colorMode}
							onclick={() => (colorMode = !colorMode)}
						>
							<ColorPaletteIcon />
							{#if showColorNew}<span
									class="absolute top-0 right-0 size-2 rounded-full bg-red-500 ring-2 ring-background"
									aria-label="New feature available"
								></span>{/if}
						</Button>
					</div>
				</div>
				<div class="search-body grid">
					<div class="min-h-0 overflow-hidden">
						{#if colorMode}
							<div
								class="flex max-h-[calc(100dvh-7rem)] flex-col items-center gap-4 overflow-y-auto p-3 pb-4.5"
							>
								<ColorPicker bind:value={color} formats={['hex']} class="w-full max-w-[22rem]" />
								<div class="grid grid-cols-5 gap-2 min-[412px]:grid-cols-10">
									{#each PRESETS as preset (preset)}
										<button
											type="button"
											aria-label="Pick {preset}"
											class="size-7 rounded-full border shadow-sm transition-transform hover:scale-110"
											style:background-color={preset}
											onclick={() => (color = preset)}
										></button>
									{/each}
								</div>
								<Button class="w-full" onclick={() => submitColor()}>
									<PaletteIcon />
									{trimmed ? `Search “${trimmed}” in this color` : 'Search this color'}
								</Button>
								<ColorTrialNote />
							</div>
						{:else}
							{@render children()}
						{/if}
					</div>
				</div>
			</Command.Root>
		</Dialog.Content>
	</Dialog.Portal>
</Dialog.Root>

<style>
	:global([data-search-panel]) {
		top: calc(env(safe-area-inset-top) + 0.75rem);
		left: 0.75rem;
		right: 0.75rem;
		padding: 6px 6px 0;
	}
	@media (min-width: 48rem) {
		:global([data-search-panel]) {
			top: calc(var(--top, 12px) - 6px);
			left: auto;
			right: calc(var(--right, 16px) - 6px);
			width: min(27rem, calc(100vw - var(--right, 16px) - 6px));
		}
	}
	@media (min-width: 48rem) and (prefers-reduced-motion: no-preference) {
		:global([data-search-panel][data-state='open']) {
			--search-motion: 260ms cubic-bezier(0.33333, 1, 0.66667, 1);
			animation: expand var(--search-motion) both;
		}
		:global([data-search-panel][data-state='open']) .search-body {
			animation: reveal var(--search-motion) 160ms both;
		}
		:global([data-search-panel][data-state='open']) .search-tools {
			animation: tools 120ms 80ms both;
		}
		:global([data-search-panel][data-state='closed']) {
			animation: show 100ms reverse;
		}
	}
	@keyframes expand {
		from {
			width: var(--start, 104px);
			translate: calc(-1 * var(--offset, 0px) - 6px) 6px;
			padding: 0;
			border-radius: 20px;
		}
	}
	@keyframes reveal {
		from {
			grid-template-rows: 0fr;
			opacity: 0;
		}
		to {
			grid-template-rows: 1fr;
			opacity: 1;
		}
	}
	@keyframes tools {
		from {
			max-width: 0;
			opacity: 0;
		}
		to {
			max-width: 8rem;
			opacity: 1;
		}
	}
	@keyframes show {
		from {
			opacity: 0;
		}
		to {
			opacity: 1;
		}
	}
</style>
