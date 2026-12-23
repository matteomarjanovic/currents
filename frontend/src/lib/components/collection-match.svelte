<script module lang="ts">
	export { highlighted };

	// One literal pattern drives both filtering and the highlighted substrings.
	export function collectionMatch(text: string) {
		const query = text.trim();
		return query
			? new RegExp('(' + query.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + ')', 'iu')
			: null;
	}
</script>

{#snippet highlighted(label: string, match: RegExp | null)}
	{#if match}
		{#each label.split(match) as part, i (i)}{#if i % 2}<strong>{part}</strong
				>{:else}{part}{/if}{/each}
	{:else}
		{label}
	{/if}
{/snippet}
