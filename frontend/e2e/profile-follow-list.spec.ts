import { test, expect, type Page } from '@playwright/test';

const APPVIEW = 'https://api-dev.currents.is';
const me = { did: 'did:plc:viewer', handle: 'viewer.test', displayName: 'Me' };
const alice = { did: 'did:plc:alice', handle: 'alice.test', displayName: 'Alice' };
const bob = {
	did: 'did:plc:bob',
	handle: 'bob.test',
	displayName: 'Bob',
	viewer: { following: `at://${me.did}/is.currents.graph.follow/bob` }
};
const profile = {
	did: 'did:plc:subject',
	handle: 'subject.test',
	displayName: 'Subject',
	followersCount: 3,
	followsCount: 3
};

async function mockApi(page: Page, loggedIn = true, followStatus = 200) {
	const calls = { followed: [] as string[], unfollowed: [] as string[] };
	await page.route(`${APPVIEW}/**`, (route) => {
		const request = route.request();
		const path = new URL(request.url()).pathname;
		const json = (value: unknown, status = 200) => route.fulfill({ status, json: value });
		if (path === '/api/me') return loggedIn ? json(me) : route.fulfill({ status: 401 });
		if (path.endsWith('getProfile')) return json(profile);
		if (path.endsWith('getFollowers')) return json({ followers: [alice, bob, me] });
		if (path.endsWith('getFollows')) return json({ follows: [alice, bob, me] });
		if (path === '/api/follow' && request.method() === 'POST') {
			calls.followed.push(request.postDataJSON().subject);
			return json(
				followStatus === 403
					? { error: 'ScopeMissing' }
					: { uri: `at://${me.did}/is.currents.graph.follow/alice` },
				followStatus
			);
		}
		if (path.startsWith('/api/follow/') && request.method() === 'DELETE') {
			calls.unfollowed.push(path.split('/').pop()!);
			return route.fulfill({ status: 204 });
		}
		if (path.includes('features/seen')) return json({ seen: [] });
		return json({ collections: [], saves: [] });
	});
	return calls;
}

for (const tab of ['Followers', 'Following']) {
	test(`${tab} rows follow and unfollow without navigating or closing the dialog`, async ({
		page
	}) => {
		const calls = await mockApi(page);
		await page.goto(`/profile/${profile.handle}`);
		await page
			.getByRole('button', {
				name: tab === 'Followers' ? '3 followers' : '3 following',
				exact: true
			})
			.click();
		const dialog = page.getByRole('dialog', { name: "Subject's connections" });
		await expect(dialog.getByRole('button', { name: 'Follow Alice', exact: true })).toBeVisible();
		await expect(dialog.getByRole('button', { name: 'Unfollow Bob', exact: true })).toHaveText(
			'Following'
		);
		await expect(dialog.getByRole('button', { name: /(?:Follow|Unfollow) Me$/ })).toHaveCount(0);
		await dialog.getByRole('button', { name: 'Follow Alice', exact: true }).click();
		await expect(dialog.getByRole('button', { name: 'Unfollow Alice', exact: true })).toHaveText(
			'Following'
		);
		expect(calls.followed).toEqual([alice.did]);
		await dialog.getByRole('button', { name: 'Unfollow Alice', exact: true }).click();
		await expect(dialog.getByRole('button', { name: 'Follow Alice', exact: true })).toBeVisible();
		await dialog.getByRole('button', { name: 'Unfollow Bob', exact: true }).click();
		await expect(dialog.getByRole('button', { name: 'Follow Bob', exact: true })).toBeVisible();
		expect(calls.unfollowed).toEqual(['alice', 'bob']);
		await expect(dialog).toBeVisible();
		await expect(page).toHaveURL(`/profile/${profile.handle}`);
		await dialog.getByRole('link', { name: /Alice/ }).click();
		await expect(page).toHaveURL(`/profile/${alice.handle}`);
		await expect(dialog).toBeHidden();
	});
}

