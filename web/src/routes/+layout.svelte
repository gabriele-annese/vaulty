<script lang="ts">
	import '../app.css';
	import favicon from '#lib/assets/favicon.png';
	import type { LayoutProps } from './$types';
	import { onMount } from 'svelte';
	import { ModeWatcher } from 'mode-watcher';
	import { Toaster } from '#lib/components/ui/sonner/index.ts';
	import { Button } from '#lib/components/ui/button/index.ts';
	import Mascot from '#lib/components/mascot.svelte';
	import { session } from '#lib/state/session.svelte.ts';

	let { children }: LayoutProps = $props();

	// Il layout radice è il punto di ingresso di OGNI pagina (anche /login, pubblica): la
	// sessione va risolta UNA volta qui, non ripetuta dentro ogni singola guardia di
	// +layout.ts delle aree autenticate — quelle si limitano a chiamare ensureLoaded() a loro
	// volta (idempotente: se questa chiamata l'ha già risolta, non rifanno la fetch) per
	// aspettare che non sia più 'unknown'.
	onMount(() => {
		void session.ensureLoaded();
	});
</script>

<svelte:head>
	<link rel="icon" type="image/png" href={favicon} />
</svelte:head>

<!-- disableHeadScriptInjection: OBBLIGATORIO con la nostra CSP script-src 'self' senza nonce
     (D19, .plan/DECISIONS.md). Senza questo flag mode-watcher inietta uno <script> inline in
     <svelte:head> per evitare il flash del tema al caricamento, che la CSP bloccherebbe. Il
     tema si applica quindi in onMount invece che prima del primo paint: resta un breve flash
     del tema sbagliato se il tema di sistema differisce dal default — compromesso già
     accettato, non un bug da risolvere qui. -->
<ModeWatcher disableHeadScriptInjection={true} />

<!-- Montato una sola volta per tutta l'app: le pagine (Condividi, Apri segreto, …) si
     limitano a chiamare toast() da 'svelte-sonner', serve che QUALCUNO monti il contenitore
     che li rende visibili. -->
<Toaster />

{#if session.status === 'authenticated'}
	<header class="border-b">
		<nav class="mx-auto flex max-w-4xl flex-wrap items-center justify-between gap-3 px-4 py-3">
			<a href="/condividi" class="inline-flex items-center gap-1.5 text-sm font-semibold">
				<Mascot variant="bust" class="size-6" />
				Vaulty
			</a>
			<div class="flex flex-wrap items-center gap-4 text-sm">
				<a href="/condividi" class="text-muted-foreground hover:text-foreground">Condividi</a>
				<a href="/vault" class="text-muted-foreground hover:text-foreground">Vault</a>
				{#if session.user?.is_company_member}
					<!-- Nascosto del tutto (non solo disabilitato) per chi non è membro
					     dell'azienda: requisito esplicito del brief, un utente non aziendale
					     non deve nemmeno vedere che questa sezione esiste. -->
					<a href="/vault/aziendale" class="text-muted-foreground hover:text-foreground">
						Vault aziendale
					</a>
				{/if}
				<a href="/impostazioni" class="text-muted-foreground hover:text-foreground">
					Impostazioni
				</a>
				<Button variant="outline" size="sm" onclick={() => session.logout()}>Esci</Button>
			</div>
		</nav>
	</header>
{:else if session.status === 'anonymous'}
	<header class="border-b">
		<nav class="mx-auto max-w-4xl px-4 py-3">
			<span class="inline-flex items-center gap-1.5 text-sm font-semibold">
				<Mascot variant="bust" class="size-6" />
				Vaulty
			</span>
		</nav>
	</header>
{/if}
<!-- status === 'unknown' (caricamento iniziale di /api/me): nessuna barra, per evitare che ne
     compaia una (quella giusta o quella sbagliata) e poi cambi un istante dopo. -->

<main class="mx-auto max-w-4xl px-4 py-6">
	{@render children()}
</main>
