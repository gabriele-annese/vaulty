<script lang="ts">
	// Schermata "Impostazioni": tema, account (email + uscita), cambio della passphrase di
	// sblocco del vault personale. La guardia di sessione è in +layout.ts (identica a
	// condividi/+layout.ts), qui diamo per scontato session.status === 'authenticated'.
	import { onMount } from 'svelte';
	import { Button } from '#lib/components/ui/button/index.ts';
	import { Input } from '#lib/components/ui/input/index.ts';
	import { Label } from '#lib/components/ui/label/index.ts';
	import { Separator } from '#lib/components/ui/separator/index.ts';
	import { Card } from '#lib/components/ui/card/index.ts';
	import { Alert, AlertDescription, AlertTitle } from '#lib/components/ui/alert/index.ts';
	import Ticks from '#lib/components/vantage/ticks.svelte';
	import { session } from '#lib/state/session.svelte.ts';
	import { getIdentity, changePassphrase, type Identity } from '#lib/api/identity.ts';
	import { decryptPrivateKey, encryptPrivateKey } from '#lib/crypto/vault.ts';
	import { vaultIdlePrefs } from '#lib/state/vault-idle-prefs.svelte.ts';

	// ---------- Blocco automatico per inattività ----------
	//
	// Un solo timeout, non uno separato per vault personale/aziendale: entrambi condividono la
	// STESSA identità (vedi la Card "Cambia la passphrase" sotto), quindi vaultKeys.lock()
	// (fatto scattare da routes/+layout.svelte) li riblocca sempre insieme — avere due valori
	// configurabili indipendenti non cambierebbe mai il comportamento osservabile.
	// Il valore persistito NON è noto quando il body di questo script gira: vaultIdlePrefs lo
	// legge in loadForUser(), chiamata da un $effect in routes/+layout.svelte, e gli effect
	// girano solo al flush — cioè dopo. Fotografare qui `vaultIdlePrefs.minutes` dava quindi
	// sempre il default di 30 dopo un ricaricamento della pagina (su navigazione SPA no, perché
	// a quel punto l'effect era già girato: da qui l'apparente intermittenza del bug), e il
	// salvataggio successivo riscriveva quel 30 sopra la scelta vera dell'utente.
	//
	// Il campo quindi non fotografa: segue lo store finché l'utente non ha scritto di suo
	// (`idleMinutesDirty`). Dopo un salvataggio riuscito torna a seguirlo, così resta allineato
	// anche se un'altra scheda o un cambio di account cambiano la preferenza sotto i piedi.
	let idleMinutesDirty = $state(false);
	let idleMinutesTyped = $state('');
	const idleMinutesInput = $derived(
		idleMinutesDirty ? idleMinutesTyped : String(vaultIdlePrefs.minutes)
	);
	let idleMessaggio = $state<string | null>(null);

	function salvaIdleTimeout(e: SubmitEvent) {
		e.preventDefault();
		idleMessaggio = null;
		const n = Number(idleMinutesInput);
		if (!Number.isFinite(n) || n < 1) {
			idleMessaggio = 'Inserisci un numero di minuti di almeno 1.';
			return;
		}
		vaultIdlePrefs.setMinutes(Math.floor(n));
		idleMinutesDirty = false;
		idleMessaggio = 'Salvato.';
	}

	// ---------- Identità / cambio passphrase ----------
	//
	// Isolamento rispetto al Task C/D (vault-keys): NON assumiamo che lo stato in-memory
	// condiviso delle chiavi (vaultKeys) esista già — questa pagina rilegge da zero il blob
	// cifrato con getIdentity() e usa decryptPrivateKey/encryptPrivateKey direttamente
	// (funzioni pure in #lib/crypto/vault.ts, non hanno bisogno di nessuno stato condiviso).
	// Questo rende la pagina autonoma anche se Task C/D non sono ancora integrati.

	type StatoCaricamento = 'in-corso' | 'nessuna-identita' | 'pronta' | 'errore';

	let statoCaricamento = $state<StatoCaricamento>('in-corso');
	let identity = $state<Identity | null>(null);

	let passphraseAttuale = $state('');
	let nuovaPassphrase = $state('');
	let confermaPassphrase = $state('');
	let inviando = $state(false);

	let messaggio = $state<{ tipo: 'errore' | 'successo'; testo: string } | null>(null);

	async function caricaIdentita() {
		statoCaricamento = 'in-corso';
		messaggio = null;
		try {
			identity = await getIdentity();
			statoCaricamento = identity ? 'pronta' : 'nessuna-identita';
		} catch (err) {
			statoCaricamento = 'errore';
			messaggio = {
				tipo: 'errore',
				testo: err instanceof Error ? err.message : 'Caricamento non riuscito.'
			};
		}
	}

	onMount(() => {
		void caricaIdentita();
	});

	async function handleCambioPassphrase(e: SubmitEvent) {
		e.preventDefault();
		if (!identity) return; // il form non è mostrato in questo caso, difesa in profondità

		messaggio = null;

		// Validazione manuale (D13, .plan/DECISIONS.md — niente libreria Form per form così
		// semplici). La lunghezza minima è solo una sanità lato UX: la sicurezza reale viene
		// da Argon2id + AES-GCM in #lib/crypto/vault.ts, non da questo controllo.
		if (nuovaPassphrase.length < 8) {
			messaggio = { tipo: 'errore', testo: 'La nuova passphrase deve avere almeno 8 caratteri.' };
			return;
		}
		if (nuovaPassphrase !== confermaPassphrase) {
			messaggio = { tipo: 'errore', testo: 'Le due passphrase non coincidono.' };
			return;
		}

		inviando = true;
		let chiavePrivata: Uint8Array | null = null;
		try {
			try {
				chiavePrivata = await decryptPrivateKey(identity.encryptedPrivateKey, passphraseAttuale);
			} catch {
				messaggio = { tipo: 'errore', testo: 'La passphrase attuale non è corretta.' };
				return;
			}

			const nuovoBlob = await encryptPrivateKey(chiavePrivata, nuovaPassphrase);
			await changePassphrase(nuovoBlob);

			messaggio = {
				tipo: 'successo',
				testo:
					'Passphrase cambiata. Se hai altre sessioni o dispositivi aperti, dovrai usare la nuova passphrase anche lì per sbloccare il vault.'
			};
			passphraseAttuale = '';
			nuovaPassphrase = '';
			confermaPassphrase = '';
		} catch (err) {
			messaggio = {
				tipo: 'errore',
				testo: err instanceof Error ? err.message : 'Non è stato possibile completare la richiesta.'
			};
		} finally {
			// La chiave privata è passata per il resto della sua vita utile: la azzeriamo
			// invece di lasciarla semplicemente non referenziata, stesso principio zero-
			// knowledge applicato altrove nel progetto a ogni materiale crittografico sensibile.
			chiavePrivata?.fill(0);
			inviando = false;
		}
	}
