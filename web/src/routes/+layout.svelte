<script lang="ts">
	import '../app.css';
	import favicon from '#lib/assets/favicon.png';
	import type { LayoutProps } from './$types';
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { Toaster } from '#lib/components/ui/sonner/index.ts';
	import { Button } from '#lib/components/ui/button/index.ts';
	import * as Dialog from '#lib/components/ui/dialog/index.ts';
	import Mascot from '#lib/components/mascot.svelte';
	import { cn } from '#lib/utils.ts';
	import LiveDot from '#lib/components/vantage/live-dot.svelte';
	import { session } from '#lib/state/session.svelte.ts';
	import { vaultKeys } from '#lib/state/vault-keys.svelte.ts';
	import { vaultIdlePrefs } from '#lib/state/vault-idle-prefs.svelte.ts';
	import MenuIcon from '@lucide/svelte/icons/menu';

	let { children }: LayoutProps = $props();

	// Sotto `sm:` la riga di navigazione diventa questo pannello (aperto dall'icona hamburger
	// nell'header), invece della riga orizzontale: a 360px di larghezza "Condividi · Vault ·
	// Vault aziendale · Impostazioni · Esci" non ci sta per intero, e la versione precedente
	// (scroll orizzontale sulla sola riga dei link) nascondeva l'ultima voce ("Impostazioni")
	// SENZA alcun indizio visivo che ce ne fossero altre fuori schermo — bug reale, verificato
	// in un browser vero a 360px. Un pannello con righe impilate, ciascuna un intero target di
	// tocco, non ha questo problema qualunque sia il numero di voci.
	let mobileMenuOpen = $state(false);

	/** Le voci della navigazione autenticata, uniche per entrambe le rese (riga orizzontale
	 *  desktop e pannello mobile): un solo posto che decide "quali voci esistono", mai due
	 *  elenchi che potrebbero andare fuori sincrono tra loro. */
	const navLinks = $derived(
		[
			{ href: '/condividi', label: 'Condividi' },
			{ href: '/vault', label: 'Vault' },
			...(session.user?.is_company_member
				? [{ href: '/vault/aziendale', label: 'Vault aziendale' }]
				: []),
			{ href: '/impostazioni', label: 'Impostazioni' },
			{ href: '/informazioni', label: 'Informazioni' }
		] satisfies { href: string; label: string }[]
	);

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
		// Il trattino si posa SULLA riga di separazione dell'header (-bottom-[13px] = i 12px di
		// padding inferiore della barra più il pixel del bordo), così la sezione attiva sembra
		// agganciata alla riga invece che sottolineata: lo stesso gesto delle cornici ad angoli,
		// un segno corto su un filo sottile.
		const base =
			'relative inline-flex shrink-0 items-center text-sm transition-colors after:absolute after:inset-x-0 after:-bottom-[13px] after:h-px after:origin-left after:bg-primary after:transition-transform';
		return active
			? `${base} text-foreground after:scale-x-100`
			: `${base} text-muted-foreground hover:text-foreground after:scale-x-0`;
	}

	// Riga del pannello mobile: niente trattino (quel device ha senso per una riga di testo
	// affiancato, non per righe impilate a piena larghezza) — qui l'attivo si segna con uno
	// sfondo pieno, più leggibile su una riga alta quanto un target di tocco.
	function mobileNavLinkClass(href: string): string {
		const active = isActive(href);
		return cn(
			'flex h-11 items-center rounded-card px-3 text-sm',
			active
				? 'bg-secondary text-foreground'
				: 'text-muted-foreground hover:bg-secondary hover:text-foreground'
		);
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
	// Attraverso un $derived, non leggendo session.user dentro l'effect: così la dipendenza è
	// l'ID, non l'intero oggetto utente. Un session.refresh() sostituisce l'oggetto anche
	// quando l'ID è identico, e rileggerebbe inutilmente localStorage sopra lo stato corrente.
	const idlePrefsUserId = $derived(session.user?.user_id ?? null);

	$effect(() => {
		vaultIdlePrefs.loadForUser(idlePrefsUserId);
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

<!-- mode-watcher non c'è più: Vaulty è solo scuro (tema Vantage, vedi app.css). Con lui se ne
     va anche il flash del tema sbagliato al primo paint, che la CSP `script-src 'self'` senza
     nonce (D19) rendeva inevitabile — il colore di fondo ora è nel CSS, applicato prima di
     qualunque JavaScript. -->

<!-- Montato una sola volta per tutta l'app: le pagine (Condividi, Apri segreto, …) si
     limitano a chiamare toast() da 'svelte-sonner', serve che QUALCUNO monti il contenitore
     che li rende visibili. -->
<Toaster />

{#if session.status === 'authenticated'}
	<header class="border-border border-b">
		<nav class="app-container flex items-center justify-between gap-4 py-3">
			<a
				href="/condividi"
				class="text-foreground inline-flex h-11 shrink-0 items-center gap-2 text-sm tracking-[0.01em] sm:h-auto"
			>
				<Mascot variant="bust" mood="scan" class="size-6" />
				Vaulty
			</a>
			<!--
				Da `sm:` in su le voci stanno comodamente affiancate (verificato: anche con
				"Vault aziendale" visibile, il logo e il pulsante "Esci" non le spingono mai
				fuori dai 640px — nessuno scroll necessario). Sotto `sm:` questa riga sparisce
				del tutto: la navigazione vive invece nel pannello aperto dall'icona qui accanto.
			-->
			<div class="hidden items-center gap-6 sm:flex">
				{#each navLinks as link (link.href)}
					<a href={link.href} class={navLinkClass(link.href)}>{link.label}</a>
				{/each}
			</div>
			<div class="flex shrink-0 items-center gap-3">
				<!--
					Lo stato del vault, che prima non si vedeva da nessuna parte: l'app si
					riblocca da sola dopo l'inattività (vedi l'effetto qui sopra) e nulla nella
					chrome lo diceva — ci si accorgeva del blocco solo sbattendoci contro, cioè
					ritrovandosi la richiesta di passphrase a metà di un'altra cosa.
					Nel vocabolario di Vantage il lime significa "vivo": qui marca esattamente
					questo. Il colore non è mai l'unico portatore, la parola è accanto.
				-->
				<span
					class={cn(
						'hidden items-center gap-1.5 text-sm sm:inline-flex',
						vaultKeys.isUnlocked ? 'text-foreground' : 'text-muted-foreground'
					)}
				>
					<LiveDot on={vaultKeys.isUnlocked} label="Stato del vault:" />
					{vaultKeys.isUnlocked ? 'sbloccato' : 'bloccato'}
				</span>
				<Button variant="outline" size="sm" class="hidden sm:inline-flex" onclick={() => session.logout()}>
					Esci
				</Button>
				<Button
					variant="ghost"
					size="icon"
					class="sm:hidden"
					aria-label="Apri il menu"
					onclick={() => (mobileMenuOpen = true)}
				>
					<MenuIcon />
				</Button>
			</div>
		</nav>
	</header>

	<Dialog.Root bind:open={mobileMenuOpen}>
		<Dialog.Content>
			<Dialog.Header>
				<Dialog.Title>Menu</Dialog.Title>
			</Dialog.Header>
			<nav aria-label="Menu di navigazione" class="flex flex-col gap-1">
				{#each navLinks as link (link.href)}
					<a
						href={link.href}
						class={mobileNavLinkClass(link.href)}
						onclick={() => (mobileMenuOpen = false)}
					>
						{link.label}
					</a>
				{/each}
			</nav>
			<Dialog.Footer class="sm:justify-between">
				<span
					class={cn(
						'inline-flex items-center gap-1.5 text-sm',
						vaultKeys.isUnlocked ? 'text-foreground' : 'text-muted-foreground'
					)}
				>
					<LiveDot on={vaultKeys.isUnlocked} label="Stato del vault:" />
					{vaultKeys.isUnlocked ? 'sbloccato' : 'bloccato'}
				</span>
				<Button variant="outline" onclick={() => session.logout()}>Esci</Button>
			</Dialog.Footer>
		</Dialog.Content>
	</Dialog.Root>
{:else if session.status === 'anonymous'}
	<header class="border-border border-b">
		<nav class="app-container flex items-center justify-between gap-4 py-3">
			<span class="text-foreground inline-flex h-11 items-center gap-2 text-sm tracking-[0.01em] sm:h-auto">
				<Mascot variant="bust" mood="scan" class="size-6" />
				Vaulty
			</span>
			<!-- /informazioni è pubblica: è l'unica cosa che un visitatore non autenticato può
			     leggere, quindi da qui dev'essere raggiungibile. -->
			<a href="/informazioni" class={navLinkClass('/informazioni')}>Informazioni</a>
		</nav>
	</header>
{/if}
<!-- status === 'unknown' (caricamento iniziale di /api/me): nessuna barra, per evitare che ne
     compaia una (quella giusta o quella sbagliata) e poi cambi un istante dopo. -->

<!-- L'UNICA ricetta di contenitore dell'app (.app-container, in app.css). Prima ogni pagina
     ne aggiungeva uno proprio DENTRO questo: la larghezza del contenuto saltava fra 512, 672 e
     896 pixel passando da una sezione all'altra, e su quattro pagine il padding era doppio. -->
<main class="app-container py-8">
	{@render children()}
</main>
