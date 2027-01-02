<script lang="ts">
	import Grid from '@lucide/svelte/icons/grid-2x2';
	import { resolve } from '$app/paths';
	import { isNative } from '$lib/platform';
	import { apiFetch } from '$lib/api';
	import * as Dialog from '$lib/components/ui/dialog';
	import { Button } from '$lib/components/ui/button';
	import { Input } from '$lib/components/ui/input';
	import { Textarea } from '$lib/components/ui/textarea';
	import { Label } from '$lib/components/ui/label';
	import CollectionCover from './collection-cover.svelte';
	import CollectionCoverPicker, { type CoverPick } from './collection-cover-picker.svelte';
	import { updateCollection } from '$lib/stores/collections.svelte';
	import type { CollectionView } from '$lib/types';

	interface Props {
		open: boolean;
		collection: CollectionView;
		onSaved?: (update: Partial<CollectionView>) => void;
	}

	let { open = $bindable(), collection, onSaved }: Props = $props();

	let editingCover = $state(false);
	let draft = $state<CoverPick[]>();
	let name = $state('');
	let description = $state('');
	let submitting = $state(false);
	let error = $state<string | null>(null);
	let needsLogin = $state(false);

	$effect(() => {
		if (open) {
			editingCover = false;
			draft = undefined;
			name = collection.name;
			description = collection.description ?? '';
			error = null;
			needsLogin = false;
		}
	});

	const custom = $derived(draft ? draft.length > 0 : collection.customCover);
	const rkey = $derived(collection.uri.split('/').pop() ?? '');

	async function submit(e: Event) {
		e.preventDefault();
		const trimmedName = name.trim();
		if (!trimmedName) {
			error = 'Name is required.';
			return;
		}
		submitting = true;
		error = null;
		needsLogin = false;
		try {
			const res = await apiFetch(`/api/collection/${rkey}`, {
				method: 'PUT',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({
					name: trimmedName,
					description: description.trim(),
					coverSaves: draft?.map((p) => p.uri)
				})
			});
			if (res.status === 401) {
				needsLogin = true;
				return;
			}
			if (!res.ok) {
				error = res.status === 400 ? await res.text() : `Failed to save (${res.status}).`;
				return;
			}
			const { cid, cover } = await res.json();
			const update: Partial<CollectionView> = {
				name: trimmedName,
				description: description.trim() || undefined,
				cid
			};
			if (cover) {
				update.customCover = !!cover.customCover;
				update.unavailableCoverCount = cover.unavailableCoverCount;
				update.previews = cover.previews;
			}
			updateCollection(collection.uri, update);
			onSaved?.(update);
			open = false;
		} catch {
			error = 'Network error. Please try again.';
		} finally {
			submitting = false;
		}
	}
</script>

<Dialog.Root bind:open>
	<!-- Keep the centered dialog and preview in place while the picker loads. -->
	<Dialog.Content class="flex h-[34rem] flex-col gap-4">
		<Dialog.Header>
			<Dialog.Title>{editingCover ? 'Edit cover' : 'Edit collection'}</Dialog.Title>
			<Dialog.Description class="sr-only">
				{editingCover
					? 'Choose up to four images. Select a preview image to make it first.'
					: 'Collections and saves are public.'}
			</Dialog.Description>
		</Dialog.Header>
		{#if editingCover}
			<CollectionCoverPicker
				{collection}
				{draft}
				onDone={(picks) => {
					draft = picks;
					editingCover = false;
				}}
				onCancel={() => (editingCover = false)}
			/>
		{:else}
			<form onsubmit={submit} class="flex flex-1 flex-col gap-4">
				<div class="flex flex-col items-center gap-3">
					{#if draft && !draft.length && collection.customCover}
						<div class="grid size-36 place-items-center rounded-3xl bg-muted text-muted-foreground">
							<Grid aria-label="Automatic cover" />
						</div>
					{:else}
						<CollectionCover
							editor
							class="size-36 rounded-3xl"
							previews={draft?.length ? draft : collection.previews}
							customCover={custom}
						/>
					{/if}
					<Button
						type="button"
						variant="outline"
						onclick={() => (editingCover = true)}
						disabled={submitting}>Edit cover</Button
					>
				</div>
				<div class="space-y-2">
					<Label for="collection-name">Name</Label>
					<Input
						id="collection-name"
						bind:value={name}
						maxlength={100}
						required
						disabled={submitting}
					/>
				</div>
				<div class="flex flex-1 flex-col gap-2">
					<Label for="collection-description">Description</Label>
					<Textarea
						id="collection-description"
						bind:value={description}
						maxlength={1000}
						class="field-sizing-fixed flex-1"
						disabled={submitting}
					/>
				</div>
				{#if needsLogin}
					<p role="alert" class="text-sm">
						Your session expired. <a
							class="font-medium underline"
							href={resolve('login')}
							target={isNative() ? undefined : '_blank'}
							rel="noopener">Sign in again</a
						> to save your changes.
					</p>
				{:else if error}
					<p class="text-sm text-destructive">{error}</p>
				{/if}
				<Dialog.Footer class="flex-row justify-end">
					<Button
						type="button"
						variant="outline"
						onclick={() => (open = false)}
						disabled={submitting}
					>
						Cancel
					</Button>
					<Button type="submit" disabled={submitting}>
						{submitting ? 'Saving…' : 'Save'}
					</Button>
				</Dialog.Footer>
			</form>
		{/if}
	</Dialog.Content>
</Dialog.Root>
