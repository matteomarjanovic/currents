import { test, expect, type Page } from '@playwright/test';

// Explore is the one grid where a tile is a link to the detail view, so a normal
// tap has to keep navigating — long-pressing is the only way to reach Quick
// actions without a trip through the detail view first.

const APPVIEW = 'https://api-dev.currents.is';
const me = { did: 'did:plc:test', handle: 'test.bsky.social', displayName: 'Tester' };
const collections = Array.from({ length: 30 }, (_, i) => ({
	uri: `at://did:plc:test/is.currents.collection/c${i}`,
	author: { did: me.did, handle: me.handle, displayName: me.displayName },
	name: i === 0 ? 'Test Collection' : `Test Collection ${i + 1}`,
	previews: i === 0 ? [{ url: `${APPVIEW}/img/${me.did}/collection-preview` }] : [],
	saveCount: 1,
	createdAt: '2026-01-01T00:00:00Z'
}));

function makeSave(i: number) {
	return {
		uri: `at://did:plc:test/is.currents.save/s${i}`,
		author: { did: me.did, handle: me.handle, displayName: me.displayName },
		content: {
			$type: 'is.currents.content.defs#imageView',
			blobCid: `bafy${i}`,
			imageUrl: `${APPVIEW}/img/${me.did}/bafy${i}?w=400&h=500`,
			width: 400,
			height: 500
		},
		originUrl: 'https://example.com/pin',
		createdAt: '2026-01-01T00:00:00Z',
		viewer: { saves: [] }
	};
}

const feed = [makeSave(1)];

async function mockApi(page: Page) {
	await page.route(`${APPVIEW}/**`, (route) => {
		const url = route.request().url();
		const json = (o: unknown) =>
			route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(o) });
		if (url.includes('/img/')) {
			return route.fulfill({
				status: 200,
				contentType: 'image/svg+xml',
				body: `<svg xmlns="http://www.w3.org/2000/svg" width="400" height="500"><rect width="100%" height="100%" fill="#3b82f6"/></svg>`
			});
		}
		if (url.includes('/api/me')) return json(me);
		if (url.includes('getActorCollections')) return json({ collections });
		if (url.includes('getFeed')) return json({ feed, cursor: null });
		if (url.includes('getSaves')) return json({ saves: [feed[0]] });
		if (url.includes('getRelatedSaves')) return json({ saves: [] });
		if (url.includes('getImageCollections')) return json({ collections: [] });
		if (url.includes('features/seen')) return json({ seen: [] });
		if (url.includes('moderation/prefs')) return json({ adult: 'blur', aiGenerated: 'show' });
		if (url.includes('/resave')) return json({ uri: 'at://did:plc:test/is.currents.save/new' });
		return json({});
	});
}

// Playwright's `.tap()` fires pointerdown/up back-to-back with no gap, so a real
// long-press needs a held touch — drive it through CDP directly.
async function longPress(page: Page, locator: ReturnType<Page['locator']>, ms = 650) {
	const box = (await locator.boundingBox())!;
	const point = { x: box.x + box.width / 2, y: box.y + box.height / 2 };
	const client = await page.context().newCDPSession(page);
	await client.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [point] });
	await page.waitForTimeout(ms);
	await client.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
}

async function touchDrag(page: Page, point: { x: number; y: number }, distance: number) {
	const client = await page.context().newCDPSession(page);
	await client.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [point] });
	for (let step = 1; step <= 12; step++) {
		await client.send('Input.dispatchTouchEvent', {
			type: 'touchMove',
			touchPoints: [{ x: point.x, y: point.y + (distance * step) / 12 }]
		});
	}
	await client.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
}

async function touchDragAndReverse(
	page: Page,
	point: { x: number; y: number },
	upDistance: number,
	downDistance: number
) {
	const client = await page.context().newCDPSession(page);
	await client.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [point] });
	for (let step = 1; step <= 8; step++) {
		await client.send('Input.dispatchTouchEvent', {
			type: 'touchMove',
			touchPoints: [{ x: point.x, y: point.y - (upDistance * step) / 8 }]
		});
	}
	for (let step = 1; step <= 12; step++) {
		await client.send('Input.dispatchTouchEvent', {
			type: 'touchMove',
			touchPoints: [
				{ x: point.x, y: point.y - upDistance + ((upDistance + downDistance) * step) / 12 }
			]
		});
	}
	await client.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
}

