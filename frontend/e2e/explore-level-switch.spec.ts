import { test, expect, type Page } from '@playwright/test';

// Switching feed levels (Discover/For you/Collection based) reuses this route's
// component instance — only `page.params.level` changes — so a debounced
// $effect is what actually refetches. That effect also fires once on the
// component's first run, which used to trigger a redundant, unconditional
// reload ~300ms after every explore page load (see explore-long-press-save
// .spec.ts). Skipping that first run must not break the real case this
// effect exists for: an actual level switch still has to refetch.

const APPVIEW = 'https://api-dev.currents.is';
const me = { did: 'did:plc:test', handle: 'test.bsky.social', displayName: 'Tester' };
const collections = [
	{
		uri: 'at://did:plc:test/is.currents.feed.collection/c1',
		author: { did: me.did, handle: me.handle, displayName: me.displayName },
		name: 'Test Collection',
		previews: [],
		saveCount: 1,
		createdAt: '2026-01-01T00:00:00Z'
	}
];

function makeSave(i: number) {
	return {
		uri: `at://did:plc:test/is.currents.save/s${i}`,
		author: { did: me.did, handle: me.handle, displayName: me.displayName },
		content: {
			$type: 'is.currents.content.defs#imageView',
			blobCid: `bafy${i}`,
			imageUrl: `${APPVIEW}/img/${me.did}/bafy${i}?w=400&h=500`,
			width: 400,
			height: 500,
			alt: `general-tile-${i}`
		},
		originUrl: 'https://example.com/pin',
		createdAt: '2026-01-01T00:00:00Z',
		viewer: { saves: [] }
	};
}

function makePersonalSave(i: number) {
	const s = makeSave(i);
	s.content.alt = `personal-tile-${i}`;
	return s;
}

const favourite = {
	...collections[0],
	uri: 'at://did:plc:other/is.currents.feed.collection/favourite',
	author: { did: 'did:plc:other', handle: 'other.example', displayName: 'Other' },
	name: 'Favourite Collection'
};

const generalFeed = [makeSave(1)];
const personalFeed = [makePersonalSave(2)];

async function mockApi(page: Page, signedIn = true) {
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
		if (url.includes('/api/me')) return signedIn ? json(me) : route.fulfill({ status: 401 });
		if (url.includes('/api/feed/preferences')) {
			return json({ excludedCollections: [], defaultFeed: 'new-worlds' });
		}
		if (url.includes('getActorCollections')) return json({ collections });
		if (url.includes('getFavouriteCollections')) return json({ collections: [favourite] });
		if (url.includes('getFeed')) {
			const params = new URL(url).searchParams;
			const chosen = params.get('collection');
			const feed =
				chosen === favourite.uri
					? [makeSave(4)]
					: chosen === collections[0].uri
						? [makeSave(3)]
						: params.get('personalized') === '1'
							? personalFeed
							: generalFeed;
			return json({ feed, cursor: null });
		}
		if (url.includes('getSaves')) return json({ saves: [] });
		if (url.includes('getRelatedSaves')) return json({ saves: [] });
		if (url.includes('getImageCollections')) return json({ collections: [] });
		if (url.includes('features/seen')) return json({ seen: [] });
		if (url.includes('moderation/prefs')) return json({ adult: 'blur', aiGenerated: 'show' });
		return json({});
	});
}

test('switching to For you refetches and shows the personal feed', async ({ page }) => {
	await mockApi(page);
	await page.goto('/explore/general');
	await page.waitForSelector('a.block img', { timeout: 10_000 });
	await expect(page.locator('img[alt="general-tile-1"]')).toBeVisible();

	await page.getByRole('link', { name: 'For you', exact: true }).tap();

	await expect(page).toHaveURL(/\/explore\/personal/);
	await expect(page.locator('img[alt="personal-tile-2"]')).toBeVisible();
	await expect(page.locator('img[alt="general-tile-1"]')).toHaveCount(0);
});

