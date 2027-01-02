// These clients use the same post permalinks as the clipper's Bluesky adapters.
const postApps = [
	['bsky.app', 'Bluesky'],
	['mu.social', 'Mu'],
	['witchsky.app', 'Witchsky'],
	['blacksky.community', 'Blacksky'],
	['northsky.app', 'Northsky'],
	['anisota.net', 'Anisota'],
	['tokimeki.blue', 'Tokimeki']
] as const;

export interface SourcePreview {
	uri: string;
	cid: string;
	status: 'ok' | 'changed' | 'unknown' | 'unavailable' | 'restricted';
	handle?: string;
	displayName?: string;
	avatar?: string;
	text?: string;
}

export function sourceLinks(uri: string, web: URL | null, lastPostApp: string, handle?: string) {
	const match =
		/^at:\/\/(did:[a-z0-9]+:[a-zA-Z0-9._:%-]+)\/([a-zA-Z0-9.-]+)\/([a-zA-Z0-9._~:-]+)$/.exec(uri);
	if (!match || ['.', '..'].includes(match[3])) return null;
	const [, did, ns, key] = match;
	const record = { label: 'PDSls', href: 'https://pdsls.dev/' + uri };
	const host = web?.hostname ?? '';
	const site = (domain: string) => host === domain || host.endsWith('.' + domain);
	const post = ns === 'app.bsky.feed.post';
	const path = '/profile/' + did + '/post/' + key;
	const apps = post
		? postApps.map(([host, label]) => ({ host, label, href: 'https://' + host + path }))
		: [];
	if (post) {
		// The client where the image was saved and the viewer's last choice
		// are independent. Never turn an arbitrary URL into a trusted app link.
		const original = apps.find(
			(a) =>
				web?.origin === 'https://' + a.host &&
				(web.pathname === path ||
					(handle && web.pathname === '/profile/' + handle + '/post/' + key))
		);
		const primary = apps.find((a) => a.host === lastPostApp) ?? original ?? apps[0];
		return {
			record,
			apps,
			primary,
			kind: 'Post',
			original: original?.label,
			extra: original ? null : web
		};
	}
	const article = ['site.standard.document', 'blog.pckt.document', 'pub.leaflet.document'].includes(
		ns
	);
	const photo = ns === 'social.grain.photo';
	const profile = ns === 'app.bsky.actor.profile';
	const app =
		photo && host === 'grain.social'
			? 'Grain'
			: article && site('leaflet.pub')
				? 'Leaflet'
				: article && site('offprint.app')
					? 'Offprint'
					: article && site('pckt.blog')
						? 'Pckt'
						: host;
	const kind = photo ? 'Photo' : article ? 'Article' : profile ? 'Profile' : 'AT Protocol record';
	const primary = web ? { label: app, href: web.href } : record;
	return {
		record,
		apps,
		primary,
		kind,
		standardSite: ns === 'site.standard.document',
		extra: null
	};
}