test('long-pressing a tile opens Quick actions and quick-saves without navigating', async ({
	page
}) => {
	await mockApi(page);
	await page.goto('/explore/general');
	await page.waitForSelector('a.block img', { timeout: 10_000 });

	// Pressing right away, with no settle delay, used to race explore's
	// debounced feed-reload effect (fired once, unconditionally, ~300ms after
	// every mount) and lose the gesture when it tore the tile down mid-press.
	await longPress(page, page.locator('a.block').first());

	await expect(page.getByText('Quick actions', { exact: true })).toBeVisible();
	for (const action of ['Download', 'Copy image', 'Share', 'Copy link', 'Hide', 'Report']) {
		await expect(page.getByRole('button', { name: action, exact: true })).toBeVisible();
	}
	await expect(page).toHaveURL(/\/explore\/general/);

	const quickSave = page.getByRole('button', {
		name: 'Quick save to Test Collection',
		exact: true
	});
	await expect(quickSave.locator('img')).toHaveCount(1);
	await expect(
		quickSave.locator('span').filter({ hasText: 'Test Collection' }).last()
	).toBeVisible();
	await quickSave.click();
	await expect(page.getByText('Quick actions', { exact: true })).toBeHidden();
});

test('desktop: right-clicking a tile opens the same image actions', async ({ page }) => {
	await mockApi(page);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/explore/general');
	await page.waitForSelector('a.block img', { timeout: 10_000 });

	await page.locator('a.block').first().click({ button: 'right' });

	for (const action of ['Download', 'Copy image', 'Share', 'Copy link', 'Hide', 'Report']) {
		await expect(page.getByRole('menuitem', { name: action, exact: true })).toBeVisible();
	}
	await expect(page.getByText('Quick actions', { exact: true })).not.toBeVisible();
	const actions = await page.getByRole('menuitem').allTextContents();
	await page.keyboard.press('Escape');
	const tile = page.locator('[data-save-uri]').first();
	await tile.hover();
	const more = tile.getByRole('button', { name: 'Image actions' });
	await expect(more).toBeVisible();
	const box = (await tile.boundingBox())!;
	const button = (await more.boundingBox())!;
	expect(Math.round(button.y - box.y)).toBe(8);
	expect(Math.round(box.x + box.width - button.x - button.width)).toBe(8);
	await more.click();
	await expect(page.getByRole('menuitem')).toHaveText(actions);
	await expect(page).toHaveURL(/\/explore\/general$/);
});

test('hiding an image removes it from the active feed', async ({ page }) => {
	await mockApi(page);
	await page.goto('/explore/general');
	await page.waitForSelector('a.block img', { timeout: 10_000 });
	await longPress(page, page.locator('a.block').first());

	const hidden = page.waitForRequest((request) => request.url().includes('/api/feed/hidden'));
	await page.getByRole('button', { name: 'Hide', exact: true }).click();
	await hidden;

	await expect(page.locator('a.block img')).toHaveCount(0);
});

test('desktop: detail uses the overflow menu for report and other image actions', async ({
	page
}) => {
	await mockApi(page);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/explore/general');
	await page.waitForSelector('a.block img', { timeout: 10_000 });
	await page.locator('a.block').first().click();

	await expect(page.getByText('Report', { exact: true })).toHaveCount(0);
	await page.getByRole('button', { name: 'Image actions' }).click();
	for (const action of ['Download', 'Copy image', 'Share', 'Copy link', 'Hide', 'Report']) {
		await expect(page.getByRole('menuitem', { name: action, exact: true })).toBeVisible();
	}
});

test('Save somewhere else turns Quick actions into the collection selector', async ({ page }) => {
	await mockApi(page);
	await page.goto('/explore/general');
	await page.waitForSelector('a.block img', { timeout: 10_000 });
	await longPress(page, page.locator('a.block').first());

	await page.getByRole('button', { name: 'Save somewhere else', exact: true }).click();
	await expect(page.getByText('Save somewhere else', { exact: true })).toBeVisible();
	await page.getByRole('option', { name: 'Test Collection Public', exact: true }).click();
	await expect(page.getByText('Save somewhere else', { exact: true })).toBeHidden();
});