for (const [slug, name] of [
	['personal', 'For you'],
	['general', 'Discover']
] as const) {
	test(`clicking the active ${name} link returns to the top and requests a fresh feed`, async ({
		page
	}) => {
		await mockApi(page, slug === 'personal');
		let firstPages = 0;
		await page.route(`${APPVIEW}/xrpc/is.currents.feed.getFeed?**`, (route) => {
			const params = new URL(route.request().url()).searchParams;
			expect(params.get('personalized')).toBe(slug === 'personal' ? '1' : '0');
			expect(params.has('cursor')).toBe(false);
			return route.fulfill({
				json: {
					feed:
						++firstPages === 1
							? Array.from({ length: 40 }, (_, i) => makeSave(i + 1))
							: [makeSave(99)]
				}
			});
		});
		await page.goto(`/explore/${slug}`);
		await expect(page.locator('img[alt="general-tile-1"]')).toBeVisible();
		await page.evaluate(() => scrollTo(0, 400));
		await expect.poll(() => page.evaluate(() => scrollY)).toBe(400);
		await page.getByRole('link', { name, exact: true }).click();
		await expect(page.locator('img[alt="general-tile-99"]')).toBeVisible();
		expect(await page.evaluate(() => scrollY)).toBe(0);
		expect(firstPages).toBe(2);
	});
}

