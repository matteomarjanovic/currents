<script lang="ts">
	import '../layout.css';
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { ModeWatcher } from 'mode-watcher';
	import { isNative } from '$lib/platform';
	import { auth, checkAuth } from '$lib/stores/auth.svelte';
	import TopBar from '$lib/components/top-bar.svelte';
	import LoginDialog from '$lib/components/login-dialog.svelte';
	import { Toaster } from '$lib/components/ui/sonner';

	let { children } = $props();

	// App Store rules forbid selling digital goods in-app through an external processor, so this
	// page (external Polar checkout) is hidden from the native apps entirely, same as /organize
	// while it's preview-gated.
	onMount(() => {
		if (isNative()) {
			goto(resolve(''));
			return;
		}
		void checkAuth();
	});
</script>

<ModeWatcher />

<TopBar user={auth.user} site authPending={!auth.checked} fadeContent />

{@render children()}

<!-- This route is outside (with-navbar)/(without-navbar), so it has to mount the
     login prompt itself — the tier buttons raise it for logged-out visitors. -->
<LoginDialog />

<Toaster />
