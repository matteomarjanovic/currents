import { test, expect, type Page } from '@playwright/test';

// While a search is open the top bar keeps showing what's being searched: the
// query beside the lens on desktop, a chip above the bottom cluster on mobile
// (no room beside the lens there), and a lens painted with the searched color.

const APPVIEW = 'https://api-dev.currents.is';
const me = { did: 'did:plc:test', handle: 'test.bsky.social', displayName: 'Tester' };

async function mockApi(page: Page) {
	await page.route(`${APPVIEW}/**`, (route) => {
		const url = route.request().url();
		const json = (o: unknown) =>
			route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(o) });
		if (url.includes('/api/me')) return json(me);
		if (url.includes('/api/supporter/status'))
			return json({ active: true, subscribed: true, colorTrialsLeft: 0 });
		if (url.includes('searchSaves')) return json({ saves: [], cursor: null });
		if (url.includes('features/seen')) return json({ seen: ['color-search'] });
		if (url.includes('moderation/prefs')) return json({ adult: 'blur', aiGenerated: 'show' });
		return json({});
	});
}

const lens = (page: Page) => page.locator('button[aria-label="Search"]:visible');

test('a hybrid search shows its text, hex and colored lens on mobile', async ({ page }) => {
	await mockApi(page);
	await page.goto('/search/color/e63946?q=sunset');

	await expect(page.getByRole('button', { name: 'sunset #E63946' })).toBeVisible();
	await expect(lens(page).locator('circle[fill="#e63946"]')).toHaveCount(1);
});