test('choosing an owned or favourited collection opens its own feed', async ({ page }) => {
	await mockApi(page);
	await page.goto('/explore/general');
	const nav = page.getByRole('navigation', { name: 'Explore feeds' });
	await expect(nav.getByRole('link', { name: 'Discover' })).toHaveAttribute('aria-current', 'page');
	await expect(nav.getByRole('link', { name: 'Discover' })).toHaveCSS('font-weight', '550');
	const activeColor = await nav
		.getByRole('link', { name: 'Discover' })
		.evaluate((el) => getComputedStyle(el).color);
	await expect(nav.getByRole('link', { name: 'For you' })).not.toHaveCSS('color', activeColor);
	expect(await nav.evaluate((el) => getComputedStyle(el, '::before').backgroundImage)).toContain(
		'linear-gradient'
	);
	await expect(nav.getByRole('link', { name: 'Discover' })).toHaveCSS(
		'text-decoration-thickness',
		'2px'
	);
	const picker = nav.getByRole('button', { name: /^Collection based/ });
	const pickerLabel = picker.locator('span');
	await picker.click();
	const list = page.getByRole('dialog', { name: /a collection/ });
	const search = list.getByRole('combobox', { name: 'Search collections' });
	const mine = list.getByRole('tab', { name: 'My collections' });
	const favourites = list.getByRole('tab', { name: 'Favourites' });
	await expect(mine).toHaveAttribute('aria-selected', 'true');
	const firstOption = list.getByRole('option', { name: /^Test Collection/ });
	await expect(firstOption).toBeVisible();
	const spacing = await list.getByRole('tablist').evaluate((track) => {
		const root = track.closest('[data-slot=tabs]')!;
		const searchBox = root.querySelector('[data-slot=input-group]')!.getBoundingClientRect();
		const option = root.querySelector('[data-slot=command-item]')!.getBoundingClientRect();
		const bounds = track.getBoundingClientRect();
		const [first, second] = Array.from(track.querySelectorAll('[role=tab]'), (el) =>
			el.getBoundingClientRect()
		);
		const border = parseFloat(getComputedStyle(track).borderTopWidth);
		return {
			insets: [
				first.top - bounds.top - border,
				bounds.bottom - first.bottom - border,
				first.left - bounds.left - border,
				bounds.right - second.right - border,
				second.left - first.right
			].map(Math.round),
			gaps: [searchBox.top - bounds.bottom, option.top - searchBox.bottom].map(Math.round)
		};
	});
	expect(spacing.insets).toEqual([4, 4, 4, 4, 4]);
	expect(spacing.gaps).toEqual([8, 8]);
	const footer = await list.evaluate((drawer) => {
		const sheet = getComputedStyle(drawer, '::before');
		const button = drawer
			.querySelector('[data-slot=drawer-footer] button')!
			.getBoundingClientRect();
		const box = drawer.getBoundingClientRect();
		return {
			inset: parseFloat(sheet.borderBottomRightRadius) - button.height / 2,
			right: Math.round(box.right - parseFloat(sheet.right) - button.right),
			bottom: Math.round(box.bottom - parseFloat(sheet.bottom) - button.bottom)
		};
	});
	expect(footer.right).toBe(footer.inset);
	expect(footer.bottom).toBe(footer.inset);
	await expect(list.getByText(/^(Public|Private)\b/)).toHaveCount(0);
	await expect(
		list.getByRole('button', { name: /Create new collection|Save without a collection/ })
	).toHaveCount(0);
	await search.fill('nothing matches this');
	await expect(list.getByText('No collections found.')).toBeVisible();
	await search.fill('TEST COLL');
	await expect(list.getByRole('option', { name: /^Test Collection/ })).toBeVisible();
	const tabFill = await mine.evaluate((el) => getComputedStyle(el).backgroundColor);
	await expect(list.getByRole('option', { name: /^Test Collection/ })).not.toHaveCSS(
		'background-color',
		tabFill
	);
	await expect(favourites).not.toHaveCSS('background-color', tabFill);
	await expect(list.getByRole('option', { name: /^Favourite Collection/ })).toBeHidden();
	await search.press('Enter');
	await expect(page.locator('img[alt="general-tile-3"]')).toBeVisible();
	await expect(nav.getByRole('link', { name: 'Discover' })).not.toHaveAttribute('aria-current');
	await expect(picker).toHaveAttribute('aria-current', 'page');
	await expect(pickerLabel).toHaveCSS('text-decoration-line', 'underline');
	await expect(pickerLabel).toHaveCSS('text-decoration-thickness', '2px');
	await picker.click();
	await expect(search).toHaveValue('');
	await favourites.click();
	await expect(favourites).toHaveAttribute('aria-selected', 'true');
	await search.fill('favourite');
	await expect(list.getByRole('option', { name: /^Test Collection/ })).toBeHidden();
	await list.getByRole('option', { name: /^Favourite Collection/ }).click();
	await expect(page.locator('img[alt="general-tile-4"]')).toBeVisible();
	await expect(page).toHaveURL('/explore/collection/other.example/favourite');
	await expect(page.locator('img[alt="general-tile-3"]')).toHaveCount(0);
	expect(await page.evaluate(() => localStorage.getItem('lastUsedCollectionUri'))).toBeNull();
	await picker.click();
	await expect(favourites).toHaveAttribute('aria-selected', 'true');
	await expect(search).toHaveValue('');
});

test('the feed picker scrolls to the edge and keeps padding after the last result', async ({
	page
}) => {
	await mockApi(page);
	await page.route(`${APPVIEW}/xrpc/is.currents.feed.getActorCollections?**`, (route) =>
		route.fulfill({
			json: {
				collections: Array.from({ length: 30 }, (_, i) => ({
					...collections[0],
					uri: `${collections[0].uri}-${i}`,
					name: `Collection ${i + 1}`
				}))
			}
		})
	);
	await page.setViewportSize({ width: 1440, height: 800 });
	await page.goto('/explore/general');
	await page.getByRole('button', { name: 'Collection based', exact: true }).click();
	const picker = page.getByRole('dialog', { name: 'Choose a collection' });
	await expect(picker.getByRole('option', { name: 'Collection 30', exact: true })).toBeAttached();
	await expect.poll(() => picker.evaluate((el) => el.getAnimations().length)).toBe(0);
	const geometry = await picker.evaluate((el) => {
		const list = el.querySelector('[data-slot=command-list]')!.parentElement!;
		const tablist = el.querySelector('[role=tablist]')!;
		const box = el.getBoundingClientRect();
		list.scrollTop = list.scrollHeight;
		return {
			topPadding: Math.round(tablist.getBoundingClientRect().top - box.top),
			bottomGap: Math.round(Math.abs(box.bottom - list.getBoundingClientRect().bottom)),
			bottomPadding: Math.round(
				box.bottom -
					Array.from(list.querySelectorAll('[role=option]')).at(-1)!.getBoundingClientRect().bottom
			),
			onlyResultsScroll: list.scrollTop > 0 && el.scrollHeight === el.clientHeight
		};
	});
	expect(geometry).toEqual({
		topPadding: 6,
		bottomGap: 0,
		bottomPadding: 6,
		onlyResultsScroll: true
	});
	await expect(picker.getByRole('option', { name: 'Collection 30', exact: true })).toBeInViewport();
});

