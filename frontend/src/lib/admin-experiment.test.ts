import { expect, it } from 'vitest';
import { diagnostics, dailySeries, saveDifference, type Arm } from './admin-experiment';

it('keeps days and groups without activity at zero', () => {
	const record = { assigned: 3, views: 10, opens: 2, saves: 1 };
	expect(
		dailySeries(
			[
				{ ...record, day: '2026-03-28', variant: 'a' },
				{ ...record, day: '2026-03-30', variant: 'b' }
			],
			'opens'
		)
	).toEqual([
		{ day: '2026-03-28', a: 2, b: 0 },
		{ day: '2026-03-29', a: 0, b: 0 },
		{ day: '2026-03-30', a: 0, b: 2 }
	]);
	expect(dailySeries([], 'views')).toEqual([]);
});

it('flags imbalances, crossovers and missing impressions separately', () => {
	const a = {
		variant: 'a',
		crossovers: 1,
		split_abs_z: 3,
		pages: 12,
		delivered: 100,
		empty_pages: 2,
		views: 0
	} as Arm;
	const b = { variant: 'b', pages: 10, delivered: 0, empty_pages: 10 } as Arm;
	expect(diagnostics([a, b])).toHaveLength(4);
	expect(diagnostics([{ ...a, views: 100, recent_pages: 10, recent_views: 0 }, b])).toContainEqual(
		expect.stringContaining('past hour')
	);
	expect(
		diagnostics([
			{ ...a, crossovers: 0, split_abs_z: 0, views: 1 },
			{ ...b, pages: 0 }
		])
	).toEqual([]);
});

it('compares means per viewer only after sufficient uninterrupted follow-up', () => {
	const a = { mature_users: 100, mean_saves_7d: 2, sd_saves_7d: 1 } as Arm;
	const b = { ...a, mean_saves_7d: 3 };
	expect(saveDifference([a, { ...b, mature_users: 29 }])).toBeUndefined();
	expect(saveDifference([a, b])?.low).toBeCloseTo(1 - 1.96 * Math.sqrt(0.02));
	expect(saveDifference([a, b])?.high).toBeCloseTo(1 + 1.96 * Math.sqrt(0.02));
});
