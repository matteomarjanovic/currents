import { defineParams } from '@sveltejs/kit/params';

export const params = defineParams({
	organize(source) {
		if (
			!source ||
			source === 'unsorted' ||
			/^collection\/(?:did:[^/]+\/)?[a-zA-Z0-9._~:-]+$/.test(source)
		)
			return source;
	}
});
