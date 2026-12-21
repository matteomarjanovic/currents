<span aria-hidden="true" class="pigment relative size-5 shrink-0 overflow-hidden rounded-full"
></span>

<style>
	.pigment {
		background:
			radial-gradient(ellipse 66% 56% at 20% 85%, #242bdd 16%, #5a29fd 54%, transparent 95%),
			radial-gradient(ellipse 65% 75% at 96% 75%, #ff2451 7%, #f824a8 42%, transparent 90%), #cc49ff;
	}
	.pigment::before,
	.pigment::after {
		content: '';
		position: absolute;
		filter: blur(1.2px);
	}
	.pigment::before {
		inset: -20% -12% 46% -18%;
		border-radius: 0 0 70% 22% / 0 0 82% 45%;
		background: radial-gradient(ellipse at 86% 26%, #5bf5c0, #08bfdf 30%, #38dc76 57%);
		rotate: -12deg;
	}
	.pigment::after {
		inset: -9% 44% 39% 10%;
		border-radius: 56% 44% 88% 24% / 57% 47% 65% 43%;
		background: radial-gradient(
			ellipse at 51% 47%,
			#ffe259 3%,
			#ff9d38 28%,
			#ff6257 50%,
			transparent 76%
		);
		rotate: 27deg;
	}
	@media (hover: hover) and (prefers-reduced-motion: no-preference) {
		.pigment::before,
		.pigment::after {
			transition: transform 650ms cubic-bezier(0.22, 1, 0.36, 1);
		}
		:global(button:hover) .pigment::before {
			transform: translateY(14%) rotate(16deg);
		}
		:global(button:hover) .pigment::after {
			transform: translate(14%, -4%) rotate(-24deg);
		}
	}
</style>
