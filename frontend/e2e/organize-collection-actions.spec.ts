import { test, expect, type Locator, type Page } from '@playwright/test';

// Collection actions in organize mode: right-click on a sidebar row (desktop)
// and long-press on a sidebar row or the three-dots menu beside the breadcrumb (touch).
// "Move into" re-parents a collection — the one operation that writes a new
// `parent` onto the collection record.

const APPVIEW = 'https://api-dev.currents.is';
const me = { did: 'did:plc:test', handle: 'test.bsky.social', displayName: 'Tester' };

const uri = (rkey: string) => `at://did:plc:test/is.currents.feed.collection/${rkey}`;
const INTERIORS = uri('interiors');
const TRAVEL = uri('travel');
const KYOTO = uri('kyoto');

// Interiors is a plain root, Travel a root with one section (Kyoto) — enough to
// cover both sides of the single-level rule.
const COLLECTIONS = [
	{ uri: INTERIORS, name: 'Interiors', saveCount: 4, createdAt: '2026-01-01T00:00:00Z' },
	{ uri: TRAVEL, name: 'Travel', saveCount: 9, createdAt: '2026-01-02T00:00:00Z' },
	{ uri: KYOTO, name: 'Kyoto', parentUri: TRAVEL, saveCount: 3, createdAt: '2026-01-03T00:00:00Z' }
];

async function mockApi(page: Page, onPut?: (body: string) => void) {
	await page.route(`${APPVIEW}/**`, (route) => {
		const req = route.request();
		const url = req.url();
		const json = (o: unknown) =>
			route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(o) });
		if (url.includes('/collection/') && req.method() === 'PUT') {
			onPut?.(req.postData() ?? '');
			return json({ uri: '', cid: '' });
		}
		if (url.includes('/collection/') && req.method() === 'DELETE') {
			return route.fulfill({ status: 202 });
		}
		if (url.includes('/api/me/role')) return json({ role: 'moderator' });
		if (url.includes('/api/me')) return json(me);
		if (url.includes('/api/supporter/status'))
			return json({ active: true, subscribed: true, colorTrialsLeft: 0 });
		if (url.includes('getActorCollections')) return json({ collections: COLLECTIONS });
		if (url.includes('getFavouriteCollections')) return json({ collections: [] });
		if (url.includes('features/seen')) return json({ seen: [] });
		if (url.includes('moderation/prefs')) return json({ adult: 'blur', aiGenerated: 'show' });
		return json({ saves: [], cursor: null });
	});
}

const menu = (page: Page) => page.locator('[data-state=open][data-slot$=menu-content]');

async function longPress(page: Page, row: Locator) {
	const box = (await row.boundingBox())!;
	const touch = await page.context().newCDPSession(page);
	await touch.send('Input.dispatchTouchEvent', {
		type: 'touchStart',
		touchPoints: [{ x: box.x + box.width / 2, y: box.y + box.height / 2 }]
	});
	await expect(menu(page).getByRole('menuitem', { name: 'Pin', exact: true })).toBeVisible();
	await touch.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
	await expect(menu(page)).toBeVisible();
}

for (const name of ['Interiors', 'Kyoto']) {
	test(`mobile: long-pressing ${name} opens actions without dragging or navigating`, async ({
		page
	}) => {
		await mockApi(page);
		await page.goto('/organize');
		await page.getByRole('button', { name: 'Toggle Sidebar' }).tap();
		const sidebar = page.locator('[data-sidebar=sidebar][data-mobile=true]');
		if (name === 'Kyoto') {
			await sidebar.getByRole('button', { name: 'Toggle sections' }).tap();
		}
		const row = sidebar.getByRole('link', { name, exact: true });
		await expect(row).toBeVisible();
		expect(await row.evaluate((element) => (element as HTMLAnchorElement).draggable)).toBe(false);
		await expect(row).toHaveCSS('-webkit-user-drag', 'none');
		await longPress(page, row);
		await expect(page).toHaveURL(/\/organize$/);

		// Tap where Travel sits, even though the menu's dismissal layer covers it.
		const travel = sidebar.getByRole('link', { name: 'Travel', exact: true });
		const travelBox = (await travel.boundingBox())!;
		await page.touchscreen.tap(travelBox.x + 12, travelBox.y + travelBox.height / 2);
		await expect(menu(page)).toHaveCount(0);
		await expect(sidebar).toBeVisible();
		await expect(page).toHaveURL(/\/organize$/);

		// The next tap is an ordinary collection selection.
		await travel.tap();
		await expect(page).toHaveURL('/organize/collection/travel');
		await expect(sidebar).toBeHidden();
	});
}

