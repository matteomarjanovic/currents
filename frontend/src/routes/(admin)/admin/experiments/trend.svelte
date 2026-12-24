<script lang="ts">
	import { dailySeries, type Day, type Metric } from '$lib/admin-experiment';
	import * as Card from '$lib/components/ui/card';

	let { rows }: { rows: Day[] } = $props();
	const metrics = { assigned: 'Viewers', views: 'Views', opens: 'Opens', saves: 'Saves' };
	let metric = $state<Metric>('views');
	let selected = $state('');
	let days = $derived(dailySeries(rows, metric));
	let current = $derived(days.find((d) => d.day === selected) ?? days[days.length - 1]);
	let peak = $derived(Math.max(1, ...days.flatMap((d) => [d.a, d.b])));
	const date = (day: string) =>
		new Date(day).toLocaleDateString('en', { day: 'numeric', month: 'short', timeZone: 'UTC' });
</script>

<Card.Root class="gap-4 px-5">
	<div class="flex flex-wrap items-center justify-between gap-3">
		<h2 class="text-base font-semibold">Daily activity</h2>
		<div class="flex gap-0.5 rounded-full bg-muted p-1" role="group" aria-label="Chart metric">
			{#each Object.entries(metrics) as [key, label] (key)}
				<button
					class="rounded-full px-2.5 py-1 text-xs font-medium text-muted-foreground aria-pressed:bg-background aria-pressed:text-foreground aria-pressed:shadow-sm"
					aria-pressed={metric === key}
					onclick={() => (metric = key as Metric)}>{label}</button
				>
			{/each}
		</div>
	</div>
	{#if current}
		<div class="flex items-center gap-4 text-sm tabular-nums">
			<span class="text-muted-foreground">{date(current.day)} UTC</span>
			<span
				><i class="mr-1 inline-block size-2 rounded-full bg-teal-600 dark:bg-teal-400"></i>A
				<b>{current.a.toLocaleString()}</b></span
			>
			<span
				><i class="mr-1 inline-block size-2 rounded-full bg-indigo-500 dark:bg-indigo-400"></i>B
				<b>{current.b.toLocaleString()}</b></span
			>
		</div>
		<div class="flex gap-2">
			<div
				class="flex h-40 flex-col justify-between text-right text-xs text-muted-foreground tabular-nums"
			>
				<span>{peak.toLocaleString()}</span><span>0</span>
			</div>
			<div class="min-w-0 flex-1">
				<div
					class="relative flex h-40 border-y border-dashed"
					role="group"
					aria-label={`Daily ${metrics[metric].toLowerCase()}`}
				>
					<div class="pointer-events-none absolute inset-x-0 top-1/2 border-t border-dashed"></div>
					{#each days as d (d.day)}
						<button
							class="relative flex h-full flex-1 items-end justify-center gap-px rounded-sm hover:bg-muted/70 aria-pressed:bg-muted/50"
							aria-label={`${d.day}, A ${d.a}, B ${d.b}`}
							aria-pressed={d.day === current.day}
							onmouseenter={() => (selected = d.day)}
							onfocus={() => (selected = d.day)}
							onclick={() => (selected = d.day)}
						>
							<span
								class="w-1/3 max-w-7 rounded-t-sm bg-teal-600 dark:bg-teal-400"
								style:height={`${(100 * d.a) / peak}%`}
							></span>
							<span
								class="w-1/3 max-w-7 rounded-t-sm bg-indigo-500 dark:bg-indigo-400"
								style:height={`${(100 * d.b) / peak}%`}
							></span>
						</button>
					{/each}
				</div>
				<div class="mt-2 flex text-xs text-muted-foreground">
					{#each days as d, i (d.day)}
						<span class="relative h-4 flex-1">
							{#if i === 0 || i === days.length - 1 || (days.length > 4 && i === Math.floor(days.length / 2))}
								<span
									class={[
										'absolute whitespace-nowrap',
										days.length === 1 || (i > 0 && i < days.length - 1)
											? 'left-1/2 -translate-x-1/2'
											: i === 0
												? 'left-0'
												: 'right-0'
									]}>{date(d.day)}</span
								>
							{/if}
						</span>
					{/each}
				</div>
			</div>
		</div>
		<p class="text-xs text-muted-foreground">
			Grouped by the day the page was served. The first and last days may be partial.
		</p>
	{:else}
		<p class="text-sm text-muted-foreground">
			Daily counts will appear after the first page is measured.
		</p>
	{/if}
</Card.Root>
