import { expect, test, type Page } from '@playwright/test';

const api = 'https://api-dev.currents.is';
const user = { did: 'did:plc:sample', handle: 'studio.example', displayName: 'Studio' };
const actor = {
	did: 'did:plc:olive',
	handle: 'olive.example',
	displayName: 'Olive Green',
	avatar: 'http://localhost:5173/landing/profile-flower.webp'
};
const collection = {
	uri: 'at://did:plc:olive/is.currents.feed.collection/one',
	author: actor,
	name: 'Olive interiors',
	saveCount: 18,
	previews: [{ url: 'http://localhost:5173/landing/feed-interior.webp' }]
};

async function setup(
	page: Page,
	recent = ['Olive grove', 'Quiet interiors', 'Ceramic glazes', 'Japanese typography']
) {
	let entries: { q: string; color?: string }[] = recent.map((q) => ({ q }));
	const writes: string[] = [];
	const requests: string[] = [];
	await page.route(api + '/**', async (route) => {
		const req = route.request();
		const { pathname, searchParams } = new URL(req.url());
		const json = (value: unknown) => route.fulfill({ json: value });
		if (pathname === '/api/me') return json(user);
		if (pathname === '/api/supporter/status') return json({ active: true, subscribed: true });
		if (pathname.includes('recent-searches')) {
			if (req.method() === 'GET') return json({ entries });
			if (req.method() === 'DELETE') entries = [];
			else {
				const { q, color } = req.postDataJSON();
				if (pathname.endsWith('/remove'))
					entries = entries.filter((item) => item.q !== q || item.color !== color);
				else {
					writes.push(q);
					entries.unshift({ q, color });
				}
			}
			return route.fulfill({ status: 204 });
		}
		if (pathname.includes('searchActors') || pathname.includes('searchCollections')) {
			const q = searchParams.get('q')!;
			requests.push(q);
			const fullPage = page.url().includes('/search/');
			expect(searchParams.get('limit')).toBe(fullPage ? '50' : '3');
			expect(searchParams.get('autocomplete')).toBe(
				!fullPage && pathname.endsWith('searchCollections') ? 'true' : null
			);
			if (q === 'slow') await new Promise((resolve) => setTimeout(resolve, 900));
			return json(
				q === 'olive'
					? { actors: [actor], collections: [collection] }
					: { actors: [], collections: [] }
			);
		}
		if (pathname.endsWith('getProfile')) return json(actor);
		if (pathname.endsWith('getCollectionSaves')) return json({ collection, saves: [] });
		if (pathname.includes('features/seen')) return json({ seen: ['color-search'] });
		return json({ collections: [], feed: [], saves: [] });
	});
	await page.goto('/explore/general');
	const trigger = page.getByRole('button', { name: 'Search', exact: true });
	await trigger.click();
	const panel = page.getByRole('dialog', { name: 'Search', exact: true });
	const input = panel.getByRole('combobox');
	await expect(input).toBeFocused();
	return { panel, input, writes, requests };
}

test.use({ viewport: { width: 1280, height: 800 }, isMobile: false, hasTouch: false });
test('opens over the actions, manages account history and reuses a submitted query', async ({
	page
}, info) => {
	const { panel, input, writes } = await setup(page);
	await expect(panel.getByText('Quiet interiors')).toBeVisible();
	await expect(panel.getByText('Esc', { exact: true })).toHaveCount(0);
	const [start, wide, overlap, full] = await panel.evaluate((el) => {
		const animations = el.getAnimations({ subtree: true });
		return [0, 150, 210, 420].map((time) => {
			for (const animation of animations) {
				animation.pause();
				animation.currentTime = time;
			}
			const { width, height } = el.getBoundingClientRect();
			return { width, height };
		});
	});
	expect(wide.width).toBeGreaterThan(start.width + 200);
	expect(wide.height).toBeLessThan(55);
	expect(overlap.width).toBeLessThan(full.width);
	expect(overlap.height).toBeGreaterThan(wide.height);
	expect(overlap.height).toBeLessThan(full.height);
	expect(full.height).toBeGreaterThan(wide.height + 100);
	await panel.evaluate((el) => el.getAnimations({ subtree: true }).forEach((a) => a.finish()));
	const box = (await panel.boundingBox())!;
	expect(box.y).toBeLessThan(20);
	expect(box.x + box.width).toBeGreaterThan(1260);
	await panel.screenshot({ path: info.outputPath('recent.png') });
	await panel.getByRole('button', { name: 'Remove Quiet interiors' }).click();
	await expect(panel.getByText('Quiet interiors')).toHaveCount(0);
	await input.fill('Olive');
	await expect(panel.getByText('Ceramic glazes')).toHaveCount(0);
	await panel.getByText('Olive grove').click();
	await expect(page).toHaveURL(/search\/saves\/Olive%20grove/);
	await expect.poll(() => writes).toEqual(['Olive grove']);
});
test('suggests current profiles and collections without writing drafts', async ({ page }, info) => {
	const { panel, input, writes, requests } = await setup(page);
	await input.fill('slow');
	await expect.poll(() => requests.length).toBe(2);
	await input.fill('olive');
	await expect(panel.getByText('Olive Green')).toBeVisible();
	await expect(panel.getByText('Olive interiors')).toBeVisible();
	await page.waitForTimeout(700);
	await panel.screenshot({ path: info.outputPath('results.png') });
	await panel.getByText('Olive interiors').click();
	await expect(page).toHaveURL(/profile\/olive.example\/collection\/one/);
	expect(writes).toEqual([]);
});
test('can clear history and open a suggested profile', async ({ page }) => {
	const { panel, input, writes } = await setup(page);
	await panel.getByRole('button', { name: 'Clear all' }).click();
	await expect(panel.getByText('No recent searches')).toBeVisible();
	await input.fill('olive');
	await panel.getByText('Olive Green').click();
	await expect(page).toHaveURL(/profile\/olive.example$/);
	expect(writes).toEqual([]);
});
test('keyboard search defaults to images even with matching history', async ({ page }) => {
	const { panel, input, writes } = await setup(page);
	await input.fill('olive');
	await expect(panel.getByText('Olive Green')).toBeVisible();
	await input.press('Enter');
	await expect(page).toHaveURL(/search\/saves\/olive$/);
	await expect.poll(() => writes).toEqual(['olive']);
});