test('mobile: a long-press menu can pin a collection without closing the sidebar', async ({
	page
}) => {
	await mockApi(page);
	await page.goto('/organize');
	await page.getByRole('button', { name: 'Toggle Sidebar' }).tap();
	const sidebar = page.locator('[data-sidebar=sidebar][data-mobile=true]');
	const row = sidebar.getByRole('link', { name: 'Interiors', exact: true });
	await expect(row).toBeVisible();
	await longPress(page, row);

	const pinRequest = page.waitForRequest(
		(request) => request.url().endsWith('/api/collections/pinned') && request.method() === 'PUT'
	);
	await menu(page).getByRole('menuitem', { name: 'Pin', exact: true }).tap();
	expect((await pinRequest).postDataJSON()).toEqual({ collectionUri: INTERIORS, pinned: true });
	await expect(menu(page)).toHaveCount(0);
	await expect(sidebar.getByRole('button', { name: 'Unpin Interiors' })).toHaveCSS('opacity', '1');
	await expect(page).toHaveURL(/\/organize$/);
});

test('desktop: right-clicking a collection row opens its actions', async ({ page }) => {
	await mockApi(page);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/organize');

	await page.getByRole('link', { name: 'Interiors' }).click({ button: 'right' });

	await expect(menu(page).getByText('Edit')).toBeVisible();
	await expect(menu(page).getByText('Create section')).toBeVisible();
	await expect(menu(page).getByText('Move into')).toBeVisible();
	await expect(menu(page).getByText('Delete')).toBeVisible();
});

test('desktop: a collection holding sections cannot be moved into another', async ({ page }) => {
	await mockApi(page);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/organize');

	await page.getByRole('link', { name: 'Travel' }).click({ button: 'right' });

	const item = menu(page).getByRole('menuitem').filter({ hasText: 'Move into' });
	await expect(item).toHaveAttribute('data-disabled');
	await expect(item).toContainText("A collection with sections can't become one");
});

test('desktop: moving a collection writes the new parent and nests the row', async ({ page }) => {
	let put = '';
	await mockApi(page, (body) => (put = body));
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/organize');

	await page.getByRole('link', { name: 'Interiors' }).click({ button: 'right' });
	await menu(page).getByText('Move into').click();
	await page.getByRole('menuitem', { name: 'Travel' }).click();

	await expect.poll(() => put).toContain(`"parent":"${TRAVEL}"`);
	// Nested rows live in the sidebar's sub-menu, revealed by the row's expander.
	await page.getByRole('button', { name: 'Toggle sections' }).click();
	await expect(page.locator('[data-slot=sidebar-menu-sub]').getByText('Interiors')).toBeVisible();
});

test('the delete warning names the sections and saves it takes with it', async ({ page }) => {
	await mockApi(page);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/organize');

	await page.getByRole('link', { name: 'Travel' }).click({ button: 'right' });
	await menu(page).getByText('Delete').click();

	await expect(page.getByRole('alertdialog')).toContainText(
		'This deletes the collection, its 1 section, and all 9 saves inside them.'
	);
	await page.getByRole('alertdialog').getByRole('button', { name: 'Delete' }).click();
	await expect(page.getByText('Deleting "Travel" and its contents')).toBeVisible();
	await expect(page.getByRole('link', { name: 'Travel', exact: true })).toHaveCount(0);
});

