import { test, expect, type Page } from '@playwright/test';

const APPVIEW = 'https://api-dev.currents.is';
const collectionUri = 'at://did:plc:test/is.currents.feed.collection/ideas';
const imageUrls = [400, 800, 1200].map((width) => `${APPVIEW}/img/page/${width}.svg`);
const galleryUrl = 'https://example.com/gallery';

test.use({ viewport: { width: 1280, height: 800 }, hasTouch: false, isMobile: false });

async function mockUploadApi(page: Page, images = imageUrls, extraCollections = 0) {
	const uploads: FormData[] = [];
	let lookups = 0;
	await page.route(`${APPVIEW}/**`, async (route) => {
		const request = route.request();
		const url = request.url();
		const json = (value: unknown) =>
			route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(value) });
		if (url.includes('/img/page/')) {
			const width = Number(url.match(/\/(\d+)\.svg$/)?.[1]);
			return route.fulfill({
				status: 200,
				contentType: 'image/svg+xml',
				body: `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="500"/>`
			});
		}
		if (url.endsWith('/api/extract-images')) {
			lookups++;
			return json({ images });
		}
		if (url.endsWith('/api/save') && request.method() === 'POST') {
			uploads.push(
				await new Response(request.postData(), {
					headers: { 'Content-Type': request.headers()['content-type'] }
				}).formData()
			);
			return json({ uri: `at://did:plc:test/is.currents.feed.save/new${uploads.length}` });
		}
		if (url.includes('/api/me/role')) return json({ role: 'user' });
		if (url.includes('/api/me')) return json({ did: 'did:plc:test', handle: 'test.bsky.social' });
		if (url.includes('getActorCollections'))
			return json({
				collections: [
					{ uri: collectionUri, name: 'Ideas', createdAt: '2026-01-01T00:00:00Z' },
					...Array.from({ length: extraCollections }, (_, index) => ({
						uri: `at://did:plc:test/is.currents.feed.collection/collection-${index + 1}`,
						name: `Collection ${index + 1}`,
						createdAt: '2026-01-01T00:00:00Z'
					}))
				]
			});
		if (url.includes('getFavouriteCollections')) return json({ collections: [] });
		if (url.includes('features/seen')) return json({ seen: [] });
		if (url.includes('/api/preferences')) return json({});
		return json({});
	});
	return { uploads, lookupCount: () => lookups };
}

async function findImages(page: Page) {
	await page.getByLabel('Page or image URL').fill(galleryUrl);
	await page.getByRole('button', { name: 'Find images', exact: true }).click();
}

