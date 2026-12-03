import { test, expect, type Page } from '@playwright/test';

// Multi-select / bulk actions in organize mode: enter via the header "Select"
// toggle or a tile's context menu, then act on the whole selection (copy / move /
// download / attribution / labels).

const APPVIEW = 'https://api-dev.currents.is';
const me = { did: 'did:plc:test', handle: 'test.bsky.social', displayName: 'Tester' };

const col = (rkey: string) => `at://did:plc:test/is.currents.feed.collection/${rkey}`;
const INTERIORS = col('interiors');

const COLLECTIONS = [
	{ uri: INTERIORS, name: 'Interiors', saveCount: 3, createdAt: '2026-01-01T00:00:00Z' }
];

// Three image saves for the library grid.
function librarySaves(withMembership = false) {
	return [1, 2, 3].map((n) => ({
		uri: `at://did:plc:test/is.currents.feed.save/save${n}`,
		author: me,
		createdAt: `2026-02-0${n}T00:00:00Z`,
		content: {
			$type: 'is.currents.content.defs#imageView',
			imageUrl: `https://example.com/img${n}.jpg`,
			blobCid: `cid${n}`,
			width: 400,
			height: 500
		},
		...(withMembership
			? {
					viewer: {
						saves: [
							{ collectionUri: '', saveUri: `at://did:plc:test/is.currents.feed.save/save${n}` },
							...(n === 1
								? [
										{
											collectionUri: INTERIORS,
											saveUri: 'at://did:plc:test/is.currents.feed.save/interior1'
										}
									]
								: [])
						]
					}
				}
			: {})
	}));
}

function collectionSaves() {
	return [1, 2].map((n) => {
		const uri = `at://did:plc:test/is.currents.feed.save/interior${n}`;
		return {
			uri,
			author: me,
			createdAt: `2026-02-0${n}T00:00:00Z`,
			content: {
				$type: 'is.currents.content.defs#imageView',
				imageUrl: `https://example.com/interior${n}.jpg`,
				blobCid: `interior-cid${n}`,
				width: 400,
				height: 500
			},
			viewer: { saves: [{ collectionUri: INTERIORS, saveUri: uri }] }
		};
	});
}

type Calls = { labelBulk: string[]; resave: string[]; deleted: string[] };

async function mockApi(page: Page, calls: Calls, withMembership = false) {
	await page.route(`${APPVIEW}/**`, (route) => {
		const req = route.request();
		const url = req.url();
		const json = (o: unknown) =>
			route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(o) });
		if (url.includes('/save/labels/bulk') && req.method() === 'PUT') {
			calls.labelBulk.push(req.postData() ?? '');
			return json({ applied: 2, skipped: 0, failed: 0 });
		}
		if (url.endsWith('/resave') && req.method() === 'POST') {
			calls.resave.push(req.postData() ?? '');
			return json({ uri: 'at://did:plc:test/is.currents.feed.save/new', cid: 'newcid' });
		}
		if (url.includes('/api/save/') && req.method() === 'DELETE') {
			calls.deleted.push(url.split('/').pop() ?? '');
			return json({});
		}
		if (url.includes('/api/me/role')) return json({ role: 'user' });
		if (url.includes('/api/me')) return json(me);
		if (url.includes('/api/supporter/status'))
			return json({ active: true, subscribed: true, colorTrialsLeft: 0 });
		if (url.includes('getActorCollections')) return json({ collections: COLLECTIONS });
		if (url.includes('getFavouriteCollections')) return json({ collections: [] });
		if (url.includes('features/seen')) return json({ seen: [] });
		if (url.includes('moderation/prefs')) return json({ adult: 'blur', aiGenerated: 'show' });
		if (url.includes('getCollectionSaves')) return json({ saves: collectionSaves(), cursor: null });
		if (url.includes('getLibrarySaves'))
			return json({ saves: librarySaves(withMembership), cursor: null });
		return json({ saves: [], cursor: null });
	});
}