test('Escape and the keyboard shortcut preserve focus and reopen without a draft', async ({
	page
}) => {
	const { panel, input, writes } = await setup(page);
	await input.fill('draft');
	await input.press('Escape');
	await expect(panel).toBeHidden();
	await page.keyboard.press('Control+k');
	await expect(input).toBeFocused();
	await expect(input).toHaveValue('');
	await panel.getByRole('button', { name: 'Clear all' }).press('Enter');
	await expect(panel.getByText('No recent searches')).toBeVisible();
	expect(writes).toEqual([]);
});
test('reduced motion opens immediately and can still search all profiles', async ({ page }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	const { panel, input } = await setup(page);
	await expect(panel).toHaveCSS('animation-name', 'none');
	await input.fill('olive');
	await expect(panel.getByText('Olive Green')).toBeVisible();
	await panel.getByRole('heading', { name: 'Profiles' }).click();
	await expect(panel).toBeVisible();
	await panel.getByRole('button', { name: 'See all profiles' }).click();
	await expect(page).toHaveURL(/search\/users\/olive$/);
});

test('profiles appear without waiting for a slow collection lookup', async ({ page }) => {
	const { panel, input } = await setup(page);
	let release!: () => void;
	const delayed = new Promise<void>((resolve) => {
		release = resolve;
	});
	await page.route(api + '/xrpc/is.currents.feed.searchCollections?**', async (route) => {
		await delayed;
		await route.fulfill({ json: { collections: [collection] } });
	});
	await input.fill('olive');
	try {
		await expect(panel.getByText('Olive Green')).toBeVisible();
		await expect(panel.getByText('Olive interiors')).toHaveCount(0);
		await expect(panel.getByRole('status', { name: 'Searching profiles' })).toHaveCount(0);
		await expect(
			panel
				.getByRole('heading', { name: /Collections/ })
				.getByRole('status', { name: 'Searching collections' })
		).toBeVisible();
		await expect(
			panel.getByRole('option', { name: /Search images/ }).locator('svg.lucide-corner-down-left')
		).toBeVisible();
	} finally {
		release();
	}
	await expect(panel.getByText('Olive interiors')).toBeVisible();
});

test('only the See all link opens the full collection search', async ({ page }) => {
	const { panel, input } = await setup(page);
	await input.fill('olive');
	await expect(panel.getByText('Olive interiors')).toBeVisible();
	await panel.getByRole('heading', { name: 'Collections' }).click();
	await expect(panel).toBeVisible();
	await panel.getByRole('button', { name: 'See all collections' }).press('Enter');
	await expect(page).toHaveURL(/search\/collections\/olive$/);
});

test('color pigments move on hover, return on leave and respect reduced motion', async ({
	page
}) => {
	const { panel } = await setup(page);
	const toggle = panel.getByRole('button', { name: 'Search by color' });
	const pigment = toggle.locator('.pigment');
	const transform = () => pigment.evaluate((el) => getComputedStyle(el, '::after').transform);
	await toggle.hover();
	await expect.poll(transform).not.toBe('none');
	await page.mouse.move(0, 0);
	await expect.poll(transform).toBe('none');
	await page.emulateMedia({ reducedMotion: 'reduce' });
	await toggle.hover();
	expect(await transform()).toBe('none');
});