test('mobile: the breadcrumb collapses its ancestors and carries the actions menu', async ({
	page
}) => {
	await mockApi(page);
	await page.goto(`/organize?c=${encodeURIComponent(KYOTO)}`);

	// The trail is "… › Kyoto": both ancestors sit behind the ellipsis so the
	// name and the actions button fit.
	const trail = page.locator('[data-slot=breadcrumb-list]');
	await expect(trail.getByText('Kyoto')).toBeVisible();
	await expect(trail.getByRole('link', { name: 'My library' })).toBeHidden();
	await expect(trail.getByRole('link', { name: 'Travel' })).toBeHidden();
	await expect(page.getByRole('button', { name: 'Collection options' })).toBeVisible();

	await page.getByRole('button', { name: 'Go to a parent collection' }).tap();
	await expect(page.getByRole('menuitem', { name: 'My library' })).toBeVisible();
	await expect(page.getByRole('menuitem', { name: 'Travel' })).toBeVisible();
});

test('desktop: the breadcrumb shows the full trail', async ({ page }) => {
	await mockApi(page);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto(`/organize?c=${encodeURIComponent(KYOTO)}`);

	const trail = page.locator('[data-slot=breadcrumb-list]');
	await expect(trail.getByRole('link', { name: 'My library' })).toBeVisible();
	await expect(trail.getByRole('link', { name: 'Travel' })).toBeVisible();
	await expect(trail.getByText('Kyoto')).toBeVisible();
	await expect(trail.getByRole('button', { name: 'Go to a parent collection' })).toBeHidden();
});

test('mobile: a section can be moved back out to the top level', async ({ page }) => {
	let put = '';
	await mockApi(page, (body) => (put = body));
	await page.goto(`/organize?c=${encodeURIComponent(KYOTO)}`);

	await page.getByRole('button', { name: 'Collection options' }).tap();
	await menu(page).getByText('Move into').tap();
	await page.getByRole('menuitem', { name: 'My library' }).tap();

	await expect.poll(() => put).toContain('"parent":""');
});

test('a collection with only sections opens the section bar and links into its grid', async ({
	page
}) => {
	await mockApi(page);
	await page.goto(`/organize?c=${encodeURIComponent(TRAVEL)}`);
	const bar = page.getByRole('navigation', { name: 'Collection sections' });
	const toggle = bar.getByRole('button', { name: /Sections/ });
	await expect(toggle).toHaveAttribute('aria-expanded', 'true');
	await expect(bar.getByText('3 saves')).toBeVisible();
	await expect(page.getByText(/No images saved directly here/)).toBeVisible();
	await toggle.click();
	await expect(toggle).toHaveAttribute('aria-expanded', 'false');
	await expect(bar.getByText('3 saves')).toBeHidden();
	await bar.getByRole('link', { name: 'Kyoto' }).click();
	await expect(page).toHaveURL('/organize/collection/kyoto');
	await expect(bar).toBeVisible();
	await expect(bar.getByRole('link', { name: 'Kyoto' })).toHaveAttribute('aria-current', 'page');
	await expect(page.getByText('No images in this section yet.')).toBeVisible();
});

