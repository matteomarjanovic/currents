<script lang="ts">
	import { apiFetch } from '$lib/api';
	import FollowScopeDialog from './follow-scope-dialog.svelte';
	import { Button } from '$lib/components/ui/button';
	import * as Dialog from '$lib/components/ui/dialog';
	import { Textarea } from '$lib/components/ui/textarea';
	import { toast } from 'svelte-sonner';

	let {
		did,
		handle,
		action = $bindable('')
	}: {
		did: string;
		handle: string;
		action?: string;
	} = $props();

	let reason = $state('');
	let busy = $state(false);
	let reauthorize = $state(false);

	async function submit() {
		if (busy) return;
		const block = action === 'block';
		busy = true;
		try {
			const response = await apiFetch(
				block ? '/api/block' : '/xrpc/com.atproto.moderation.createReport',
				{
					method: 'POST',
					headers: { 'Content-Type': 'application/json' },
					body: JSON.stringify(
						block
							? { subject: did }
							: {
									subject: { $type: 'com.atproto.admin.defs#repoRef', did },
									reasonType: 'com.atproto.moderation.defs#reasonOther',
									reason: reason.trim()
								}
					)
				}
			);
			if (!response.ok) {
				const fault = await response.json().catch(() => null);
				if (fault?.error === 'ScopeMissing') {
					reauthorize = true;
					return;
				}
				throw new Error();
			}
			action = '';
			reason = '';
			if (block) window.location.replace('/');
			else toast.success('Report sent');
		} catch {
			toast.error(block ? 'Could not block this account.' : 'Could not send your report.');
		} finally {
			busy = false;
		}
	}
</script>

<Dialog.Root
	open={!!action && !reauthorize}
	onOpenChange={(open) => {
		if (!open && !busy) {
			action = '';
			reason = '';
		}
	}}
>
	<Dialog.Content>
		<Dialog.Header>
			<Dialog.Title>{action === 'block' ? 'Block' : 'Report'} @{handle}?</Dialog.Title>
			<Dialog.Description>
				{#if action === 'block'}
					You won’t see each other’s content or be able to interact on Currents. They won’t be
					notified. Your block is public on the AT Protocol.
				{:else}
					Describe what happened for the Currents moderation team.
				{/if}
			</Dialog.Description>
		</Dialog.Header>
		{#if action === 'report'}
			<Textarea aria-label="Report details" maxlength={1000} bind:value={reason} />
		{/if}
		<Dialog.Footer>
			<Button
				variant="outline"
				disabled={busy}
				onclick={() => {
					action = '';
					reason = '';
				}}>Cancel</Button
			>
			<Button
				variant={action === 'block' ? 'destructive' : 'default'}
				disabled={busy || (action === 'report' && !reason.trim())}
				onclick={submit}
			>
				{action === 'block' ? 'Block user' : 'Send report'}
			</Button>
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>

<FollowScopeDialog
	bind:open={reauthorize}
	description="Sign in again to grant Currents permission to create and remove public block records on your AT Protocol account."
/>
