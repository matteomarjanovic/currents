import { browser } from '$app/env';
import { isNative } from '$lib/platform';
import { stardustPath, trackingAllowed } from './analytics-path';

export type AuthIntent = 'login' | 'signup';
export type AuthProvider = 'bluesky' | 'eurosky' | 'blacksky' | 'custom';
export type AnalyticsSurface = 'web' | 'native' | 'extension';
export type SupporterFeature = 'library_search' | 'similar_library' | 'color_search';
export type CheckoutPlacement = 'paywall' | 'settings' | 'support_page';

type EventData = {
	landing_cta_clicked: { destination: 'explore' };
	auth_started: { intent: AuthIntent; provider: AuthProvider; surface: AnalyticsSurface };
	auth_succeeded: { intent: AuthIntent; provider: AuthProvider; surface: AnalyticsSurface };
	paywall_viewed: { feature: SupporterFeature; placement: 'feature_gate' };
	checkout_started: {
		plan: 'monthly' | 'yearly';
		placement: CheckoutPlacement;
		feature?: SupporterFeature;
	};
	checkout_succeeded: {
		plan: 'monthly' | 'yearly';
		placement: CheckoutPlacement;
		feature?: SupporterFeature;
	};
};

const AUTH_ATTEMPT_KEY = 'currents-analytics-auth-attempt';
const AUTH_ATTEMPT_MAX_AGE = 60 * 60 * 1000;

function enabledHere() {
	return (
		browser &&
		!isNative() &&
		location.hostname === 'currents.is' &&
		trackingAllowed() &&
		!navigator.webdriver &&
		!/googlebot|bingbot|duckduckbot/i.test(navigator.userAgent)
	);
}

// Use Stardust's wire format directly. Its auto-pageview tracker reads the live
// pathname, which can include a search term or change during script loading.
function collect(name?: keyof EventData, properties?: EventData[keyof EventData]) {
	if (!enabledHere()) return;
	const path = stardustPath(location.pathname);
	if (!path) return;
	let referrer_domain = '';
	try {
		if (document.referrer) referrer_domain = new URL(document.referrer).hostname;
	} catch {
		// Treat malformed referrers as direct visits.
	}
	void fetch('https://analytics.matteomarjanovic.com/api/collect', {
		method: 'POST',
		headers: { 'Content-Type': 'text/plain' },
		credentials: 'omit',
		referrerPolicy: 'no-referrer',
		keepalive: true,
		body: JSON.stringify({
			site: 'ITLFSXDWBIDDHSOHCAUGDSHAYP',
			type: name ? 'event' : 'pageview',
			path,
			referrer_domain,
			name,
			properties
		})
	}).catch(() => {});
}

export function trackStardustPageview() {
	collect();
}

export function trackEvent<K extends keyof EventData>(name: K, data: EventData[K]): void {
	collect(name, data);
}

export function authProvider(username: string): AuthProvider {
	if (username === 'https://bsky.social') return 'bluesky';
	if (username === 'https://eurosky.social') return 'eurosky';
	if (username === 'https://blacksky.app') return 'blacksky';
	return 'custom';
}

export function trackAuthStarted(
	intent: AuthIntent,
	provider: AuthProvider,
	surface: AnalyticsSurface
): void {
	if (enabledHere()) {
		try {
			sessionStorage.setItem(
				AUTH_ATTEMPT_KEY,
				JSON.stringify({ intent, provider, surface, startedAt: Date.now() })
			);
		} catch {
			// Storage can be unavailable in a locked-down browser; login still proceeds.
		}
	}
	trackEvent('auth_started', { intent, provider, surface });
}

// OAuth leaves Currents and then returns to a fresh app instance. sessionStorage
// links that return to the anonymous attempt in this tab without identifying the user.
export function trackPendingAuthSuccess(): void {
	if (!browser) return;
	try {
		const raw = sessionStorage.getItem(AUTH_ATTEMPT_KEY);
		if (!raw) return;
		sessionStorage.removeItem(AUTH_ATTEMPT_KEY);
		const attempt = JSON.parse(raw) as {
			intent: AuthIntent;
			provider: AuthProvider;
			surface: AnalyticsSurface;
			startedAt?: number;
		};
		if (
			!['login', 'signup'].includes(attempt.intent) ||
			!['bluesky', 'eurosky', 'blacksky', 'custom'].includes(attempt.provider) ||
			!['web', 'extension'].includes(attempt.surface) ||
			!attempt.startedAt ||
			Date.now() - attempt.startedAt > AUTH_ATTEMPT_MAX_AGE
		)
			return;
		trackEvent('auth_succeeded', {
			intent: attempt.intent,
			provider: attempt.provider,
			surface: attempt.surface
		});
	} catch {
		// Missing storage or a malformed value must not affect auth itself.
	}
}
