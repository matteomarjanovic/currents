import { test, expect } from '@playwright/test';

for (const subscribed of [true, false]) {
	test(`account deletion confirms subscription loss only for supporters (${subscribed})`, async ({
		page
	}) => {
		const actor = { did: 'did:plc:test', handle: 'test.example' };
		await page.route('https://api-dev.currents.is/**', async (route) => {
			const path = new URL(route.request().url()).pathname;
			if (path === '/api/me') return route.fulfill({ json: actor });
			if (path === '/api/supporter/status')
				return route.fulfill({ json: { subscribed, active: true } });
			if (path === '/api/account/delete') return route.fulfill({ status: 503 });
			return route.fulfill({ json: { seen: [], collections: [] } });
		});
		await page.goto('/settings/account');
		await page.getByRole('button', { name: 'Delete account', exact: true }).click();
		const alert = page.getByRole('alertdialog');
		await expect(alert).toBeVisible();
		await expect(alert.getByText('Your Supporter subscription will end immediately.')).toHaveCount(
			subscribed ? 1 : 0
		);
		const sent = page.waitForRequest((r) => r.url().endsWith('/api/account/delete'));
		await alert.getByRole('button', { name: 'Delete account' }).click();
		expect((await sent).postDataJSON()).toEqual({
			deletePdsData: false,
			cancelSupporter: subscribed
		});
		await expect(page.getByText(/couldn’t verify your subscription/).first()).toBeVisible();
	});
}

test('a newly detected subscription requires a second confirmation', async ({ page }) => {
	const requests: boolean[] = [];
	await page.route('https://api-dev.currents.is/**', async (route) => {
		const path = new URL(route.request().url()).pathname;
		if (path === '/api/me')
			return route.fulfill({ json: { did: 'did:plc:test', handle: 'test.example' } });
		if (path === '/api/supporter/status')
			return route.fulfill({ json: { subscribed: false, active: true } });
		if (path === '/api/account/delete') {
			requests.push(route.request().postDataJSON().cancelSupporter);
			return route.fulfill({ status: requests.length === 1 ? 409 : 503 });
		}
		return route.fulfill({ json: { seen: [], collections: [] } });
	});
	await page.goto('/settings/account');
	await page.getByRole('button', { name: 'Delete account', exact: true }).click();
	const alert = page.getByRole('alertdialog');
	await alert.getByRole('button', { name: 'Delete account' }).click();
	await expect(alert.getByText('Your Supporter subscription will end immediately.')).toBeVisible();
	expect(requests).toEqual([false]);
	await alert.getByRole('button', { name: 'Delete account' }).click();
	await expect.poll(() => requests).toEqual([false, true]);
});

test('Apple subscribers manage renewal with Apple and never cancel Polar on deletion', async ({
	page
}) => {
	await page.route('https://api-dev.currents.is/**', async (route) => {
		const path = new URL(route.request().url()).pathname;
		if (path === '/api/me')
			return route.fulfill({ json: { did: 'did:plc:test', handle: 'test.example' } });
		if (path === '/api/supporter/status')
			return route.fulfill({ json: { subscribed: true, active: true, apple: true, polar: false } });
		if (path === '/api/account/delete') return route.fulfill({ status: 202, json: { ok: true } });
		return route.fulfill({ json: { seen: [], collections: [] } });
	});
	await page.goto('/settings/subscription');
	await expect(page.getByRole('link', { name: 'Manage Apple subscription' })).toHaveAttribute(
		'href',
		'https://apps.apple.com/account/subscriptions'
	);
	await expect(page.getByText('Billed monthly')).toHaveCount(0);
	await page.goto('/settings/account');
	await page.getByRole('button', { name: 'Delete account', exact: true }).click();
	const alert = page.getByRole('alertdialog');
	await expect(alert.getByText('Deleting your account won’t cancel Apple billing.')).toBeVisible();
	await expect(alert.getByText('Your Supporter subscription will end immediately.')).toHaveCount(0);
	const sent = page.waitForRequest((r) => r.url().endsWith('/api/account/delete'));
	await alert.getByRole('button', { name: 'Delete account' }).click();
	expect((await sent).postDataJSON().cancelSupporter).toBe(false);
});