</script>

<!-- La Card "Tema" non c'è più: Vaulty ha un solo tema (vedi app.css), quindi non c'era nulla
     da scegliere. Era anche l'unica impostazione per-dispositivo invece che per-account.

     Le tre impostazioni restanti non pesano uguale — cambiare la passphrase del vault è
     l'unica operazione da cui non si torna indietro con un click — e prima stavano in quattro
     Card identiche impilate con lo stesso gap: una scala grigia senza gerarchia, dove "Tema"
     e "Cambia la passphrase" avevano lo stesso peso visivo. Ora le due impostazioni ordinarie
     stanno affiancate in pannelli a cornice, e quella pericolosa sta sotto, sola, su una
     superficie propria e separata da una riga. -->
<div class="flex flex-col gap-8">
	<h1>Impostazioni</h1>

	<div class="grid gap-5 md:grid-cols-2 md:gap-8">
		<Ticks class="flex flex-col gap-4">
			<div class="flex flex-col gap-1.5">
				<h2 class="text-title">Blocco automatico</h2>
				<p class="text-muted-foreground text-sm">
					Dopo quanti minuti di inattività richiedere di nuovo la passphrase, bloccando sia
					il vault personale sia quello aziendale (condividono la stessa identità).
				</p>
			</div>
			<!-- Il modulo compare solo quando la preferenza dell'utente è stata davvero letta: il
			     valore vero arriva al primo flush degli effect (routes/+layout.svelte), quindi
			     questo ramo in pratica non si vede mai — ma evita che un click velocissimo su
			     "Salva" scriva il default sopra la scelta dell'utente. -->
			{#if !vaultIdlePrefs.loaded}
				<p class="text-sm text-muted-foreground">Caricamento in corso…</p>
			{:else}
			<form class="flex flex-col gap-3 sm:flex-row sm:items-end" onsubmit={salvaIdleTimeout}>
				<div class="flex flex-col gap-1.5">
					<Label for="idle-timeout-minuti">Minuti di inattività</Label>
					<!-- value + oninput invece di bind:value: il campo segue lo store finché l'utente
					     non scrive, e `bind:` non può scrivere dentro un $derived. -->
					<Input
						id="idle-timeout-minuti"
						type="number"
						min="1"
						step="1"
						class="w-32"
						value={idleMinutesInput}
						oninput={(e: Event) => {
							idleMinutesDirty = true;
							idleMinutesTyped = (e.currentTarget as HTMLInputElement).value;
						}}
					/>
				</div>
				<Button type="submit">Salva</Button>
				{#if idleMessaggio}
					<p class="text-sm text-muted-foreground">{idleMessaggio}</p>
				{/if}
			</form>
			{/if}
		</Ticks>

		<Ticks class="flex flex-col gap-4">
			<div class="flex flex-col gap-1.5">
				<h2 class="text-title">Account</h2>
				<p class="text-muted-foreground text-sm">Il tuo accesso a Vaulty.</p>
			</div>
			<p class="text-sm break-words">{session.user?.email}</p>
			<div class="mt-auto">
				<Button variant="outline" onclick={() => session.logout()}>Esci</Button>
			</div>
		</Ticks>
	</div>

	<!-- L'unica operazione irreversibile della pagina sta da sola, su una superficie propria,
	     dopo una riga che la stacca dalle due ordinarie qui sopra. -->
	<Card class="gap-5 px-5">
		<div class="flex flex-col gap-1.5">
			<h2 class="text-title">Cambia la passphrase del vault</h2>
			<p class="text-muted-foreground text-sm">
				La passphrase serve a sbloccare la tua chiave privata su questo e sugli altri
				dispositivi: non viene mai inviata al server in chiaro. È una sola per entrambi i
				vault (personale e aziendale): non esistono due passphrase separate da ricordare.
			</p>
		</div>
		<div class="flex flex-col gap-4">
			{#if statoCaricamento === 'in-corso'}
				<p class="text-sm text-muted-foreground">Caricamento…</p>
			{:else if statoCaricamento === 'errore'}
				<Alert variant="destructive">
					<AlertTitle>Impossibile verificare lo stato del vault</AlertTitle>
					<AlertDescription>{messaggio?.testo}</AlertDescription>
				</Alert>
				<Button variant="outline" size="sm" onclick={() => void caricaIdentita()}>Riprova</Button>
			{:else if statoCaricamento === 'nessuna-identita'}
				<p class="text-sm text-muted-foreground">
					Configura prima il tuo vault personale da «Vault» per poter impostare una
					passphrase.
				</p>
			{:else}
				<form class="flex flex-col gap-4" onsubmit={handleCambioPassphrase}>
					<div class="flex flex-col gap-1.5">
						<Label for="passphrase-attuale">Passphrase attuale</Label>
						<Input
							id="passphrase-attuale"
							type="password"
							autocomplete="current-password"
							bind:value={passphraseAttuale}
							required
						/>
					</div>

					<Separator />

					<div class="flex flex-col gap-1.5">
						<Label for="nuova-passphrase">Nuova passphrase</Label>
						<Input
							id="nuova-passphrase"
							type="password"
							autocomplete="new-password"
							bind:value={nuovaPassphrase}
							required
						/>
					</div>
					<div class="flex flex-col gap-1.5">
						<Label for="conferma-passphrase">Conferma la nuova passphrase</Label>
						<Input
							id="conferma-passphrase"
							type="password"
							autocomplete="new-password"
							bind:value={confermaPassphrase}
							required
						/>
					</div>

					{#if messaggio}
						<Alert variant={messaggio.tipo === 'errore' ? 'destructive' : 'default'}>
							<AlertTitle>
								{messaggio.tipo === 'errore' ? 'Non è stato possibile cambiarla' : 'Fatto'}
							</AlertTitle>
							<AlertDescription>{messaggio.testo}</AlertDescription>
						</Alert>
					{/if}

					<Button type="submit" disabled={inviando}>
						{inviando ? 'Cambio in corso…' : 'Cambia passphrase'}
					</Button>
				</form>
			{/if}
		</div>
	</Card>
</div>
