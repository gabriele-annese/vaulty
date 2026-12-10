<script lang="ts">
	// "/" non ha contenuto proprio: è solo un dispatcher che manda l'utente dove serve in base
	// alla sessione. session.status parte da 'unknown' (lo risolve il layout radice in modo
	// asincrono) e questo effetto si ri-attiva da solo quando cambia — niente da chiamare qui
	// per "far partire" il caricamento, è già in corso.
	import { goto } from '$app/navigation';
	import { session } from '#lib/state/session.svelte.ts';

	$effect(() => {
		if (session.status === 'authenticated') {
			goto('/condividi');
		} else if (session.status === 'anonymous') {
			goto('/login');
		}
	});
</script>
