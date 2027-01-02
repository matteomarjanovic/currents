import { test, expect, type Page } from '@playwright/test';

const me = { did: 'did:plc:saver', handle: 'saver.test' };
const uri = `at://${me.did}/is.currents.feed.save/one`;
const ref = { uri: 'at://did:plc:origin/app.bsky.feed.post/key', cid: 'saved-version' };
const source = 'https://mu.social/profile/did:plc:origin/post/key';
const path = '/profile/saver.test/save/one';
async function setup(
	page: Page,
	status = 'ok',
	originUrl = source,
	article = false,
	guest = false,
	ns = article ? 'site.standard.document' : 'app.bsky.feed.post'
) {
	const record = { ...ref, uri: `at://did:plc:origin/${ns}/key` };
	let preferred = '',
		reads = 0;
	const save = {
		uri,
		author: me,
		originUrl,
		originAtprotoRef: status === 'web' ? undefined : record,
		viewer: { saves: [{ saveUri: uri, collectionUri: '' }] },
		createdAt: '2026-01-01T00:00:00Z',
		content: {
			$type: 'is.currents.content.defs#imageView',
			blobCid: 'photo',
			imageUrl: 'http://localhost:5173/landing/sea-steps.webp',
			width: 360,
			height: 360,
			attribution: { credit: 'Studio Adriatico' }
		}
	};
	await page.route('https://api-dev.currents.is/**', (route) => {
		const req = route.request(),
			url = new URL(req.url());
		const respond = (json: unknown) => route.fulfill({ json });
		if (guest && url.pathname === '/api/me') return route.fulfill({ status: 401 });
		if (url.pathname === '/api/me' || url.pathname.endsWith('.getProfile')) return respond(me);
		if (url.pathname.endsWith('.getSaves')) return respond({ saves: [save] });
		if (url.pathname === '/api/preferences') {
			if (req.method() === 'PUT') preferred = req.postDataJSON().postLinkApp;
			return respond({ postLinkApp: preferred });
		}
		if (url.pathname === '/api/save-source') {
			reads++;
			expect(url.searchParams.get('uri')).toBe(uri);
			if (status === 'blocked') return route.fulfill({ status: 403 });
			return respond({
				...record,
				status,
				...(article
					? { handle: 'renderg.host', text: 'The Atmosphere needs a front door' }
					: status === 'ok'
						? {
								displayName: 'Elena Mori',
								handle: 'elena.example',
								text: 'The last swim of the season. By October we had the whole pier to ourselves.'
							}
						: {})
			});
		}
		return respond({ seen: [], collections: [], saves: [] });
	});
	return { reads: () => reads, preferred: () => preferred };
}
for (const width of [393, 1280]) {
	test('source card, app chooser and preference at ' + width, async ({ page }, testInfo) => {
		await page.setViewportSize({ width, height: 840 });
		const app = await setup(page);
		await page.goto(path);
		const card = page.locator('[data-save-source]');
		await expect(card).toContainText('Elena Mori');
		await expect(card).toContainText('Image source');
		await expect(card.getByRole('link')).toHaveCount(1);
		await expect(card.getByRole('button', { name: 'Image actions' })).toHaveCount(0);
		await expect(
			page.getByText(/(Add attribution|Edit attribution|Add content labels)/)
		).toHaveCount(0);
		const back = await page.getByRole('button', { name: 'Go back' }).first().boundingBox();
		const actions = await page.getByRole('button', { name: 'Image actions' }).boundingBox();
		expect(actions!.y).toBeCloseTo(back!.y, 0);
		expect(actions!.x).toBeGreaterThan(back!.x);
		await card.getByText('Elena Mori').click();
		expect(page.context().pages()).toHaveLength(1);
		await expect(card).toContainText('The last swim');
		await expect(card.getByRole('link', { name: 'Open in Mu' })).toHaveAttribute('href', source);
		await expect(page.getByText('Source:', { exact: true })).toHaveCount(0);
		await expect(
			page.getByText('Credit: Studio Adriatico').filter({ visible: true })
		).toBeVisible();
		await expect(page.locator('meta[name="at:canonical"]')).toHaveAttribute('content', uri);
		await expect(page.locator('meta[name="at:alternate"]')).toHaveAttribute('content', ref.uri);
		expect(app.reads()).toBe(1);
		await page.screenshot({ path: testInfo.outputPath('detail.png'), scale: 'css' });
		await card.getByRole('button', { name: 'Source options' }).click();
		const menu = page.getByRole('menu');
		await expect(menu.getByRole('menuitem').nth(0)).toHaveText('View in PDSls');
		await expect(menu.getByRole('menuitem').nth(1)).toHaveText('Copy AT URI');
		await expect(menu.getByRole('menuitem').nth(2)).toHaveText('Bluesky');
		await expect(menu.getByText('Preferred app')).toHaveCount(0);
		await expect(menu.getByText('Copy AT URI')).toBeVisible();
		await page.screenshot({ path: testInfo.outputPath('menu.png'), scale: 'css' });
		await page
			.context()
			.route('https://bsky.app/**', (route) => route.fulfill({ body: 'Mock client' }));
		const opening = page.context().waitForEvent('page');
		await menu.getByRole('menuitem', { name: 'Bluesky', exact: true }).click();
		const post = await opening;
		await expect(post).toHaveURL(source.replace('mu.social', 'bsky.app'));
		await post.close();
		await expect.poll(app.preferred).toBe('bsky.app');
		await expect(card.getByRole('link', { name: 'Open in Bluesky' })).toHaveAttribute(
			'href',
			source.replace('mu.social', 'bsky.app')
		);
		await page.reload();
		await expect(card.getByRole('link', { name: 'Open in Bluesky' })).toBeVisible();
	});
}
test('distinct website stays visible and changed records omit the new excerpt', async ({
	page
}) => {
	await setup(page, 'changed', 'https://photos.example/pier');
	await page.goto(path);
	const card = page.locator('[data-save-source]');
	await expect(card).toContainText('Edited since it was saved');
	await expect(card.getByRole('link')).toHaveCount(1);
	await card.getByRole('button', { name: 'Source options' }).click();
	await expect(page.getByRole('menuitem', { name: 'photos.example' })).toBeVisible();
});
test('a web-only save keeps its source without a lookup', async ({ page }) => {
	const app = await setup(page, 'web');
	await page.goto(path);
	await expect(page.getByText('Source:').last()).toBeVisible();
	await expect(page.locator('[data-save-source]')).toHaveCount(0);
	expect(app.reads()).toBe(0);
});
test('blocked sources suppress the card and keep image actions', async ({ page }) => {
	const app = await setup(page, 'blocked');
	await page.goto(path);
	await expect.poll(app.reads).toBe(1);
	await expect(page.locator('[data-save-source]')).toHaveCount(0);
	await expect(page.getByRole('button', { name: 'Image actions' }).first()).toBeVisible();
});

