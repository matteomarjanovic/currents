<script lang="ts">
	import { onMount } from 'svelte';
	import {
		Check,
		ChevronLeft,
		ChevronRight,
		Expand,
		HelpCircle,
		Images,
		LoaderCircle,
		X
	} from '@lucide/svelte';
	import { apiFetch } from '$lib/api';
	import { Button } from '$lib/components/ui/button';

	const choices = [
		{ value: 'same', label: 'Same image', icon: Check },
		{ value: 'different', label: 'Different image', icon: X },
		{ value: 'unsure', label: 'Unsure', icon: HelpCircle }
	] as const;
	type Verdict = (typeof choices)[number]['value'];
	type Pair = { id: number; batch: number; left: string; right: string; verdict: Verdict | '' };

	let allPairs = $state<Pair[]>([]);
	let batches = $derived([...new Set(allPairs.map((p) => p.batch))]);
	let batch = $state(1);
	let pairs = $derived(allPairs.filter((p) => p.batch === batch));
	let index = $state(0);
	let current = $derived(pairs[index]);
	let reviewed = $derived(pairs.filter((p) => p.verdict).length);
	let loading = $state(true);
	let saving = $state(false);
	let error = $state('');
	let loaded = $state([false, false]);
	let ready = $derived(loaded.every(Boolean));
	let failed = $state(false);
	let finished = $state(false);
	let revision = $state(0);

	function show(i: number) {
		if (saving || i < 0 || i >= pairs.length) return;
		loaded = [false, false];
		failed = false;
		error = '';
		finished = false;
		index = i;
		revision++;
	}

	function selectBatch(value: number) {
		batch = value;
		const first = pairs.findIndex((p) => !p.verdict);
		show(Math.max(0, first));
		finished = first === -1;
	}

	async function load() {
		loading = true;
		error = '';
		try {
			const res = await apiFetch('/api/admin/dedup');
			if (!res.ok) throw new Error();
			allPairs = await res.json();
			if (allPairs.length) selectBatch(batches[0]);
		} catch {
			error = 'Could not load the review queue.';
		} finally {
			loading = false;
		}
	}

	onMount(() => {
		void load();
	});

	async function vote(verdict: Verdict) {
		if (saving || failed || !ready || !current || finished) return;
		saving = true;
		error = '';
		try {
			const res = await apiFetch(`/api/admin/dedup/${current.id}`, {
				method: 'PUT',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ verdict })
			});
			if (!res.ok) throw new Error();
			current.verdict = verdict;
		} catch {
			error = 'Could not save your decision. Choose again to retry.';
			return;
		} finally {
			saving = false;
		}
		const next = pairs.findIndex((p, i) => i > index && !p.verdict);
		const pending = next >= 0 ? next : pairs.findIndex((p) => !p.verdict);
		if (pending === -1) finished = true;
		else show(pending);
	}

	function shortcut(e: KeyboardEvent) {
		if (
			e.target instanceof HTMLSelectElement ||
			e.repeat ||
			e.altKey ||
			e.ctrlKey ||
			e.metaKey ||
			e.shiftKey ||
			!current ||
			finished
		)
			return;
		if (e.key === 'ArrowLeft') show(index - 1);
		else if (e.key === 'ArrowRight') show(index + 1);
		else if (['1', '2', '3'].includes(e.key)) void vote(choices[Number(e.key) - 1].value);
		else return;
		e.preventDefault();
	}
</script>

<svelte:head><title>Duplicate review · Currents</title></svelte:head>
<svelte:window onkeydown={shortcut} />

