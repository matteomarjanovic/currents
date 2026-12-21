import { test, expect, type Page } from '@playwright/test';

// The button clusters keep one menu open at a time. This only ever broke under
// touch: a tap on a second trigger doesn't reach bits-ui's interact-outside
// handler, so both menus sat open (the second one behind the first). Mouse
// clicks always closed the first, hence the desktop case below as a guard.

const APPVIEW = 'https://api-dev.currents.is';
const me = { did: 'did:plc:test', handle: 'test.bsky.social', displayName: 'Tester' };

async function mockApi(page: Page) {
	await page.route(`${APPVIEW}/**`, (route) => {
		const url = route.request().url();
		const json = (o: unknown) =>
			route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(o) });
		if (url.includes('/api/import/sessions')) return json({ sessions: [] });
		if (url.includes('/api/me/role')) return json({ role: 'moderator' });
		if (url.includes('/api/me')) return json(me);
		if (url.includes('getProfile')) return json(me);
		if (url.includes('getActorCollections')) return json({ collections: [] });
		if (url.includes('getFeed')) return json({ feed: [], cursor: null });
		if (url.includes('/api/feed/preferences')) {
			return json({ excludedCollections: [], defaultFeed: 'personal' });
		}
		if (url.includes('features/seen')) return json({ seen: [] });
		if (url.includes('moderation/prefs')) return json({ adult: 'blur', aiGenerated: 'show' });
		return json({});
	});
}

const openMenus = (page: Page) =>
	page.locator('[data-slot=dropdown-menu-content][data-state=open]');
const trigger = (page: Page, label: string) =>
	page.locator(`button[aria-label="${label}"]:visible`);

// One pair per menu kind: the reported case, its reverse, and one covering the
// mode switcher (whose open state is plumbed through a prop).
const PAIRS: [string, string][] = [
	['Add', 'Profile menu'],
	['Profile menu', 'Add'],
	['Add', 'Switch mode']
];

for (const [first, second] of PAIRS) {
	test(`touch: ${first} then ${second} leaves only the second open`, async ({ page }) => {
		await mockApi(page);
		await page.goto('/explore');
		await expect(trigger(page, first)).toBeVisible({ timeout: 10000 });

		await trigger(page, first).tap();
		await expect(openMenus(page)).toHaveCount(1);

		await trigger(page, second).tap();
		await expect(openMenus(page)).toHaveCount(1);
	});
}

test('touch: a menu still toggles itself shut', async ({ page }) => {
	await mockApi(page);
	await page.goto('/explore');
	await expect(trigger(page, 'Add')).toBeVisible();

	await trigger(page, 'Add').tap();
	await expect(openMenus(page)).toHaveCount(1);

	await trigger(page, 'Add').tap();
	await expect(openMenus(page)).toHaveCount(0);
});

test('mouse: the desktop cluster opens the menu that was clicked', async ({ page }) => {
	await mockApi(page);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto('/explore');
	await expect(trigger(page, 'Add')).toBeVisible();

	await trigger(page, 'Add').click();
	await trigger(page, 'Profile menu').click();

	await expect(openMenus(page)).toHaveCount(1);
	await expect(openMenus(page)).toContainText('Tester');
});

for (const pointer of ['touch', 'mouse'] as const) {
	test(`${pointer}: profile navigation from a scrolled page starts at the top`, async ({
		page
	}) => {
		await mockApi(page);
		if (pointer === 'mouse') await page.setViewportSize({ width: 1280, height: 800 });
		await page.goto('/explore/general');

		// Keep this focused on navigation completion instead of masonry layout.
		await page.locator('main').evaluate((el) => (el.style.minHeight = '3000px'));
		await page.evaluate(() => window.scrollTo(0, 900));
		await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(900);

		if (pointer === 'touch') await trigger(page, 'Profile menu').tap();
		else await trigger(page, 'Profile menu').click();
		const item = page.getByRole('menuitem', { name: /Go to profile/ });
		if (pointer === 'touch') await item.tap();
		else await item.click();

		await expect(page).toHaveURL(new RegExp(`/profile/${me.handle}$`));
		await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(0);
	});
}

