import { test, expect, type Page } from '@playwright/test';

const APPVIEW = 'https://api-dev.currents.is';

const overview = {
	now: new Date().toISOString(),
	appview: {
		heapBytes: 1,
		systemBytes: 1,
		goroutines: 1,
		pool: { acquiredConns: 0, idleConns: 1, totalConns: 1, maxConns: 12, emptyAcquireCount: 0 }
	},
	database: {
		sizeBytes: 1,
		connectionCount: 1,
		maxConnections: 100,
		pendingReview: 0,
		largestTables: []
	},
	inference: {
		available: true,
		health: {
			device: 'cpu',
			model: 'test',
			umap: true,
			queues: { text: { pending: 0, max: 8 }, image: { pending: 0, max: 8 } }
		}
	},
	background: {
		missingVisualIdentityCount: 193,
		distinctMissingBlobCidCount: 191,
		collectionsMissingEmbeddingCount: 1,
		pendingEnrichmentCount: 2,
		failedEnrichmentCount: 2,
		unsupportedMediaCount: 144,
		invalidMediaCount: 41,
		unavailableSourceCount: 4,
		oldestMissingAgeSec: 129 * 86400,
		oldestPendingAgeSec: 20 * 60
	},
	jobs: [],
	hosts: [
		{
			host: 'main',
			reportedAt: new Date().toISOString(),
			payload: {
				memory: { totalBytes: 8e9, availableBytes: 4e9 },
				load1: 0.5,
				storage: { path: '/mnt/pgdata', totalBytes: 30e9, usedBytes: 16e9, availableBytes: 12e9 },
				rootStorage: { path: '/', totalBytes: 60e9, usedBytes: 24e9, availableBytes: 33e9 },
				containers: [],
				modelVersion: null,
				modelUpdatedAt: null
			}
		}
	]
};

async function mockApi(page: Page, role: { admin: boolean; moderatorRole: string | null }) {
	await page.route(`${APPVIEW}/**`, (route) => {
		const url = route.request().url();
		const json = (body: unknown) =>
			route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(body) });
		if (url.includes('/api/me/role')) return json(role);
		if (url.includes('/api/admin/overview')) return json(overview);
		if (url.includes('/api/moderation/queue')) return json({ items: [] });
		return json({});
	});
}

test('site admins get the operations dashboard at /admin', async ({ page }) => {
	await mockApi(page, { admin: true, moderatorRole: null });
	await page.goto('/admin');

	await expect(page.getByRole('heading', { name: 'Operations' })).toBeVisible();
	await expect(page.getByText('PostgreSQL', { exact: true })).toBeVisible();
	await expect(page.getByText('24 GB / 60 GB (33 GB free)', { exact: true })).toHaveCount(2);
	await expect(page.getByText('Root disk', { exact: true })).toBeVisible();
	await expect(page.getByText('Operating system and Docker storage.')).toBeVisible();
	const pipeline = page.getByTestId('enrichment-status');
	for (const [label, count] of [
		['Pending', 2],
		['Retry needed', 2],
		['Unsupported media', 144],
		['Invalid images', 41],
		['Source unavailable', 4],
		['Collection embeddings', 1]
	] as const) {
		await expect(
			pipeline.getByText(label, { exact: true }).locator('..').locator('p').first()
		).toHaveText(String(count));
	}
	await expect(pipeline).toContainText('193 unresolved saves · 191 distinct blobs.');
	await expect(pipeline).toContainText('Oldest pending: 20m ago');
	await expect(pipeline).not.toContainText('129d ago');
});

test('moderators get the review queue at /moderation', async ({ page }) => {
	await mockApi(page, { admin: false, moderatorRole: 'reviewer' });
	await page.goto('/moderation/queue');

	await expect(page.getByRole('heading', { name: 'Review queue' })).toBeVisible();
	await expect(page.getByText('Currents · moderation')).toBeVisible();
});