test('a short tap still opens the detail view instead of the drawer', async ({ page }) => {
	await mockApi(page);
	await page.goto('/explore/general');
	await page.waitForSelector('a.block img', { timeout: 10_000 });

	await page.locator('a.block').first().tap();

	await expect(page.locator('.fixed.inset-0.z-50').first()).toBeVisible();
	await expect(page.getByText('Quick actions', { exact: true })).not.toBeVisible();
});

test('an outside tap dismisses a menu without opening the image behind it', async ({ page }) => {
	await mockApi(page);
	await page.goto('/explore/general');
	const image = page.locator('a.block').first();
	await expect(image).toBeVisible();

	await page.getByRole('button', { name: 'Add', exact: true }).tap();
	await expect(page.locator('[data-slot="dropdown-menu-content"][data-state="open"]')).toHaveCount(
		1
	);
	const box = (await image.boundingBox())!;
	await page.touchscreen.tap(box.x + box.width / 2, box.y + box.height / 2);

	await expect(page.locator('[data-slot="dropdown-menu-content"][data-state="open"]')).toHaveCount(
		0
	);
	await expect(page).toHaveURL(/\/explore\/general$/);
	await expect(page.locator('[data-save-detail-overlay]')).toHaveCount(0);
});

test('a scrolled list must be released before a collection row can close the drawer', async ({
	page
}) => {
	await mockApi(page);
	await page.goto('/explore/general');
	await page.waitForSelector('a.block img', { timeout: 10_000 });
	await longPress(page, page.locator('a.block').first());
	await page.getByRole('button', { name: 'Save somewhere else', exact: true }).click();
	await page.waitForTimeout(600); // Vaul's opening animation is intentionally not draggable.

	const list = page.locator('[data-vaul-drawer] > div.overflow-y-auto');
	const box = (await list.boundingBox())!;
	const row = { x: box.x + box.width / 2, y: box.y + 30 };
	// A gesture that begins at the top but scrolls upward first remains list-owned
	// when it reverses downward; only lifting the finger resets ownership.
	await touchDragAndReverse(page, row, 120, 300);
	await expect(page.getByText('Save somewhere else', { exact: true })).toBeVisible();
	await expect.poll(() => list.evaluate((element) => element.scrollTop)).toBe(0);

	await touchDrag(page, row, -180); // Scroll the list down.
	await expect.poll(() => list.evaluate((element) => element.scrollTop)).toBeGreaterThan(0);
	// The gesture that returns the list to its top must not also drag the drawer.
	await touchDrag(page, row, 420);
	await expect(page.getByText('Save somewhere else', { exact: true })).toBeVisible();
	await expect.poll(() => list.evaluate((element) => element.scrollTop)).toBe(0);

	// A fresh gesture that begins at the top owns the drawer.
	await touchDrag(page, row, 260);

	await expect(page.getByText('Save somewhere else', { exact: true })).toBeHidden();
});

test('Save somewhere else restores the drawer position after browsing sections', async ({
	page
}) => {
	await mockApi(page);
	const parent = collections[22];
	const sections = collections.map((c, i) => ({
		...c,
		uri: c.uri + '-section',
		name: 'Room ' + i,
		parentUri: parent.uri
	}));
	await page.route(`${APPVIEW}/xrpc/is.currents.feed.getActorCollections?**`, (route) =>
		route.fulfill({ json: { collections: [...collections, ...sections] } })
	);
	await page.goto('/explore/general');
	await longPress(page, page.locator('a.block').first());
	await page.getByRole('button', { name: 'Save somewhere else', exact: true }).click();
	const list = page.locator('[data-vaul-drawer] > div.overflow-y-auto');
	const scroll = () => list.evaluate((el) => el.scrollTop);
	const row = list.getByRole('option', { name: /Test Collection 23 Public/ });
	await row.scrollIntoViewIfNeeded();
	const position = await scroll();
	expect(position).toBeGreaterThan(0);
	await row.tap();
	await expect(list.getByText('Whole collection · Public', { exact: true })).toBeInViewport();
	await expect.poll(scroll).toBe(0);
	await list.evaluate((el) => (el.scrollTop = 500));
	await list.getByRole('button', { name: 'All collections' }).tap();
	await expect.poll(scroll).toBe(position);
	await expect(row).toBeInViewport();
});
