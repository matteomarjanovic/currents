<script lang="ts">
	import '../../layout.css';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { onMount } from 'svelte';
	import { apiFetch } from '$lib/api';
	import { ModeWatcher } from 'mode-watcher';
	import { Toaster } from '$lib/components/ui/sonner';

	let { children } = $props();

	let admin = $state(false);
	let checked = $state(false);

	onMount(async () => {
		try {
			const res = await apiFetch('/api/me/role');
			if (res.ok) {
				const data = (await res.json()) as { admin: boolean };
				admin = data.admin;
			}
		} catch {
			// appview unreachable; treat as no grant
		}
		checked = true;
		if (!admin) goto('/');
	});

	const navLinks = $derived([
		{ href: '/admin', label: 'Overview', exact: true },
		{ href: '/admin/stats', label: 'Stats', exact: false },
		{ href: '/admin/experiments', label: 'Experiments', exact: false },
		...(page.url.hostname === 'dev.currents.is'
			? [
					{ href: '/admin/dedup', label: 'Duplicates', exact: false },
					{ href: '/admin/pdq', label: 'PDQ', exact: false }
				]
			: [])
	]);
</script>

<ModeWatcher />

{#if !checked}
	<div class="flex min-h-screen items-center justify-center text-sm text-muted-foreground">
		Loading…
	</div>
{:else if !admin}
	<div class="flex min-h-screen items-center justify-center text-sm text-muted-foreground">
		Redirecting…
	</div>
{:else}
	<div class="min-h-screen">
		<header class="sticky top-0 z-10 border-b border-border bg-background/95 backdrop-blur">
			<div class="mx-auto flex max-w-6xl items-center justify-between gap-4 px-4 py-3">
				<div class="flex flex-wrap items-center gap-x-4 gap-y-1">
					<a href="/admin" class="text-sm font-semibold tracking-tight">Currents · admin</a>
					<nav class="flex flex-wrap items-center gap-1 text-sm">
						{#each navLinks as link (link.href)}
							{@const active = link.exact
								? page.url.pathname === link.href
								: page.url.pathname.startsWith(link.href)}
							<a
								href={link.href}
								class="rounded-md px-2 py-1 transition-colors hover:bg-muted {active
									? 'bg-muted font-medium'
									: 'text-muted-foreground'}"
							>
								{link.label}
							</a>
						{/each}
					</nav>
				</div>
				<span class="hidden text-xs text-muted-foreground sm:inline">admin</span>
			</div>
		</header>
		<main class="mx-auto max-w-6xl px-4 py-6">
			{@render children()}
		</main>
	</div>
{/if}

<Toaster />