test('the mobile chip is absent without an active search', async ({ page }) => {
	await mockApi(page);
	await page.goto('/explore');

	await expect(lens(page)).toBeVisible();
	await expect(lens(page).locator('circle[fill]')).toHaveCount(0);
	await expect(page.getByRole('button', { name: /#/ })).toHaveCount(0);
});

// Text search is public, so the chip has to work without a session too — it
// rides above the logged-out bottom cluster (log in / theme / search).
test('a logged-out viewer reaches a text search and sees the chip', async ({ page }) => {
	await page.route(`${APPVIEW}/**`, (route) => {
		const url = route.request().url();
		if (url.includes('/api/me') || url.includes('/api/supporter/status'))
			return route.fulfill({ status: 401, body: '' });
		return route.fulfill({
			status: 200,
			contentType: 'application/json',
			body: JSON.stringify({ saves: [], cursor: null })
		});
	});
	await page.goto('/search/saves/mountain%20cabin');

	await expect(page.getByRole('button', { name: 'mountain cabin' })).toBeVisible();
	await expect(page).toHaveURL(/\/search\/saves\/mountain/);
	await page.setViewportSize({ width: 768, height: 800 });
	const nav = page.getByRole('navigation', { name: 'Explore feeds' });
	await expect(nav.getByText('Collection based')).toBeVisible();
	await expect(nav.locator('[aria-current]')).toHaveCount(0);
	const pill = (await page.locator('[data-search-pill]:visible').boundingBox())!;
	expect((await nav.boundingBox())!.y).toBeGreaterThan(pill.y + pill.height);
});

async function expectPillAlignment(page: Page) {
	// Allow subpixel rounding as the button resizes between breakpoints.
	await expect
		.poll(() =>
			lens(page).evaluate((button) => {
				const box = button.getBoundingClientRect();
				const icon = button.querySelector('svg')!.getBoundingClientRect();
				const label = button.querySelector('span')!.getBoundingClientRect();
				const radius = box.height / 2;
				const inset = box.right - label.right;
				const rightError = button.closest('[data-search-pill]')
					? inset - 10
					: inset - radius * (1 - Math.PI / 4) - 16;
				return Math.max(
					Math.abs(icon.left + icon.width / 2 - box.left - radius),
					Math.abs(icon.top + icon.height / 2 - box.top - radius),
					Math.abs(rightError)
				);
			})
		)
		.toBeLessThan(0.1);
}

test('the desktop search button carries the query beside the lens', async ({ page }) => {
	await mockApi(page);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/search/saves/mountain%20cabin');

	await expect(lens(page)).toContainText('mountain cabin');
	await expectPillAlignment(page);
	await page.goto('/search/saves/art');
	await expect(lens(page)).toContainText('art');
	await expectPillAlignment(page);
});

test('desktop search is labeled and separate from Add and Profile', async ({ page }) => {
	await mockApi(page);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/explore/general');
	const actions = page.locator('[data-desktop-actions]');
	const search = lens(page);
	await expect(search).toHaveText('Search');
	const add = actions.getByRole('button', { name: 'Add' });
	const profile = actions.getByRole('button', { name: 'Profile menu' });
	for (const width of [768, 1280, 1920]) {
		await page.setViewportSize({ width, height: 800 });
		await expect
			.poll(async () => {
				const [feed, s, a, p] = await Promise.all(
					[page.getByRole('navigation', { name: 'Explore feeds' }), search, add, profile].map(
						async (el) => (await el.boundingBox())!
					)
				);
				return (
					feed.x + feed.width < s.x &&
					s.width > a.width * 2 &&
					s.x + s.width < a.x &&
					a.x + a.width < p.x &&
					s.height === 40 &&
					a.width === 40 &&
					a.height === 40 &&
					p.width === 40 &&
					p.height === 40
				);
			})
			.toBe(true);
		await expect(search).toHaveCSS('font-size', '14px');
		await expectPillAlignment(page);
		const fillsButton = await profile.evaluate((button) => {
			const avatar = button.querySelector<HTMLElement>('[data-slot=avatar]')!;
			return (
				avatar.offsetWidth === button.clientWidth && avatar.offsetHeight === button.clientHeight
			);
		});
		expect(fillsButton).toBe(true);
		for (const button of [search, add, profile])
			await expect(button).not.toHaveCSS('box-shadow', 'none');
	}
	await search.click();
	await expect(page.getByRole('dialog', { name: 'Search' })).toBeVisible();
});

test('the results selector preserves punctuation and fits beside a long query', async ({
	page
}) => {
	await mockApi(page);
	const query = encodeURIComponent('mountain cabins & cottages #12');
	await page.goto('/search/saves/' + query);
	const picker = page.getByRole('button', { name: /Search type:/ });
	for (const width of [320, 393, 768, 1024, 1280]) {
		await page.setViewportSize({ width, height: 800 });
		await expect(picker).toBeInViewport({ ratio: 1 });
		const pill = page.locator('[data-search-pill]:visible');
		expect(await pill.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
	}
	await picker.click();
	await page.getByRole('menuitem', { name: 'Profiles' }).click();
	await expect(page).toHaveURL('/search/users/' + query);
	await page.setViewportSize({ width: 393, height: 800 });
	await picker.tap();
	await page.getByRole('menuitem', { name: 'Collections' }).tap();
	await expect(page).toHaveURL('/search/collections/' + query);
});

test('desktop action edges are stationary between Explore and Organize', async ({ page }) => {
	await mockApi(page);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/explore/general');
	const actions = page.locator('[data-desktop-actions]');
	const positions = () =>
		actions.evaluate((el) =>
			Array.from(el.querySelectorAll('button'))
				.filter((b) => b.offsetWidth)
				.map((b) => {
					const box = b.getBoundingClientRect();
					return [box.right, box.y];
				})
		);
	await expect(actions.getByRole('button', { name: 'Profile menu' })).toBeVisible();
	const explore = await positions();
	expect(explore).toHaveLength(3);
	await page.getByRole('tab', { name: 'Organize' }).click();
	await expect(page.getByRole('button', { name: 'Search your library' })).toBeVisible();
	await expect.poll(positions).toEqual(explore);
});

test('search keeps all feed choices unselected and Back returns to the results', async ({
	page
}) => {
	await mockApi(page);
	for (const type of ['users', 'collections', 'color', 'saves']) {
		await page.goto(
			'/search/' +
				type +
				'/' +
				(type === 'color' ? '457b9d' : 'mountain%20cabins%20and%20cottages%20in%20the%20alps')
		);
		const nav = page.getByRole('navigation', { name: 'Explore feeds' });
		await expect(nav.getByText('For you')).toBeVisible();
		await expect(nav.getByText('Discover')).toBeVisible();
		await expect(nav.getByText('Collection based')).toBeVisible();
		await expect(nav.locator('[aria-current]')).toHaveCount(0);
		for (const width of [320, 393, 768, 1024, 1280]) {
			await page.setViewportSize({ width, height: 800 });
			const label = nav.getByText('Collection based');
			await expect
				.poll(() => label.evaluate((el) => el.scrollWidth - el.clientWidth))
				.toBeLessThanOrEqual(1);
			const left =
				width < 768
					? page.getByRole('button', { name: 'Go back' })
					: page.locator('[data-mode-tabs]:visible');
			const l = (await left.boundingBox())!;
			const first = (await nav.getByText('For you').boundingBox())!;
			const last = (await nav.getByRole('button', { name: 'Collection based' }).boundingBox())!;
			expect(first.x).toBeGreaterThan(l.x + l.width);
			expect(last.x + last.width).toBeLessThan(
				width < 768 ? width : (await page.locator('[data-desktop-actions]').boundingBox())!.x
			);
		}
	}
	const nav = page.getByRole('navigation', { name: 'Explore feeds' });
	await nav.getByRole('button', { name: 'Collection based' }).click();
	await expect(page.getByRole('tab', { name: 'My collections' })).toBeVisible();
	await page.keyboard.press('Escape');
	const previous = page.url();
	await nav.getByText('Discover').click();
	await expect(page).toHaveURL('/explore/general');
	await expect(nav.getByText('Discover')).toHaveAttribute('aria-current', 'page');
	await page.goBack();
	await expect(page).toHaveURL(previous);
	await expect(nav.locator('[aria-current]')).toHaveCount(0);
});