test('a pasted page URL saves the chosen images with individual alt text and labels', async ({
	page
}) => {
	const { uploads, lookupCount } = await mockUploadApi(page);
	await page.goto('/upload');
	await expect(page.getByLabel('Page or image URL')).toBeVisible({ timeout: 10000 });
	await expect(page.getByText('or', { exact: true })).toBeVisible();
	await findImages(page);

	const start = page.getByRole('button', { name: 'Start upload' });
	const next = page.getByRole('button', { name: 'Continue', exact: true });
	await expect(page.getByText('0 of 3 images selected')).toBeVisible();
	await expect(start).toHaveCount(0);
	await expect(next).toBeDisabled();
	const first = page.getByRole('button', { name: 'Image 1, 400 by 500 pixels' });
	const middle = page.getByRole('button', { name: 'Image 2, 800 by 500 pixels' });
	const last = page.getByRole('button', { name: 'Image 3, 1200 by 500 pixels' });
	await expect(first).toHaveAttribute('aria-pressed', 'false');
	await expect(page.getByRole('group', { name: 'Images found at this URL' })).toHaveCSS(
		'mask-image',
		'none'
	);
	await expect(page.getByText('400×500')).toBeVisible();
	await expect(page.getByText('800×500')).toBeVisible();
	await expect(page.getByText('1200×500')).toBeVisible();
	await page.getByRole('button', { name: 'Preview image 2' }).click();
	const viewer = page.getByRole('dialog', { name: 'Image viewer' });
	await expect(viewer.getByRole('img', { name: 'Image 2' })).toBeVisible();
	await page.keyboard.press('Escape');
	await expect(viewer).toBeHidden();
	await expect(middle).toHaveAttribute('aria-pressed', 'false');
	await first.click();
	await expect(first).toHaveAttribute('aria-pressed', 'true');
	await first.click();
	await expect(page.getByText('0 of 3 images selected')).toBeVisible();
	await first.click();
	await last.click();
	await expect(page.getByText('2 of 3 images selected')).toBeVisible();
	await expect(middle).toHaveAttribute('aria-pressed', 'false');
	await page.getByRole('button', { name: 'Edit image source' }).click();
	await expect(page.getByLabel('Page or image URL')).toHaveValue(galleryUrl);
	await page.getByRole('button', { name: 'Find images', exact: true }).click();
	await expect(page.getByText('2 of 3 images selected')).toBeVisible();
	expect(lookupCount()).toBe(1);

	await next.click();
	const alt = page.getByRole('textbox', { name: /^Alt text/ });
	await alt.fill('A green glass bottle on a shelf');
	await page.getByRole('button', { name: 'Next image' }).click();
	await expect(alt).toHaveValue('');
	await alt.fill('An old street sign against a wall');
	await next.click();

	await page.getByRole('button', { name: 'Nudity', exact: true }).click();
	const firstLabel = page.getByRole('button', { name: 'Apply Nudity to image 1' });
	const secondLabel = page.getByRole('button', { name: 'Apply Nudity to image 2' });
	await page.getByRole('button', { name: 'Add to all', exact: true }).click();
	await expect(firstLabel).toHaveAttribute('aria-pressed', 'true');
	await expect(secondLabel).toHaveAttribute('aria-pressed', 'true');
	await expect(firstLabel.getByText('Nudity', { exact: true })).toBeVisible();
	await expect(secondLabel.getByText('Nudity', { exact: true })).toBeVisible();
	await page.getByRole('button', { name: 'Remove from all', exact: true }).click();
	await expect(firstLabel).toHaveAttribute('aria-pressed', 'false');
	await expect(secondLabel).toHaveAttribute('aria-pressed', 'false');
	await expect(firstLabel.getByText('Nudity', { exact: true })).toHaveCount(0);
	await firstLabel.click();
	await page.getByRole('button', { name: 'AI-generated', exact: true }).click();
	await expect(
		page
			.getByRole('button', { name: 'Apply AI-generated to image 1' })
			.getByText('Nudity', { exact: true })
	).toBeVisible();
	const secondImage = page.getByRole('button', { name: 'Apply AI-generated to image 2' });
	await secondImage.click();
	await expect(secondImage.getByText('AI-generated', { exact: true })).toBeVisible();
	await next.click();

	await expect(page.getByRole('heading', { name: 'Choose a collection' })).toBeVisible();
	const collectionList = page.getByRole('group', { name: 'Available collections' });
	const destination = collectionList.getByRole('button', { name: /^Ideas/ });
	await expect(destination).toBeVisible();
	await collectionList.getByRole('button', { name: /^Profile/ }).hover();
	const { inset, gaps } = await collectionList.evaluate((list) => {
		const frame = list.parentElement!;
		const rows = list.querySelectorAll('button');
		const first = rows[0];
		const last = rows[rows.length - 1];
		const outer = frame.getBoundingClientRect();
		const top = first.getBoundingClientRect();
		const bottom = last.getBoundingClientRect();
		const frameStyle = getComputedStyle(frame);
		const firstStyle = getComputedStyle(first);
		const lastStyle = getComputedStyle(last);
		return {
			inset: parseFloat(frameStyle.paddingLeft) + parseFloat(frameStyle.borderLeftWidth),
			gaps: [
				top.top - outer.top,
				top.left - outer.left,
				outer.right - top.right,
				outer.bottom - bottom.bottom,
				bottom.left - outer.left,
				outer.right - bottom.right,
				parseFloat(frameStyle.borderTopLeftRadius) - parseFloat(firstStyle.borderTopLeftRadius),
				parseFloat(frameStyle.borderTopRightRadius) - parseFloat(firstStyle.borderTopRightRadius),
				parseFloat(frameStyle.borderBottomLeftRadius) -
					parseFloat(lastStyle.borderBottomLeftRadius),
				parseFloat(frameStyle.borderBottomRightRadius) -
					parseFloat(lastStyle.borderBottomRightRadius)
			]
		};
	});
	expect(gaps).toEqual(Array<number>(gaps.length).fill(inset));
	await destination.click();
	expect(uploads).toHaveLength(0);
	await start.click();
	await expect.poll(() => uploads.length).toBe(2);
	const byUrl = new Map(uploads.map((body) => [body.get('imageUrl'), body]));
	expect(byUrl.has(imageUrls[1])).toBe(false);
	expect(byUrl.get(imageUrls[0])?.get('alt')).toBe('A green glass bottle on a shelf');
	expect(byUrl.get(imageUrls[0])?.get('labels')).toBe('nudity');
	expect(byUrl.get(imageUrls[2])?.get('alt')).toBe('An old street sign against a wall');
	expect(byUrl.get(imageUrls[2])?.get('labels')).toBe('currents-ai-generated');
	expect(uploads.map((body) => body.get('collection'))).toEqual([collectionUri, collectionUri]);
	expect(uploads.map((body) => body.get('url'))).toEqual([galleryUrl, galleryUrl]);
	await expect(page.getByText('2 uploaded')).toBeVisible();
});

