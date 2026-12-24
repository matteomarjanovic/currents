<script lang="ts">
	import { onMount } from 'svelte';
	import { RefreshCw, Play, Pause, Square, TriangleAlert } from '@lucide/svelte';
	import { apiFetch } from '$lib/api';
	import { Button } from '$lib/components/ui/button';
	import { Input } from '$lib/components/ui/input';
	import { Switch } from '$lib/components/ui/switch';
	import * as Card from '$lib/components/ui/card';
	import * as AlertDialog from '$lib/components/ui/alert-dialog';
	import {
		diagnostics,
		saveDifference,
		type Experiment,
		type Report,
		type Arm
	} from '$lib/admin-experiment';
	import Trend from './trend.svelte';

	const endpoint = '/api/admin/experiments';
	let experiment = $state<Experiment>();
	let report = $state<Report>();
	let control = $derived(experiment?.control);
	let arms = $derived(report?.arms);
	let totals = $derived(
		arms
			? [
					['Assigned viewers', arms[0].users],
					['Exposed viewers', arms[0].exposed + arms[1].exposed],
					['Views', (arms[0].views ?? 0) + (arms[1].views ?? 0)],
					['Saves', (arms[0].saves ?? 0) + (arms[1].saves ?? 0)]
				]
			: []
	);
	let warnings = $derived(arms ? diagnostics(arms) : []);
	let difference = $derived(arms && saveDifference(arms));
	let traffic = $state(100);
	let refreshing = $state(false);
	let saving = $state(false);
	let stopping = $state(false);
	let error = $state('');
	let commandError = $state('');

	async function refresh() {
		if (refreshing || saving || stopping) return;
		refreshing = true;
		try {
			const res = await apiFetch(endpoint);
			if (!res.ok) throw new Error('Unable to load experiment controls.');
			const next: Experiment = await res.json();
			if (next.control.revision !== control?.revision) traffic = next.control.traffic;
			experiment = next;
			if (next.control.state !== 'ready') {
				const metrics = await apiFetch(`${endpoint}/${next.definition.key}`);
				if (!metrics.ok)
					throw new Error('Unable to update measurements. Controls are still available.');
				report = await metrics.json();
			}
			error = '';
		} catch (e) {
			error = String(e);
		} finally {
			refreshing = false;
		}
	}

	async function change(action: 'start' | 'pause' | 'resume' | 'stop' | 'exclusion') {
		if (!experiment || saving || refreshing) return;
		const { definition, control } = experiment;
		saving = true;
		stopping = false;
		commandError = '';
		try {
			const personal = action === 'exclusion';
			const body = personal
				? { excludeSelf: !control.excludeSelf }
				: {
						action,
						revision: control.revision,
						traffic: action === 'start' || action === 'resume' ? traffic : undefined
					};
			const res = await apiFetch(`${endpoint}/${personal ? 'exclusion' : definition.key}`, {
				method: 'PUT',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify(body)
			});
			if (res.status === 409)
				commandError =
					'Another admin changed this experiment. Review its current state before trying again.';
			else if (!res.ok)
				commandError = personal
					? 'Could not change your experiment participation.'
					: `Could not ${action} the experiment (${res.status}).`;
		} catch {
			commandError = 'Could not confirm the change. Check the current state before trying again.';
		} finally {
			saving = false;
			await refresh();
		}
	}

	onMount(() => {
		void refresh();
		const timer = window.setInterval(() => {
			if (!document.hidden) void refresh();
		}, 60000);
		return () => window.clearInterval(timer);
	});

	function duration(seconds: number) {
		if (seconds < 60) return '<1 min';
		if (seconds < 3600) return `${Math.floor(seconds / 60)} min`;
		if (seconds < 86400)
			return `${Math.floor(seconds / 3600)}h ${Math.floor((seconds % 3600) / 60)}m`;
		return `${Math.floor(seconds / 86400)}d ${Math.floor((seconds % 86400) / 3600)}h`;
	}
	function timestamp(value: string | null) {
		return value
			? new Date(value).toLocaleString('en', {
					day: 'numeric',
					month: 'short',
					hour: '2-digit',
					minute: '2-digit',
					hour12: false,
					timeZone: 'UTC'
				}) + ' UTC'
			: '—';
	}
	function count(value: number | null) {
		return (value ?? 0).toLocaleString();
	}
	function number(value: number | null, unit = '') {
		return value == null ? '—' : value.toLocaleString() + unit;
	}
	const metrics: [string, (arm: Arm) => string][] = [
		['Assigned viewers', (a) => count(a.assigned)],
		['Exposed viewers', (a) => count(a.exposed)],
		[
			'Exposure rate',
			(a) => (a.assigned ? ((100 * a.exposed) / a.assigned).toFixed(1) + '%' : '—')
		],
		['Feed starts', (a) => count(a.starts)],
		['Pages served', (a) => count(a.pages)],
		['Empty pages', (a) => count(a.empty_pages)],
		['Pages with activity', (a) => count(a.pages_with_action)],
		['Images delivered', (a) => count(a.delivered)],
		['Views', (a) => count(a.views)],
		['Detail opens', (a) => count(a.opens)],
		['Saves', (a) => count(a.saves)],
		['Positions with actions but no view', (a) => count(a.actions_without_dwell)],
		['Repeat views', (a) => number(a.repeat_view_pct, '%')],
		['Sources per viewed run', (a) => number(a.mean_sources_per_run)],
		['Server p95', (a) => number(a.p95_ms, ' ms')],
		['Last page', (a) => timestamp(a.last_page)],
		['Last interaction', (a) => timestamp(a.last_action)]
	];
	const outcomes: typeof metrics = [
		['Viewers with 7 days', (a) => count(a.mature_users)],
		['Unique saves per viewer', (a) => number(a.mean_saves_7d)],
		['Viewers who saved', (a) => number(a.saver_pct, '%')],
		['Returned after 24 hours', (a) => number(a.return_pct, '%')]
	];
