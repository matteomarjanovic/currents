// Only literal routes and fixed templates leave the browser. Unknown routes
// (including staff pages) stay private until deliberately added.
const publicPaths = new Set([
	'/',
	'/explore',
	'/explore/general',
	'/explore/personal',
	'/explore/collection',
	'/organize',
	'/login',
	'/login/extension',
	'/login/success',
	'/register',
	'/upload',
	'/import/pinterest',
	'/privacy',
	'/terms',
	'/refunds',
	'/support',
	'/support-us',
	'/share',
	'/share-target',
	'/blog',
	'/settings'
]);

export function stardustPath(path: string): string | undefined {
	if (publicPaths.has(path)) return path;
	const parts = path.split('/').filter(Boolean);
	if (parts[0] === 'explore' && parts[1] === 'collection' && parts[2])
		return '/explore/collection/:collection';
	if (parts[0] === 'organize' && parts[1] === 'collection')
		return '/organize/collection/:collection';
	if (parts[0] === 'search' && parts.length >= 3) return '/search/:type/:query';
	if (parts[0] === 'profile' && parts.length >= 2) {
		if (parts[2] === 'collection' && parts[3]) return '/profile/:actor/collection/:collection';
		if (parts[2] === 'save' && parts[3]) return '/profile/:actor/save/:save';
		return '/profile/:actor';
	}
	if (parts[0] === 'collection' && parts[1]) return '/collection/:collection';
	if (parts[0] === 'save' && parts[1]) return '/save/:save';
	if (parts[0] === 'settings') return '/settings';
	if (parts[0] === 'blog') return '/blog/:post';
}

export function trackingAllowed() {
	return (
		navigator.doNotTrack !== '1' &&
		!('globalPrivacyControl' in navigator && navigator.globalPrivacyControl === true)
	);
}