test('sections stay compact and fixed above a scrolling collection', async ({ page }) => {
	await mockApi(page);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.route(`${APPVIEW}/xrpc/is.currents.feed.getCollectionSaves?**`, (route) =>
		route.fulfill({
			json: {
				saves: Array.from({ length: 30 }, (_, i) => ({
					uri: `at://${me.did}/is.currents.feed.save/s${i}`,
					author: me,
					content: {
						$type: 'is.currents.content.defs#imageView',
						imageUrl: `${APPVIEW}/img/${me.did}/bafy${i}`,
						width: 400,
						height: 500
					}
				}))
			}
		})
	);
	await page.goto(`/organize?c=${encodeURIComponent(TRAVEL)}`);
	const bar = page.getByRole('navigation', { name: 'Collection sections' });
	const toggle = bar.getByRole('button', { name: /Sections/ });
	const grid = page.locator('[data-organize-scroll]');
	await expect(grid.locator('[data-uri]').first()).toBeVisible();
	await expect(toggle).toHaveAttribute('aria-expanded', 'false');
	const before = await bar.boundingBox();
	await grid.evaluate((el) => el.scrollTo(0, 500));
	await expect.poll(() => grid.evaluate((el) => el.scrollTop)).toBe(500);
	expect(await bar.boundingBox()).toEqual(before);
	const gridPosition = () =>
		grid.evaluate((el) => ({
			top: el.getBoundingClientRect().top,
			height: el.clientHeight,
			scroll: el.scrollTop,
			tileTop: el.querySelector('[data-uri]')!.getBoundingClientRect().top
		}));
	const position = await gridPosition();
	await toggle.click();
	await expect(bar.getByText('3 saves')).toBeVisible();
	expect(await gridPosition()).toEqual(position);
	await toggle.click();
	await expect(toggle).toHaveAttribute('aria-expanded', 'false');
	expect(await gridPosition()).toEqual(position);
});

for (const width of [393, 1280]) {
	test(`selecting a section collapses the bar and centers within scroll limits at ${width}px`, async ({
		page
	}) => {
		await mockApi(page);
		const sections = Array.from({ length: 25 }, (_, i) => ({
			...COLLECTIONS[2],
			uri: uri('section' + i),
			name: 'Section ' + String(i).padStart(2, '0')
		}));
		await page.route(`${APPVIEW}/xrpc/is.currents.feed.getActorCollections?**`, (route) =>
			route.fulfill({ json: { collections: [COLLECTIONS[1], ...sections] } })
		);
		await page.setViewportSize({ width, height: 800 });
		await page.goto(`/organize?c=${encodeURIComponent(TRAVEL)}`);
		const bar = page.getByRole('navigation', { name: 'Collection sections' });
		const toggle = bar.getByRole('button', { name: /Sections/ });
		const strip = bar.locator('#organize-sections');
		await expect(toggle).toHaveAttribute('aria-expanded', 'true');
		if (
			await page.evaluate(() =>
				CSS.supports('border-shape', 'polygon(round 1px, 0 0, 100% 0, 50% 100%)')
			)
		) {
			await expect
				.poll(() =>
					bar.evaluate((el) => getComputedStyle(el, '::before').getPropertyValue('border-shape'))
				)
				.toContain('polygon');
			await expect(toggle).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
		}
		const mask = () => strip.evaluate((el) => (el as HTMLElement).style.maskImage);
		await expect.poll(mask).toMatch(/black.*transparent\)$/);
		await strip.evaluate((el) => (el.scrollTop = el.scrollHeight));
		await expect.poll(mask).toMatch(/transparent.*black\)$/);
		await strip.evaluate((el) => el.setAttribute('data-persistent', 'yes'));
		for (const i of [0, 24, 2, 22, 13, 9]) {
			const link = bar.getByRole('link', { name: new RegExp(sections[i].name) });
			await link.click();
			await expect(link).toHaveAttribute('aria-current', 'page');
			await expect(toggle).toHaveAttribute('aria-expanded', 'false');
			await expect(strip).toHaveAttribute('data-persistent', 'yes');
			await expect(bar.locator('[aria-current=page]')).toHaveCount(1);
			const box = (await strip.boundingBox())!;
			const active = (await link.boundingBox())!;
			const button = (await toggle.boundingBox())!;
			expect(Math.abs(button.x + button.width / 2 - box.x - box.width / 2)).toBeLessThan(1);
			expect(button.y).toBeGreaterThanOrEqual(box.y + box.height);
			if (i === 0) await expect.poll(mask).toMatch(/to right, black.*transparent\)$/);
			if (i === 24) await expect.poll(mask).toMatch(/to right, transparent.*black\)$/);
			if (i === 13) await expect.poll(mask).toMatch(/transparent.*transparent/);
			const first = (await strip.getByRole('link').first().boundingBox())!;
			const last = (await strip.getByRole('link').last().boundingBox())!;
			const centerOffset = active.x + active.width / 2 - box.x - box.width / 2;
			const leftGap = first.x - box.x;
			const rightGap = box.x + box.width - last.x - last.width;
			expect(leftGap).toBeLessThan(1);
			expect(rightGap).toBeLessThan(1);
			if (centerOffset < -1) expect(Math.abs(leftGap)).toBeLessThan(1);
			if (centerOffset > 1) expect(Math.abs(rightGap)).toBeLessThan(1);
			await toggle.click();
		}
		await page.goBack();
		await expect(bar.getByRole('link', { name: /Section 13/ })).toHaveAttribute(
			'aria-current',
			'page'
		);
	});
}