test('recent searches scroll flush with the bottom edge and keep the final inset', async ({
	page
}) => {
	await page.emulateMedia({ reducedMotion: 'reduce' });
	const { panel } = await setup(
		page,
		Array.from({ length: 20 }, (_, i) => 'Search ' + i)
	);
	await expect(panel.getByText('Search 19')).toBeAttached();
	for (const width of [1280, 393]) {
		await page.setViewportSize({ width, height: 800 });
		const geometry = await panel.evaluate((el) => {
			const list = el.querySelector<HTMLElement>('[data-slot=command-list]')!;
			const bottom = el.getBoundingClientRect().bottom;
			list.scrollTop = 100;
			const gap = bottom - list.getBoundingClientRect().bottom;
			list.scrollTop = list.scrollHeight;
			const last = Array.from(list.querySelectorAll('[role=option]')).at(-1)!;
			return {
				gap,
				scrolls: list.scrollTop > 100,
				inset: bottom - last.getBoundingClientRect().bottom
			};
		});
		expect(geometry).toEqual({ gap: 0, scrolls: true, inset: 6 });
	}
});

for (const q of ['', 'sunset & sand']) {
	test(`color history restores ${q || 'a color alone'}`, async ({ page }) => {
		const { panel, input } = await setup(page, []);
		await panel.getByRole('button', { name: 'Search by color' }).click();
		await panel.getByRole('button', { name: 'Pick #457b9d' }).click();
		await input.fill(q);
		await input.press('Enter');
		const target = '/search/color/457b9d' + (q ? '?q=' + encodeURIComponent(q) : '');
		await expect(page).toHaveURL(target);
		await page.goto('/explore/general');
		await page.getByRole('button', { name: 'Search', exact: true }).click();
		const item = panel.getByRole('option', {
			name: [q, '#457B9D'].filter(Boolean).join(' '),
			exact: true
		});
		await expect(item).toHaveText(q || '#457B9D');
		await expect(item.getByTitle('#457B9D')).toHaveCSS('background-color', 'rgb(69, 123, 157)');
		await item.click();
		await expect(page).toHaveURL(target);
	});
}

test('the results pill keeps the query across types and Back, outside expanded search', async ({
	page
}) => {
	const { input, writes, panel } = await setup(page);
	await input.fill('olive');
	await input.press('Enter');
	const picker = page.getByRole('button', { name: /Search type:/ });
	await expect(picker).toHaveText('Images');
	await picker.click();
	await page.getByRole('menuitem', { name: 'Profiles' }).click();
	await expect(page).toHaveURL('/search/users/olive');
	await expect(page.getByText('Olive Green', { exact: true })).toBeVisible();
	await picker.click();
	await page.getByRole('menuitem', { name: 'Collections' }).click();
	await expect(page).toHaveURL('/search/collections/olive');
	await expect(page.getByText('Olive interiors', { exact: true })).toBeVisible();
	await page.goBack();
	await expect(picker).toHaveText('Profiles');
	await picker.click();
	await page.getByRole('menuitem', { name: 'Images' }).click();
	await expect(page).toHaveURL('/search/saves/olive');
	await page.getByRole('button', { name: 'Search', exact: true }).click();
	await expect(input).toHaveValue('olive');
	await expect(panel.getByRole('button', { name: /Search type:/ })).toHaveCount(0);
	expect(writes).toEqual(['olive']);
});

test('collection search reserves card space and keeps earlier results while loading more', async ({
	page
}) => {
	const { input } = await setup(page);
	await input.fill('olive');
	await input.press('Enter');
	const picker = page.getByRole('button', { name: 'Search type: Images' });
	const first = Promise.withResolvers<void>();
	const next = Promise.withResolvers<void>();
	await page.route(api + '/xrpc/is.currents.feed.searchCollections?**', async (route) => {
		const more = new URL(route.request().url()).searchParams.has('cursor');
		await (more ? next : first).promise;
		await route.fulfill({
			json: more ? { collections: [] } : { collections: [collection], cursor: 'next' }
		});
	});
	await picker.click();
	await page.getByRole('menuitem', { name: 'Collections' }).click();
	const skeleton = page.locator('[data-slot=collection-skeleton]').first();
	const card = page.getByRole('link', { name: /Olive interiors/ });
	try {
		await expect(skeleton).toBeVisible();
		const box = await skeleton.boundingBox();
		const radius = await skeleton
			.locator('> div')
			.first()
			.evaluate((el) => getComputedStyle(el).borderRadius);
		await expect(page.getByText('No collections found.')).toBeHidden();
		first.resolve();
		await expect(card).toBeVisible();
		await expect(skeleton).toBeVisible();
		expect(await card.boundingBox()).toEqual(box);
		await expect(card.locator('> div').first()).toHaveCSS('border-radius', radius);
	} finally {
		first.resolve();
		next.resolve();
	}
	await expect(skeleton).toHaveCount(0);
	await expect(card).toBeVisible();
});
