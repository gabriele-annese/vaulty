<script lang="ts">
	import '../app.css';
	import favicon from '#lib/assets/favicon.png';
	import type { LayoutProps } from './$types';
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { ModeWatcher } from 'mode-watcher';
	import { Toaster } from '#lib/components/ui/sonner/index.ts';
	import { Button } from '#lib/components/ui/button/index.ts';
	import Mascot from '#lib/components/mascot.svelte';
	import { session } from '#lib/state/session.svelte.ts';
	import { vaultKeys } from '#lib/state/vault-keys.svelte.ts';
	import { vaultIdlePrefs } from '#lib/state/vault-idle-prefs.svelte.ts';

	let { children }: LayoutProps = $props();

	// "/vault" è un caso speciale: non deve apparire attivo quando si è dentro
	// "/vault/aziendale" (sono due voci di menu distinte che condividono il prefisso
	// "/vault"), altrimenti risulterebbero evidenziate entrambe insieme — confuso, non
	// informativo.
	function isActive(href: string): boolean {
		const path = page.url.pathname;
		if (href === '/vault') {
			return path === '/vault' || (path.startsWith('/vault/') && !path.startsWith('/vault/aziendale'));
		}
		return path === href || path.startsWith(`${href}/`);
	}

	// Trattino sotto il link, stesso device visivo del tab attivo in
	// #lib/components/ui/tabs/tabs-trigger.svelte: qui risponde alla navigazione (non a un
	// click diretto sull'elemento), è l'unico modo per sapere "dove sono" dal menu stesso —
	// oggi non esisteva alcun segnale di sezione attiva.
	function navLinkClass(href: string): string {
		const active = isActive(href);
		const base =
			'relative inline-flex shrink-0 items-center pb-1 transition-colors after:absolute after:inset-x-0 after:-bottom-0.5 after:h-0.5 after:origin-left after:bg-primary after:transition-transform';
		return active
			? `${base} text-foreground after:scale-x-100`
			: `${base} text-muted-foreground hover:text-foreground after:scale-x-0`;
	}

	// Il layout radice è il punto di ingresso di OGNI pagina (anche /login, pubblica): la
	// sessione va risolta UNA volta qui, non ripetuta dentro ogni singola guardia di
	// +layout.ts delle aree autenticate — quelle si limitano a chiamare ensureLoaded() a loro
	// volta (idempotente: se questa chiamata l'ha già risolta, non rifanno la fetch) per
	// aspettare che non sia più 'unknown'.
	onMount(() => {
		void session.ensureLoaded();
	});

	// Ricarica il timeout di blocco automatico per l'utente CORRENTE ogni volta che
	// session.user cambia (login, logout, o switch di account sullo stesso browser): la
	// preferenza è per-account, non per-dispositivo (vedi il commento in testa a
	// vault-idle-prefs.svelte.ts — bug reale, due account sullo stesso browser si
	// "passavano" a vicenda lo stesso valore prima di questa correzione).
	$effect(() => {
		vaultIdlePrefs.loadForUser(session.user?.user_id ?? null);
	});

	// Blocco automatico per inattività (vedi #lib/state/vault-idle-prefs.svelte.ts): montato
	// qui nel layout radice, non in routes/vault/+layout.svelte, perché il materiale
	// crittografico resta in memoria in vaultKeys (singleton condiviso) indipendentemente da
	// quale pagina si sta visitando — l'inattività deve contare anche su /condividi o
	// /impostazioni, non solo dentro /vault/*.
	//
	// vaultKeys.lock() azzera identityPrivateKey (oltre a entrambe le chiavi di vault): è
	// quello che fa scattare di nuovo la richiesta di passphrase nel gate reattivo di
	// routes/vault/+layout.svelte ({#if vaultKeys.isUnlocked}) — e dato che
	// routes/vault/aziendale è annidato sotto quello stesso layout, viene ribloccato
	// automaticamente insieme, senza bisogno di alcuna logica dedicata in quella pagina.
	$effect(() => {
		if (!vaultKeys.isUnlocked) return;

		// Azzerato qui, non prima: evita un blocco istantaneo se l'utente è rimasto a lungo
		// sulla schermata della passphrase PRIMA di sbloccare con successo.
		let lastActivity = Date.now();
		const bumpActivity = () => {
			lastActivity = Date.now();
		};

		window.addEventListener('pointerdown', bumpActivity);
		window.addEventListener('keydown', bumpActivity);

		const interval = setInterval(() => {
			const idleMs = Date.now() - lastActivity;
			if (idleMs >= vaultIdlePrefs.minutes * 60_000) {
				vaultKeys.lock();
			}
		}, 15_000);

		return () => {
			window.removeEventListener('pointerdown', bumpActivity);
			window.removeEventListener('keydown', bumpActivity);
			clearInterval(interval);
		};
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
		<nav class="mx-auto flex max-w-4xl items-center justify-between gap-3 px-4 py-3">
			<a href="/condividi" class="inline-flex shrink-0 items-center gap-1.5 text-sm font-semibold">
				<Mascot variant="bust" class="size-6" />
				Vaulty
			</a>
			<!--
				min-w-0 sul contenitore flex + overflow-x-auto sul solo gruppo di link (non su
				"Esci", tenuto sempre visibile fuori dallo scroll): a schermi stretti la riga non
				va più a capo link-per-link, scorre orizzontalmente — stesso pattern già usato
				per le briciole di pane in vault-toolbar.svelte, nessun menu hamburger nuovo.
			-->
			<div class="flex min-w-0 flex-1 items-center justify-end gap-3">
				<div
					class="flex min-w-0 items-center gap-4 overflow-x-auto text-sm [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
				>
					<a href="/condividi" class={navLinkClass('/condividi')}>Condividi</a>
					<a href="/vault" class={navLinkClass('/vault')}>Vault</a>
					{#if session.user?.is_company_member}
						<!-- Nascosto del tutto (non solo disabilitato) per chi non è membro
						     dell'azienda: requisito esplicito del brief, un utente non aziendale
						     non deve nemmeno vedere che questa sezione esiste. -->
						<a href="/vault/aziendale" class={navLinkClass('/vault/aziendale')}>Vault aziendale</a>
					{/if}
					<a href="/impostazioni" class={navLinkClass('/impostazioni')}>Impostazioni</a>
				</div>
				<Button variant="outline" size="sm" class="shrink-0" onclick={() => session.logout()}>
					Esci
				</Button>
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