test.describe('desktop sidebar', () => {
	test.use({ viewport: { width: 1280, height: 800 }, hasTouch: false, isMobile: false });
	test('sidebar keeps folders visible and places pins before the expander on their own row', async ({
		page
	}) => {
		await mockApi(page);

		await page.goto('/organize');
		const root = page.getByRole('link', { name: 'Travel', exact: true });
		const folder = root.locator('svg');
		const pin = page.getByRole('button', { name: 'Pin Travel' });
		const expand = page.getByRole('button', { name: 'Toggle sections' });
		await root.hover();
		await expect(folder).toHaveCSS('opacity', '1');
		await expect(pin).toHaveCSS('opacity', '1');
		const labelBox = (await root.locator('span').boundingBox())!;
		const pinBox = (await pin.boundingBox())!;
		expect(labelBox.x + labelBox.width).toBeLessThanOrEqual(pinBox.x);
		expect(pinBox.x + pinBox.width).toBeLessThanOrEqual((await expand.boundingBox())!.x);
		const rowColor = await root.evaluate((el) => getComputedStyle(el).backgroundColor);
		await expand.hover();
		await expect(root).toHaveCSS('background-color', rowColor);
		await expect(expand).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
		await expand.click();
		const section = page.getByRole('link', { name: 'Kyoto', exact: true });
		await section.hover();
		await section.focus();
		await expect(pin).toHaveCSS('opacity', '0');
		await expect(page.getByRole('button', { name: 'Pin Kyoto' })).toHaveCSS('opacity', '1');
		const branch = page.locator('[data-sidebar=menu-sub-item]');
		const connector = await branch.evaluate((el) => {
			const style = getComputedStyle(el, '::before');
			return {
				x: el.getBoundingClientRect().x + parseFloat(style.left),
				radius: style.borderBottomLeftRadius,
				tail: getComputedStyle(el, '::after').content
			};
		});
		const icon = (await folder.boundingBox())!;
		expect(connector.x).toBeCloseTo(icon.x + icon.width / 2);
		expect(connector.radius).toBe('12px');
		expect(connector.tail).toBe('none');
		await root.hover();
		await pin.click();
		await page.mouse.move(500, 500);
		await expect(folder).toHaveCSS('opacity', '1');
		await expect(page.getByRole('button', { name: 'Unpin Travel' })).toHaveCSS('opacity', '1');
		await expect(page).toHaveURL('/organize');
	});
});

