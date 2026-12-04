import { expect, test, type Page } from '@playwright/test';

test.use({
	viewport: { width: 1280, height: 800 },
	hasTouch: false,
	isMobile: false,
	serviceWorkers: 'block'
});

const viewer = { did: 'did:plc:test', handle: 'test.bsky.social', displayName: 'Tester' };
const collection = {
	uri: `at://${viewer.did}/is.currents.feed.collection/one`,
	name: 'Test Collection'
};
const save = {
	uri: `at://${viewer.did}/is.currents.feed.save/one`,
	author: viewer,
	content: {
		$type: 'is.currents.content.defs#imageView',
		blobCid: 'test-image',
		imageUrl: 'https://images.example.test/test.svg',
		width: 400,
		height: 500
	},
	viewer: { saves: [] }
};

async function mockApi(page: Page, failures: number) {
	const requests: (string | null)[] = [];
	const errors: string[] = [];
	page.on('pageerror', (error) => errors.push(error.message));
	await page.route('https://images.example.test/**', (route) =>
		route.fulfill({
			contentType: 'image/svg+xml',
			body: '<svg xmlns="http://www.w3.org/2000/svg" width="400" height="500"></svg>'
		})
	);
	await page.route(
		(url) => url.pathname.startsWith('/api/') || url.pathname.startsWith('/xrpc/'),
		(route) => {
			const url = new URL(route.request().url());
			if (url.pathname === '/api/me') return route.fulfill({ json: viewer });
			if (url.pathname === '/xrpc/is.currents.feed.getFeed') {
				return route.fulfill({ json: { feed: [save] } });
			}
			if (url.pathname === '/xrpc/is.currents.actor.getProfile') {
				return route.fulfill({ json: viewer });
			}
			if (url.pathname === '/xrpc/is.currents.feed.getSaves') {
				return route.fulfill({ json: { saves: [save] } });
			}
			if (url.pathname === '/xrpc/is.currents.feed.getActorCollections') {
				const cursor = url.searchParams.get('cursor');
				requests.push(cursor);
				if (requests.length <= failures) return route.abort('connectionreset');
				return route.fulfill({
					json: cursor ? { collections: [collection] } : { collections: [], cursor: 'next' }
				});
			}
			return route.fulfill({ json: {} });
		}
	);
	return { requests, errors };
}

async function expectSaveAvailable(page: Page) {
	await page.locator('a.block[href$="/save/one"]').hover();
	await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeVisible();
}

test('a failed startup request recovers automatically and completes pagination', async ({
	page
}) => {
	const { requests, errors } = await mockApi(page, 1);
	await page.goto('/explore/personal');

	await expectSaveAvailable(page);
	expect(requests).toEqual([null, null, 'next']);
	await expect(page.getByText('Could not load your collections')).toHaveCount(0);
	expect(errors).toEqual([]);
});

test('persistent startup failure offers a retry without reloading the page', async ({ page }) => {
	const { requests, errors } = await mockApi(page, 2);
	await page.goto('/explore/personal');

	const retry = page.getByRole('button', { name: 'Retry', exact: true });
	await expect(page.getByText('Could not load your collections')).toBeVisible();
	await expect(retry).toBeVisible();
	expect(requests).toEqual([null, null]);

	await retry.click();
	await expectSaveAvailable(page);
	await expect(retry).toBeHidden();
	await expect(page).toHaveURL(/\/explore\/personal$/);
	expect(requests).toEqual([null, null, null, 'next']);
	expect(errors).toEqual([]);
});