test('anonymous visitors can browse connections without follow buttons', async ({ page }) => {
	await mockApi(page, false);
	await page.goto(`/profile/${profile.handle}`);
	await expect(page.getByRole('button', { name: 'Profile options' })).toHaveCount(0);
	await page.getByRole('button', { name: '3 followers', exact: true }).click();
	const dialog = page.getByRole('dialog', { name: "Subject's connections" });
	await expect(dialog.getByRole('link', { name: /Alice/ })).toBeVisible();
	await expect(dialog.getByRole('button', { name: /^(?:Follow|Unfollow) / })).toHaveCount(0);
});

test('following from the list handles missing OAuth permission', async ({ page }) => {
	await mockApi(page, true, 403);
	await page.goto(`/profile/${profile.handle}`);
	await page.getByRole('button', { name: '3 followers', exact: true }).click();
	await page.getByRole('button', { name: 'Follow Alice', exact: true }).click();
	await expect(page.getByRole('dialog', { name: 'New permission required' })).toBeVisible();
});

test('reporting and blocking an account require separate explicit actions', async ({ page }) => {
	await mockApi(page);
	const writes: string[] = [];
	await page.route(`${APPVIEW}/xrpc/com.atproto.moderation.createReport`, (route) => {
		const report = route.request().postDataJSON();
		expect(report.subject).toEqual({ $type: 'com.atproto.admin.defs#repoRef', did: profile.did });
		expect(report.reason).toBe('Test account report');
		writes.push('report');
		return route.fulfill({ json: { id: 1 } });
	});
	await page.route(`${APPVIEW}/api/block`, (route) => {
		expect(route.request().postDataJSON()).toEqual({ subject: profile.did });
		writes.push('block');
		return route.fulfill({ json: { uri: `at://${me.did}/is.currents.graph.block/test` } });
	});
	await page.goto(`/profile/${profile.handle}`);
	const options = page.getByRole('button', { name: 'Profile options' });
	await expect(options).toBeVisible();
	await expect(page.getByRole('button', { name: /^(Report|Block) user$/ })).toHaveCount(0);
	await options.tap();
	await page.getByRole('menuitem', { name: 'Report user' }).tap();
	await page.getByLabel('Report details').fill('Test account report');
	await page.getByRole('button', { name: 'Send report' }).click();
	await expect(page.getByText('Report sent')).toBeVisible();
	await options.tap();
	await page.getByRole('menuitem', { name: 'Block user' }).tap();
	const dialog = page.getByRole('dialog', { name: 'Block @subject.test?' });
	await expect(dialog.getByText(/public on the AT Protocol/)).toBeVisible();
	await dialog.getByRole('button', { name: 'Cancel' }).click();
	expect(writes).toEqual(['report']);
	await options.tap();
	await page.getByRole('menuitem', { name: 'Block user' }).tap();
	await dialog.getByRole('button', { name: 'Block user' }).click();
	await expect(page).toHaveURL('/');
	expect(writes).toEqual(['report', 'block']);
});

test('profile options support keyboard navigation on desktop', async ({ page }) => {
	await mockApi(page);
	await page.setViewportSize({ width: 1280, height: 800 });
	await page.goto(`/profile/${profile.handle}`);
	const options = page.getByRole('button', { name: 'Profile options' });
	await options.press('Enter');
	await page.getByRole('menuitem', { name: 'Report user' }).press('Enter');
	await expect(page.getByRole('dialog', { name: 'Report @subject.test?' })).toBeVisible();
	await expect(page.getByRole('menu')).toHaveCount(0);
	await page.keyboard.press('Escape');
	await expect(page.getByRole('dialog')).toHaveCount(0);
});

test('own profile has no block or report menu', async ({ page }) => {
	await mockApi(page);
	await page.route('**/is.currents.actor.getProfile?*', (route) => route.fulfill({ json: me }));
	await page.goto(`/profile/${me.handle}`);
	await expect(page.getByRole('button', { name: 'Edit profile' })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Profile options' })).toHaveCount(0);
});