test('sidebar filter highlights literal matches and reveals only matching sections', async ({
	page
}) => {
	await mockApi(page);
	await page.route(`${APPVIEW}/xrpc/is.currents.graph.getFavouriteCollections?**`, (route) =>
		route.fulfill({
			json: {
				collections: [{ uri: uri('places'), name: 'Places' }],
				hierarchy: [{ uri: uri('tokyo'), parentUri: uri('places'), name: 'Tokyo' }]
			}
		})
	);
	await page.goto('/organize');
	await page.getByRole('button', { name: 'Toggle Sidebar' }).tap();
	const sidebar = page.locator('[data-sidebar=sidebar][data-mobile=true]');
	const filter = sidebar.getByPlaceholder('Filter collections…');
	const travel = sidebar.getByRole('link', { name: 'Travel' });
	const kyoto = sidebar.getByRole('link', { name: 'Kyoto' });
	await filter.fill(' kYo ');
	await expect(kyoto.locator('strong')).toHaveText('Kyo');
	await expect(travel).toBeVisible();
	await expect(travel.locator('strong')).toHaveCount(0);
	await expect(sidebar.getByRole('link', { name: 'Tokyo' }).locator('strong')).toHaveText('kyo');
	await expect(sidebar.getByRole('link', { name: 'Places' })).toBeVisible();
	await sidebar.getByRole('button', { name: 'Toggle sections' }).tap();
	await expect(kyoto).toBeHidden();
	await filter.fill('T');
	await expect(travel.locator('strong')).toHaveText('T');
	await expect(kyoto.locator('strong')).toHaveText('t');
	await filter.fill('rav');
	await expect(travel.locator('strong')).toHaveText('rav');
	await expect(kyoto).toBeHidden();
	await filter.fill('.');
	await expect(sidebar.getByText('No collections match.')).toBeVisible();
	await filter.clear();
	await expect(travel).toBeVisible();
	await expect(kyoto).toBeHidden();
	await expect(sidebar.getByRole('link', { name: 'Places' })).toBeHidden();
	await expect(sidebar.locator('strong')).toHaveCount(0);
});

test('legacy links become short paths and retain collection identity across reload and Back', async ({
	page
}) => {
	await mockApi(page);
	await page.setViewportSize({ width: 1280, height: 800 });
	const other = 'at://did:plc:other/is.currents.feed.collection/travel';
	await page.route(`${APPVIEW}/xrpc/is.currents.graph.getFavouriteCollections?**`, (route) =>
		route.fulfill({ json: { collections: [{ uri: other, name: 'Other travel' }] } })
	);
	await page.goto('/organize?c=' + encodeURIComponent(TRAVEL));
	await expect(page).toHaveURL('/organize/collection/travel');
	await page.reload();
	await expect(page.locator('[data-organize-header]')).toContainText('Travel');
	await page.getByText('Favourites from others').click();
	await page.getByRole('link', { name: 'Other travel' }).click();
	await expect(page).toHaveURL('/organize/collection/did:plc:other/travel');
	await page.reload();
	await expect(page.locator('[data-organize-header]')).toContainText('Other travel');
	await page.goBack();
	await expect(page.locator('[data-organize-header]')).toContainText('Travel');
});

