<script lang="ts">
	// Pagina pubblica (nessuna guardia di sessione: è l'unica pagina che DEVE essere
	// raggiungibile senza autenticazione). Il pulsante "Accedi" è un <a href="/auth/login">
	// VERO, mai un goto(): /auth/login fa un redirect 302 reale verso Keycloak (Authorization
	// Code + PKCE), il browser deve davvero lasciare l'app — un goto() di SvelteKit tratterebbe
	// quell'URL come una rotta interna e non funzionerebbe.
	import { goto } from '$app/navigation';
	import { Button } from '#lib/components/ui/button/index.ts';
	import PointCloud from '#lib/components/vantage/point-cloud.svelte';
	import LockIcon from '@lucide/svelte/icons/lock';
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

<!-- L'unica pagina di Vaulty che si legge invece di usarla, e l'unica che vede chi non è
     ancora entrato: qui sta la firma del tema. La mascotte non è appoggiata accanto al
     titolo, è la cosa che il tema misura — un oggetto rilevato punto per punto, che oscilla
     sotto una sweep, e i cui punti arancioni (gli occhi, la chiave) sono quelli che la sweep
     segna in lime.

     La nuvola sta ACCANTO al testo, mai sotto: è una regola esplicita di Vantage, e il motivo
     è leggibilità. Titolo, frase e azione stanno tutti sopra la piega a 1280x800. -->
<div
	class="grid min-h-[68vh] items-center gap-10 md:grid-cols-[minmax(0,0.85fr)_minmax(0,1fr)] md:gap-16"
>
	<PointCloud
		size={560}
		class="mx-auto aspect-square w-56 shrink-0 sm:w-80 md:mx-0 md:w-full md:max-w-[26rem]"
	/>

	<div class="flex flex-col items-center gap-7 text-center md:items-start md:text-left">
		<div class="flex flex-col gap-4">
			<h1 class="text-hero max-w-none">Vaulty</h1>
			<p class="lead text-muted-foreground">
				Condividi segreti che si autodistruggono dopo la lettura, e tieni le password del tuo
				team in un vault cifrato.
			</p>
		</div>

		<Button href="/auth/login" size="lg">Accedi</Button>

		<!-- La garanzia strutturale del prodotto, detta come una misura: è un fatto verificabile
		     (docs/ARCHITETTURA.md), non una promessa di marketing. -->
		<div class="flex flex-col items-center gap-3 md:items-start">
			<p class="text-muted-foreground flex items-center gap-2 text-sm">
				<LockIcon class="size-3.5 shrink-0" aria-hidden="true" />
				Cifratura nel browser: il server non vede mai il contenuto in chiaro.
			</p>
			<a
				href="/informazioni"
				class="text-muted-foreground hover:text-foreground text-sm underline underline-offset-4"
			>
				Cos'è Vaulty
			</a>
		</div>
	</div>
</div>
