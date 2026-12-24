import { auth } from './stores/auth.svelte';
import { recordKey } from './record-path';

export function organizeCollectionPath(uri: string) {
	return uri ? `/organize/collection/${recordKey(uri, auth.user!.did)}` : '/organize';
}
