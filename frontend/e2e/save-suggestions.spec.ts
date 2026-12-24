import { test, expect, type Page } from '@playwright/test';

test.use({ viewport: { width: 1280, height: 800 }, hasTouch: false, isMobile: false });

const APPVIEW = 'https://api-dev.currents.is';
const me = { did: 'did:plc:test', handle: 'test.bsky.social', displayName: 'Tester' };
const collection = (rkey: string) => `at://${me.did}/is.currents.feed.collection/${rkey}`;
const FLOWERS = collection('flowers');
const CARS = collection('cars');
const SPORTS_CARS = collection('sports-cars');
const LANDSCAPES = collection('landscapes');

const collections = [
	{ uri: FLOWERS, name: 'Flowers', createdAt: '2026-01-01T00:00:00Z' },
	{ uri: CARS, name: 'Cars', sectionCount: 1, createdAt: '2026-01-02T00:00:00Z' },
	{
		uri: SPORTS_CARS,
		name: 'Sports Cars',
		parentUri: CARS,
		createdAt: '2026-01-03T00:00:00Z'
	},
	{ uri: LANDSCAPES, name: 'Landscapes', createdAt: '2026-01-04T00:00:00Z' }
];

const saves = [1, 2, 3].map((n) => ({
	uri: `at://did:plc:source/is.currents.feed.save/s${n}`,
	author: { did: 'did:plc:source', handle: 'source.bsky.social' },
	createdAt: `2026-02-0${n}T00:00:00Z`,
	content: {
		$type: 'is.currents.content.defs#imageView',
		blobCid: `blob${n}`,
		imageUrl: `${APPVIEW}/img/did:plc:source/blob${n}`,
		width: 400,
		height: 500
	},
	viewer: { saves: [] }
}));

async function mockApi(
	page: Page,
	resaves: { saveUri: string; collectionUri: string }[],
	signedIn = true
) {
	await page.route(`${APPVIEW}/**`, (route) => {
		const request = route.request();
		const url = request.url();
		const json = (value: unknown) =>
			route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(value) });
		if (url.includes('/img/')) {
			return route.fulfill({
				status: 200,
				contentType: 'image/svg+xml',
				body: '<svg xmlns="http://www.w3.org/2000/svg" width="400" height="500"><rect width="400" height="500" fill="#888"/></svg>'
			});
		}
		if (url.endsWith('/resave') && request.method() === 'POST') {
			resaves.push(request.postDataJSON() as { saveUri: string; collectionUri: string });
			return json({ uri: `at://${me.did}/is.currents.feed.save/new${resaves.length}` });
		}
		if (url.includes('/api/save-suggestions')) {
			const requested = (request.postDataJSON() as { saveUris: string[] }).saveUris;
			const byURI: Record<string, string> = {
				[saves[0].uri]: FLOWERS,
				[saves[1].uri]: LANDSCAPES,
				[saves[2].uri]: LANDSCAPES
			};
			return json({
				suggestions: Object.fromEntries(requested.map((uri) => [uri, byURI[uri]]))
			});
		}
		if (url.includes('/api/feed/preferences')) {
			return json({ excludedCollections: [], defaultFeed: 'general' });
		}
		if (url.includes('/api/preferences')) {
			return json({
				gifAutoplay: true,
				organizeCollectionSort: 'name',
				saveSuggestionMode: 'recommended-then-last-used'
			});
		}
		if (url.includes('/api/me/role')) return json({ role: 'user' });
		if (url.includes('/api/me')) return signedIn ? json(me) : route.fulfill({ status: 401 });
		if (url.includes('getActorCollections')) return json({ collections });
		if (url.includes('getFeed')) return json({ feed: saves, cursor: null });
		if (url.includes('getLibrarySaves')) return json({ saves: [], cursor: null });
		if (url.includes('getFavouriteCollections')) return json({ collections: [] });
		if (url.includes('/api/supporter/status')) {
			return json({ active: true, subscribed: false, colorTrialsLeft: 5 });
		}
		if (url.includes('features/seen')) return json({ seen: [] });
		if (url.includes('moderation/prefs')) {
			return json({
				porn: 'blur',
				sexual: 'blur',
				nudity: 'blur',
				graphicMedia: 'blur',
				aiGenerated: 'show'
			});
		}
		return json({});
	});
}

