<script lang="ts">
	import type { Snippet } from 'svelte';
	import LandingImage, { type Reference } from './landing-image.svelte';

	let { action }: { action: Snippet } = $props();

	const columns: {
		offset: number;
		drift: number;
		minWidth?: number;
		images: [Reference, number][];
	}[] = [
		{
			offset: -57,
			drift: 92,
			images: [
				['two-tawny-owls', 0.92],
				['rocky-woodland-stream', 0.69],
				['monochrome-spiral', 1.2],
				['sunlit-palm-frond', 0.9]
			]
		},
		{
			offset: -27,
			drift: -58,
			minWidth: 850,
			images: [
				['mountains-at-dawn', 0.78],
				['white-domed-atrium', 1.02],
				['green-moss-texture', 0.85]
			]
		},
		{
			offset: -108,
			drift: 64,
			images: [
				['misty-waterfall', 0.65],
				['abstract-bokeh', 0.68],
				['submerged-skull-island', 1.1]
			]
		},
		{
			offset: -20,
			drift: -82,
			images: [
				['star-filled-sky', 1.44],
				['courtyard-sky', 0.76],
				['monk-in-red-robes', 0.8],
				['handheld-camera-lens', 0.9]
			]
		},
		{
			offset: -62,
			drift: 52,
			minWidth: 1120,
			images: [
				['blue-glass-facade', 0.74],
				['cat-in-sunlight', 1.1],
				['terracotta-tea', 0.88]
			]
		},
		{
			offset: -21,
			drift: -62,
			images: [
				['red-mushroom-cloud', 0.91],
				['turquoise-ripples', 0.74],
				['motocross-turn', 1.06],
				['monarch-on-stem', 0.92]
			]
		}
	];

	function pointerParallax(hero: HTMLElement) {
		const motion = matchMedia('(any-pointer: fine) and (prefers-reduced-motion: no-preference)');
		let frame = 0;

		function reset() {
			cancelAnimationFrame(frame);
			hero.style.removeProperty('--pointer-x');
			hero.style.removeProperty('--pointer-y');
		}

		function move(event: PointerEvent) {
			if (event.pointerType !== 'mouse' || !motion.matches) return;
			cancelAnimationFrame(frame);
			frame = requestAnimationFrame(() => {
				const { left, top, width, height } = hero.getBoundingClientRect();
				hero.style.setProperty('--pointer-x', `${((event.clientX - left) / width - 0.5) * 14}px`);
				hero.style.setProperty('--pointer-y', `${((event.clientY - top) / height - 0.5) * 8}px`);
			});
		}

		hero.addEventListener('pointermove', move, { passive: true });
		hero.addEventListener('pointerleave', reset);
		motion.addEventListener('change', reset);
		return () => {
			reset();
			hero.removeEventListener('pointermove', move);
			hero.removeEventListener('pointerleave', reset);
			motion.removeEventListener('change', reset);
		};
	}
</script>