test('articles lead with a headline and byline, and only the button links out', async ({
	page
}, testInfo) => {
	await page.emulateMedia({ colorScheme: 'dark' });
	await setup(page, 'ok', 'https://wecanjustdothings.leaflet.pub/article', true);
	await page.goto(path);
	const card = page.getByRole('region', { name: 'Image source' });
	await expect(
		card.getByRole('heading', { name: 'The Atmosphere needs a front door' })
	).toBeVisible();
	const type = card.getByText('standard.site article', { exact: true });
	await expect(type).toBeVisible();
	await expect(type.locator('svg')).toBeVisible();
	await expect(card.getByText('By @renderg.host')).toBeVisible();
	const bounds = await card.boundingBox();
	const control = await card
		.getByRole('button', { name: 'Source options' })
		.locator('..')
		.boundingBox();
	expect(control!.width).toBeLessThan(bounds!.width * 0.7);
	expect(bounds!.x + bounds!.width - control!.x - control!.width).toBeCloseTo(16, 0);
	expect(bounds!.y + bounds!.height - control!.y - control!.height).toBeCloseTo(16, 0);
	await expect(card.getByRole('link', { name: 'Open in Leaflet' })).toHaveAttribute(
		'href',
		'https://wecanjustdothings.leaflet.pub/article'
	);
	await page.screenshot({ path: testInfo.outputPath('article.png'), scale: 'css' });
	await card.getByRole('button', { name: 'Source options' }).click();
	await expect(page.getByRole('menuitem')).toHaveCount(2);
	await expect(page.getByRole('menu').getByRole('separator')).toHaveCount(0);
});
for (const [label, logo, ns, web] of [
	['Bluesky post', 'bluesky', 'app.bsky.feed.post', source.replace('mu.social', 'bsky.app')],
	[
		'Grain photo',
		'grain',
		'social.grain.photo',
		'https://grain.social/profile/origin.test/gallery/example'
	]
]) {
	test(label + ' shows its source logo', async ({ page }, testInfo) => {
		await setup(page, 'ok', web, false, false, ns);
		await page.goto(path);
		const card = page.getByRole('region', { name: 'Image source' });
		const type = card.getByText(label, { exact: true });
		const icon = type.locator('svg');
		await expect(icon).toBeVisible();
		await expect(icon).toHaveCSS('width', logo === 'bluesky' ? '12px' : '13px');
		for (const colorScheme of ['dark', 'light'] as const) {
			await page.emulateMedia({ colorScheme });
			await expect(page.locator('html')).toHaveCSS('color-scheme', colorScheme);
			await expect(icon.locator('path')).toHaveCSS(
				'fill',
				await type.evaluate((el) => getComputedStyle(el).color)
			);
		}
		await card.screenshot({ path: testInfo.outputPath(logo + '.png'), scale: 'css' });
	});
}

test('guests remember a post app locally', async ({ page }) => {
	const app = await setup(page, 'ok', source, false, true);
	await page.goto(path);
	const card = page.locator('[data-save-source]');
	await expect(card).toContainText('Elena Mori');
	await card.getByRole('button', { name: 'Source options' }).click();
	await page
		.context()
		.route('https://witchsky.app/**', (route) => route.fulfill({ body: 'Mock client' }));
	const opening = page.context().waitForEvent('page');
	await page.getByRole('menuitem', { name: 'Witchsky' }).click();
	await (await opening).close();
	await page.reload();
	await expect(card.getByRole('link', { name: 'Open in Witchsky' })).toBeVisible();
	expect(app.preferred()).toBe('');
});