test('the sticky feed header blocks clicks on the portion of a tile behind it', async ({
	page
}) => {
	await mockApi(page);
	await page.route(`${APPVIEW}/xrpc/is.currents.feed.getFeed?**`, (route) =>
		route.fulfill({ json: { feed: Array.from({ length: 40 }, (_, i) => makeSave(i + 1)) } })
	);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/explore/general');
	const tile = page.locator('main a.block').first();
	await expect(tile).toBeVisible();
	const box = (await tile.boundingBox())!;
	await page.evaluate((y) => window.scrollTo(0, y), box.y + 50);

	const header = page
		.getByRole('banner')
		.filter({ has: page.getByRole('navigation', { name: 'Explore feeds' }) });
	const bounds = (await header.boundingBox())!;
	const scrollPosition = await page.evaluate(() => scrollY);
	await header.getByRole('button', { name: 'Collection based' }).click();
	const picker = page.getByRole('dialog', { name: 'Choose a collection' });
	await expect(picker.getByRole('option', { name: /^Test Collection/ })).toBeVisible();
	expect(await page.evaluate(() => scrollY)).toBe(scrollPosition);
	await page.keyboard.press('Escape');
	await expect(picker).toBeHidden();
	expect(await page.evaluate(() => scrollY)).toBe(scrollPosition);
	const x = box.x + 20;
	const y = bounds.y + bounds.height - 3;
	const hitTargets = await page.evaluate(
		({ x, y }) => {
			const layers = document.elementsFromPoint(x, y);
			return [!!layers[0]?.closest('header'), layers.some((el) => !!el.closest('main a.block'))];
		},
		{ x, y }
	);
	expect(hitTargets).toEqual([true, true]);
	await page.mouse.click(x, y);
	await expect(page.locator('[data-save-detail-overlay]')).toHaveCount(0);
	await page.mouse.click(x, y + 40);
	await expect(page.locator('[data-save-detail-overlay]')).toHaveCount(1);
});

test('the Explore entry route maps the retired New worlds default to For you', async ({ page }) => {
	await mockApi(page);
	await page.goto('/explore');

	await expect(page).toHaveURL(/\/explore\/personal/);
});

test('an expired feed cursor offers a fresh first page', async ({ page }) => {
	await mockApi(page);
	let firstPages = 0;
	await page.route(`${APPVIEW}/xrpc/is.currents.feed.getFeed**`, (route) => {
		if (new URL(route.request().url()).searchParams.has('cursor')) {
			return route.fulfill({
				status: 400,
				contentType: 'application/json',
				body: JSON.stringify({ error: 'ExpiredCursor' })
			});
		}
		firstPages++;
		return route.fulfill({
			status: 200,
			contentType: 'application/json',
			body: JSON.stringify({
				feed: [makeSave(firstPages === 1 ? 1 : 2)],
				cursor: firstPages === 1 ? 'expired' : null
			})
		});
	});
	await page.goto('/explore/general');
	await expect(page.getByRole('alert')).toContainText('The feed has refreshed');
	await expect(page.locator('img[alt="general-tile-1"]')).toBeVisible();
	await page.getByRole('button', { name: 'Refresh feed', exact: true }).click();
	await expect(page.locator('img[alt="general-tile-2"]')).toBeVisible();
	await expect(page.locator('img[alt="general-tile-1"]')).toHaveCount(0);
	await expect(page.getByRole('alert')).toHaveCount(0);
	expect(firstPages).toBe(2);
});

