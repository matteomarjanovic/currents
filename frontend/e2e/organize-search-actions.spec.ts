import { test, expect, type Page } from '@playwright/test';

const APPVIEW = 'https://api-dev.currents.is';
const me = { did: 'did:plc:test', handle: 'test.bsky.social', displayName: 'Tester' };
const collectionUri = (rkey: string) => `at://did:plc:test/is.currents.feed.collection/${rkey}`;
const saveUri = (rkey: string) => `at://did:plc:test/is.currents.feed.save/${rkey}`;
const INTERIORS = collectionUri('interiors');
const TRAVEL = collectionUri('travel');
const COLLECTIONS = [
	{ uri: INTERIORS, name: 'Interiors', saveCount: 1, createdAt: '2026-01-01T00:00:00Z' },
	{ uri: TRAVEL, name: 'Travel', saveCount: 1, createdAt: '2026-01-02T00:00:00Z' }
];

type Calls = { resave: string[]; deleted: string[] };

function result(memberships: { collectionUri: string; saveUri: string }[]) {
	return {
		uri: memberships[0].saveUri,
		author: me,
		createdAt: '2026-02-01T00:00:00Z',
		content: {
			$type: 'is.currents.content.defs#imageView',
			imageUrl: 'https://example.com/result.jpg',
			blobCid: 'cid-result',
			width: 400,
			height: 500
		},
		viewer: { saves: memberships }
	};
}

async function mockApi(
	page: Page,
	calls: Calls,
	memberships: { collectionUri: string; saveUri: string }[]
) {
	await page.route(`${APPVIEW}/**`, (route) => {
		const request = route.request();
		const url = request.url();
		const json = (body: unknown) =>
			route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(body) });
		if (url.endsWith('/resave') && request.method() === 'POST') {
			calls.resave.push(request.postData() ?? '');
			return json({ uri: saveUri('moved') });
		}
		if (url.includes('/api/save/') && request.method() === 'DELETE') {
			calls.deleted.push(url.split('/').pop() ?? '');
			return route.fulfill({ status: 204 });
		}
		if (url.includes('/api/me/role')) return json({ role: 'user' });
		if (url.includes('/api/me')) return json(me);
		if (url.includes('/api/supporter/status'))
			return json({ active: true, subscribed: true, colorTrialsLeft: 0 });
		if (url.includes('getActorCollections')) return json({ collections: COLLECTIONS });
		if (url.includes('getFavouriteCollections')) return json({ collections: [] });
		if (url.includes('features/seen')) return json({ seen: [] });
		if (url.includes('moderation/prefs')) return json({ adult: 'blur', aiGenerated: 'show' });
		if (url.includes('/api/preferences')) return json({ lastSaveRemovalAction: 'ask' });
		if (url.includes('searchLibrarySaves')) return json({ saves: [result(memberships)] });
		return json({ saves: [] });
	});
}

async function search(page: Page, collections: string[]) {
	await expect(page.getByRole('button', { name: 'Select' })).toBeVisible();
	await page.keyboard.press('Control+k');
	const dialog = page.getByRole('dialog', { name: 'Search your library' });
	await dialog.getByPlaceholder('Search your images…').fill('chair');
	for (const uri of collections) {
		const name = COLLECTIONS.find((collection) => collection.uri === uri)!.name;
		await dialog.getByText(name, { exact: true }).click();
	}
	await dialog.getByText('Search for “chair”').click();
	await expect(page.locator('[data-uri]').first()).toBeVisible();
}

test('search across collections asks which matching membership to remove', async ({ page }) => {
	const calls: Calls = { resave: [], deleted: [] };
	await mockApi(page, calls, [
		{ collectionUri: INTERIORS, saveUri: saveUri('interiors') },
		{ collectionUri: TRAVEL, saveUri: saveUri('travel') }
	]);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/organize');
	await search(page, [INTERIORS, TRAVEL]);

	await page.getByRole('button', { name: 'Select' }).click();
	await page.locator('[data-uri]').first().click();
	await expect(page.getByRole('button', { name: 'Move', exact: true })).toBeHidden();
	await expect(page.getByRole('button', { name: 'Remove from collection' })).toBeHidden();
	await page.getByRole('button', { name: 'Done' }).click();

	await page.locator('[data-uri]').first().click({ button: 'right' });
	await expect(page.getByRole('menuitem', { name: 'Move to collection' })).toBeHidden();
	await page.getByRole('menuitem', { name: 'Remove from…' }).hover();
	await page.getByRole('menuitem', { name: 'Interiors' }).click();

	await expect.poll(() => calls.deleted).toContain('interiors');
});