function card(page: Page, n: number) {
	return page
		.locator(`a[href$="/save/s${n}"]`)
		.locator('xpath=ancestor::div[contains(@class,"group")][1]');
}

test('Explore and save detail use default Save and secondary Saved buttons', async ({ page }) => {
	const resaves: { saveUri: string; collectionUri: string }[] = [];
	await mockApi(page, resaves);
	await page.goto('/explore/general');

	const first = card(page, 1);
	await first.hover();
	const save = first.getByRole('button', { name: 'Save', exact: true });
	await expect(save).toHaveAttribute('data-slot', 'button');
	await expect(save).toHaveClass(/bg-primary/);
	await save.click();
	await expect.poll(() => resaves.length).toBe(1);
	const saved = first.getByRole('button', { name: 'Saved', exact: true });
	await expect(saved).toHaveClass(/bg-secondary/);

	await first.locator('a').click({ position: { x: 40, y: 40 } });
	const detailSaved = page
		.locator('[data-save-detail-overlay][data-active="true"]')
		.getByRole('button', { name: 'Saved', exact: true });
	await expect(detailSaved).toHaveClass(/bg-secondary/);
});

test('Explore shows existing destinations and Saved even when Quick Save suggests another collection', async ({
	page
}) => {
	const resaves: { saveUri: string; collectionUri: string }[] = [];
	await mockApi(page, resaves);
	await page.route(`${APPVIEW}/xrpc/is.currents.feed.getFeed?**`, (route) =>
		route.fulfill({
			json: {
				feed: [
					saves[0],
					{ ...saves[1], viewer: { saves: [{ collectionUri: SPORTS_CARS, saveUri: 'saved-2' }] } },
					{ ...saves[2], viewer: { saves: [{ collectionUri: '', saveUri: 'saved-3' }] } }
				]
			}
		})
	);
	await page.goto('/explore/general');
	const first = card(page, 1);
	await first.hover();
	await first.getByRole('button', { name: 'Save', exact: true }).click();
	await expect.poll(() => resaves.at(-1)?.collectionUri).toBe(FLOWERS);

	const second = card(page, 2);
	await second.hover();
	await expect(second.getByRole('button', { name: 'Sports Cars', exact: true })).toBeVisible();
	await expect(second.getByRole('button', { name: 'Saved', exact: true })).toHaveAttribute(
		'aria-pressed',
		'true'
	);
	await second.locator('a').click({ position: { x: 40, y: 40 } });
	const detail = page.locator('[data-save-detail-overlay][data-active="true"]');
	await expect(detail.getByRole('button', { name: 'Sports Cars', exact: true })).toBeVisible();
	await expect(detail.getByRole('button', { name: 'Saved', exact: true })).toBeEnabled();
	await page.goBack();

	const third = card(page, 3);
	await third.hover();
	await expect(
		third.getByRole('button', { name: 'Profile (unsorted)', exact: true })
	).toBeVisible();
	await expect(third.getByRole('button', { name: 'Saved', exact: true })).toBeEnabled();
});