test('header toggle enters select mode and bulk-labels the selection', async ({ page }) => {
	const calls: Calls = { labelBulk: [], resave: [], deleted: [] };
	await mockApi(page, calls);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/organize');

	await expect(page.locator('[data-uri]').first()).toBeVisible();
	await page.getByRole('button', { name: 'Select' }).click();

	// Select the first two tiles.
	await page.locator('[data-uri]').nth(0).click();
	await page.locator('[data-uri]').nth(1).click();
	await expect(page.getByText('2 selected')).toBeVisible();

	// Apply a self-label to both.
	await page.getByRole('button', { name: 'Labels' }).click();
	await page.getByRole('button', { name: 'Porn', exact: true }).click();
	await page.getByRole('button', { name: 'Apply to 2' }).click();

	await expect.poll(() => calls.labelBulk.length).toBeGreaterThan(0);
	const body = JSON.parse(calls.labelBulk[0]);
	expect(body.labels).toContain('porn');
	expect(body.rkeys).toEqual(['save1', 'save2']);
	// The bar exits after a terminal action.
	await expect(page.getByText('2 selected')).toBeHidden();
});

test('dragging across images applies the starting image state once per tile', async ({ page }) => {
	await mockApi(page, { labelBulk: [], resave: [], deleted: [] });
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/organize');
	await page.getByRole('button', { name: 'Select', exact: true }).click();

	const tiles = page.locator('button[data-uri]');
	await expect(tiles).toHaveCount(3);
	await tiles.nth(1).click();
	const centers = await tiles.evaluateAll((elements) =>
		elements.map((element) => {
			const { x, y, width, height } = element.getBoundingClientRect();
			return { x: x + width / 2, y: y + height / 2 };
		})
	);
	const [first, second, third] = centers;

	await page.mouse.move(first.x, first.y);
	await page.mouse.down();
	// A single pointer update crosses the middle tile. Returning to the first tile
	// also checks that the release does not toggle it back via a click.
	await page.mouse.move(third.x, third.y);
	await page.mouse.move(first.x, first.y);
	await page.mouse.up();
	await expect(page.getByText('3 selected')).toBeVisible();

	await page.mouse.down();
	await page.mouse.move(second.x, second.y);
	await page.mouse.move(first.x, first.y);
	await page.mouse.up();
	await expect(page.getByText('1 selected')).toBeVisible();
	await expect(tiles.nth(0)).toHaveAttribute('aria-pressed', 'false');
	await expect(tiles.nth(1)).toHaveAttribute('aria-pressed', 'false');
	await expect(tiles.nth(2)).toHaveAttribute('aria-pressed', 'true');

	await tiles.nth(0).click();
	await expect(tiles.nth(0)).toHaveAttribute('aria-pressed', 'true');
	await tiles.nth(1).focus();
	await page.keyboard.press('Space');
	await expect(tiles.nth(1)).toHaveAttribute('aria-pressed', 'true');
});

test('a selection drag scrolls gently over and beyond both bars', async ({ page }) => {
	await mockApi(page, { labelBulk: [], resave: [], deleted: [] });
	await page.route(`${APPVIEW}/xrpc/is.currents.feed.getLibrarySaves?**`, (route) =>
		route.fulfill({
			json: {
				saves: Array.from({ length: 60 }, (_, i) => ({
					...librarySaves()[0],
					uri: `at://did:plc:test/is.currents.feed.save/s${i}`
				}))
			}
		})
	);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/organize');
	await page.getByRole('button', { name: 'Select', exact: true }).click();

	const grid = page.locator('[data-organize-scroll]');
	const first = grid.locator('button[data-uri]').first();
	await expect(first).toBeVisible();
	const bottomBar = page.locator('[data-bulk-action-bar]');
	await expect(bottomBar).toBeVisible();
	await expect.poll(() => bottomBar.evaluate((el) => el.getAnimations().length)).toBe(0);
	const firstBox = (await first.boundingBox())!;
	const bottom = (await bottomBar.boundingBox())!;
	const top = (await page.locator('[data-organize-header]').boundingBox())!;
	const beyondBottom = bottom.y + bottom.height + 2;
	const beyondTop = top.y - 2;
	expect(beyondBottom).toBeLessThan(800);
	expect(beyondTop).toBeGreaterThan(0);
	const x = firstBox.x + firstBox.width / 2;
	const scrollTop = () => grid.evaluate((el) => el.scrollTop);
	const selectedCount = () => grid.locator('button[data-uri][aria-pressed=true]').count();

	await page.clock.install();
	await page.clock.pauseAt(new Date(Date.now() + 500));
	await page.mouse.move(x, firstBox.y + firstBox.height / 2);
	await page.mouse.down();
	await page.mouse.move(x, bottom.y + 3);
	await page.clock.runFor(130);
	expect(await scrollTop()).toBeGreaterThan(0);
	expect(await scrollTop()).toBeLessThan(5);
	await page.clock.runFor(400);
	const shallowDistance = await scrollTop();
	expect(shallowDistance).toBeGreaterThan(0);
	expect(shallowDistance).toBeLessThan(24);

	const beforeDeep = await selectedCount();
	await page.mouse.move(x, beyondBottom);
	await page.clock.runFor(850);
	const deepPosition = await scrollTop();
	expect(deepPosition - shallowDistance).toBeGreaterThan(shallowDistance * 3);
	expect(await selectedCount()).toBeGreaterThan(beforeDeep);

	await page.mouse.move(x, top.y + top.height + 40);
	await page.clock.runFor(400);
	expect(await scrollTop()).toBe(deepPosition);
	await page.mouse.move(x, beyondTop);
	await page.clock.runFor(130);
	expect(await scrollTop()).toBeLessThan(deepPosition);
	await page.clock.runFor(550);
	const afterUp = await scrollTop();
	expect(afterUp).toBeLessThan(deepPosition);

	await page.mouse.up();
	await page.mouse.move(x, beyondBottom);
	await page.clock.runFor(500);
	expect(await scrollTop()).toBe(afterUp);
});

