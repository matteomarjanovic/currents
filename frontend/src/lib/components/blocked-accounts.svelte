<script lang="ts">
	import { onMount } from 'svelte';
	import { apiFetch } from '$lib/api';
	import FollowScopeDialog from './follow-scope-dialog.svelte';
	import { Button } from '$lib/components/ui/button';
	import { auth } from '$lib/stores/auth.svelte';
	import * as Avatar from '$lib/components/ui/avatar';
	import { toast } from 'svelte-sonner';

	type Block = { uri: string; did: string; handle: string; displayName?: string; avatar?: string };
	let accounts = $state<Block[]>([]);
	let loading = $state(true);
	let failed = $state(false);
	let busy = $state(false);
	let reauthorize = $state(false);

	async function load() {
		loading = true;
		failed = false;
		try {
			const res = await apiFetch('/xrpc/is.currents.graph.getBlocks');
			if (!res.ok) throw new Error();
			accounts = (await res.json()).blocks;
		} catch {
			failed = true;
		} finally {
			loading = false;
		}
	}
	onMount(() => {
		void load();
	});

	async function unblock(account: Block) {
		const prefix = `at://${auth.user?.did}/is.currents.graph.block/`;
		if (busy || !account.uri.startsWith(prefix) || !window.confirm(`Unblock @${account.handle}?`))
			return;
		busy = true;
		try {
			const res = await apiFetch(
				'/api/block/' + encodeURIComponent(account.uri.slice(prefix.length)),
				{ method: 'DELETE' }
			);
			if (!res.ok) {
				if (res.status === 403) {
					reauthorize = true;
					return;
				}
				throw new Error();
			}
			accounts = accounts.filter((item) => item.uri !== account.uri);
			toast.success('User unblocked');
		} catch {
			toast.error('Could not unblock this account.');
		} finally {
			busy = false;
		}
	}
</script>

<section class="flex flex-col gap-3">
	<h3 class="text-sm font-medium">Blocked accounts</h3>
	{#if loading}
		<p class="text-sm text-muted-foreground">Loading blocked accounts…</p>
	{:else if failed}
		<Button variant="outline" onclick={load}>Retry loading blocked accounts</Button>
	{:else}
		{#each accounts as account (account.uri)}
			<div class="flex items-center gap-3">
				<Avatar.Root>
					{#if account.avatar}<Avatar.Image src={account.avatar} alt="" />{/if}
					<Avatar.Fallback>{account.handle.slice(0, 1)}</Avatar.Fallback>
				</Avatar.Root>
				<div class="min-w-0 flex-1 truncate text-sm">
					{account.displayName || account.handle}
					<div class="truncate text-muted-foreground">@{account.handle}</div>
				</div>
				<Button size="sm" variant="outline" disabled={busy} onclick={() => unblock(account)}
					>Unblock</Button
				>
			</div>
		{:else}
			<p class="text-sm text-muted-foreground">No blocked accounts</p>
		{/each}
	{/if}
</section>

<FollowScopeDialog
	bind:open={reauthorize}
	description="Sign in again to grant Currents permission to create and remove public block records on your AT Protocol account."
/>
