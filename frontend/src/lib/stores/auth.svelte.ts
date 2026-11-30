import { apiFetch } from '$lib/api';

export const auth = $state({
	user: null as { did: string; handle: string; displayName?: string; avatar?: string } | null,
	checked: false
});

let pendingCheck: Promise<void> | undefined;

// Prerendered pages resolve the viewer in the browser.
export function checkAuth() {
	if (auth.checked) return;
	return (pendingCheck ??= (async () => {
		try {
			const res = await apiFetch('/api/me');
			const viewer = res.ok ? await res.json() : null;
			if (!auth.checked) auth.user = viewer;
		} catch {
			// Keep public pages usable when appview is unreachable.
		} finally {
			auth.checked = true;
			pendingCheck = undefined;
		}
	})());
}
