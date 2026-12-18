import { apiFetch } from '$lib/api';
import { auth } from '$lib/stores/auth.svelte';
import type { LabelView, PreviewItem } from '$lib/types';
import { resolveVisibility } from '$lib/moderation-visibility';

export type AdultVisibility = 'show' | 'blur' | 'hide';
export type AiVisibility = 'show' | 'hide';

export type AdultKey = 'porn' | 'sexual' | 'nudity' | 'graphicMedia';

interface Prefs {
	porn: AdultVisibility;
	sexual: AdultVisibility;
	nudity: AdultVisibility;
	graphicMedia: AdultVisibility;
	aiGenerated: AiVisibility;
}

const DEFAULTS: Prefs = {
	porn: 'hide',
	sexual: 'hide',
	nudity: 'hide',
	graphicMedia: 'hide',
	aiGenerated: 'show'
};

function isAdult(v: unknown): v is AdultVisibility {
	return v === 'show' || v === 'blur' || v === 'hide';
}
function isAi(v: unknown): v is AiVisibility {
	return v === 'show' || v === 'hide';
}

/**
 * Reactive viewer preferences for moderation rendering. Server-backed so they
 * follow the user across browsers and devices. Consumed by <LabeledMedia>
 * (blur + badge) and the upstream filter via shouldHide().
 */
export const modPrefs = $state<Prefs>({ ...DEFAULTS });
export const modPrefsLoaded = $state({ value: false, did: '' });

export async function loadModerationPrefs() {
	const did = auth.user?.did;
	if (!did) return;
	if (modPrefsLoaded.did !== did) {
		modPrefsLoaded.value = false;
		Object.assign(modPrefs, DEFAULTS);
	}
	try {
		const res = await apiFetch(`/api/moderation/prefs`);
		if (!res.ok) return;
		const data = (await res.json()) as Partial<Prefs>;
		if (auth.user?.did !== did) return;
		if (isAdult(data.porn)) modPrefs.porn = data.porn;
		if (isAdult(data.sexual)) modPrefs.sexual = data.sexual;
		if (isAdult(data.nudity)) modPrefs.nudity = data.nudity;
		if (isAdult(data.graphicMedia)) modPrefs.graphicMedia = data.graphicMedia;
		if (isAi(data.aiGenerated)) modPrefs.aiGenerated = data.aiGenerated;
		modPrefsLoaded.did = did;
		modPrefsLoaded.value = true;
	} catch {
		// best-effort; the defaults remain in effect until a later load
	}
}

async function persist(values: Partial<Prefs>) {
	try {
		await apiFetch(`/api/moderation/prefs`, {
			method: 'PUT',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify(values)
		});
	} catch {
		// best-effort; will resync from the server on next load
	}
}

export function setAdult(key: AdultKey, val: AdultVisibility) {
	modPrefs[key] = val; // optimistic
	void persist({ ...modPrefs });
}

export function setAi(val: AiVisibility) {
	modPrefs.aiGenerated = val; // optimistic
	void persist({ aiGenerated: val });
}

// ─────────────────────────────────────────────────────────────────────────────
// Resolution helpers used by LabeledMedia (blur/badge) and MasonryGrid + save
// detail (upstream filter).

/**
 * Map an atproto label value to the viewer's chosen visibility under the
 * current prefs. Unknown / non-moderation labels return 'show' (no-op).
 *
 * Special cases:
 *  - `!hide` (takedown): always 'hide' regardless of prefs (defense in depth;
 *    backend usually filters these at the SQL layer first).
 *  - `currents-ai-generated`: AiVisibility is 2-state; "show" is treated as
 *    show, "hide" as hide. Blur is not an option for AI.
 */
// The preferences actually in force for the current viewer: a logged-in user's
// own prefs, or the safe logged-out defaults for unauthenticated visitors (which
// also covers the brief window before auth resolves — erring on the side of
// hiding). Reads `auth.user` reactively, so visibility recomputes on login/logout.
function activePrefs(): Prefs {
	if (!auth.user || modPrefsLoaded.did !== auth.user.did || !modPrefsLoaded.value) return DEFAULTS;
	return modPrefs;
}

/**
 * True while the viewer's own preferences aren't known yet — auth is still
 * resolving, or it resolved to a logged-in user whose prefs haven't arrived.
 *
 * Rendering labeled content under the DEFAULTS during that window is wrong in
 * both directions: a viewer who set an axis to "show" watches their feed unblur
 * a beat later, and one who set it to "hide" gets a glimpse of what they asked
 * never to see. <LabeledMedia> holds the image back until this clears — the tile
 * keeps its reserved box and dominant-color background until the image lands.
 * Collection previews default to hiding sensitive images until preferences load.
 */
export function prefsPending(): boolean {
	return !auth.checked || (!!auth.user && !modPrefsLoaded.value);
}

export function visibilityFor(labelVal: string): 'show' | 'blur' | 'hide' {
	const prefs = activePrefs();
	switch (labelVal) {
		case '!hide':
			return 'hide';
		case '!warn':
			return 'hide';
		case 'currents-nsfw-suspected':
		case 'porn':
			return prefs.porn;
		case 'sexual':
			return prefs.sexual;
		case 'nudity':
			return prefs.nudity;
		case 'currents-violence-suspected':
		case 'graphic-media':
			return prefs.graphicMedia;
		case 'currents-ai-generated-suspected':
		case 'currents-ai-generated':
			return prefs.aiGenerated;
		default:
			return 'show';
	}
}

/**
 * Whether a save should be filtered out of the user's view entirely (no card,
 * no image fetch). Called by MasonryGrid and save-detail.
 */
function provisionalValues(categories: string[] = []) {
	return categories.map((key) =>
		['nsfw', 'violence', 'ai-generated'].includes(key) ? `currents-${key}-suspected` : '!warn'
	);
}

export function shouldHide(labels?: LabelView[], categories?: string[]): boolean {
	if (!labels?.length && !categories?.length) return false;
	// Never drop a card on a guess: while prefs are pending the tile stays (empty,
	// see prefsPending) so the grid doesn't reflow around a provisional decision.
	if (prefsPending()) return false;
	return effectiveVisibility(labels, categories) === 'hide';
}

export function effectiveVisibility(labels?: LabelView[], categories?: string[]): AdultVisibility {
	return resolveVisibility(visibilityFor, !!auth.user, labels, provisionalValues(categories));
}

export function previewVisibility(preview: PreviewItem): AdultVisibility {
	return resolveVisibility(visibilityFor, !!auth.user, preview.externalLabels, [
		...(preview.labels ?? []),
		...provisionalValues(preview.suspectedCategories)
	]);
}
