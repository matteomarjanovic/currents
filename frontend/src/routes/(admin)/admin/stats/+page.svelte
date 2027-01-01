<script lang="ts">
	import { onMount } from 'svelte';
	import { RefreshCw } from '@lucide/svelte';
	import { apiFetch } from '$lib/api';
	import * as Button from '$lib/components/ui/button';
	import * as Chart from '$lib/components/ui/chart';
	import * as Card from '$lib/components/ui/card';
	import * as Select from '$lib/components/ui/select';
	import { scaleUtc } from 'd3-scale';
	import { BarChart, LineChart } from 'layerchart';
	import { bucketLabel, changeLabel, statsSeries, type Stats } from '$lib/stats';

	const ranges = ['24h', '7d', '30d', '90d', '1y', 'all'];
	const intervals = { hour: 'Hourly', day: 'Daily', week: 'Weekly', month: 'Monthly' };
	const metrics = [
		{ key: 'activeUsers', label: 'Active users', color: '#0d9488' },
		{ key: 'saves', label: 'Saves', color: '#3b82f6' },
		{ key: 'registrations', label: 'New registrations', color: '#8b5cf6' },
		{ key: 'totalUsers', label: 'Registered users', color: '#8b5cf6' },
		{ key: 'resaves', label: 'Resaves', color: '#3b82f6' },
		{ key: 'collections', label: 'Collections created', color: '#0d9488' }
	] as const;

	let range = $state('30d');
	let stats = $state.raw<Stats | null>(null);
	let loading = $state(true);
	let error = $state('');
	let request: AbortController | undefined;

	async function load(window: string, interval = '') {
		request?.abort();
		request = new AbortController();
		const { signal } = request;
		range = window;
		loading = true;
		error = '';
		try {
			const res = await apiFetch(`/api/admin/stats?window=${window}&interval=${interval}`, {
				signal
			});
			if (!res.ok) throw new Error(`Could not load stats (${res.status})`);
			const data: Stats = await res.json();
			if (!signal.aborted) stats = data;
		} catch (e) {
			if (!signal.aborted) {
				stats = null;
				error = String(e);
			}
		} finally {
			if (!signal.aborted) loading = false;
		}
	}

	onMount(() => {
		void load(range);
		return () => request?.abort();
	});

	const points = $derived(stats ? statsSeries(stats) : []);
	const ticks = $derived(
		points.filter((_, i) => i % Math.ceil(points.length / 4) === 0).map((p) => p.date)
	);
	const compact = new Intl.NumberFormat('en-US', { notation: 'compact', maximumFractionDigits: 1 });
	const timestamp = new Intl.DateTimeFormat('en-US', {
		month: 'short',
		day: 'numeric',
		year: 'numeric',
		hour: '2-digit',
		minute: '2-digit',
		hourCycle: 'h23',
		timeZone: 'UTC'
	});
</script>

<svelte:head>
	<title>Stats · Currents</title>
</svelte:head>

