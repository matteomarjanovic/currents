<script lang="ts">
	import { resolve } from '$app/paths';
	import Logo from '$lib/assets/logo.svelte';
	import { cn } from '$lib/utils.js';

	let {
		destination = '',
		label = 'Go to home',
		compact = false,
		class: className,
		style
	}: {
		destination?: '' | 'explore';
		label?: string;
		compact?: boolean;
		class?: string;
		style?: string;
	} = $props();

	const logoPillId = $props.id();
</script>

<a
	href={resolve(destination)}
	{style}
	aria-label={label}
	class={cn(
		'pointer-events-auto relative inline-flex h-12 shrink-0 items-center rounded-full px-3.5 text-foreground focus-visible:outline-2 max-[360px]:px-2 sm:h-13 sm:px-4',
		compact && 'max-md:h-10',
		className
	)}
>
	<span
		class="pointer-events-none absolute inset-0 bg-primary-foreground/80 backdrop-blur-sm"
		style:clip-path="url(#logo-pill-clip-{logoPillId})"
		aria-hidden="true"
	></span>
	<svg
		class="pointer-events-none absolute inset-0 size-full overflow-visible"
		viewBox="0 0 1 1"
		preserveAspectRatio="none"
		aria-hidden="true"
	>
		<defs>
			<!-- Capsule ends with a shallow bow along each long edge. -->
			<path
				id="logo-pill-{logoPillId}"
				d="M.15 .04 Q.5 .021 .85 .04 C.9375 .04475 .996 .24 .996 .5 C.996 .76 .9375 .95525 .85 .96 Q.5 .979 .15 .96 C.0625 .95525 .004 .76 .004 .5 C.004 .24 .0625 .04475 .15 .04 Z"
				vector-effect="non-scaling-stroke"
			/>
			<clipPath id="logo-pill-clip-{logoPillId}" clipPathUnits="objectBoundingBox">
				<use href="#logo-pill-{logoPillId}" />
			</clipPath>
			<filter id="logo-pill-shadow-{logoPillId}" x="-20%" y="-30%" width="140%" height="170%">
				<feGaussianBlur in="SourceAlpha" stdDeviation=".02 .065" />
				<feOffset dy=".07" />
				<feComposite in2="SourceAlpha" operator="out" />
				<feComponentTransfer><feFuncA type="linear" slope=".15" /></feComponentTransfer>
			</filter>
		</defs>
		<use href="#logo-pill-{logoPillId}" fill="black" filter="url(#logo-pill-shadow-{logoPillId})" />
		<use href="#logo-pill-{logoPillId}" fill="none" stroke="var(--border)" stroke-width="1" />
	</svg>
	<span class="relative block h-[1.125rem] sm:h-[1.375rem]"><Logo /></span>
</a>
