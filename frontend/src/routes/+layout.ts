import { browser, building } from '$app/env';
import { apiFetch } from '$lib/api';
import type { LayoutLoad } from './$types';

// The web build renders on the server. Capacitor has no server, so its static artifact retains
// the existing SPA behavior and hydrates entirely in the webview.
export const ssr = !import.meta.env.VITE_CAPACITOR;
export const prerender = false;
export const trailingSlash = 'ignore';

export const load: LayoutLoad = async ({ fetch, route, untrack }) => {
	// Replay the app shell's SSR viewer during hydration. Other layouts keep
	// their existing browser session checks, including on prerendered pages.
	if (
		building ||
		import.meta.env.VITE_CAPACITOR ||
		(browser && !untrack(() => route.id?.startsWith('/(with-navbar)')))
	) {
		return { viewer: null };
	}

	try {
		const res = await apiFetch('/api/me', {}, fetch);
		const viewer = await res.json();
		if (res.ok) return { viewer };
	} catch {
		// Public pages still render when appview is unavailable.
	}
	return { viewer: null };
};