test.describe('phone preview and scrolling', () => {
	test.use({ viewport: { width: 390, height: 660 }, hasTouch: true, isMobile: true });

	test('holding a thumbnail previews it and fades follow the available scroll directions', async ({
		page
	}) => {
		const images = Array.from(
			{ length: 8 },
			(_, index) => `${APPVIEW}/img/page/${400 + index}.svg`
		);
		await mockUploadApi(page, images, 12);
		await page.goto('/upload');

		const title = page.getByRole('heading', { name: 'Upload images', exact: true });
		const pageBack = page.getByRole('button', { name: 'Go back', exact: true });
		await expect(title).toBeVisible({ timeout: 10000 });
		const titleBox = (await title.boundingBox())!;
		const backBox = (await pageBack.boundingBox())!;
		expect(titleBox.x).toBeGreaterThan(backBox.x + backBox.width);
		expect(
			Math.abs(titleBox.y + titleBox.height / 2 - (backBox.y + backBox.height / 2))
		).toBeLessThan(1);

		const bottomBar = page.locator('[data-mobile-bottom-bar]');
		const actions = page.locator('section[aria-labelledby="upload-step-heading"] footer');
		const backing = page.locator('[data-upload-actions-backing]');
		const expectActionsAboveBar = async () => {
			await expect(actions).toBeVisible();
			await expect(bottomBar).toBeVisible();
			await expect
				.poll(async () => {
					const barBox = (await bottomBar.boundingBox())!;
					const actionsBox = (await actions.boundingBox())!;
					return barBox.y - actionsBox.y - actionsBox.height;
				})
				.toBeGreaterThanOrEqual(8);
			const actionsBox = (await actions.boundingBox())!;
			const backingBox = (await backing.boundingBox())!;
			const viewport = page.viewportSize()!;
			expect(backingBox.x).toBeCloseTo(0);
			expect(backingBox.y).toBeCloseTo(actionsBox.y);
			expect(backingBox.width).toBeCloseTo(viewport.width);
			expect(backingBox.y + backingBox.height).toBeCloseTo(viewport.height);
			for (const side of ['top', 'right', 'bottom', 'left']) {
				await expect(actions).toHaveCSS(`border-${side}-width`, '1px');
			}
		};

		await findImages(page);
		await expectActionsAboveBar();

		const grid = page.getByRole('group', { name: 'Images found at this URL' });
		const fadeAtStart = /(?:transparent|rgba\(0, 0, 0, 0\)) 0(?:px|%)/;
		const fadeAtEnd = /(?:transparent|rgba\(0, 0, 0, 0\)) 100%/;
		await expect(grid).toHaveCSS('mask-image', fadeAtEnd);
		await expect(grid).not.toHaveCSS('mask-image', fadeAtStart);

		const first = page.getByRole('button', { name: /^Image 1(?:,|$)/ });
		const box = (await first.boundingBox())!;
		const client = await page.context().newCDPSession(page);
		await client.send('Input.dispatchTouchEvent', {
			type: 'touchStart',
			touchPoints: [{ x: box.x + box.width / 2, y: box.y + box.height / 2 }]
		});
		const viewer = page.getByRole('dialog', { name: 'Image viewer' });
		await expect(viewer).toBeVisible();
		await client.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
		await viewer.getByRole('button', { name: 'Close image viewer' }).click();
		await expect(viewer).toBeHidden();
		await expect(first).toHaveAttribute('aria-pressed', 'false');

		await grid.evaluate((element) => (element.scrollTop = element.scrollHeight));
		await expect(grid).toHaveCSS('mask-image', fadeAtStart);
		await expect(grid).not.toHaveCSS('mask-image', fadeAtEnd);
		for (let index = 1; index <= images.length; index++) {
			await page.getByRole('button', { name: new RegExp(`^Image ${index}(?:,|$)`) }).tap();
		}
		await expect(first).toHaveAttribute('aria-pressed', 'true');
		await page.getByRole('button', { name: 'Continue', exact: true }).click();
		await expectActionsAboveBar();

		const thumbnails = page.getByRole('group', { name: 'Images to describe' });
		await expect(thumbnails).toHaveCSS('mask-image', fadeAtEnd);
		await thumbnails.evaluate((element) => (element.scrollLeft = element.scrollWidth));
		await expect(thumbnails).toHaveCSS('mask-image', fadeAtStart);
		await expect(thumbnails).not.toHaveCSS('mask-image', fadeAtEnd);

		await page.getByRole('button', { name: 'Continue', exact: true }).click();
		await page.getByRole('button', { name: 'Continue without labels' }).click();
		const uploadArea = page.locator('[data-upload-step-scroll]');
		await uploadArea.evaluate((element) => (element.scrollTop = element.scrollHeight));
		await expect.poll(() => uploadArea.evaluate((element) => element.scrollTop)).toBeGreaterThan(0);
		expect((await title.boundingBox())!.y).toBeCloseTo(titleBox.y);
		await expectActionsAboveBar();
		const collections = page.getByRole('group', { name: 'Available collections' });
		await expect(collections).toHaveCSS('mask-image', fadeAtEnd);
		await collections.evaluate((element) => (element.scrollTop = element.scrollHeight));
		await expect(collections).not.toHaveCSS('mask-image', fadeAtEnd);
		const gaps = await collections.evaluate((element) => {
			const rows = element.querySelectorAll('button');
			const last = rows[rows.length - 1].getBoundingClientRect();
			const frame = element.parentElement!.getBoundingClientRect();
			return { bottom: frame.bottom - last.bottom, side: last.left - frame.left };
		});
		expect(gaps.bottom).toBe(gaps.side);
	});
});
