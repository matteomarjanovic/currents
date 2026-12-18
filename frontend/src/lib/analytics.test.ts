import { afterEach, expect, it, vi } from 'vitest';
import { trackStardustPageview } from './analytics';

vi.mock('$app/env', () => ({ browser: true }));
vi.mock('$app/env/public', () => ({}));
vi.mock('$lib/platform', () => ({ isNative: () => false }));

afterEach(() => vi.unstubAllGlobals());

it('loads Stardust once on the production website and counts subsequent eligible visits', () => {
	const append = vi.fn();
	const trackPageview = vi.fn();
	const location = { hostname: 'dev.currents.is', pathname: '/explore/general' };
	const navigator = { doNotTrack: '1' };
	vi.stubGlobal('location', location);
	vi.stubGlobal('navigator', navigator);
	vi.stubGlobal('document', { head: { append }, createElement: () => ({ dataset: {} }) });
	vi.stubGlobal('window', { stardust: { trackPageview } });

	trackStardustPageview();
	location.hostname = 'currents.is';
	trackStardustPageview();
	navigator.doNotTrack = '0';
	location.pathname = '/search/saves/private';
	trackStardustPageview();
	expect(append).not.toHaveBeenCalled();

	location.pathname = '/organize';
	trackStardustPageview();
	expect(append).toHaveBeenCalledWith({
		defer: true,
		src: 'https://analytics.matteomarjanovic.com/tracker.js',
		dataset: { site: 'ITLFSXDWBIDDHSOHCAUGDSHAYP' },
		referrerPolicy: 'no-referrer'
	});
	expect(trackPageview).not.toHaveBeenCalled();
	location.pathname = '/profile/alice';
	trackStardustPageview();
	location.pathname = '/explore/personal';
	trackStardustPageview();
	expect(trackPageview).toHaveBeenCalledTimes(1);
	expect(append).toHaveBeenCalledTimes(1);
});
