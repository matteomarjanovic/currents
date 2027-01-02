import { apiFetch } from '$lib/api';
import type { OrganizeCollectionSort } from '$lib/organize-collections';
import { DEFAULT_SAVE_SUGGESTION_MODE, type SaveSuggestionMode } from '$lib/save-suggestion';

export type LastSaveRemovalAction = 'move-to-profile' | 'delete';
export type LastSaveRemovalPreference = 'ask' | LastSaveRemovalAction;

// Reactive viewer preferences for UI/rendering behavior. Server-backed so they
// follow the user across browsers and devices (web + mobile). Distinct from
// moderation-prefs, which gate content visibility.
interface Prefs {
	postLinkApp: string;
	// Autoplay animated GIFs. When false, GIFs render frozen at their first frame
	// and play on hover (see save-image.svelte).
	gifAutoplay: boolean;
	organizeCollectionSort: OrganizeCollectionSort;
	organizeSidebarAutoClose: boolean;
	saveSuggestionMode: SaveSuggestionMode;
	lastSaveRemovalAction: LastSaveRemovalPreference;
}

// Defaults mirror the appview DB column defaults (migrations 042, 048, 050, 052, and 053).
const DEFAULTS: Prefs = {
	postLinkApp: '',
	gifAutoplay: true,
	organizeCollectionSort: 'name',
	organizeSidebarAutoClose: false,
	saveSuggestionMode: DEFAULT_SAVE_SUGGESTION_MODE,
	lastSaveRemovalAction: 'ask'
};

export const preferences = $state<Prefs>({ ...DEFAULTS });
export const preferencesLoaded = $state({ value: false });

export async function loadPreferences() {
	try {
		const res = await apiFetch(`/api/preferences`);
		if (!res.ok) return;
		const data = (await res.json()) as Partial<Prefs>;
		if (typeof data.gifAutoplay === 'boolean') preferences.gifAutoplay = data.gifAutoplay;
		if (data.organizeCollectionSort === 'name' || data.organizeCollectionSort === 'recent') {
			preferences.organizeCollectionSort = data.organizeCollectionSort;
		}
		if (typeof data.organizeSidebarAutoClose === 'boolean') {
			preferences.organizeSidebarAutoClose = data.organizeSidebarAutoClose;
		}
		if (
			data.saveSuggestionMode === 'last-used' ||
			data.saveSuggestionMode === 'recommended' ||
			data.saveSuggestionMode === 'recommended-then-last-used'
		) {
			preferences.saveSuggestionMode = data.saveSuggestionMode;
		}
		if (
			data.lastSaveRemovalAction === 'ask' ||
			data.lastSaveRemovalAction === 'move-to-profile' ||
			data.lastSaveRemovalAction === 'delete'
		) {
			preferences.lastSaveRemovalAction = data.lastSaveRemovalAction;
		}
		preferences.postLinkApp = data.postLinkApp ?? '';
		preferencesLoaded.value = true;
	} catch {
		// best-effort; the defaults remain in effect until a later load
	}
}

async function persist() {
	try {
		await apiFetch(`/api/preferences`, {
			method: 'PUT',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify({
				gifAutoplay: preferences.gifAutoplay,
				organizeCollectionSort: preferences.organizeCollectionSort,
				organizeSidebarAutoClose: preferences.organizeSidebarAutoClose,
				saveSuggestionMode: preferences.saveSuggestionMode,
				lastSaveRemovalAction: preferences.lastSaveRemovalAction
			})
		});
	} catch {
		// best-effort; will resync from the server on next load
	}
}

export function setGifAutoplay(val: boolean) {
	preferences.gifAutoplay = val; // optimistic
	void persist();
}

export function setOrganizeCollectionSort(val: OrganizeCollectionSort) {
	preferences.organizeCollectionSort = val; // optimistic
	void persist();
}

export function setOrganizeSidebarAutoClose(val: boolean) {
	preferences.organizeSidebarAutoClose = val; // optimistic
	void persist();
}

export function setSaveSuggestionMode(val: SaveSuggestionMode) {
	preferences.saveSuggestionMode = val; // optimistic
	void persist();
}

export function setLastSaveRemovalAction(val: LastSaveRemovalPreference) {
	preferences.lastSaveRemovalAction = val; // optimistic
	void persist();
}

export async function setPostLinkApp(postLinkApp: string) {
	const previous = preferences.postLinkApp;
	preferences.postLinkApp = postLinkApp;
	try {
		const res = await apiFetch('/api/preferences', {
			method: 'PUT',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify({ postLinkApp })
		});
		if (!res.ok) throw new Error();
		return true;
	} catch {
		preferences.postLinkApp = previous;
		return false;
	}
}