test('a failed feed request can be refreshed', async ({ page }) => {
	await mockApi(page);
	let fail = true;
	await page.route(`${APPVIEW}/xrpc/is.currents.feed.getFeed**`, (route) => {
		if (fail) return route.fulfill({ status: 502, body: 'upstream unavailable' });
		return route.fulfill({
			status: 200,
			contentType: 'application/json',
			body: JSON.stringify({ feed: generalFeed })
		});
	});
	await page.goto('/explore/general');
	await expect(page.getByRole('alert')).toContainText('Couldn’t load the feed');
	fail = false;
	await page.getByRole('button', { name: 'Refresh feed', exact: true }).click();
	await expect(page.locator('img[alt="general-tile-1"]')).toBeVisible();
});

for (const width of [393, 1280]) {
	test(`collection feed browses by parent and finds sections directly at ${width}px`, async ({
		page
	}) => {
		await mockApi(page);
		const root = collections[0];
		const section = {
			...root,
			name: 'Kyoto',
			saveCount: 12,
			uri: root.uri + '-kyoto',
			parentUri: root.uri
		};
		const sibling = { ...section, name: 'Osaka', uri: root.uri + '-osaka' };
		await page.addInitScript(
			(uri) => localStorage.setItem('lastUsedCollectionUri', uri),
			section.uri
		);
		await page.route(`${APPVIEW}/xrpc/is.currents.feed.getActorCollections?**`, (route) =>
			route.fulfill({ json: { collections: [section, sibling, root] } })
		);
		await page.setViewportSize({ width, height: 800 });
		await page.goto('/explore/general');
		const trigger = page.getByRole('button', { name: /^Collection based/ });
		await trigger.click();
		const list = page
			.getByRole('dialog')
			.filter({ has: page.getByRole('tab', { name: 'My collections' }) });
		const option = (name: RegExp) => list.getByRole('option', { name });
		const search = list.getByRole('combobox');
		await expect(search).toBeFocused();
		await page.keyboard.type('Test');
		await expect(search).toHaveValue('Test');
		await expect(option(/Kyoto/)).toHaveCount(0);
		await option(/Test Collection.*2 sections/).click();
		const rowHeight = await option(/Kyoto/).evaluate((row) => row.clientHeight);
		const back = list.getByRole('button', { name: 'All collections' });
		const heading = list.getByText('Sections', { exact: true });
		await expect(heading).toHaveCSS('text-transform', 'uppercase');
		await expect(back.locator('..')).toHaveCSS('opacity', '1');
		const backBox = (await back.boundingBox())!;
		const searchBox = (await search.boundingBox())!;
		expect(backBox.x + backBox.width).toBeLessThan(searchBox.x);
		expect(Math.abs(backBox.y - searchBox.y)).toBeLessThan(8);
		await back.click();
		await expect(option(/Kyoto/)).toHaveCount(0);
		await expect
			.poll(async () => (await search.boundingBox())!.width)
			.toBeGreaterThan(searchBox.width + 35);
		await search.fill('est');
		await expect(option(/Test Collection/).locator('strong')).toHaveText('est');
		await search.fill('kYo');
		const group = list.getByRole('group', { name: root.name });
		const result = group.getByRole('option', { name: 'Kyoto', exact: true });
		await expect(result.locator('strong')).toHaveText('Kyo');
		await expect(result.getByText('12 saves')).toHaveCount(0);
		expect(await result.evaluate((row) => row.clientHeight)).toBe(rowHeight);
		await expect(option(/Osaka/)).toHaveCount(0);
		await list.getByRole('button', { name: /Test Collection/ }).click();
		await expect(search).toHaveValue('');
		await expect(option(/Osaka/)).toBeVisible();
		await back.click();
		await search.fill('kYo');
		await search.press('Enter');
		await expect(trigger).toHaveAccessibleName('Collection based: Kyoto');
		await expect(page).toHaveURL('/explore/collection/test.bsky.social/c1-kyoto');
		await trigger.click();
		await expect(search).toBeFocused();
		await option(/Test Collection/).click();
		await expect(option(/Kyoto/)).toHaveAttribute('data-checked', 'true');
		await option(/Whole collection/).click();
		await expect(trigger).toHaveAccessibleName('Collection based: Test Collection');
		await expect(page).toHaveURL('/explore/collection/test.bsky.social/c1');
		expect(await page.evaluate(() => localStorage.getItem('lastUsedCollectionUri'))).toBe(
			section.uri
		);
	});
}

