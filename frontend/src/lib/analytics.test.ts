import { afterEach, expect, it, vi } from 'vitest';
import { trackStardustPageview, trackEvent } from './analytics';

vi.mock('$app/env', () => ({ browser: true }));
vi.mock('$lib/platform', () => ({ isNative: () => false }));

afterEach(() => vi.unstubAllGlobals());

it('sends one sanitized Stardust request per page or named event and respects opt-outs', () => {
	const send = vi.fn().mockResolvedValue({});
	const location = {
		hostname: 'dev.currents.is',
		pathname: '/search/saves/private',
		search: '?q=secret'
	};
	const navigator = { doNotTrack: '1', globalPrivacyControl: false };
	vi.stubGlobal('location', location);
	vi.stubGlobal('navigator', navigator);
	vi.stubGlobal('document', { referrer: 'https://other.example/private?secret' });
	vi.stubGlobal('fetch', send);
	trackStardustPageview();
	location.hostname = 'currents.is';
	trackStardustPageview();
	navigator.doNotTrack = '0';
	navigator.globalPrivacyControl = true;
	trackEvent('landing_cta_clicked', { destination: 'explore' });
	expect(send).not.toHaveBeenCalled();
	navigator.globalPrivacyControl = false;
	trackStardustPageview();
	trackEvent('paywall_viewed', { feature: 'color_search', placement: 'feature_gate' });
	location.pathname = '/admin';
	trackStardustPageview();
	expect(send).toHaveBeenCalledTimes(2);
	expect(send.mock.calls[0][0]).toBe('https://analytics.matteomarjanovic.com/api/collect');
	expect(send.mock.calls[0][1]).toMatchObject({
		credentials: 'omit',
		referrerPolicy: 'no-referrer',
		keepalive: true
	});
	const base = {
		site: 'ITLFSXDWBIDDHSOHCAUGDSHAYP',
		path: '/search/:type/:query',
		referrer_domain: 'other.example'
	};
	expect(JSON.parse(send.mock.calls[0][1].body)).toEqual({ ...base, type: 'pageview' });
	expect(JSON.parse(send.mock.calls[1][1].body)).toEqual({
		...base,
		type: 'event',
		name: 'paywall_viewed',
		properties: { feature: 'color_search', placement: 'feature_gate' }
	});
});