<div class="flex flex-col gap-5">
	<header class="flex flex-wrap items-center justify-between gap-3">
		<h1 class="text-xl font-semibold tracking-tight">Stats</h1>
		<div class="flex flex-wrap items-center gap-2">
			<div class="flex rounded-full bg-muted p-1" role="group" aria-label="Time window">
				{#each ranges as value (value)}
					<button
						class="h-8 rounded-full px-2.5 text-sm font-medium transition-colors sm:px-3 {range ===
						value
							? 'bg-background shadow-sm'
							: 'text-muted-foreground hover:text-foreground'}"
						aria-pressed={range === value}
						onclick={() => load(value)}>{value === 'all' ? 'All time' : value}</button
					>
				{/each}
			</div>
			{#if stats}
				<Select.Root
					type="single"
					value={stats.interval}
					disabled={loading || stats.intervals.length === 1}
					onValueChange={(v) => {
						if (v) void load(range, v);
					}}
				>
					<Select.Trigger aria-label="Aggregation interval"
						>{intervals[stats.interval]}</Select.Trigger
					>
					<Select.Content>
						{#each stats.intervals as interval (interval)}
							<Select.Item value={interval} label={intervals[interval]}
								>{intervals[interval]}</Select.Item
							>
						{/each}
					</Select.Content>
				</Select.Root>
			{/if}
			<Button.Root
				variant="outline"
				size="icon"
				aria-label="Refresh stats"
				disabled={loading}
				onclick={() => load(range, stats?.interval)}
			>
				<RefreshCw class={loading ? 'animate-spin' : ''} />
			</Button.Root>
		</div>
	</header>

	{#if error}
		<div
			role="alert"
			class="flex items-center justify-between gap-2 rounded-xl border border-destructive/30 bg-destructive/5 p-3 text-sm"
		>
			{error}
			<Button.Root size="sm" onclick={() => load(range)}>Retry</Button.Root>
		</div>
	{:else if loading}
		<div role="status" class="py-10 text-center text-sm text-muted-foreground">Loading stats…</div>
	{:else if stats}
		{@const interval = stats.interval}
		{#snippet tooltip()}
			<Chart.Tooltip labelFormatter={(d: Date) => bucketLabel(d, interval, true)} />
		{/snippet}
		{@const xAxis = {
			ticks,
			format: (d: Date) =>
				interval === 'hour' && range === '7d' ? bucketLabel(d, 'day') : bucketLabel(d, interval)
		}}
		{@const yAxis = {
			ticks: 4,
			format: (v: number) =>
				Number.isInteger(v) ? (v < 10000 ? v.toLocaleString() : compact.format(v)) : ''
		}}
		<div class="space-y-1 text-sm text-muted-foreground">
			<p class="font-medium text-foreground">
				{timestamp.formatRange(new Date(stats.start), new Date(stats.end))} UTC
				{#if stats.previous}<span class="ml-1 inline-block text-muted-foreground"
						>vs. previous period</span
					>{/if}
			</p>
			<p>
				Active users created at least one save, collection or section. Each user counts once per
				interval and once in the window total.
			</p>
		</div>

		<div class="grid gap-5 md:grid-cols-2">
			{#each metrics as metric (metric.key)}
				{@const { key, label, color } = metric}
				{@const value = key === 'totalUsers' ? stats.totalUsers : stats.current[key]}
				{@const previous = key === 'totalUsers' ? null : stats.previous?.[key]}
				<Card.Root class="min-w-0 gap-4 rounded-3xl shadow-sm">
					<Card.Header>
						<h2 class="font-medium">{label}</h2>
						<div class="flex flex-wrap items-baseline gap-x-3 gap-y-1 tabular-nums">
							<span class="text-3xl font-semibold tracking-tight">{value.toLocaleString()}</span>
							{#if previous != null && previous > 0}
								<span
									class="text-sm font-medium {value > previous
										? 'text-teal-700 dark:text-teal-400'
										: 'text-muted-foreground'}"
								>
									{changeLabel(value, previous)}
								</span>
								<span class="text-xs text-muted-foreground">{previous.toLocaleString()} prior</span>
							{:else if previous === 0}
								<span class="text-xs text-muted-foreground">0 prior</span>
							{:else if key === 'totalUsers'}
								<span class="text-xs text-muted-foreground">Cumulative</span>
							{/if}
						</div>
					</Card.Header>
					<Card.Content class="px-4">
						{#if !value}
							<p class="grid h-44 place-items-center text-sm text-muted-foreground">
								No activity in this window
							</p>
						{:else}
							<Chart.Container config={{ [key]: metric }} class="aspect-auto h-44 w-full">
								{#if key === 'totalUsers' && points.length > 1}
									<LineChart
										data={points}
										x="date"
										xScale={scaleUtc()}
										yDomain={[
											Math.max(0, stats.totalUsers - Math.max(4, stats.current.registrations)),
											stats.totalUsers + 1
										]}
										series={[{ key, label, color }]}
										props={{
											xAxis,
											yAxis: {
												...yAxis,
												format: (v: number) => (Number.isInteger(v) ? v.toLocaleString() : '')
											},
											spline: { strokeWidth: 2 }
										}}
										{tooltip}
									/>
								{:else}
									<BarChart
										data={points}
										x="date"
										series={[{ key, label, color }]}
										props={{ xAxis, yAxis, bars: { stroke: 'none', rounded: 'none' } }}
										{tooltip}
									/>
								{/if}
							</Chart.Container>
						{/if}
					</Card.Content>
				</Card.Root>
			{/each}
		</div>

		<p class="text-sm text-muted-foreground">
			Based on currently indexed records, including imports. Deletions can change past counts. Saves
			include resaves and collections include sections. Weeks start on Monday. First and last
			intervals may be partial.
		</p>
		<details>
			<summary class="cursor-pointer text-sm font-medium">View data by {interval}</summary>
			<div class="mt-3 overflow-x-auto">
				<table class="w-full text-right text-sm whitespace-nowrap tabular-nums">
					<thead>
						<tr class="border-b text-muted-foreground">
							<th class="p-2 text-left">Interval (UTC)</th>
							{#each metrics as metric (metric.key)}<th class="p-2">{metric.label}</th>{/each}
						</tr>
					</thead>
					<tbody>
						{#each points as point (point.date)}
							<tr class="border-b">
								<th class="p-2 text-left font-normal">{bucketLabel(point.date, interval, true)}</th>
								{#each metrics as metric (metric.key)}<td class="p-2"
										>{point[metric.key].toLocaleString()}</td
									>{/each}
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		</details>
	{/if}
</div>