{#if loading}
	<p class="text-sm text-muted-foreground" role="status">Loading pairs…</p>
{:else if !pairs.length}
	<p class="mb-3 text-sm">{error || 'No pairs available to review.'}</p>
	<Button variant="outline" onclick={load}>Reload</Button>
{:else}
	<div class="mb-5 flex flex-wrap items-center justify-between gap-3">
		<div>
			<div class="flex flex-wrap items-center gap-3">
				<h1 class="text-2xl font-semibold tracking-tight">Duplicate review</h1>
				{#if batches.length > 1}
					<select
						aria-label="Review batch"
						class="rounded-md border bg-background px-2 py-1 text-sm"
						disabled={saving}
						value={batch}
						onchange={(e) => selectBatch(Number(e.currentTarget.value))}
					>
						{#each batches as number (number)}
							<option value={number}>Round {number}</option>
						{/each}
					</select>
				{/if}
			</div>
			<p class="mt-1 text-sm text-muted-foreground">
				Decisions save automatically and are used only to evaluate duplicate detection.
			</p>
		</div>
		{#if reviewed === pairs.length && !finished}
			<Button variant="outline" onclick={() => (finished = true)} disabled={saving}>Summary</Button>
		{/if}
		<div class="w-44">
			<p class="mb-1.5 text-sm tabular-nums" aria-live="polite">
				{reviewed} of {pairs.length} reviewed
			</p>
			<progress
				class="block h-1.5 w-full overflow-hidden rounded-full accent-foreground"
				value={reviewed}
				max={pairs.length}
			></progress>
		</div>
	</div>
	{#if finished}
		<div class="flex flex-col items-center gap-5 rounded-2xl border py-16">
			<Images class="size-8" />
			<h2 class="text-xl font-medium">All pairs reviewed</h2>
			<div class="flex flex-wrap justify-center gap-4">
				{#each choices as choice (choice.value)}
					{@const first = pairs.findIndex((p) => p.verdict === choice.value)}
					<Button variant="outline" disabled={first < 0} onclick={() => show(first)}>
						{choice.label} · {pairs.filter((p) => p.verdict === choice.value).length}
					</Button>
				{/each}
			</div>
			<Button onclick={() => show(0)}>Browse decisions</Button>
		</div>
	{:else if current}
		<div class="mb-3 flex items-center justify-between gap-2">
			<h2 class="font-medium">Are these the same image?</h2>
			<div class="flex items-center gap-1">
				<Button
					variant="ghost"
					size="icon"
					aria-label="Previous pair"
					disabled={saving || index === 0}
					onclick={() => show(index - 1)}><ChevronLeft /></Button
				>
				<span class="text-sm tabular-nums">{index + 1} / {pairs.length}</span>
				<Button
					variant="ghost"
					size="icon"
					aria-label="Next pair"
					disabled={saving || index === pairs.length - 1}
					onclick={() => show(index + 1)}><ChevronRight /></Button
				>
			</div>
		</div>
		{#key revision}
			<div class="grid grid-cols-2 gap-2 sm:gap-4">
				{#each [current.left, current.right] as src, i (src)}
					<a
						href={src}
						target="_blank"
						rel="noopener noreferrer"
						aria-label={`Open ${i ? 'right' : 'left'} original in a new tab`}
						class="group relative flex h-[clamp(210px,52svh,650px)] items-center justify-center overflow-hidden rounded-xl border bg-muted/50 max-sm:h-[34svh]"
					>
						{#if !loaded[i] && !failed}<LoaderCircle
								class="absolute size-5 animate-spin text-muted-foreground"
							/>{/if}
						<img
							class="relative h-full w-full object-contain"
							{src}
							alt={i ? 'Right comparison' : 'Left comparison'}
							onload={() => (loaded[i] = true)}
							onerror={() => (failed = true)}
						/>
						<span
							class="absolute right-2 bottom-2 rounded-full bg-background/90 p-2 shadow-sm transition-opacity sm:opacity-0 sm:group-hover:opacity-100 sm:group-focus:opacity-100"
							><Expand class="size-4" /></span
						>
					</a>
				{/each}
			</div>
		{/key}
		{#if failed}
			<div class="mt-3 flex items-center justify-center gap-2 text-sm" role="alert">
				Image unavailable. <Button variant="outline" onclick={() => show(index)}>Retry</Button>
			</div>
		{/if}
		<div class="mt-5 grid grid-cols-3 gap-2 sm:flex sm:justify-center sm:gap-3">
			{#each choices as choice, i (choice.value)}
				<Button
					variant={current.verdict === choice.value ? 'default' : 'outline'}
					aria-pressed={current.verdict === choice.value}
					class="h-12 px-1 text-xs sm:min-w-40 sm:px-5 sm:text-sm"
					disabled={saving || failed || !ready}
					onclick={() => vote(choice.value)}
				>
					<choice.icon class="hidden sm:block" />{choice.label}<kbd
						class="ml-1 hidden rounded border px-1.5 text-xs opacity-70 sm:inline">{i + 1}</kbd
					>
				</Button>
			{/each}
		</div>
		<p class="mx-auto mt-3 max-w-2xl text-center text-sm text-muted-foreground" role="status">
			{#if error}<span class="text-destructive">{error}</span>
			{:else if saving}Saving…
			{:else}Count resized or recompressed copies as the same. Treat changed text or colors as
				different. Open either image to inspect details.{/if}
		</p>
	{/if}
{/if}
