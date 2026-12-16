<script lang="ts">
	// Pagina pubblica (nessuna guardia di sessione: è l'unica pagina che DEVE essere
	// raggiungibile senza autenticazione). Il pulsante "Accedi" è un <a href="/auth/login">
	// VERO, mai un goto(): /auth/login fa un redirect 302 reale verso Keycloak (Authorization
	// Code + PKCE), il browser deve davvero lasciare l'app — un goto() di SvelteKit tratterebbe
	// quell'URL come una rotta interna e non funzionerebbe.
	import { goto } from '$app/navigation';
	import { Button } from '#lib/components/ui/button/index.ts';
	import Mascot from '#lib/components/mascot.svelte';
	import { session } from '#lib/state/session.svelte.ts';

	// Chi arriva qui con una sessione già attiva (bookmark, tab rimasta apera da prima, …) non
	// deve rivedere la schermata di login: lo spostiamo subito su /condividi. Questa invece È
	// una navigazione client-side pura (nessun giro su Keycloak), quindi va bene goto().
	// session.status parte da 'unknown' e lo risolve il layout radice in modo asincrono:
	// l'effetto si ri-attiva da solo quando status cambia, non serve chiamare ensureLoaded()
	// di nuovo qui.
	$effect(() => {
		if (session.status === 'authenticated') {
			goto('/condividi');
		}
	});
</script>

<div class="flex min-h-[70vh] flex-col items-center justify-center gap-6 text-center">
	<Mascot variant="full" class="h-40 w-auto sm:h-56" />

	<div class="flex flex-col gap-2">
		<h1 class="text-3xl font-bold tracking-tight">Vaulty</h1>
		<p class="max-w-md text-muted-foreground">
			Condividi segreti che si autodistruggono dopo la lettura, e tieni le password del tuo
			team in un vault cifrato.
		</p>
	</div>

	<Button href="/auth/login" size="lg">Accedi</Button>
</div>
