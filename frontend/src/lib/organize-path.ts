import { auth } from './stores/auth.svelte';

// Own records need only their key. Keep the owner for shared collections and saves
// from other accounts, whose keys may coincide with one of ours.
export function organizeRecordKey(uri: string) {
	const [, , did, , key] = uri.split('/');
	return did === auth.user?.did ? key : `${did}/${key}`;
}

export function organizeRecordUri(key: string, type: 'collection' | 'save') {
	if (!key || key.startsWith('at://')) return key;
	const [owner, record] = key.split('/');
	return `at://${record ? owner : auth.user!.did}/is.currents.feed.${type}/${record ?? owner}`;
}

export function organizeCollectionPath(uri: string) {
	return uri ? `/organize/collection/${organizeRecordKey(uri)}` : '/organize';
}