for (const mobile of [true, false]) {
	test.describe(mobile ? 'phone' : 'desktop', () => {
		if (!mobile)
			test.use({
				viewport: { width: 1280, height: 800 },
				hasTouch: false,
				isMobile: false,
				userAgent:
					'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36'
			});
		test('profile groups resources, theme and settings', async ({ page }, testInfo) => {
			await mockApi(page);
			await page.goto('/explore/general');
			await trigger(page, 'Profile menu').click();
			await expect(trigger(page, 'Menu')).toHaveCount(0);
			const menu = openMenus(page);
			const help = menu.getByRole('menuitem', { name: 'Help & Resources' });
			await expect(help).toHaveAttribute('aria-expanded', 'false');
			await expect(menu.getByText('Blog')).toHaveCount(0);
			await expect(menu.getByText('Import from Pinterest')).toHaveCount(0);
			const height = (await menu.boundingBox())!.height;
			if (mobile) await help.tap();
			else await help.press('ArrowRight');
			const submenu = page.locator('[data-slot=dropdown-menu-sub-content]');
			await expect(submenu).toBeInViewport({ ratio: 0.99 });
			await expect(submenu).toHaveCSS(
				'background-color',
				await menu.evaluate((el) => getComputedStyle(el).backgroundColor)
			);
			expect((await menu.boundingBox())!.height).toBeCloseTo(height);
			await expect(help).toHaveAttribute('aria-expanded', 'true');
			for (const name of [
				'Blog',
				mobile ? 'Install app' : 'Get browser extension',
				'Leave feedback'
			]) {
				await expect(submenu.getByRole('menuitem', { name })).toBeVisible();
			}
			if (!mobile) {
				await page.keyboard.press('ArrowLeft');
				await expect(submenu).toBeHidden();
				await help.hover();
				await expect(submenu).toBeVisible();
			}
			const dark = menu.getByRole('menuitemradio', { name: 'Dark' });
			await dark.click();
			await expect(dark).toBeChecked();
			for (const part of [menu.getByRole('group', { name: 'Theme' }), dark]) {
				const rounded = await part.evaluate((node) => {
					const css = getComputedStyle(node);
					return [css.borderTopLeftRadius, css.borderTopRightRadius].every(
						(r) => parseFloat(r) >= node.clientHeight / 2
					);
				});
				expect(rounded).toBe(true);
			}
			await expect(page.locator('html')).toHaveClass(/dark/);
			await page.mouse.move(0, 0);
			await menu.screenshot({ path: testInfo.outputPath('profile.png') });
			await menu.getByRole('menuitemradio', { name: 'Light' }).click();
			await expect(page.locator('html')).not.toHaveClass(/dark/);
			await menu.getByRole('menuitemradio', { name: 'System' }).click();
			await menu.getByRole('menuitem', { name: 'Settings' }).click();
			await expect(page.getByRole('dialog', { name: 'Settings' })).toBeVisible();
		});
		test('Add includes Pinterest alongside creation and upload', async ({ page }, testInfo) => {
			await mockApi(page);
			await page.goto('/explore/general');
			const add = trigger(page, 'Add');
			await expect(add.getByLabel('New feature available')).toBeAttached();
			await add.click();
			const menu = openMenus(page);
			await expect(menu.getByRole('menuitem')).toHaveCount(3);
			await expect(menu.getByText('Create collection')).toBeVisible();
			await expect(menu.getByText('Upload images')).toBeVisible();
			await menu.screenshot({ path: testInfo.outputPath('add.png') });
			await menu.getByRole('menuitem', { name: /Import from Pinterest/ }).click();
			await expect(page).toHaveURL(/\/import\/pinterest/);
			await expect(page.getByRole('heading', { name: 'Import from Pinterest' })).toBeVisible();
		});
	});
}

test('on a short phone the resources submenu stays in view', async ({ page }) => {
	await mockApi(page);
	await page.setViewportSize({ width: 320, height: 568 });
	await page.goto('/explore/general');
	const profile = trigger(page, 'Profile menu');
	await profile.tap();
	const menu = openMenus(page);
	await menu.getByRole('menuitem', { name: 'Help & Resources' }).tap();
	await expect(page.getByRole('menuitem', { name: 'Leave feedback' })).toBeInViewport();
	await expect(menu).toBeInViewport({ ratio: 0.99 });
	await menu.getByRole('menuitemradio', { name: 'System' }).tap();
	await expect(menu.getByRole('menuitemradio', { name: 'System' })).toBeInViewport();
	await profile.tap();
	await profile.tap();
	await expect(menu.getByRole('menuitem', { name: 'Help & Resources' })).toHaveAttribute(
		'aria-expanded',
		'false'
	);
});

for (const width of [393, 900, 1280]) {
	test(`Organize shares the Add and Profile menus at ${width}px`, async ({ page }) => {
		await mockApi(page);
		await page.setViewportSize({ width, height: 800 });
		await page.goto('/organize');
		const area = page.locator(width < 768 ? '[data-mobile-bottom-bar]' : '[data-desktop-actions]');
		const profile = area.getByRole('button', { name: 'Profile menu' });
		await expect(profile).toBeInViewport();
		if (width >= 768) {
			await expect(
				page.locator('[data-sidebar=sidebar]').getByText('Create collection')
			).toHaveCount(0);
			const button = (await profile.boundingBox())!;
			const panel = page.locator('[data-organize-header]').locator('..');
			const outer = (await panel.boundingBox())!;
			const radius = await panel.evaluate((el) =>
				parseFloat(getComputedStyle(el).borderTopRightRadius)
			);
			expect(outer.x + outer.width - button.x - button.width / 2).toBeCloseTo(radius, 0);
			expect(button.y + button.height / 2 - outer.y).toBeCloseTo(radius, 0);
		}
		await profile.click();
		await expect(openMenus(page).getByText('Settings')).toBeVisible();
		await expect(openMenus(page).getByText('Help & Resources')).toBeVisible();
		await page.keyboard.press('Escape');
		await area.getByRole('button', { name: 'Add', exact: true }).click();
		await expect(openMenus(page).getByText('Import from Pinterest')).toBeVisible();
		await openMenus(page).getByText('Create collection').click();
		await expect(page.getByRole('dialog', { name: 'Create collection' })).toBeVisible();
	});
}
