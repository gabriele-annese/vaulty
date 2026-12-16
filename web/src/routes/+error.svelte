<script lang="ts">
	// +error.svelte è il confine di errore di SvelteKit per QUALUNQUE rotta non gestita
	// altrove (404 su un percorso inesistente, o un errore lanciato da un load/+page.ts):
	// non sostituisce il fallback SPA del server (internal/webui.go, che risponde sempre 200
	// con la shell per far decidere al router client chi mostrare) — questo file è proprio
	// quel "chi mostrare" quando il router stesso non trova nessuna rotta corrispondente.
	import { page } from '$app/state';
	import { Button } from '#lib/components/ui/button/index.ts';
	import Mascot from '#lib/components/mascot.svelte';

	const isNotFound = $derived(page.status === 404);

	// Citazioni reali e verificabili sul tema segreto/silenzio/impermanenza — non inventate,
	// per restare attribuibili. Una scelta a caso per montaggio della pagina (non reattiva:
	// resta ferma finché l'utente non ricarica o rinavighiano qui un'altra volta), così la
	// pagina di errore non mostra sempre la stessa identica frase.
	const quotes = [
		{ text: 'Chi parla non sa, chi sa non parla.', author: 'Lao Tzu', source: 'Tao Te Ching' },
		{
			text: 'Tre persone possono mantenere un segreto, se due di loro sono morte.',
			author: 'Benjamin Franklin',
			source: "Poor Richard's Almanack"
		},
		{ text: 'Non ci si bagna due volte nello stesso fiume.', author: 'Eraclito' },
		{
			text: 'Non spiegarti mai: chi ti è amico non ne ha bisogno, chi non lo è non ti crederà comunque.',
			author: 'Elbert Hubbard'
		},
		{ text: 'Un segreto detto a uno solo non è già più un segreto.', author: 'Proverbio' }
	];
	const quote = quotes[Math.floor(Math.random() * quotes.length)];
</script>

<div class="flex min-h-[70vh] flex-col items-center justify-center gap-6 text-center">
	<Mascot variant="full" mood="sad" mirror class="h-28 w-auto sm:h-36" />

	<div class="flex flex-col gap-2">
		<h1 class="text-3xl font-bold tracking-tight">
			{isNotFound ? 'Questo segreto non esiste (più).' : 'Qualcosa è andato storto.'}
		</h1>
		<p class="text-muted-foreground max-w-md">
			{isNotFound
				? 'Il link potrebbe essere già stato letto una volta — ed è così che dovrebbe funzionare.'
				: 'Ci scusiamo per il disagio: nel frattempo, il resto del vault è al sicuro.'}
		</p>
	</div>

	<blockquote class="text-muted-foreground max-w-sm text-sm italic">
		«{quote.text}»
		<footer class="mt-1 not-italic">
			— {quote.author}{#if quote.source}, <cite>{quote.source}</cite>{/if}
		</footer>
	</blockquote>

	<Button href="/" size="lg">Torna alla home</Button>
</div>
