import { page } from '$app/state';
import { apiFetch } from '$lib/api';
import { auth } from '$lib/stores/auth.svelte';
import { getImageContent, type SaveView } from '$lib/types';
import { distinctImages, type Comparison } from '$lib/pdq-preview';
import { SvelteMap } from 'svelte/reactivity';
import { untrack } from 'svelte';

let role: { did: string; admin: Promise<boolean> } | undefined;

function isAdmin(did: string) {
	if (role?.did !== did) {
		const admin = apiFetch('/api/me/role')
			.then(async (res) => res.ok && (await res.json()).admin === true)
			.catch(() => false);
		role = { did, admin };
	}
	return role.admin;
}

// Scope lookups to this grid. Never hold up rendering on the staging worker.
export function usePDQ(source: () => boolean | SaveView, items: () => SaveView[]) {
	const hashes = new SvelteMap<string, string | null>();
	const viewer = $derived(
		page.url.hostname === 'dev.currents.is' && page.url.searchParams.get('pdq') === 'preview'
			? auth.user?.did
			: undefined
	);
	const enabled = $derived(viewer && source());
	const reference = $derived(typeof enabled === 'object' && enabled ? enabled : undefined);
	function fingerprint(item: SaveView) {
		const image = getImageContent(item);
		return image && !item.labels?.length ? (hashes.get(image.blobCid) ?? undefined) : undefined;
	}

	$effect(() => {
		const did = viewer;
		if (!did || !enabled || !items().length) return;
		const candidates = reference ? [reference, ...items()] : items();
		const pending = candidates.filter((item) => {
			const image = getImageContent(item);
			return image && !item.labels?.length && !untrack(() => hashes.has(image.blobCid));
		});
		if (!pending.length) return;
		const controller = new AbortController();
		async function check(did: string) {
			if (!(await isAdmin(did)) || controller.signal.aborted) return;
			for (let i = 0; i < pending.length; i += 12) {
				const batch = pending.slice(i, i + 12);
				const res = await apiFetch('/api/admin/pdq?ranked=1', {
					method: 'POST',
					headers: { 'Content-Type': 'application/json' },
					body: JSON.stringify(batch.map((item) => item.uri)),
					signal: controller.signal
				});
				if (!res.ok) return;
				const data: Comparison = await res.json();
				if (controller.signal.aborted) return;
				for (const item of batch) {
					const cid = getImageContent(item)?.blobCid;
					if (cid) hashes.set(cid, data.hashes[cid]?.hash ?? null);
				}
			}
		}
		void check(did).catch(() => {
			// Navigation and worker failures leave unchecked items visible.
		});
		return () => controller.abort();
	});

	const filtered = $derived(
		enabled ? distinctImages(items(), fingerprint, reference && fingerprint(reference)) : items()
	);
	return {
		get items() {
			return filtered;
		}
	};
}