test('manual and scroll paging work when the intersection observer is silent', async ({ page }) => {
	const calls: Calls = { labelBulk: [], resave: [], deleted: [] };
	await page.addInitScript(() => {
		window.IntersectionObserver = class {
			root = null;
			rootMargin = '0px';
			thresholds = [0];
			observe() {}
			unobserve() {}
			disconnect() {}
			takeRecords() {
				return [];
			}
		} as typeof IntersectionObserver;
	});
	await mockApi(page, calls);
	const template = collectionSaves()[0];
	const saves = Array.from({ length: 150 }, (_, i) => ({
		...template,
		uri: `at://did:plc:test/is.currents.feed.save/s${i}`,
		content: { ...template.content, blobCid: `cid${i}` }
	}));
	await page.route(`${APPVIEW}/**`, (route) => {
		const url = new URL(route.request().url());
		if (!url.pathname.endsWith('getLibrarySaves')) return route.fallback();
		const start = Number(url.searchParams.get('cursor') ?? 0);
		return route.fulfill({
			status: 200,
			contentType: 'application/json',
			body: JSON.stringify({
				saves: saves.slice(start, start + 50),
				cursor: start + 50 < saves.length ? String(start + 50) : null
			})
		});
	});
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/organize');
	await expect(page.locator('[data-uri]')).toHaveCount(50);
	await page.getByRole('button', { name: 'Select', exact: true }).click();
	await page.getByRole('button', { name: 'Select all loaded' }).click();
	await expect(page.getByText('50 selected')).toBeVisible();
	await page
		.getByRole('button', { name: 'Load more' })
		.evaluate((el) => (el as HTMLButtonElement).click());
	await expect(page.locator('[data-uri]')).toHaveCount(100);

	const canvas = page.locator('main[data-slot="sidebar-inset"] > div > div.overflow-y-auto');
	await canvas.evaluate((el) => (el.scrollTop = el.scrollHeight));
	await expect(page.locator('[data-uri]')).toHaveCount(150);
	await page.getByRole('button', { name: 'Select all loaded' }).click();
	await expect(page.getByText('150 selected')).toBeVisible();
});

test('the tile menu Select enters the mode with that tile picked, and Copy resaves', async ({
	page
}) => {
	const calls: Calls = { labelBulk: [], resave: [], deleted: [] };
	await mockApi(page, calls);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/organize');

	const firstTile = page.locator('[data-uri]').first();
	await expect(firstTile).toBeVisible();
	await firstTile.click({ button: 'right' });
	await page.getByRole('menuitem', { name: 'Select' }).click();
	await expect(page.getByText('1 selected')).toBeVisible();

	// Copy to a collection: resave the one selected save into it.
	await page.getByRole('button', { name: 'Copy' }).click();
	await page.getByRole('button', { name: 'Interiors Public', exact: true }).click();

	await expect.poll(() => calls.resave.length).toBeGreaterThan(0);
	const body = JSON.parse(calls.resave[0]);
	expect(body.collectionUri).toBe(INTERIORS);
});

