export type Granularity = 'hour' | 'day' | 'week' | 'month';
type Counts = {
	activeUsers: number;
	registrations: number;
	saves: number;
	resaves: number;
	collections: number;
};
export type Stats = {
	start: string;
	end: string;
	interval: Granularity;
	intervals: Granularity[];
	totalUsers: number;
	current: Counts;
	previous: Counts | null;
	buckets: (Counts & { date: string })[];
};

// Weeks begin on Monday, matching PostgreSQL's date_trunc in UTC.
function truncate(d: Date, g: Granularity): Date {
	if (g === 'hour') return new Date(Math.floor(+d / 3600000) * 3600000);
	if (g === 'month') return new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), 1));
	const midnight = new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()));
	if (g === 'week') midnight.setUTCDate(midnight.getUTCDate() - ((midnight.getUTCDay() + 6) % 7));
	return midnight;
}

function nextBucket(d: Date, g: Granularity): Date {
	if (g === 'month') return new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + 1, 1));
	const hours = g === 'week' ? 168 : g === 'day' ? 24 : 1;
	return new Date(+d + hours * 3600000);
}

// Counts are already distinct at the selected interval. Only fill the gaps,
// including quiet periods at either edge of the selected window.
export function statsSeries(stats: Stats) {
	const { start, end, interval } = stats;
	const buckets = new Map(stats.buckets.map((b) => [Date.parse(b.date), b]));
	let totalUsers = stats.totalUsers - stats.current.registrations;
	const points = [];
	const endTime = Date.parse(end);
	for (
		let date = truncate(new Date(start), interval);
		+date < endTime;
		date = nextBucket(date, interval)
	) {
		const counts = buckets.get(+date) ?? {
			activeUsers: 0,
			registrations: 0,
			saves: 0,
			resaves: 0,
			collections: 0
		};
		totalUsers += counts.registrations;
		points.push({ ...counts, date, totalUsers });
	}
	return points;
}

export function changeLabel(value: number, previous: number) {
	if (value === previous) return 'No change';
	return (value / previous - 1).toLocaleString('en-US', {
		style: 'percent',
		signDisplay: 'always',
		maximumFractionDigits: 1
	});
}

export function bucketLabel(date: Date, interval: Granularity, full = false) {
	const base = date.toLocaleDateString('en-US', {
		timeZone: 'UTC',
		month: 'short',
		day: interval === 'month' ? undefined : 'numeric',
		year: full ? 'numeric' : interval === 'month' ? '2-digit' : undefined
	});
	if (interval === 'hour') {
		const hour = date.toISOString().slice(11, 16);
		return full ? `${base}, ${hour} UTC` : hour;
	}
	return full && interval === 'week' ? `Week of ${base}` : base;
}