test('Quick Save recommends, follows successful choices, and resets after leaving Explore', async ({
	page
}) => {
	const resaves: { saveUri: string; collectionUri: string }[] = [];
	await page.addInitScript(
		(lastUsed) => localStorage.setItem('lastUsedCollectionUri', lastUsed),
		SPORTS_CARS
	);
	await mockApi(page, resaves);
	await page.goto('/explore/general');

	const first = card(page, 1);
	await expect(first).toBeVisible();
	await expect(first.getByRole('button', { name: 'Flowers', exact: true })).toHaveCount(0);
	await first.hover();
	await expect(first.getByRole('button', { name: 'Flowers', exact: true })).toBeVisible();

	// The suggested target and the persistent menu order are independent: the
	// button says Flowers while the previous Sports Cars choice remains first.
	await first.getByRole('button', { name: 'Flowers', exact: true }).click();
	const options = page.locator('[data-slot="popover-content"]:visible').getByRole('option');
	await expect(options.nth(1)).toContainText('Sports Cars');
	await page.keyboard.press('Escape');
	await expect(page.locator('[data-slot="popover-content"]:visible')).toHaveCount(0);

	await first.getByRole('button', { name: 'Save', exact: true }).click();
	await expect.poll(() => resaves.at(-1)?.collectionUri).toBe(FLOWERS);

	const second = card(page, 2);
	await second.hover();
	// Its own recommendation is Landscapes, but the successful Flowers save now wins.
	await expect(second.getByRole('button', { name: 'Flowers', exact: true })).toBeVisible();
	await second.getByRole('button', { name: 'Flowers', exact: true }).click();
	const secondMenu = page.locator('[data-slot="popover-content"]:visible');
	await secondMenu.getByRole('option', { name: /Cars Public.*section/ }).click();
	await secondMenu.getByRole('option', { name: 'Sports Cars Public', exact: true }).click();
	await expect.poll(() => resaves.at(-1)?.collectionUri).toBe(SPORTS_CARS);

	const third = card(page, 3);
	await third.hover();
	await expect(third.getByRole('button', { name: 'Sports Cars', exact: true })).toBeVisible();

	// Navigate through the real mode tabs so this is a client-side route
	// transition: leaving Explore must clear only the temporary destination.
	await page.getByRole('tab', { name: /Organize/ }).click();
	await expect(page).toHaveURL(/\/organize/);
	await page.getByRole('tab', { name: 'Explore', exact: true }).click();
	await expect(page).toHaveURL(/\/explore\/general/);

	const returnedThird = card(page, 3);
	await returnedThird.hover();
	await expect(
		returnedThird.getByRole('button', { name: 'Landscapes', exact: true })
	).toBeVisible();
});

test('Quick Save ignores an orphan section returned by a stale API response', async ({ page }) => {
	const resaves: { saveUri: string; collectionUri: string }[] = [];
	const orphan = collection('orphan');
	await page.addInitScript(
		(uri) => localStorage.setItem('lastUsedCollectionUri', uri),
		SPORTS_CARS
	);
	await mockApi(page, resaves);
	await page.route(`${APPVIEW}/xrpc/is.currents.feed.getActorCollections?**`, (route) =>
		route.fulfill({
			json: {
				collections: [
					...collections,
					{ uri: orphan, name: 'Hidden section', parentUri: collection('deleted') }
				]
			}
		})
	);
	await page.route(`${APPVIEW}/api/save-suggestions`, (route) =>
		route.fulfill({
			json: { suggestions: Object.fromEntries(saves.map((save) => [save.uri, orphan])) }
		})
	);
	await page.goto('/explore/general');
	const first = card(page, 1);
	await first.hover();
	await expect(first.getByRole('button', { name: 'Sports Cars', exact: true })).toBeVisible();
	await expect(page.getByText('Hidden section')).toHaveCount(0);
	await first.getByRole('button', { name: 'Save', exact: true }).click();
	await expect.poll(() => resaves.at(-1)?.collectionUri).toBe(SPORTS_CARS);
});

test('Explore hover controls hide after a pointer save and collection menu dismissal', async ({
	page
}) => {
	const resaves: { saveUri: string; collectionUri: string }[] = [];
	await mockApi(page, resaves);
	await page.goto('/explore/general');
	const first = card(page, 1);
	await first.hover();
	const save = first.getByRole('button', { name: 'Save', exact: true });
	const overlay = first.locator('[class*="bg-black/20"]');
	await save.click();
	await expect.poll(() => resaves.length).toBe(1);
	await page.mouse.move(1250, 750);
	await expect(overlay).toHaveCSS('opacity', '0');
	await expect(first.getByRole('button', { name: 'Saved', exact: true }).locator('..')).toHaveCSS(
		'pointer-events',
		'none'
	);

	await first.hover();
	await first.getByRole('button', { name: 'Flowers', exact: true }).click();
	await expect(page.locator('[data-slot="popover-content"]:visible')).toBeVisible();
	await page.mouse.move(1250, 750);
	await expect(overlay).toHaveCSS('opacity', '1');
	await page.mouse.click(1250, 750);
	await expect(page.locator('[data-slot="popover-content"]:visible')).toHaveCount(0);
	await expect(overlay).toHaveCSS('opacity', '0');
});