test('mobile: image long-press opens actions without dragging or selecting a tile', async ({
	page
}) => {
	await mockApi(page, { labelBulk: [], resave: [], deleted: [] });
	await page.route('https://example.com/*.jpg', (route) =>
		route.fulfill({
			contentType: 'image/svg+xml',
			body: '<svg xmlns="http://www.w3.org/2000/svg" width="400" height="500" />'
		})
	);
	await page.goto('/organize');
	const firstTile = page.locator('a[data-uri]').first();
	await expect(firstTile).toBeVisible();
	expect(await firstTile.evaluate((element) => (element as HTMLAnchorElement).draggable)).toBe(
		false
	);
	await expect(firstTile.locator('img')).toHaveCSS('-webkit-user-drag', 'none');
	const menu = page.locator('[data-slot=context-menu-content][data-state=open]');
	const details = page.getByRole('button', { name: 'Close details', exact: true });
	const imageBox = (await firstTile.boundingBox())!;
	const touch = await page.context().newCDPSession(page);
	await touch.send('Input.dispatchTouchEvent', {
		type: 'touchStart',
		touchPoints: [{ x: imageBox.x + imageBox.width / 2, y: imageBox.y + imageBox.height / 2 }]
	});
	await expect(menu).toBeVisible();
	await touch.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
	await expect(menu).toBeVisible();
	await expect(details).toBeHidden();

	// The menu covers part of the neighbouring tile; dismiss over the first tile's
	// top-left corner so the tap is on the image and outside the menu.
	const box = (await firstTile.boundingBox())!;
	await page.touchscreen.tap(box.x + 12, box.y + 12);
	await expect(menu).toHaveCount(0);
	await expect(details).toBeHidden();
	await expect(page.getByRole('button', { name: 'Done selecting', exact: true })).toBeHidden();

	await page.locator('a[data-uri]').nth(1).tap();
	await expect(details).toBeVisible();
});

test('My library can remove one membership without losing the deduplicated image', async ({
	page
}) => {
	const calls: Calls = { labelBulk: [], resave: [], deleted: [] };
	await mockApi(page, calls, true);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/organize');

	const firstTile = page.locator('[data-uri]').first();
	await expect(firstTile).toBeVisible();
	await firstTile.click({ button: 'right' });
	await page.getByRole('menuitem', { name: 'Remove from…' }).hover();
	await page.getByRole('menuitem', { name: 'Interiors' }).click();

	await expect.poll(() => calls.deleted).toContain('interior1');
	await expect(firstTile).toBeVisible();
});

// Mobile has no room for the bar, so it gets a floating pill and one drawer whose
// view swaps in place. The swap is the point: stacking a second drawer over the
// menu is what leaks the body scroll-lock (see scroll-lock.spec.ts).
test('mobile: the floating pill opens the menu, and Copy swaps the drawer in place', async ({
	page
}) => {
	const calls: Calls = { labelBulk: [], resave: [], deleted: [] };
	await mockApi(page, calls);
	await page.goto('/organize');

	await expect(page.locator('[data-uri]').first()).toBeVisible();
	await page.getByRole('button', { name: 'Select' }).click();
	await page.locator('[data-uri]').nth(0).click();
	await page.locator('[data-uri]').nth(1).click();

	// The bar belongs to desktop only; mobile carries the count on the pill.
	await expect(page.getByText('2 selected')).toBeHidden();
	const pill = page.getByRole('button', { name: 'Bulk actions (2)' });
	await expect(pill).toBeVisible();
	await pill.click();

	await expect(page.getByRole('button', { name: 'Copy to collection' })).toBeVisible();
	await page.getByRole('button', { name: 'Copy to collection' }).click();

	// Same drawer, new view — the menu is gone and the destination list is in its place.
	await expect(page.getByRole('button', { name: 'Copy to collection' })).toBeHidden();
	await page.getByRole('button', { name: 'Interiors' }).click();

	await expect.poll(() => calls.resave.length).toBeGreaterThan(0);
	expect(JSON.parse(calls.resave[0]).collectionUri).toBe(INTERIORS);

	// The drawer closed behind the action and left the page scrollable.
	await expect(page.locator('[data-vaul-drawer]')).toHaveCount(0);
	await expect
		.poll(() => page.evaluate(() => getComputedStyle(document.body).overflow), { timeout: 4000 })
		.not.toBe('hidden');
});

