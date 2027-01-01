import { expect, it } from 'vitest';
import { statsSeries, type Stats } from './stats';

const counts = { activeUsers: 3, saves: 12, resaves: 4, collections: 1, registrations: 2 };
const stats: Stats = {
	start: '2026-12-27T00:00:00Z',
	end: '2027-01-05T13:00:00Z',
	interval: 'week',
	intervals: ['week'],
	totalUsers: 10,
	current: counts,
	previous: null,
	buckets: [{ date: '2026-12-28T00:00:00Z', ...counts }]
};

it('includes partial UTC weeks and carries earlier registrations through quiet weeks', () => {
	const rows = statsSeries(stats);
	expect(rows.map((r) => [r.date.toISOString().slice(0, 10), r.activeUsers, r.totalUsers])).toEqual(
		[
			['2026-12-21', 0, 8],
			['2026-12-28', 3, 10],
			['2027-01-04', 0, 10]
		]
	);
});

it('includes the starting hour and excludes the exact end boundary', () => {
	const rows = statsSeries({
		...stats,
		start: '2026-12-27T23:15:00Z',
		end: '2026-12-28T01:00:00Z',
		interval: 'hour'
	});
	expect(rows.map((r) => r.saves)).toEqual([0, 12]);
});

it('uses calendar months across leap day', () => {
	const rows = statsSeries({
		...stats,
		start: '2024-01-31T23:00:00Z',
		end: '2024-03-01T01:00:00Z',
		interval: 'month',
		buckets: []
	});
	expect(rows.map((r) => r.date.toISOString().slice(0, 10))).toEqual([
		'2024-01-01',
		'2024-02-01',
		'2024-03-01'
	]);
});