test('search in one owned collection offers direct remove and move', async ({ page }) => {
	const calls: Calls = { resave: [], deleted: [] };
	await mockApi(page, calls, [{ collectionUri: INTERIORS, saveUri: saveUri('interiors') }]);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/organize');
	await search(page, [INTERIORS]);

	await page.getByRole('button', { name: 'Select' }).click();
	await page.locator('[data-uri]').first().click();
	await expect(page.getByRole('button', { name: 'Move', exact: true })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Remove from collection' })).toBeVisible();
	await page.getByRole('button', { name: 'Done' }).click();

	await page.locator('[data-uri]').first().click({ button: 'right' });
	await expect(page.getByRole('menuitem', { name: 'Remove from Interiors' })).toBeVisible();
	await page.getByRole('menuitem', { name: 'Move to collection' }).hover();
	await page.getByRole('option', { name: 'Travel Public', exact: true }).click();

	await expect.poll(() => calls.resave.length).toBe(1);
	expect(JSON.parse(calls.resave[0])).toEqual({
		saveUri: saveUri('interiors'),
		collectionUri: TRAVEL
	});
	await expect.poll(() => calls.deleted).toContain('interiors');
});

for (const menu of ['context', 'options'] as const) {
	for (const action of ['Copy', 'Move'] as const) {
		test(`${menu} menu ${action} creates a collection and uses it as the destination`, async ({
			page
		}, testInfo) => {
			await page.emulateMedia({ colorScheme: menu === 'context' ? 'dark' : 'light' });
			const calls: Calls = { resave: [], deleted: [] };
			await mockApi(page, calls, [{ collectionUri: INTERIORS, saveUri: saveUri('interiors') }]);
			const extra = Array.from({ length: 20 }, (_, i) => ({
				...COLLECTIONS[0],
				uri: collectionUri('extra' + i),
				name: 'Extra ' + i
			}));
			await page.route('**/is.currents.feed.getActorCollections?*', (route) =>
				route.fulfill({ json: { collections: [...COLLECTIONS, ...extra] } })
			);
			await page.route(`${APPVIEW}/api/collection`, (route) =>
				route.fulfill({ json: { uri: collectionUri('new') } })
			);
			await page.setViewportSize({ width: 1280, height: 800 });
			await page.goto('/organize');
			await search(page, [INTERIORS]);
			if (menu === 'context') {
				await page.locator('[data-uri]').first().click({ button: 'right' });
			} else {
				await page.getByRole('button', { name: 'Options', exact: true }).first().click();
			}
			await page.getByRole('menuitem', { name: `${action} to collection`, exact: true }).hover();
			const submenu = page.locator(
				`[data-slot="${menu === 'context' ? 'context' : 'dropdown'}-menu-sub-content"]`
			);
			const header = submenu.locator('[data-slot=command-input-wrapper]').locator('..');
			const results = submenu.locator('[data-slot=command-list]').locator('..');
			await expect(header).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
			await expect(results).toHaveCSS('scrollbar-width', 'none');
			const top = await header.boundingBox();
			await results.evaluate((el) => {
				el.scrollTop = 100;
			});
			await expect.poll(() => results.evaluate((el) => el.scrollTop)).toBe(100);
			expect(await header.boundingBox()).toEqual(top);
			await submenu.screenshot({
				path: testInfo.outputPath('collection-filter.png'),
				scale: 'css'
			});
			await submenu.getByPlaceholder('Search collections…').fill('Travel');
			await expect(submenu.getByRole('option', { name: 'Travel Public' })).toBeVisible();
			await expect(submenu.getByText('Interiors', { exact: true })).toHaveCount(0);
			const create = page.getByRole('button', { name: /Create new collection/ });
			await create.click();
			const dialog = page.getByRole('dialog', { name: 'Create collection', exact: true });
			await expect(dialog).toBeVisible();
			await expect(page.getByRole('menu')).toHaveCount(0);
			await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('New collection');
			await dialog.getByRole('button', { name: 'Create', exact: true }).click();
			await expect.poll(() => calls.resave.length).toBe(1);
			expect(JSON.parse(calls.resave[0])).toEqual({
				saveUri: saveUri('interiors'),
				collectionUri: collectionUri('new')
			});
			if (action === 'Move') await expect.poll(() => calls.deleted).toContain('interiors');
			else expect(calls.deleted).toEqual([]);
			await expect(dialog).toBeHidden();
		});
	}
}

test('desktop bulk actions move into More as the panel narrows', async ({ page }) => {
	const calls: Calls = { resave: [], deleted: [] };
	await mockApi(page, calls, [{ collectionUri: INTERIORS, saveUri: saveUri('interiors') }]);
	await page.setViewportSize({ width: 1440, height: 800 });
	await page.goto('/organize');
	await search(page, [INTERIORS]);

	await page.getByRole('button', { name: 'Select' }).click();
	await page.locator('[data-uri]').first().click();
	const bar = page.locator('[data-bulk-action-bar]');
	const more = bar.getByRole('button', { name: 'More actions' });
	const cancel = bar.getByRole('button', { name: 'Cancel', exact: true });
	const labels = bar.getByRole('button', { name: 'Labels', exact: true });
	await expect(bar).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');
	await expect(labels).toBeVisible();
	await expect(more).toBeHidden();

	await page.setViewportSize({ width: 1024, height: 800 });
	await expect(more).toBeVisible();
	const intermediateButtonCount = await bar.getByRole('button').count();

	await page.setViewportSize({ width: 800, height: 800 });
	await expect(more).toBeInViewport();
	await expect(cancel).toBeInViewport();
	await expect(labels).toBeHidden();
	await expect.poll(() => bar.getByRole('button').count()).toBeLessThan(intermediateButtonCount);
	expect(await bar.evaluate((el) => el.scrollWidth)).toBe(
		await bar.evaluate((el) => el.clientWidth)
	);

	await more.focus();
	await page.keyboard.press('Enter');
	const overflow = page.getByRole('dialog', { name: 'More actions' });
	await overflow.getByRole('button', { name: 'Labels', exact: true }).click();
	const back = overflow.getByRole('button', { name: 'Back to more actions' });
	await expect(back).toBeFocused();
	await expect(overflow.getByRole('button', { name: 'Apply to 1' })).toBeDisabled();
	await back.click();
	await expect(overflow.getByRole('button', { name: 'Labels', exact: true })).toBeVisible();
	await page.keyboard.press('Escape');
	await expect(overflow).toBeHidden();

	await page.setViewportSize({ width: 1440, height: 800 });
	await expect(labels).toBeVisible();
	await expect(more).toBeHidden();
});

for (const width of [393, 1280]) {
	test(`library search opens from its button, refines a scoped query and switches to color at ${width}px`, async ({
		page
	}) => {
		await page.setViewportSize({ width, height: 800 });
		await mockApi(page, { resave: [], deleted: [] }, [
			{ collectionUri: TRAVEL, saveUri: saveUri('travel') }
		]);
		await page.goto('/organize');
		const trigger = page.getByRole('button', { name: 'Search your library' });
		const panel = page.getByRole('dialog', { name: 'Search your library' });
		await trigger.click();
		const input = panel.getByRole('combobox');
		await expect(input).toBeFocused();
		if (width >= 1024) {
			const button = (await page.locator('[data-desktop-actions]').boundingBox())!;
			await expect.poll(async () => (await panel.boundingBox())?.width).toBe(432);
			const box = (await panel.boundingBox())!;
			expect(Math.abs(box.x + box.width - button.x - button.width - 6)).toBeLessThan(1);
		}
		await panel.getByText('Travel', { exact: true }).click();
		await input.fill('blue vase');
		const request = page.waitForRequest((r) => r.url().includes('searchLibrarySaves'));
		await input.press('Enter');
		const params = new URL((await request).url()).searchParams;
		expect(params.getAll('collections')).toEqual([TRAVEL]);
		expect(params.get('q')).toBe('blue vase');
		await expect(panel).toBeHidden();
		await page.keyboard.press('Control+k');
		await expect(input).toHaveValue('blue vase');
		await expect(panel.getByRole('option', { name: /Travel/ })).toHaveAttribute(
			'aria-checked',
			'true'
		);
		await panel.getByRole('button', { name: 'Clear search' }).click();
		await expect(input).toBeFocused();
		await expect(input).toHaveValue('');
		await panel.getByRole('button', { name: 'Search by color' }).click();
		await panel.getByRole('button', { name: 'Pick #457b9d' }).click();
		await input.fill('vase');
		await input.press('Enter');
		await expect(page).toHaveURL(/color=457b9d/);
		await expect(panel).toBeHidden();
	});
}

for (const width of [393, 1280]) {
	test(`library collection filter browses and matches sections independently at ${width}px`, async ({
		page
	}) => {
		await page.setViewportSize({ width, height: 800 });
		await mockApi(page, { resave: [], deleted: [] }, [
			{ collectionUri: TRAVEL, saveUri: saveUri('travel') }
		]);
		const sections = ['Kyoto', 'Osaka'].map((name) => ({
			name,
			uri: collectionUri(name),
			parentUri: TRAVEL
		}));
		await page.route(`${APPVIEW}/xrpc/is.currents.feed.getActorCollections?**`, (r) =>
			r.fulfill({ json: { collections: [...COLLECTIONS, ...sections] } })
		);
		await page.route(`${APPVIEW}/xrpc/is.currents.graph.getFavouriteCollections?**`, (r) =>
			r.fulfill({ json: { collections: [{ name: 'Kyoto art', uri: collectionUri('favourite') }] } })
		);
		await page.goto('/organize');
		await page.getByRole('button', { name: 'Search your library' }).click();
		const panel = page.getByRole('dialog', { name: 'Search your library' });
		const input = panel.getByRole('combobox');
		const filter = panel.getByRole('searchbox', { name: 'Filter collections' });
		const option = (name: RegExp) => panel.getByRole('option', { name });
		await expect(input).toBeFocused();
		await input.fill('red chair');
		await expect(option(/Travel 2 sections/)).toBeVisible();
		await expect(option(/^Kyoto$/)).toHaveCount(0);
		await filter.fill('kYo');
		await expect(option(/^Kyoto$/).locator('strong')).toHaveText('Kyo');
		await expect(option(/Kyoto art/)).toBeVisible();
		await expect(option(/Osaka/)).toHaveCount(0);
		await option(/^Kyoto$/).click();
		await expect(option(/^Kyoto$/)).toHaveAttribute('aria-checked', 'true');
		await panel.getByRole('button', { name: /Travel/ }).click();
		await expect(filter).toHaveValue('');
		await expect(option(/^Kyoto$/)).toHaveAttribute('aria-checked', 'true');
		await expect(option(/Whole collection/)).toHaveAttribute('aria-checked', 'mixed');
		await option(/Whole collection/).click();
		await expect(option(/Whole collection/)).toHaveAttribute('aria-checked', 'true');
		await expect(option(/Osaka/)).toHaveAttribute('aria-checked', 'true');
		await panel.getByRole('button', { name: 'All collections' }).click();
		await expect(filter).toHaveValue('kYo');
		await filter.fill('[missing]');
		await expect(panel.getByText('No collections found.')).toBeVisible();
		await expect(input).toHaveValue('red chair');
		const request = page.waitForRequest((r) => r.url().includes('searchLibrarySaves'));
		await input.press('Enter');
		const params = new URL((await request).url()).searchParams;
		expect(params.getAll('collections').sort()).toEqual(
			[TRAVEL, ...sections.map((s) => s.uri)].sort()
		);
		expect(params.get('q')).toBe('red chair');
	});
}
