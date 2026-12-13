<script lang="ts">
	// +error.svelte è il confine di errore di SvelteKit per QUALUNQUE rotta non gestita
	// altrove (404 su un percorso inesistente, o un errore lanciato da un load/+page.ts):
	// non sostituisce il fallback SPA del server (internal/webui.go, che risponde sempre 200
	// con la shell per far decidere al router client chi mostrare) — questo file è proprio
	// quel "chi mostrare" quando il router stesso non trova nessuna rotta corrispondente.
	import { page } from '$app/state';
	import { Button } from '#lib/components/ui/button/index.ts';

	const isNotFound = $derived(page.status === 404);
</script>

<div class="flex min-h-[70vh] flex-col items-center justify-center gap-6 text-center">
	<svg
		class="text-muted-foreground size-12"
		viewBox="0 0 24 24"
		fill="none"
		stroke="currentColor"
		stroke-width="1.5"
	>
		<rect x="4" y="11" width="16" height="9" rx="2" />
		<path d="M8 11V7a4 4 0 0 1 8 0v4" />
		<circle cx="12" cy="15.5" r="1.25" fill="currentColor" stroke="none" />
	</svg>

	<div class="flex flex-col gap-2">
		<h1 class="text-3xl font-semibold">
			{isNotFound ? 'Questo segreto non esiste (più).' : 'Qualcosa è andato storto.'}
		</h1>
		<p class="text-muted-foreground max-w-md">
			{isNotFound
				? 'Il link potrebbe essere già stato letto una volta — ed è così che dovrebbe funzionare.'
				: 'Ci scusiamo per il disagio: nel frattempo, il resto del vault è al sicuro.'}
		</p>
	</div>

	<blockquote class="text-muted-foreground max-w-sm text-sm italic">
		«Chi parla non sa, chi sa non parla.»
		<footer class="mt-1 not-italic">— Lao Tzu, <cite>Tao Te Ching</cite></footer>
	</blockquote>

	<Button href="/" size="lg">Torna alla home</Button>
</div>