for (const signedIn of [true, false]) {
	test(`first and repeat hovers animate identically when signed ${signedIn ? 'in' : 'out'}`, async ({
		page
	}) => {
		await mockApi(page, [], signedIn);
		await page.emulateMedia({ reducedMotion: 'no-preference' });
		await page.addInitScript(() => {
			document.addEventListener('transitionrun', (event) => {
				if (!(event.target instanceof Element)) return;
				if (!event.target.matches('.desktop-save-overlay, .desktop-save-actions')) return;
				const root = document.documentElement;
				root.dataset.testTransitions = `${root.dataset.testTransitions ?? ''} ${event.propertyName}`;
			});
		});
		await page.goto('/explore/general');
		const first = card(page, 1);
		const overlay = first.locator('.desktop-save-overlay');
		const transitions = () =>
			page.evaluate(() =>
				(document.documentElement.dataset.testTransitions ?? '').trim().split(/\s+/).sort()
			);
		await expect(overlay).toHaveCount(0);
		await first.hover();
		await expect.poll(transitions).toEqual(['opacity', 'translate']);
		await expect(overlay).toHaveCSS('opacity', '1');

		await page.mouse.move(1250, 750);
		await expect(overlay).toHaveCSS('opacity', '0');
		await page.evaluate(() => {
			delete document.documentElement.dataset.testTransitions;
		});
		await first.hover();
		await expect.poll(transitions).toEqual(['opacity', 'translate']);
		await expect(overlay).toHaveCSS('opacity', '1');
	});
}

test('Explore hover controls remain available to keyboard users', async ({ page }) => {
	await mockApi(page, []);
	await page.goto('/explore/general');
	const first = card(page, 1);
	await first.locator('a').focus();
	await page.keyboard.press('Tab');
	const collectionButton = first.getByRole('button', { name: 'Flowers', exact: true });
	const overlay = first.locator('[class*="bg-black/20"]');
	await expect(collectionButton).toBeFocused();
	await expect(overlay).toHaveCSS('opacity', '1');
	await page.keyboard.press('Enter');
	await expect(page.locator('[data-slot="popover-content"]:visible')).toBeVisible();
	await page.keyboard.press('Escape');
	await expect(collectionButton).toBeFocused();
	await expect(overlay).toHaveCSS('opacity', '1');
});