test('admins can sample, pause, resume and permanently stop the A/A baseline', async ({ page }) => {
	await mockApi(page, { admin: true, moderatorRole: null });
	const key = 'for-you-aa-v1';
	const now = '2026-12-24T11:00:00Z';
	const control = {
		state: 'ready',
		revision: 0,
		traffic: 100,
		activeSeconds: 735000,
		startedAt: null as string | null,
		changedAt: now
	};
	const definition = {
		key,
		name: 'For You baseline',
		surface: 'For You · Web',
		hypothesis:
			'Both groups receive the current ranking. Exposure rates and saves per viewer should be similar. A persistent gap could indicate assignment or tracking issues.'
	};
	const arm = {
		users: 330,
		crossovers: 0,
		split_abs_z: 0.33,
		assigned: 162,
		exposed: 130,
		starts: 600,
		pages: 1200,
		empty_pages: 0,
		pages_with_action: 1080,
		delivered: 60000,
		views: 14403,
		opens: 1025,
		saves: 421,
		actions_without_dwell: 23,
		repeat_view_pct: 22.3,
		mean_sources_per_run: 2.47,
		p95_ms: 126,
		mature_users: 80,
		mean_saves_7d: 1.75,
		sd_saves_7d: 2,
		saver_pct: 33,
		return_pct: 41,
		last_page: now,
		last_action: now
	};
	const actions: unknown[] = [];
	await page.route(`${APPVIEW}/api/admin/experiments`, (route) =>
		route.fulfill({ json: { control, definition } })
	);
	await page.route(`${APPVIEW}/api/admin/experiments/${key}`, (route) => {
		if (route.request().method() === 'PUT') {
			const cmd = route.request().postDataJSON();
			actions.push(cmd);
			control.state =
				cmd.action === 'stop' ? 'stopped' : cmd.action === 'pause' ? 'paused' : 'running';
			control.revision++;
			control.traffic = cmd.traffic ?? control.traffic;
			control.startedAt = '2026-12-16T08:30:00Z';
			return route.fulfill({ status: 204 });
		}
		return route.fulfill({
			json: {
				asOf: now,
				arms: [
					{ ...arm, variant: 'a' },
					{
						...arm,
						variant: 'b',
						assigned: 168,
						exposed: 133,
						views: 14203,
						saves: 440,
						mean_saves_7d: 1.84
					}
				],
				daily: Array.from({ length: 9 }, (_, i) =>
					['a', 'b'].map((variant, j) => ({
						day: `2026-12-${16 + i}`,
						variant,
						assigned: 40 + i,
						views: 1200 + i * 50 + ((i * j * 137) % 600),
						saves: 35 + i + j,
						opens: 102 + i
					}))
				).flat()
			}
		});
	});
	await page.goto('/admin');
	await page.getByRole('link', { name: 'Experiments' }).click();
	const button = (name: string) => page.getByRole('button', { name, exact: true });
	await expect(page.getByText('Measurement is off')).toBeVisible();
	const input = page.getByLabel('Traffic');
	await input.fill('101');
	await expect(button('Start')).toBeDisabled();
	await input.fill('25');
	await button('Start').click();
	await expect(page.getByText('Running', { exact: true })).toBeVisible();
	await expect(page.getByText(/Approximate 95%/)).toBeVisible();
	await expect(page.getByRole('group', { name: 'Daily views' })).toBeVisible();
	expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(
		true
	);
	await page.setViewportSize({ width: 1280, height: 940 });
	await button('Saves').click();
	await expect(button('2026-12-16, A 35, B 36')).toBeVisible();
	await button('Pause').click();
	await expect(input).toHaveValue('25');
	await input.fill('100');
	await button('Resume').click();
	await button('Stop').click();
	await button('Cancel').click();
	await button('Stop').click();
	await button('Stop permanently').click();
	await expect(page.getByText('Stopped', { exact: true })).toBeVisible();
	await expect(button('Start')).toHaveCount(0);
	expect(actions).toEqual([
		{ action: 'start', revision: 0, traffic: 25 },
		{ action: 'pause', revision: 1 },
		{ action: 'resume', revision: 2, traffic: 100 },
		{ action: 'stop', revision: 3 }
	]);
});

test('an admin can exclude their own activity and restore retained results without pausing', async ({
	page
}) => {
	await mockApi(page, { admin: true, moderatorRole: null });
	const endpoint = `${APPVIEW}/api/admin/experiments`;
	const definition = {
		key: 'for-you-aa-v1',
		name: 'For You baseline',
		surface: 'Web',
		hypothesis: 'Same ranking'
	};
	const control = {
		state: 'running',
		revision: 1,
		traffic: 100,
		activeSeconds: 300,
		startedAt: new Date().toISOString(),
		excludeSelf: false
	};
	await page.route(endpoint, (route) => route.fulfill({ json: { control, definition } }));
	await page.route(`${endpoint}/${definition.key}`, (route) => {
		expect(route.request().method()).toBe('GET');
		const users = control.excludeSelf ? 1 : 2;
		return route.fulfill({
			json: {
				asOf: new Date().toISOString(),
				daily: [],
				arms: ['a', 'b'].map((variant) => ({
					variant,
					users,
					crossovers: 0,
					assigned: variant === 'a' ? 1 : users - 1,
					exposed: 0,
					mature_users: 0
				}))
			}
		});
	});
	let fail = false;
	await page.route(`${endpoint}/exclusion`, (route) => {
		expect(route.request().method()).toBe('PUT');
		expect(route.request().postDataJSON()).toEqual({ excludeSelf: !control.excludeSelf });
		if (fail) return route.fulfill({ status: 500 });
		control.excludeSelf = !control.excludeSelf;
		return route.fulfill({ status: 204 });
	});
	await page.goto('/admin/experiments');
	const toggle = page.getByRole('switch', { name: 'Exclude my account from experiments' });
	const total = page
		.getByText('Assigned viewers', { exact: true })
		.first()
		.locator('..')
		.locator('strong');
	await expect(total).toHaveText('2');
	await toggle.click();
	await expect(toggle).toBeChecked();
	await expect(total).toHaveText('1');
	await page.reload();
	await expect(toggle).toBeChecked();
	await toggle.click();
	await expect(total).toHaveText('2');
	await expect(toggle).not.toBeChecked();
	fail = true;
	await toggle.click();
	await expect(page.getByRole('alert')).toContainText('Could not change');
	await expect(toggle).not.toBeChecked();
	await expect(page.getByText('Running', { exact: true })).toBeVisible();
});