test('favourites group sections and only offer whole collections that were favourited', async ({
	page
}) => {
	await mockApi(page);
	const root = { ...favourite, name: 'Art' };
	const section = { ...root, name: 'Ink', uri: root.uri + '-ink', parentUri: root.uri };
	const other = { ...root, name: 'Travel', uri: root.uri + '-travel' };
	const city = { ...other, name: 'Kyoto', uri: other.uri + '-kyoto', parentUri: other.uri };
	await page.route(`${APPVIEW}/xrpc/is.currents.graph.getFavouriteCollections?**`, (route) =>
		route.fulfill({ json: { collections: [root, city], hierarchy: [section, other] } })
	);
	await page.goto('/explore/general');
	await page.getByRole('button', { name: 'Collection based' }).click();
	await page.getByRole('tab', { name: 'Favourites' }).click();
	const option = (name: RegExp) => page.getByRole('option', { name });
	await expect(option(/Kyoto|Ink/)).toHaveCount(0);
	await option(/Travel/).click();
	await expect(option(/Whole collection/)).toHaveCount(0);
	await expect(option(/Kyoto/)).toBeVisible();
	await page.getByRole('button', { name: 'All collections' }).click();
	await option(/Art/).click();
	await expect(option(/Whole collection/)).toBeVisible();
	await option(/Ink/).click();
	await expect(page.getByRole('button', { name: 'Collection based: Ink' })).toBeVisible();
});

test('legacy collection URLs become short paths and restore the same feed after reload', async ({
	page
}) => {
	await mockApi(page);
	await page.goto('/explore/collection?collection=' + encodeURIComponent(collections[0].uri));
	await expect(page).toHaveURL('/explore/collection/test.bsky.social/c1');
	await expect(page.locator('img[alt="general-tile-3"]')).toBeVisible();
	await page.reload();
	await expect(page.locator('img[alt="general-tile-3"]')).toBeVisible();
	await page.goto('/explore/collection/did:plc:other/favourite');
	await expect(page).toHaveURL('/explore/collection/other.example/favourite');
	await page.reload();
	await expect(page.locator('img[alt="general-tile-4"]')).toBeVisible();
	await page.goBack();
	await expect(page).toHaveURL('/explore/collection/test.bsky.social/c1');
	await expect(page.locator('img[alt="general-tile-3"]')).toBeVisible();
});

test('a failed favourites lookup cannot leave a handle link loading forever', async ({ page }) => {
	await mockApi(page);
	await page.route(`${APPVIEW}/xrpc/is.currents.graph.getFavouriteCollections?**`, (r) =>
		r.fulfill({ status: 503 })
	);
	await page.goto('/explore/collection/other.example/favourite');
	await expect(page).toHaveURL('/explore/general');
	await expect(page.locator('img[alt="general-tile-1"]')).toBeVisible();
});