for (const mode of ['feed', 'save']) {
	test(`${mode} selector opens at the top and restores the filtered root list on Back`, async ({
		page
	}) => {
		const resaves: { saveUri: string; collectionUri: string }[] = [];
		await mockApi(page, resaves);
		const roots = Array.from({ length: 30 }, (_, i) => ({
			...collections[0],
			uri: collection('root' + i),
			name: 'Group ' + i
		}));
		const sections = roots.map((root, i) => ({
			...root,
			name: 'Room ' + i,
			uri: collection('section' + i),
			parentUri: roots[22].uri
		}));
		await page.route(`${APPVIEW}/xrpc/is.currents.feed.getActorCollections?**`, (route) =>
			route.fulfill({ json: { collections: [...roots, ...sections] } })
		);
		await page.goto('/explore/general');
		if (mode === 'feed') {
			await page.getByRole('button', { name: 'Collection based' }).click();
		} else {
			const tile = card(page, 1);
			await tile.hover();
			await tile.getByRole('button', { name: 'Group 0', exact: true }).click();
		}
		const menu = page.locator('[data-slot=popover-content]:visible');
		const search = menu.getByRole('combobox');
		const list = menu.locator('[data-slot=command-list]').locator('..');
		const scroll = () => list.evaluate((el) => el.scrollTop);
		await expect
			.poll(async () => (await menu.boundingBox())!.height)
			.toBeCloseTo(mode === 'save' ? 320 : 560);
		const centers = await menu.evaluate((panel) => {
			const center = (node: Element) => {
				const { x, y, width, height } = node.getBoundingClientRect();
				const radius = Math.min(
					parseFloat(getComputedStyle(node).borderTopLeftRadius),
					width / 2,
					height / 2
				);
				return [x + radius, y + radius].map(Math.round);
			};
			const header = panel.querySelector('[data-slot=tabs-list], [data-slot=input-group]')!;
			const row = panel.querySelector('[role=option]')!;
			return {
				panel: center(panel),
				header: center(header),
				row: center(row),
				preview: center(row.firstElementChild!)
			};
		});
		const panelBox = (await menu.boundingBox())!;
		const listBox = (await list.boundingBox())!;
		expect(listBox.y + listBox.height).toBeCloseTo(panelBox.y + panelBox.height);
		expect(centers.header).toEqual(centers.panel);
		expect(centers.preview).toEqual(centers.row);
		if (mode === 'save') {
			await search.fill('P');
			await expect(
				menu.getByRole('option', { name: 'Group 0 Public', exact: true }).locator('strong')
			).toHaveText('p');
			const create = menu.getByRole('button', { name: 'Create new collection' });
			await expect(create).toHaveClass(/bg-primary/);
			const field = (await search.boundingBox())!;
			expect((await create.boundingBox())!.x).toBeGreaterThan(field.x + field.width);
		}
		await search.fill('Group');
		const group = menu.getByRole('option', { name: /Group 22.*sections/ });
		await group.scrollIntoViewIfNeeded();
		const position = await scroll();
		expect(position).toBeGreaterThan(0);
		await group.click();
		await expect(
			menu.getByText(mode === 'save' ? 'Whole collection · Public' : 'Whole collection', {
				exact: true
			})
		).toBeInViewport();
		await expect.poll(scroll).toBe(0);
		await list.evaluate((el) => (el.scrollTop = 500));
		await menu.getByRole('button', { name: 'All collections' }).click();
		await expect(search).toHaveValue('Group');
		await expect.poll(scroll).toBe(position);
		await search.fill('oom 23');
		const match = menu
			.getByRole('group', { name: 'Group 22' })
			.getByRole('option', { name: /Room 23/ });
		await expect(match.locator('strong')).toHaveText('oom 23');
		await search.press('Enter');
		if (mode === 'save') await expect.poll(() => resaves[0]?.collectionUri).toBe(sections[23].uri);
		else await expect(page).toHaveURL('/explore/collection/test.bsky.social/section23');
	});
}

test('For you attributes a real view, open and completed detail save to the original page rank', async ({
	page
}) => {
	await mockApi(page, []);
	const request = 'abcabcab-1234-4111-a111-abcdefabcdef';
	const events: { request: string; position: number; kind: string }[] = [];
	await page.route(`${APPVIEW}/xrpc/is.currents.feed.getFeed?**`, (route) => {
		expect(route.request().headers()['x-currents-measure']).toBe('1');
		return route.fulfill({
			headers: {
				'X-Currents-Request': request,
				'Access-Control-Expose-Headers': 'X-Currents-Request'
			},
			json: { feed: saves }
		});
	});
	await page.route(`${APPVIEW}/api/experiments/events`, (route) => {
		events.push(...route.request().postDataJSON());
		return route.fulfill({ status: 204 });
	});
	await page.goto('/explore/personal');
	const second = card(page, 2);
	await expect.poll(() => events).toContainEqual({ request, position: 2, kind: 'view' });
	await second.locator('a').click({ position: { x: 40, y: 40 } });
	await page
		.locator('[data-save-detail-overlay][data-active="true"]')
		.getByRole('button', { name: 'Save', exact: true })
		.click();
	await expect.poll(() => events).toContainEqual({ request, position: 2, kind: 'open' });
	await expect.poll(() => events).toContainEqual({ request, position: 2, kind: 'save' });
});