// Regression: when the drawer closes itself (tap outside, swipe down) vaul writes
// its own `open` state. With a one-way `open` prop that write never reached us —
// mobileView stayed on 'menu', so re-tapping the pill assigned the same value and
// reopened nothing. Only a two-way binding observes it.
test('mobile: dismissing the drawer lets the pill reopen it', async ({ page }) => {
	const calls: Calls = { labelBulk: [], resave: [], deleted: [] };
	await mockApi(page, calls);
	await page.goto('/organize');

	await expect(page.locator('[data-uri]').first()).toBeVisible();
	await page.getByRole('button', { name: 'Select' }).click();
	await page.locator('[data-uri]').nth(0).click();

	const pill = page.getByRole('button', { name: /Bulk actions/ });
	const menuItem = page.getByRole('button', { name: 'Copy to collection' });

	await pill.click();
	await expect(menuItem).toBeVisible();
	const drawer = page.locator('[data-slot="drawer-content"]');
	await expect.poll(async () => (await drawer.boundingBox())?.y).toBeLessThan(400);

	// Tap the overlay above the sheet to dismiss it.
	await page.mouse.move(20, 30);
	await page.mouse.down();
	await page.waitForTimeout(20);
	await page.mouse.up();
	await expect(menuItem).toBeHidden();

	// The pill must reopen it.
	await pill.click();
	await expect(menuItem).toBeVisible();
});

test('mobile: Remove closes the bulk drawer before the last-copy dialog opens', async ({
	page
}) => {
	const calls: Calls = { labelBulk: [], resave: [], deleted: [] };
	await mockApi(page, calls);
	await page.goto(`/organize?c=${encodeURIComponent(INTERIORS)}`);

	await expect(page.locator('[data-uri]').first()).toBeVisible();
	await page.getByRole('button', { name: 'Select' }).click();
	await page.locator('[data-uri]').nth(0).click();
	await page.locator('[data-uri]').nth(1).click();
	await page.getByRole('button', { name: 'Bulk actions (2)' }).click();
	await page.getByRole('button', { name: 'Remove from collection' }).click();

	await expect(
		page.getByRole('alertdialog').getByText('2 images are only saved in this collection')
	).toBeVisible();
	await expect(page.locator('[data-vaul-drawer]')).toHaveCount(0);
	expect(calls.deleted).toHaveLength(0);
});

// The bar is a sibling of the rounded panel, not a strip inside it: the panel is
// flex-1, so it gives up the height the bar takes. Rendering it inside the panel
// again (or wrapping the inset, which breaks its peer-* gutter) would regress this.
test('desktop: the action bar sits outside the panel and shrinks it', async ({ page }) => {
	const calls: Calls = { labelBulk: [], resave: [], deleted: [] };
	await mockApi(page, calls);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/organize');

	const panel = page.locator('main[data-slot="sidebar-inset"] > div').first();
	await expect(page.locator('[data-uri]').first()).toBeVisible();
	const before = (await panel.boundingBox())!.height;

	await page.getByRole('button', { name: 'Select' }).click();
	await page.locator('[data-uri]').nth(0).click();
	await expect(page.getByText('1 selected')).toBeVisible();

	// The bar is its own child of the inset, not a descendant of the panel.
	await expect(page.locator('main[data-slot="sidebar-inset"] > div')).toHaveCount(2);
	expect(await panel.evaluate((el) => !!el.textContent?.includes('Select all loaded'))).toBe(false);

	// And the panel gave up the height the bar took.
	await expect.poll(async () => (await panel.boundingBox())!.height).toBeLessThan(before);
});

// The slide must be `|global`: transitions are local by default, and the block this
// element lives in is not the one that changes (the page's {#if selectMode} is), so
// a local transition silently never plays.
test('desktop: the action bar animates in', async ({ page }) => {
	const calls: Calls = { labelBulk: [], resave: [], deleted: [] };
	await mockApi(page, calls);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/organize');

	// Svelte 5 drives `css` transitions through the Web Animations API, so record
	// the calls rather than racing the 200ms window with a computed-style read.
	await page.evaluate(() => {
		const w = window as unknown as { __anims: boolean[] };
		w.__anims = [];
		const orig = Element.prototype.animate;
		Element.prototype.animate = function (this: Element, ...args: unknown[]) {
			w.__anims.push(this.hasAttribute('data-bulk-action-bar'));
			// eslint-disable-next-line @typescript-eslint/no-explicit-any
			return orig.apply(this, args as any);
		};
	});

	await expect(page.locator('[data-uri]').first()).toBeVisible();
	await page.getByRole('button', { name: 'Select' }).click();

	// The bar's own element animated in.
	await expect
		.poll(() =>
			page.evaluate(() => (window as unknown as { __anims: boolean[] }).__anims.some(Boolean))
		)
		.toBe(true);
});
