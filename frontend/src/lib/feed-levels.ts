// Discovery feed levels. The personalization dimension lives in the route
// (/explore/<slug>) rather than a query param; `value` is what getFeed expects
// as `personalized`. Anything other than Discover (value 0) needs a logged-in
// viewer to rank against.
export const FEED_LEVELS = [
	{ slug: 'personal', value: 1, label: 'For you', noiseIntensity: 0.5 },
	{ slug: 'general', value: 0, label: 'Discover', noiseIntensity: 3 }
] as const;

export type FeedLevel = (typeof FEED_LEVELS)[number];
export type FeedLevelSlug = FeedLevel['slug'];

export const findFeedLevel = (slug: string | undefined): FeedLevel | undefined =>
	FEED_LEVELS.find((l) => l.slug === slug);
