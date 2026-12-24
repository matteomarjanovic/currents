import { trackingAllowed } from './analytics-path';
import { apiFetch } from './api';
import { isNative } from './platform';
import type { SaveView } from './types';

type Attribution = NonNullable<SaveView['recommendation']>;
type Kind = 'view' | 'open' | 'save';

export function measureRecommendations() {
	return !isNative() && trackingAllowed();
}

// Attach before infinite scroll deduplicates results or moderation hides them.
// Snapshots taken by the detail stack, swipe sequence and Explore retain the rank.
export function attributePage(response: Response, items: SaveView[]) {
	const request = response.headers.get('X-Currents-Request');
	if (request) {
		items.forEach((item, i) => (item.recommendation = { request, position: i + 1 }));
	}
}

const pending: (Attribution & { kind: Kind })[] = [];
let timer: ReturnType<typeof setTimeout> | undefined;

function flush() {
	clearTimeout(timer);
	timer = undefined;
	if (!pending.length) return;
	const events = pending.splice(0);
	if (!measureRecommendations()) return;
	void apiFetch('/api/experiments/events', {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		keepalive: true,
		referrerPolicy: 'no-referrer',
		body: JSON.stringify(events)
	}).catch(() => {});
}

export function recordInteraction(rank: Attribution | undefined, kind: Kind) {
	if (!rank || !measureRecommendations()) return;
	pending.push({ request: rank.request, position: rank.position, kind });
	if (pending.length >= 50 || document.hidden) flush();
	else timer ??= setTimeout(flush, 1000);
}

if (typeof document !== 'undefined') {
	document.addEventListener('visibilitychange', () => {
		if (document.hidden) flush();
	});
	window.addEventListener('pagehide', flush);
}

// The masonry observer includes 800px of overscan. Measure the actual viewport
// separately, and start the dwell clock only once the image has loaded.
export function observeImpression(node: HTMLElement, rank: Attribution) {
	let visible = false;
	let dwell: ReturnType<typeof setTimeout> | undefined;
	function update() {
		clearTimeout(dwell);
		if (!visible || document.hidden || !node.querySelector('img')?.naturalWidth) return;
		dwell = setTimeout(() => {
			if (!document.hidden) recordInteraction(rank, 'view');
			stop();
		}, 500);
	}
	const observer = new IntersectionObserver(
		(entries) => {
			for (const entry of entries) {
				visible = entry.intersectionRatio >= 0.5;
				update();
			}
		},
		{ threshold: 0.5 }
	);
	observer.observe(node);
	node.addEventListener('load', update, true);
	document.addEventListener('visibilitychange', update);
	function stop() {
		clearTimeout(dwell);
		observer.disconnect();
		node.removeEventListener('load', update, true);
		document.removeEventListener('visibilitychange', update);
	}
	return stop;
}
