export type Experiment = {
	definition: { key: string; name: string; surface: string; hypothesis: string };
	control: {
		excludeSelf: boolean;
		state: 'ready' | 'running' | 'paused' | 'stopped';
		revision: number;
		traffic: number;
		startedAt: string | null;
		changedAt: string;
		activeSeconds: number;
	};
};

export type Metric = 'assigned' | 'views' | 'opens' | 'saves';
export type Day = { day: string; variant: 'a' | 'b' } & Record<Metric, number>;
export type Arm = {
	variant: 'a' | 'b';
	users: number;
	crossovers: number;
	split_abs_z: number | null;
	assigned: number;
	exposed: number;
	mature_users: number;
	last_page: string | null;
	last_action: string | null;
} & Record<
	| 'pages'
	| 'recent_pages'
	| 'recent_views'
	| 'starts'
	| 'empty_pages'
	| 'delivered'
	| 'p95_ms'
	| 'pages_with_action'
	| 'views'
	| 'opens'
	| 'saves'
	| 'actions_without_dwell'
	| 'repeat_view_pct'
	| 'mean_sources_per_run'
	| 'mean_saves_7d'
	| 'sd_saves_7d'
	| 'saver_pct'
	| 'return_pct',
	number | null
>;

export type Report = { asOf: string; arms: [Arm, Arm]; daily: Day[] };

export function dailySeries(rows: Day[], metric: Metric) {
	if (!rows.length) return [];
	const end = Date.parse(rows[rows.length - 1].day);
	const days = [];
	for (let ms = Date.parse(rows[0].day); ms <= end; ms += 86400000) {
		const day = new Date(ms).toISOString().slice(0, 10);
		const point = { day, a: 0, b: 0 };
		for (const row of rows) if (row.day === day) point[row.variant] = row[metric];
		days.push(point);
	}
	return days;
}

export function diagnostics([a, b]: [Arm, Arm]) {
	const warnings = [];
	if (a.crossovers)
		warnings.push(`${a.crossovers} viewers appeared in both groups. Check assignment stability.`);
	if ((a.split_abs_z ?? 0) >= 3)
		warnings.push(
			'The viewer split is unusually far from 50/50. Check assignment before comparing results.'
		);
	for (const arm of [a, b]) {
		const name = arm.variant.toUpperCase();
		if ((arm.pages ?? 0) >= 10 && !arm.delivered)
			warnings.push(`Group ${name} has returned only empty pages. Check feed retrieval.`);
		if ((arm.pages ?? 0) - (arm.empty_pages ?? 0) >= 10 && !arm.views)
			warnings.push(
				`Group ${name} has delivered at least ten nonempty pages without a recorded view. Check browser event delivery.`
			);
		else if ((arm.recent_pages ?? 0) >= 10 && !arm.recent_views)
			warnings.push(
				`Group ${name} has served at least ten nonempty pages in the past hour without a recorded view.`
			);
	}
	return warnings;
}

// Unpaired normal approximation on participant-level means. Skip small samples
// and zero variance rather than implying precision where there is none.
export function saveDifference([a, b]: [Arm, Arm]) {
	if (
		a.mature_users < 30 ||
		b.mature_users < 30 ||
		a.mean_saves_7d == null ||
		b.mean_saves_7d == null ||
		a.sd_saves_7d == null ||
		b.sd_saves_7d == null
	)
		return;
	const se = Math.sqrt(a.sd_saves_7d ** 2 / a.mature_users + b.sd_saves_7d ** 2 / b.mature_users);
	if (!se) return;
	const delta = b.mean_saves_7d - a.mean_saves_7d;
	return { delta, low: delta - 1.96 * se, high: delta + 1.96 * se };
}
