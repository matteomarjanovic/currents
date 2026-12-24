import { afterEach, expect, it, vi } from 'vitest';
import { attributePage, observeImpression, recordInteraction } from './experiment';
import type { SaveView } from './types';
import { apiFetch } from './api';

vi.mock('./platform', () => ({ isNative: () => false }));
vi.mock('./api', () => ({ apiFetch: vi.fn().mockResolvedValue({ ok: true }) }));

afterEach(() => {
	vi.useRealTimers();
	vi.unstubAllGlobals();
	vi.clearAllMocks();
});

it('keeps the original rank after filtering and sends no event for unmeasured items or opt-outs', () => {
	vi.useFakeTimers();
	const navigator = { doNotTrack: '1' };
	vi.stubGlobal('navigator', navigator);
	vi.stubGlobal('document', { hidden: false });
	const items = [{ uri: 'hidden' }, { uri: 'shown' }] as SaveView[];
	attributePage(new Response(), items);
	expect(items[1].recommendation).toBeUndefined();
	attributePage(new Response(null, { headers: { 'X-Currents-Request': 'req' } }), items);
	const rank = items.slice(1)[0].recommendation;
	recordInteraction(rank, 'view');
	navigator.doNotTrack = '0';
	recordInteraction(undefined, 'save');
	recordInteraction(rank, 'open');
	recordInteraction(rank, 'save');
	vi.advanceTimersByTime(1000);
	expect(apiFetch).toHaveBeenCalledOnce();
	expect(JSON.parse(String(vi.mocked(apiFetch).mock.calls[0][1]?.body))).toEqual([
		{ request: 'req', position: 2, kind: 'open' },
		{ request: 'req', position: 2, kind: 'save' }
	]);
});

it('requires a loaded image and continuous visible dwell, cancelling when covered or unmounted', () => {
	vi.useFakeTimers();
	vi.stubGlobal('navigator', {});
	const doc = Object.assign(new EventTarget(), { hidden: false });
	vi.stubGlobal('document', doc);
	const img = { naturalWidth: 0 };
	const node = Object.assign(new EventTarget(), { querySelector: () => img });
	let intersect: (ratio: number) => void;
	vi.stubGlobal(
		'IntersectionObserver',
		class {
			constructor(callback: (entries: { intersectionRatio: number }[]) => void) {
				intersect = (intersectionRatio) => callback([{ intersectionRatio }]);
			}
			observe() {}
			disconnect() {}
		}
	);
	const stop = observeImpression(node as unknown as HTMLElement, { request: 'req', position: 4 });
	intersect!(1);
	vi.advanceTimersByTime(600);
	img.naturalWidth = 400;
	node.dispatchEvent(new Event('load'));
	vi.advanceTimersByTime(400);
	intersect!(0.49);
	vi.advanceTimersByTime(1500);
	intersect!(1);
	doc.hidden = true;
	doc.dispatchEvent(new Event('visibilitychange'));
	vi.advanceTimersByTime(1500);
	doc.hidden = false;
	doc.dispatchEvent(new Event('visibilitychange'));
	vi.advanceTimersByTime(400);
	stop();
	vi.advanceTimersByTime(1500);
	expect(apiFetch).not.toHaveBeenCalled();
});