test('cover selections span pages and sections, survive reopening and reset to automatic', async ({
	page
}, testInfo) => {
	const image = (id: string, source = TRAVEL, blob = id) => {
		const uri = `at://${me.did}/is.currents.feed.save/${id}`;
		return {
			uri,
			author: me,
			content: {
				$type: 'is.currents.content.defs#imageView',
				blobCid: blob,
				imageUrl: `http://localhost:5173/landing/${blob}.webp`,
				alt: id
			},
			viewer: { saves: [{ saveUri: uri, collectionUri: source }] }
		};
	};
	const originals = [
		image('turquoise-ripples'),
		image('sea-steps'),
		image('pale-stairs'),
		image('sunlit-palm-frond'),
		image('blue-horizon')
	];
	// A second CDN size can be much slower than the thumbnail already on screen.
	originals[1].content.imageUrl = `https://cdn.currents.is/img/${me.did}/sea-steps`;
	const larger = Promise.withResolvers<void>();
	await page.route('https://cdn.currents.is/img/**', async (route) => {
		if (new URL(route.request().url()).searchParams.get('width') !== '224') await larger.promise;
		await route.fulfill({ path: 'static/landing/sea-steps.webp' });
	});
	const section = [image('duplicate', KYOTO, 'sea-steps'), image('sand-ripples', KYOTO)];
	const all = [...originals, ...section];
	let saved: string[] = [];
	await mockApi(page);
	const previews = originals.slice(0, 4).map((image) => ({ url: image.content.imageUrl }));
	await page.route('**/is.currents.feed.getActorCollections?*', (route) =>
		route.fulfill({
			json: { collections: COLLECTIONS.map((c) => (c.uri === TRAVEL ? { ...c, previews } : c)) }
		})
	);
	const firstPage = Promise.withResolvers<void>();
	await page.route(`${APPVIEW}/api/collection/travel`, (route) => {
		expect(route.request().method()).toBe('PUT');
		saved = route.request().postDataJSON().coverSaves;
		return route.fulfill({
			json: {
				cid: 'updated',
				cover: {
					customCover: !!saved.length,
					previews: saved.map((saveUri) => {
						const { imageUrl, blobCid } = all.find((i) => i.uri === saveUri)!.content;
						return { saveUri, blobCid, url: imageUrl };
					})
				}
			}
		});
	});
	await page.route('**/is.currents.feed.getCollectionSaves?*', async (route) => {
		await firstPage.promise;
		const params = new URL(route.request().url()).searchParams;
		return route.fulfill({
			json:
				params.get('collection') === KYOTO
					? { saves: section }
					: params.has('cursor')
						? { saves: originals.slice(3) }
						: { saves: originals.slice(0, 3), cursor: 'next' }
		});
	});
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/organize');
	const dialog = page.getByRole('dialog', { name: /Edit (collection|cover)/ });
	const button = (name: string) => dialog.getByRole('button', { name, exact: true });
	async function edit() {
		await page.getByRole('link', { name: 'Travel', exact: true }).click({ button: 'right' });
		await menu(page).getByRole('menuitem', { name: 'Edit', exact: true }).click();
		await expect(button('Edit cover')).toBeVisible();
		expect((await button('Edit cover').boundingBox())!.y).toBeLessThan(
			(await dialog.getByLabel('Name', { exact: true }).boundingBox())!.y
		);
		// Measure after the shared dialog's opening animation.
		await button('Edit cover').click({ trial: true });
		const formBounds = await dialog.boundingBox();
		await button('Edit cover').click();
		await expect(page.getByRole('dialog', { name: 'Edit cover' })).toBeVisible();
		return formBounds;
	}
	const bounds = await edit();
	await expect(dialog.getByText('Loading images…')).toBeVisible();
	expect(await dialog.boundingBox()).toEqual(bounds);
	const first = dialog.locator('img').first();
	const previous = await first.evaluateHandle((img) => img);
	firstPage.resolve();
	const tile = button('sea-steps').locator('img');
	await tile.evaluate((img) => (img as HTMLImageElement).decode());
	try {
		await button('sea-steps').click();
		// Reusing the old img can keep its pixels visible until the replacement decodes.
		expect(await previous.evaluate((img) => img.isConnected)).toBe(false);
		await expect
			.poll(() => first.evaluate((img) => (img as HTMLImageElement).currentSrc))
			.toBe(await tile.getAttribute('src'));
	} finally {
		larger.resolve();
	}
	expect(await dialog.boundingBox()).toEqual(bounds);
	await button('Load more').click();
	await button('sunlit-palm-frond').click();
	await dialog.getByLabel('Image source').selectOption(KYOTO);
	await expect(button('duplicate')).toBeDisabled();
	await button('sand-ripples').click();
	await button('Make image 3 first').click();
	await dialog.getByLabel('Image source').selectOption(TRAVEL);
	await button('turquoise-ripples').click();
	await expect(button('pale-stairs')).toBeDisabled();
	await button('Remove image 4').click();
	await page.screenshot({ path: testInfo.outputPath('cover-desktop.png'), scale: 'css' });
	await button('Done').click();
	expect(saved).toEqual([]);
	await button('Save').click();
	await expect(dialog).toHaveCount(0);
	await expect.poll(() => saved).toEqual([section[1].uri, originals[1].uri, originals[3].uri]);
	await edit();
	await expect(dialog).toContainText('3 / 4');
	await button('Use automatic').click();
	await button('Cancel').click();
	await expect(dialog.locator('img')).toHaveCount(3);
	await dialog.screenshot({ path: testInfo.outputPath('edit-collection.png'), scale: 'css' });
	await button('Edit cover').click();
	await button('Use automatic').click();
	await button('Done').click();
	await button('Save').click();
	await expect.poll(() => saved).toEqual([]);
});