</script>

<svelte:head><title>Experiments · Currents</title></svelte:head>

{#snippet comparison(title: string, rows: typeof metrics)}
	<table class="w-full table-fixed text-sm tabular-nums">
		<caption class="pb-3 text-left text-base font-semibold">{title}</caption>
		<thead
			><tr class="text-xs text-muted-foreground">
				<th scope="col" class="w-[46%] pb-2 text-left font-medium">Metric</th>
				<th scope="col" class="pb-2 text-right font-medium"
					><span class="mr-1 inline-block size-2 rounded-full bg-teal-600 dark:bg-teal-400"
					></span>A</th
				>
				<th scope="col" class="pb-2 text-right font-medium"
					><span class="mr-1 inline-block size-2 rounded-full bg-indigo-500 dark:bg-indigo-400"
					></span>B</th
				>
			</tr></thead
		>
		<tbody>
			{#each rows as [label, format] (label)}
				<tr class="border-t"
					><th scope="row" class="py-2 text-left font-normal text-muted-foreground">{label}</th>
					{#each arms ?? [] as arm (arm.variant)}
						<td class="py-2 pl-1 text-right font-medium wrap-anywhere">{format(arm)}</td>
					{/each}
				</tr>
			{/each}
		</tbody>
	</table>
{/snippet}

<div class="flex flex-col gap-5">
	<header class="flex flex-wrap items-center justify-between gap-2">
		<h1 class="text-xl font-semibold tracking-tight">Experiments</h1>
		<div class="flex items-center gap-3">
			{#if report}<span class="hidden text-xs text-muted-foreground sm:inline"
					>Updated {timestamp(report.asOf)}</span
				>{/if}
			<Button size="sm" variant="outline" onclick={refresh} disabled={refreshing || saving}
				><RefreshCw class={refreshing ? 'animate-spin' : ''} />Refresh</Button
			>
		</div>
	</header>

	{#if commandError || error}
		<div role="alert" class="rounded-xl border border-amber-500/30 bg-amber-500/5 p-3 text-sm">
			{commandError}
			{error}
			{error && report ? 'Showing the last available report.' : ''}
		</div>
	{/if}
	{#if experiment && control}
		<Card.Root class="gap-4 px-5 sm:px-6">
			<div class="flex flex-wrap items-center gap-3">
				<span class="text-xs font-medium text-muted-foreground"
					>{experiment.definition.surface} · A/A</span
				>
				<span
					role="status"
					class="inline-flex items-center gap-1.5 rounded-full bg-muted px-2.5 py-1 text-xs font-medium"
				>
					<span
						class={[
							'size-2 rounded-full',
							control.state === 'running'
								? 'bg-emerald-500'
								: control.state === 'paused'
									? 'bg-amber-500'
									: 'bg-muted-foreground'
						]}
					></span>
					{{ ready: 'Ready', running: 'Running', paused: 'Paused', stopped: 'Stopped' }[
						control.state
					]}
				</span>
			</div>
			<div>
				<h2 class="text-xl font-semibold">{experiment.definition.name}</h2>
				<p class="mt-1 max-w-2xl text-sm text-muted-foreground">
					{experiment.definition.hypothesis}
				</p>
			</div>
			<div class="flex flex-wrap items-center justify-between gap-3 border-t pt-4">
				<div class="text-sm">
					<p class="font-medium">
						50% A · 50% B {control.startedAt ? ' · ' + control.traffic + '% traffic' : ''}
					</p>
					<p class="mt-1 text-xs text-muted-foreground">
						{#if control.startedAt}
							Started {timestamp(control.startedAt)} · {duration(control.activeSeconds)} active
						{:else}
							Choose the share of eligible viewers to measure.
						{/if}
					</p>
				</div>
				<div class="flex flex-wrap items-center gap-2">
					{#if control.state === 'ready' || control.state === 'paused'}
						<label class="flex items-center gap-1.5"
							>Traffic <Input
								class="w-20"
								type="number"
								min={1}
								max={100}
								step={1}
								bind:value={traffic}
								disabled={saving}
							/>%</label
						>
						<Button
							onclick={() => change(control?.state === 'ready' ? 'start' : 'resume')}
							disabled={saving ||
								refreshing ||
								!Number.isInteger(traffic) ||
								traffic < 1 ||
								traffic > 100}><Play />{control.state === 'ready' ? 'Start' : 'Resume'}</Button
						>
					{:else if control.state === 'running'}
						<Button
							variant="outline"
							onclick={() => change('pause')}
							disabled={saving || refreshing}><Pause />Pause</Button
						>
					{/if}
					{#if control.state === 'paused' || control.state === 'running'}
						<Button
							variant="destructive"
							disabled={saving || refreshing}
							onclick={() => (stopping = true)}><Square />Stop</Button
						>
					{:else if control.state === 'stopped'}
						<p class="text-xs text-muted-foreground">Stopped {timestamp(control.changedAt)}</p>
					{/if}
				</div>
			</div>
			<div class="flex items-center justify-between gap-4 border-t pt-4">
				<div class="space-y-1">
					<label class="text-sm font-medium" for="exclude-self"
						>Exclude my account from experiments</label
					>
					<p class="text-xs text-muted-foreground" id="exclude-self-help">
						{#if control.excludeSelf}
							Your activity is excluded across devices. Turning this off restores any results still
							within the 30-day window.
						{:else}
							Skip new measurements and hide your past activity from reports. Your feed stays the
							same.
						{/if}
					</p>
				</div>
				<Switch
					id="exclude-self"
					aria-describedby="exclude-self-help"
					disabled={saving || refreshing}
					bind:checked={() => control?.excludeSelf ?? false, () => change('exclusion')}
				/>
			</div>
		</Card.Root>
		{#if control.state === 'ready'}
			<section
				class="rounded-3xl border border-dashed px-6 py-10 text-center text-sm text-muted-foreground"
			>
				<h2 class="mb-1 text-base font-medium text-foreground">Measurement is off</h2>
				<p>Start the baseline to compare views, opens and saves. The ranking stays the same.</p>
				<p>Seven-day results require a full week of uninterrupted measurement.</p>
			</section>
		{:else if arms && report}
			<div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
				{#each totals as [label, value] (label)}
					<Card.Root class="gap-1 px-5 py-4"
						><span class="text-xs text-muted-foreground">{label}</span><strong
							class="text-2xl font-semibold tabular-nums">{value.toLocaleString()}</strong
						></Card.Root
					>
				{/each}
			</div>
			{#each warnings as warning (warning)}
				<div
					role="alert"
					class="flex items-center gap-2 rounded-xl border border-amber-500/30 bg-amber-500/5 p-3 text-sm"
				>
					<TriangleAlert class="size-4 shrink-0 text-amber-600" />{warning}
				</div>
			{/each}
			<Trend rows={report.daily} />
			<div class="grid items-start gap-5 lg:grid-cols-2">
				<Card.Root class="gap-3 px-5">
					{@render comparison('Delivery and engagement', metrics)}
					<p class="text-xs text-muted-foreground">
						A view requires 50% visibility for 500 ms. A fast open or save also counts as exposure.
						Each image position counts once per action per page.
					</p>
				</Card.Root>
				<div class="grid gap-5">
					<Card.Root class="gap-3 px-5">
						<h2 class="text-base font-semibold">Assignment checks</h2>
						{#if arms[0].users}
							<div class="flex h-2 overflow-hidden rounded-full">
								{#each arms as arm (arm.variant)}
									<span
										class={arm.variant === 'a'
											? 'bg-teal-600 dark:bg-teal-400'
											: 'bg-indigo-500 dark:bg-indigo-400'}
										style:flex={arm.assigned}
									></span>
								{/each}
							</div>
							<div class="flex justify-between tabular-nums">
								{#each arms as arm (arm.variant)}
									<span
										>{arm.variant.toUpperCase()}
										{((100 * arm.assigned) / (arms[0].assigned + arms[1].assigned)).toFixed(
											1
										)}%</span
									>
								{/each}
							</div>
							<p class="text-xs text-muted-foreground">
								Split |z| {number(arms[0].split_abs_z)} · Viewers in both groups {arms[0]
									.crossovers}. Investigate a score of 3 or higher or any overlap.
							</p>
						{:else}<p class="text-muted-foreground">No measured viewers yet.</p>{/if}
					</Card.Root>
					<Card.Root class="gap-3 px-5">
						{@render comparison('Seven-day outcomes', outcomes)}
						{#if difference}
							<p>
								Difference in unique saves per viewer (B − A) <strong
									>{difference.delta.toFixed(3)}</strong
								>. Approximate 95% confidence interval [{difference.low.toFixed(3)}, {difference.high.toFixed(
									3
								)}].
							</p>
							{#if difference.low > 0 || difference.high < 0}<p
									class="text-amber-700 dark:text-amber-400"
								>
									The interval excludes zero. Check measurement differences between these identical
									groups.
								</p>{/if}
						{:else}
							<p class="text-xs text-muted-foreground">
								The confidence interval needs at least 30 viewers with seven days of data per group
								and variation in saves.
							</p>
						{/if}
						<p class="text-xs text-muted-foreground">
							Only viewers with seven uninterrupted days since first exposure qualify. A return
							means another interaction between 24 hours and seven days.
						</p>
					</Card.Root>
				</div>
			</div>
			<p class="text-xs text-muted-foreground">
				Last 30 days · Updated {timestamp(report.asOf)} · Refreshes every minute while visible.
			</p>
		{:else if !error}<p class="text-sm text-muted-foreground">Loading measurements…</p>{/if}
	{:else if !error}<p class="text-sm text-muted-foreground">Loading experiments…</p>{/if}
</div>
<AlertDialog.Root bind:open={stopping}>
	<AlertDialog.Content>
		<AlertDialog.Header>
			<AlertDialog.Title>Stop this baseline permanently?</AlertDialog.Title>
			<AlertDialog.Description
				>Stopping ends measurement for this experiment key. Results remain available for the rest of
				their 30-day retention period. Pause instead if you plan to resume.</AlertDialog.Description
			>
		</AlertDialog.Header>
		<AlertDialog.Footer>
			<AlertDialog.Cancel>Cancel</AlertDialog.Cancel>
			<AlertDialog.Action onclick={() => change('stop')}>Stop permanently</AlertDialog.Action>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>
