<script lang="ts">
	// /vault non ha un contenuto proprio: è solo il punto di ingresso che +layout.svelte
	// intercetta per il flusso di sblocco. Una volta sbloccato non ha senso restare su
	// questa rotta "vuota" — si va sempre alla vista di default (il vault personale).
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';

	onMount(() => {
		goto('/vault/personale', { replaceState: true });
	});
</script>