test('mobile profile editor keeps hidden and unavailable images out of a section cover', async ({
	page
}, testInfo) => {
	await mockApi(page);
	const collection = { ...COLLECTIONS[2], author: me, unavailableCoverCount: 1 };
	const saves = [
		'sea-steps',
		'blue-horizon',
		'turquoise-ripples',
		'sand-ripples',
		'pale-stairs',
		'red-door'
	].map((name, i) => ({
		uri: `at://${me.did}/is.currents.feed.save/${name}`,
		author: me,
		content: {
			$type: 'is.currents.content.defs#imageView',
			blobCid: name,
			imageUrl: `http://localhost:5173/landing/${name}.webp`,
			alt: name
		},
		labels: i === 5 ? [{ src: 'did:plc:labels', val: 'porn' }] : []
	}));
	await page.route('**/is.currents.actor.getProfile?*', (route) => route.fulfill({ json: me }));
	await page.route('**/is.currents.feed.getCollectionSaves?*', (route) =>
		route.fulfill({
			json:
				new URL(route.request().url()).searchParams.get('collection') === KYOTO
					? { collection, saves }
					: { collection: COLLECTIONS[1], saves: [] }
		})
	);
	let expired = true;
	await page.route(`${APPVIEW}/api/collection/kyoto`, (route) => {
		expect(route.request().method()).toBe('PUT');
		if (expired) return route.fulfill({ status: 401, body: 'not authenticated' });
		return route.fulfill({ json: { cid: 'updated' } });
	});
	await page.goto(`/profile/${me.handle}/collection/kyoto`);
	await page.getByRole('button', { name: 'Collection options' }).tap();
	await page.getByRole('menuitem', { name: 'Edit', exact: true }).tap();
	const dialog = page.getByRole('dialog', { name: /Edit (cover|collection)/ });
	const button = (name: string) => dialog.getByRole('button', { name, exact: true });
	await button('Edit cover').tap();
	await button('Remove unavailable').tap();
	await expect(dialog.getByLabel('Image source')).toHaveCount(0);
	await expect(button('red-door')).toHaveCount(0);
	for (const image of saves.slice(0, 4)) await button(image.content.alt).tap();
	await expect(button('pale-stairs')).toBeDisabled();
	await expect(dialog).toContainText('4 / 4');
	await expect.poll(() => dialog.evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);
	await page.screenshot({ path: testInfo.outputPath('cover-mobile.png'), scale: 'css' });
	await button('Done').tap();
	await button('Save').tap();
	await expect(dialog.getByRole('link', { name: 'Sign in again' })).toHaveAttribute(
		'href',
		'/login'
	);
	expired = false;
	const put = page.waitForRequest(
		(r) => r.method() === 'PUT' && r.url().endsWith('/api/collection/kyoto')
	);
	await button('Save').tap();
	expect((await put).postDataJSON().coverSaves).toEqual(saves.slice(0, 4).map((s) => s.uri));
});