<section class="hero" aria-labelledby="landing-title" {@attach pointerParallax}>
	<div class="wall" aria-hidden="true">
		{#each columns as { offset, drift, minWidth, images } (offset + ':' + drift)}
			{@const stackHeight = images.reduce((height, [, ratio]) => height + 1 / ratio, 0)}
			<div class="column" data-min-width={minWidth}>
				<div class="tiles" style:--offset="{offset}cqw" style:--drift="{drift}px">
					{#each images as [id, ratio], index (id)}
						<LandingImage
							{id}
							decorative
							eager={index < 2}
							minViewportWidth={minWidth}
							priority={id === 'abstract-bokeh'}
							style="aspect-ratio: {ratio}; --height-share: {1 / (stackHeight * ratio)}"
						/>
					{/each}
				</div>
			</div>
		{/each}
	</div>
	<div class="hero-copy">
		<h1 id="landing-title"><span>Get carried by</span> <span>the currents.</span></h1>
		<p>A calm space to discover, collect and organize visual inspiration.</p>
		{@render action()}
	</div>
</section>

<style>
	.hero {
		--hero-height: clamp(42rem, 57vw, 56rem);
		position: relative;
		isolation: isolate;
		display: grid;
		place-items: center;
		min-height: var(--hero-height);
		overflow: hidden;
		background: linear-gradient(to bottom, var(--landing-paper) 76%, var(--background));
		padding: 7rem 1rem 5rem;
		text-align: center;
	}

	.wall {
		--tile-gap: clamp(0.45rem, 1vw, 1rem);
		position: absolute;
		z-index: -1;
		inset: 0 -2.25%;
		display: grid;
		grid-template-columns: repeat(6, minmax(0, 1fr));
		gap: var(--tile-gap);
		align-items: start;
		/* Keep some texture behind the copy and fade the full wall into the page. */
		mask-image:
			linear-gradient(to bottom, #000a, #000e 15%, black 42%, #000d 74%, transparent),
			radial-gradient(ellipse 59% 58% at 50% 51%, #0002 0%, #0003 31%, #0007 59%, #000d 85%, black);
		mask-composite: intersect;
	}

	.column {
		container-type: inline-size;
		min-width: 0;
	}
	.tiles {
		display: grid;
		gap: var(--tile-gap);
		--column-offset: var(--offset);
		translate: 0 var(--column-offset);
	}

	.column :global(img) {
		/* Keep the shorter stacks behind the hero copy as they drift. */
		min-height: calc(
			(var(--hero-height) - var(--column-offset) + var(--tile-overscan, 2rem)) * var(--height-share)
		);
		border-radius: calc(var(--radius) * 0.85);
	}

	.hero-copy h1 {
		margin-inline: auto;
		font-size: clamp(3.65rem, 6.5vw, 7rem);
		font-weight: 590;
		line-height: 0.93;
		letter-spacing: -0.045em;
		word-spacing: 0.025em;
	}

	h1 span {
		display: block;
	}

	.hero-copy p {
		max-width: 29ch;
		margin: clamp(1.4rem, 3vw, 2.1rem) auto 1.65rem;
		font-size: clamp(1.05rem, 1.65vw, 1.42rem);
		line-height: 1.35;
		text-wrap: balance;
	}

	@media (prefers-reduced-motion: no-preference) {
		@supports (animation-timeline: scroll()) {
			.tiles {
				animation: drift linear both;
				animation-timeline: scroll(root block);
				animation-range: 0px 740px;
			}
		}
	}

	@media (any-pointer: fine) and (prefers-reduced-motion: no-preference) {
		.tiles {
			--pointer-depth: 0.55;
			translate: calc(var(--pointer-x, 0px) * var(--pointer-depth))
				calc(var(--column-offset) + var(--pointer-y, 0px) * var(--pointer-depth));
			transition: translate 400ms cubic-bezier(0.2, 0.65, 0.3, 1);
		}
		.column:nth-child(odd) .tiles {
			--pointer-depth: 1;
		}
	}

	@keyframes drift {
		from {
			transform: translateY(0);
		}
		to {
			transform: translateY(calc(var(--drift) * var(--drift-direction, 1)));
		}
	}

	@media (850px < width <= 1120px) {
		.column:last-child .tiles {
			--drift-direction: -1;
		}
	}

	@media (max-width: 1120px) {
		.wall {
			inset-inline: -4%;
			grid-template-columns: repeat(5, minmax(0, 1fr));
		}
		.column[data-min-width='1120'] {
			display: none;
		}
	}

	@media (max-width: 850px) {
		.hero {
			--hero-height: 42rem;
		}
		.wall {
			inset-inline: -7%;
			grid-template-columns: repeat(4, minmax(0, 1fr));
		}
		.column[data-min-width='850'] {
			display: none;
		}
		.column:nth-child(3) .tiles,
		.column:nth-child(4) .tiles {
			--drift-direction: -1;
		}
		.tiles {
			--column-offset: calc(var(--offset) / 2);
		}
	}

	@media (max-width: 580px) {
		.hero {
			--hero-height: clamp(36rem, 100svh, 42rem);
		}
		.wall {
			--tile-overscan: 6rem;
			inset: -0.8rem -7% 0;
			mask-image: linear-gradient(
				to bottom,
				#0009,
				#000d 14%,
				#0007 31%,
				#0002 47%,
				#0003 65%,
				#000a 82%,
				#000b 89%,
				transparent
			);
		}
		.tiles {
			--column-offset: 0px;
		}
		.hero-copy h1 {
			font-size: clamp(2.35rem, 12vw, 4.25rem);
			letter-spacing: -0.041em;
		}
		.hero-copy p {
			margin-bottom: 1.25rem;
		}
	}
</style>
