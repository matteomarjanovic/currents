// Own records need only their key. Keep the owner for shared collections and saves
// from other accounts, whose keys may coincide with one of ours.
export function recordKey(uri: string, viewerDID: string) {
	const [, , did, , key] = uri.split('/');
	return did === viewerDID ? key : `${did}/${key}`;
}

export function recordUri(key: string, type: 'collection' | 'save', viewerDID: string) {
	if (!key || key.startsWith('at://')) return key;
	const [owner, record] = key.split('/');
	return `at://${record ? owner : viewerDID}/is.currents.feed.${type}/${record ?? owner}`;
}
