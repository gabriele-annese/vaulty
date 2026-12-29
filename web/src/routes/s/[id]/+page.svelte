<script lang="ts">
	// Schermata pubblica "Apri segreto" (/s/[id]): nessuna guardia di sessione, chiunque abbia
	// il link può arrivare qui — inclusi bot di anteprima di Slack/Teams/client email, che
	// pre-caricano la pagina senza che l'utente reale l'abbia vista. Per questo la rivelazione
	// (POST /api/secrets/{id}/reveal, distruttiva: cancella il segreto sul server) avviene SOLO
	// al click esplicito su "Mostra", mai al mount — un bot che carica questa pagina non deve
	// poter "bruciare" il link da solo.
	import { onDestroy, onMount } from 'svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import Ticks from '#lib/components/vantage/ticks.svelte';
	import PointCloud from '#lib/components/vantage/point-cloud.svelte';
	import LiveDot from '#lib/components/vantage/live-dot.svelte';
	import { Alert, AlertTitle, AlertDescription } from '#lib/components/ui/alert/index.js';
	import Mascot from '#lib/components/mascot.svelte';
	import { toast } from 'svelte-sonner';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import CredentialFields from '#lib/components/credential-fields.svelte';
	import DownloadIcon from '@lucide/svelte/icons/download';
	import SaveIcon from '@lucide/svelte/icons/save';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import { decrypt, importKey, type BundleEntry, type Plain } from '#lib/crypto/crypto.js';
	import { revealSecret } from '#lib/api/secrets.js';
	import { session } from '#lib/state/session.svelte.ts';
	import { credentialsToCsv } from '#lib/csv/credentials.ts';
	import { downloadCsv, exportFileName } from '#lib/vault/csv-flow.ts';
	import { saveToPersonalVault, toVaultItemContent } from '#lib/vault/save-to-vault.ts';
	import { vaultKeys } from '#lib/state/vault-keys.svelte.ts';
	import {
		createIdentityAndUnlock,
		MIN_PASSPHRASE_LENGTH,
		NoIdentityError,
		unlockWithPassphrase,
		WrongPassphraseError
	} from '#lib/vault/unlock.ts';
	import { getIdentity } from '#lib/api/identity.ts';
	import type { PageProps } from './$types';

	let { params }: PageProps = $props();

	type Stato =
		| 'manca-chiave' // il fragment del link non conteneva una chiave valida
		| 'pronto' // chiave letta, in attesa del click su "Mostra"
		| 'in-corso' // reveal in volo
		| 'non-disponibile' // 404 dal server: mai esistito, scaduto o già letto — indistinguibili di proposito
		| 'errore-rete' // fetch/5xx: il segreto potrebbe non essere stato consumato, ha senso un "riprova"
		| 'errore-decifratura' // il segreto È STATO consumato, ma la chiave non lo apre
		| 'testo'
		| 'file'
		| 'credenziale' // una credenziale sola (D41)
		| 'raccolta'; // più voci in un link solo (D41)

	let stato = $state<Stato>('pronto');
	let plain = $state<Plain | null>(null);
	let fileUrl = $state<string | null>(null);

	// --- salvataggio nel vault di chi riceve (D41) ---------------------------------
	// Offerto SOLO a chi ha già una sessione: chi è anonimo vede copia e download CSV. Mandare
	// un visitatore su Keycloak a metà strada significherebbe o perdere il contenuto (il link a
	// lettura unica è già stato consumato, non si riapre) o parcheggiarlo in sessionStorage,
	// cioè scrivere un segreto in chiaro nello storage del browser — vedi la regola dichiarata
	// in vault-keys.svelte.ts.
	const puoSalvare = $derived(session.user !== null);
	// 'verifica' = stiamo chiedendo al server se questo utente abbia già un'identità, per
	// decidere se mostrargli lo sblocco o la creazione del vault. Scoprirlo DOPO che ha
	// digitato una passphrase era un vicolo cieco: il link a lettura unica è già stato
	// consumato, e si ritrovava un errore invece di una via d'uscita (D43).
	let fasesalvataggio = $state<'no' | 'verifica' | 'sblocca' | 'crea' | 'in-corso' | 'fatto'>('no');
	let passphrase = $state('');
	let passphraseConferma = $state('');
	let erroreSalvataggio = $state<string | null>(null);
	let salvati = $state(0);

	/** Le voci del link, sempre come elenco: una voce sola è un elenco di uno. */
	const voci = $derived<BundleEntry[]>(
		plain === null ? [] : plain.t === 'bundle' ? plain.items : [plain]
	);
	const credenziali = $derived(voci.filter((v) => v.t === 'credential'));

	// La chiave letta dal fragment: resta SOLO in questa variabile di modulo del componente,
	// mai persistita, mai loggata. Viene letta una volta al mount e poi il fragment viene
	// tolto dalla barra degli indirizzi (vedi onMount sotto), ma la variabile sopravvive per
	// permettere la decifratura dopo il click su "Mostra".
	let chiave: Uint8Array | null = null;

	onMount(() => {
		const fragment = location.hash;

		// Togliamo immediatamente il fragment dalla barra degli indirizzi e dalla cronologia:
		// se la pagina viene salvata nei preferiti, condivisa per errore via screenshot dell'URL,
		// o semplicemente rimane nella history del browser, la chiave non deve restarci scritta.
		history.replaceState(null, '', location.pathname);

		if (!fragment || fragment === '#') {
			stato = 'manca-chiave';
			return;
		}
		try {
			chiave = importKey(fragment);
			stato = 'pronto';
		} catch {
			// Chiave sintatticamente invalida (lunghezza errata, caratteri non base64url):
			// stesso trattamento di "manca la chiave" — non chiamiamo reveal, per non
			// consumare inutilmente un segreto che non potremmo comunque decifrare.
			stato = 'manca-chiave';
		}
	});

	onDestroy(() => {
		if (fileUrl) URL.revokeObjectURL(fileUrl);
	});

	async function mostra() {
		if (!chiave) {
			stato = 'manca-chiave';
			return;
		}
		stato = 'in-corso';
		try {
			const payload = await revealSecret(params.id);
			if (payload === null) {
				stato = 'non-disponibile';
				return;
			}
			try {
				plain = await decrypt(payload, chiave);
			} catch {
				// Il segreto è già stato cancellato sul server da revealSecret qui sopra: non
				// c'è un secondo tentativo possibile, quindi il messaggio deve dirlo chiaramente
				// invece di suggerire un "riprova" che non funzionerebbe.
				stato = 'errore-decifratura';
				return;
			}
			switch (plain.t) {
				case 'file': {
					const bytes = base64urlToBytes(plain.d);
					fileUrl = URL.createObjectURL(new Blob([bytes], { type: plain.m }));
					stato = 'file';
					break;
				}
				case 'credential':
					stato = 'credenziale';
					break;
				case 'bundle':
					stato = 'raccolta';
					break;
				default:
					stato = 'testo';
			}
		} catch (err) {
			// Errore di rete o 5xx propagato da revealSecret: qui NON sappiamo se il segreto sia
			// stato consumato, ma la funzione lo rilancia apposta per permettere un "riprova"
			// (vedi il commento su revealSecret in #lib/api/secrets.ts).
			console.error('apri-segreto: reveal fallito', err);
			stato = 'errore-rete';
		}
	}

	async function copiaTesto() {
		if (plain?.t !== 'text') return;
		try {
			await navigator.clipboard.writeText(plain.d);
			toast.success('Copiato.');
		} catch {
			// Nessun fallback bloccante: il testo resta comunque leggibile e selezionabile a
			// schermo, l'utente può copiarlo a mano.
		}
	}

	/**
	 * Scarica in CSV le credenziali contenute nel link. Composto qui nel browser dalle voci già
	 * decifrate, esattamente come l'export del vault — e con lo stesso avvertimento implicito:
	 * da quel momento le password sono su disco, in chiaro.
	 */
	function scaricaCsv() {
		const contenuti = credenziali.map(toVaultItemContent);
		downloadCsv(exportFileName(), credentialsToCsv(contenuti));
		toast.success(
			contenuti.length === 1 ? 'CSV scaricato.' : `CSV con ${contenuti.length} credenziali scaricato.`
		);
	}

	/**
	 * Salva nel vault personale di chi riceve. Se il vault è già sbloccato in questa sessione
	 * (l'utente arriva da /vault nella stessa scheda) si salta direttamente al salvataggio,
	 * altrimenti si chiede la passphrase: è lo stesso sblocco del gate di /vault, condiviso in
	 * #lib/vault/unlock.ts proprio perché qui siamo FUORI da quel gate.
	 */
	async function iniziaSalvataggio() {
		erroreSalvataggio = null;
		passphrase = '';
		passphraseConferma = '';

		if (vaultKeys.isUnlocked && vaultKeys.personalVaultKey !== null) {
			await salva();
			return;
		}

		// Il controllo si fa QUI, non dopo che l'utente ha digitato: chi non ha ancora un vault
		// deve vedere subito come crearlo, non scoprirlo con un errore. Una sola chiamata di
		// rete, e solo per chi clicca davvero su "Salva": chi si limita a leggere non la paga.
		fasesalvataggio = 'verifica';
		try {
			fasesalvataggio = (await getIdentity()) === null ? 'crea' : 'sblocca';
		} catch (err) {
			console.error('apri-segreto: controllo dell’identità fallito', err);
			erroreSalvataggio = 'Non è stato possibile verificare il tuo vault. Riprova più tardi.';
			fasesalvataggio = 'no';
		}
	}

	async function creaVaultESalva(e: SubmitEvent) {
		e.preventDefault();
		erroreSalvataggio = null;
		if (passphrase.length < MIN_PASSPHRASE_LENGTH) {
			erroreSalvataggio = `La passphrase deve avere almeno ${MIN_PASSPHRASE_LENGTH} caratteri.`;
			return;
		}
		if (passphrase !== passphraseConferma) {
			erroreSalvataggio = 'Le due passphrase non coincidono.';
			return;
		}
		fasesalvataggio = 'in-corso';
		try {
			await createIdentityAndUnlock(passphrase);
			passphrase = '';
			passphraseConferma = '';
		} catch (err) {
			console.error('apri-segreto: creazione del vault fallita', err);
			erroreSalvataggio = 'Non è stato possibile creare il tuo vault. Riprova più tardi.';
			fasesalvataggio = 'crea';
			return;
		}
		await salva();
	}

	async function sbloccaESalva(e: SubmitEvent) {
		e.preventDefault();
		erroreSalvataggio = null;
		if (passphrase === '') {
			erroreSalvataggio = 'Scrivi la passphrase del tuo vault.';
			return;
		}
		fasesalvataggio = 'in-corso';
		try {
			await unlockWithPassphrase(passphrase);
			passphrase = '';
		} catch (err) {
			if (err instanceof WrongPassphraseError) {
				erroreSalvataggio = 'Passphrase errata.';
				fasesalvataggio = 'sblocca';
				return;
			}
			if (err instanceof NoIdentityError) {
				// Rete di sicurezza: l'identità c'era al controllo e non c'è più (stesso caso
				// limite che il gate di /vault gestisce ripartendo da capo). Si passa alla
				// creazione invece di lasciare l'utente davanti a un errore senza uscita.
				passphrase = '';
				erroreSalvataggio = null;
				fasesalvataggio = 'crea';
				return;
			}
			console.error('apri-segreto: sblocco del vault fallito', err);
			erroreSalvataggio = 'Non è stato possibile sbloccare il vault. Riprova più tardi.';
			fasesalvataggio = 'sblocca';
			return;
		}
		await salva();
	}

	async function salva() {
		fasesalvataggio = 'in-corso';
		try {
			salvati = await saveToPersonalVault(voci);
			fasesalvataggio = 'fatto';
			toast.success(salvati === 1 ? 'Salvato nel tuo vault.' : `Salvati ${salvati} elementi nel tuo vault.`);
		} catch (err) {
			console.error('apri-segreto: salvataggio nel vault fallito', err);
			erroreSalvataggio =
				'Non è stato possibile salvare nel tuo vault. Il contenuto è ancora qui sotto: copialo prima di chiudere la pagina.';
			// Il vault a questo punto è sbloccato: non ha senso richiedere la passphrase, basta
			// riprovare dal pulsante.
			fasesalvataggio = 'no';
		}
	}

	/** Etichetta di una voce nell'elenco di una raccolta. */
	function etichetta(v: BundleEntry): string {
		switch (v.t) {
			case 'credential':
				return v.title;
			case 'file':
				return v.n;
			case 'text':
				return 'Testo';
		}
	}

	// Stessa codifica di #lib/crypto/crypto.ts (RFC 4648 §5, senza padding), non reimportata
	// solo perché b64urlDecode lancia un errore tipizzato pensato per il payload cifrato: qui
	// serve solo decodificare bytes, senza quella semantica d'errore.
	function base64urlToBytes(s: string): Uint8Array<ArrayBuffer> {
		const b64 = s.replace(/-/g, '+').replace(/_/g, '/') + '='.repeat((4 - (s.length % 4)) % 4);
		const bin = atob(b64);
		const out = new Uint8Array(bin.length);
		for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
		return out;
	}
</script>

<!--
	Azioni comuni a ogni tipo di contenuto rivelato: scaricare le credenziali in CSV (per
	chiunque, anche anonimo) e salvare nel proprio vault (solo con una sessione già attiva).
	Snippet e non componente: è tre righe di markup che dipendono da mezzo stato della pagina,
	e passarglielo tutto come prop costerebbe più del markup stesso.
-->
{#snippet azioniDestinatario()}
	{#if fasesalvataggio === 'fatto'}
		<p class="text-sm">
			{salvati === 1 ? 'Salvato nel tuo vault.' : `Salvati ${salvati} elementi nel tuo vault.`}
			<a href="/vault/personale" class="text-primary underline underline-offset-4">Aprilo</a>
		</p>
	{:else if fasesalvataggio === 'sblocca'}
		<form class="flex flex-col gap-3" onsubmit={sbloccaESalva}>
			<div class="flex flex-col gap-1.5">
				<Label for="passphrase-vault">Passphrase del tuo vault</Label>
				<Input
					id="passphrase-vault"
					type="password"
					autocomplete="current-password"
					bind:value={passphrase}
				/>
				<p class="text-muted-foreground text-sm">
					Serve a sbloccare il tuo vault in questo browser: non viene mai inviata al server.
				</p>
			</div>
			<div class="flex flex-wrap gap-2">
				<Button type="submit">Sblocca e salva</Button>
				<Button type="button" variant="ghost" onclick={() => (fasesalvataggio = 'no')}>
					Annulla
				</Button>
			</div>
		</form>
	{:else if fasesalvataggio === 'crea'}
		<!-- Primo accesso al vault, fatto da qui. Stesse garanzie del gate di /vault — conferma
		     della passphrase, soglia minima condivisa, e la stessa frase sull'impossibilità di
		     recuperarla: è una decisione permanente, e chi arriva qui è di fretta perché il link
		     a lettura unica è già stato consumato. Non è il posto dove togliere attrito (D43). -->
		<form class="flex flex-col gap-4" onsubmit={creaVaultESalva}>
			<div class="flex flex-col gap-2">
				<span class="text-muted-foreground flex items-center gap-2 text-sm">
					<LiveDot on={false} label="Stato del vault:" />
					nessuna chiave ancora
				</span>
				<p class="text-sm">Non hai ancora un vault</p>
				<p class="text-muted-foreground text-sm">
					Per conservare qui dentro quello che hai ricevuto devi prima crearlo: scegli una
					passphrase che userai ogni volta per sbloccarlo, su questo o altri dispositivi.
					Nessuno, nemmeno chi gestisce il server, può recuperarla per te se la perdi.
				</p>
			</div>

			<div class="flex flex-col gap-1.5">
				<Label for="nuova-passphrase-vault">Passphrase</Label>
				<Input
					id="nuova-passphrase-vault"
					type="password"
					autocomplete="new-password"
					bind:value={passphrase}
					placeholder="Almeno {MIN_PASSPHRASE_LENGTH} caratteri"
				/>
			</div>
			<div class="flex flex-col gap-1.5">
				<Label for="conferma-passphrase-vault">Conferma passphrase</Label>
				<Input
					id="conferma-passphrase-vault"
					type="password"
					autocomplete="new-password"
					bind:value={passphraseConferma}
				/>
			</div>

			<div class="flex flex-wrap gap-2">
				<Button type="submit">Crea il vault e salva</Button>
				<Button type="button" variant="ghost" onclick={() => (fasesalvataggio = 'no')}>
					Annulla
				</Button>
			</div>
		</form>
	{:else}
		<div class="flex flex-wrap gap-2">
			{#if credenziali.length > 0}
				<Button type="button" variant="outline" onclick={scaricaCsv}>
					<DownloadIcon />
					Scarica CSV
				</Button>
			{/if}
			{#if puoSalvare}
				<Button
					type="button"
					variant="outline"
					disabled={fasesalvataggio === 'in-corso' || fasesalvataggio === 'verifica'}
					onclick={iniziaSalvataggio}
				>
					{#if fasesalvataggio === 'in-corso'}
						<LoaderCircleIcon class="animate-spin" />
						Salvataggio…
					{:else if fasesalvataggio === 'verifica'}
						<LoaderCircleIcon class="animate-spin" />
						Un momento…
					{:else}
						<SaveIcon />
						Salva nel mio vault
					{/if}
				</Button>
			{/if}
		</div>
	{/if}

	{#if erroreSalvataggio}
		<Alert variant="destructive"><AlertDescription>{erroreSalvataggio}</AlertDescription></Alert>
	{/if}

	{#if !puoSalvare}
		<p class="text-muted-foreground text-sm">
			Hai un account Vaulty? Accedi <em>prima</em> di aprire un link per poterne salvare il
			contenuto direttamente nel tuo vault.
		</p>
	{/if}
{/snippet}

<!-- La pagina pubblica: la vede chi riceve un link, spesso senza sapere cosa sia Vaulty. Per
     questo è l'unica altra pagina (con /login) composta per essere LETTA, non usata.

     La sezione di punti sta ACCANTO al pannello, mai dietro il contenuto: è un divieto
     esplicito di Vantage, e qui il contenuto è un segreto da leggere con attenzione.
     Il momento lime è la rivelazione: il segreto trovato. -->
<div class="flex min-h-[60vh] flex-col justify-center gap-8">
	<div class="grid gap-8 md:grid-cols-[minmax(0,1fr)_minmax(0,1.3fr)] md:items-center">
		<div class="flex flex-col items-center gap-5 text-center md:items-start md:text-left">
			<!-- La stessa mascotte rilevata di /login: chi apre un link condiviso spesso non ha
			     mai visto Vaulty, e questa è la prima e unica pagina in cui lo incontra. Su
			     schermo stretto si rimpicciolisce e resta sopra il pannello, non sparisce. -->
			<PointCloud size={460} class="aspect-square w-36 shrink-0 sm:w-48 md:w-56" />
			<h1 class="text-section">Apri il segreto</h1>
			<p class="text-muted-foreground text-sm">
				Cifrato nel browser di chi te l'ha mandato: il server non ha mai visto il contenuto.
			</p>
			<a href="/informazioni" class="text-muted-foreground hover:text-foreground text-sm underline underline-offset-4">
				Cos'è Vaulty
			</a>
		</div>

		<Ticks padding="lg">
			{#if stato === 'manca-chiave'}
				<Alert variant="destructive">
					<AlertTitle>Link incompleto</AlertTitle>
					<AlertDescription>
						Manca la parte del link che contiene la chiave per leggere il segreto. Controlla di
						aver copiato l'intero link, dall'inizio alla fine, senza tagliarlo.
					</AlertDescription>
				</Alert>
			{:else if stato === 'pronto' || stato === 'in-corso'}
				<div class="flex flex-col gap-4">
					<p class="text-muted-foreground text-sm">
						Il segreto si autodistrugge dopo questa lettura: una volta mostrato, questo link non
						funzionerà mai più, nemmeno per te. Mostralo solo quando sei pronto a vederlo.
					</p>
					<Button type="button" onclick={mostra} disabled={stato === 'in-corso'}>
						{stato === 'in-corso' ? 'Sto recuperando il segreto…' : 'Mostra il segreto'}
					</Button>
				</div>
			{:else if stato === 'non-disponibile'}
				<div class="flex flex-col items-center gap-4">
					<Mascot variant="bust" mood="sad" class="h-20 w-auto" />
					<Alert variant="destructive">
						<AlertTitle>Questo link non è più disponibile</AlertTitle>
						<AlertDescription>
							Potrebbe essere già stato usato, essere scaduto o non essere mai esistito. Chiedi a
							chi te l'ha mandato di condividerlo di nuovo.
						</AlertDescription>
					</Alert>
				</div>
			{:else if stato === 'errore-rete'}
				<div class="flex flex-col gap-4">
					<Alert variant="destructive">
						<AlertTitle>Qualcosa è andato storto</AlertTitle>
						<AlertDescription>
							Non è stato possibile contattare il server. Il segreto potrebbe non essere stato
							ancora consumato: puoi riprovare.
						</AlertDescription>
					</Alert>
					<div><Button type="button" onclick={mostra}>Riprova</Button></div>
				</div>
			{:else if stato === 'errore-decifratura'}
				<Alert variant="destructive">
					<AlertTitle>Il segreto non è stato decifrato</AlertTitle>
					<AlertDescription>
						Il segreto è stato recuperato dal server, ma non è stato possibile leggerlo: la
						chiave contenuta nel link potrebbe essere incompleta o corrotta. Il segreto è ormai
						consumato e non può essere recuperato di nuovo: chiedi a chi te l'ha mandato di
						condividerlo una seconda volta.
					</AlertDescription>
				</Alert>
			{:else if stato === 'testo' && plain?.t === 'text'}
				<div class="flex flex-col gap-4">
					<span class="text-muted-foreground flex items-center gap-2 text-sm">
						<LiveDot label="Esito:" />
						segreto decifrato
					</span>
					<!-- Monospace per scelta, non per decorazione: in una password "l", "1" e "I" si
					     distinguono solo con un carattere a larghezza fissa. -->
					<p class="bg-card rounded-card border-border border p-4 font-mono text-sm break-words whitespace-pre-wrap">
						{plain.d}
					</p>
					<div><Button type="button" variant="outline" onclick={copiaTesto}>Copia</Button></div>
					{@render azioniDestinatario()}
				</div>
			{:else if stato === 'file' && plain?.t === 'file' && fileUrl}
				<div class="flex flex-col gap-4">
					<span class="text-muted-foreground flex items-center gap-2 text-sm">
						<LiveDot label="Esito:" />
						file decifrato
					</span>
					<p class="text-muted-foreground text-sm">
						Per sicurezza il file non viene aperto automaticamente: scaricalo e aprilo con
						un'applicazione di tua scelta.
					</p>
					<div><Button href={fileUrl} download={plain.n}>Scarica {plain.n}</Button></div>
					{@render azioniDestinatario()}
				</div>
			{:else if stato === 'credenziale' && plain?.t === 'credential'}
				<div class="flex flex-col gap-4">
					<span class="text-muted-foreground flex items-center gap-2 text-sm">
						<LiveDot label="Esito:" />
						credenziale decifrata
					</span>
					<h2 class="text-base wrap-anywhere">{plain.title}</h2>
					<CredentialFields
						username={plain.username}
						password={plain.password}
						url={plain.url}
						note={plain.note}
					/>
					{@render azioniDestinatario()}
				</div>
			{:else if stato === 'raccolta' && plain?.t === 'bundle'}
				<div class="flex flex-col gap-5">
					<span class="text-muted-foreground flex items-center gap-2 text-sm">
						<LiveDot label="Esito:" />
						{plain.items.length} elementi decifrati
					</span>
					{#each plain.items as voce, i (i)}
						<div class="flex flex-col gap-2">
							<div class="flex min-w-0 items-baseline gap-2">
								<span class="text-muted-foreground shrink-0 text-xs">
									{voce.t === 'credential' ? 'Credenziale' : voce.t === 'file' ? 'File' : 'Testo'}
								</span>
								<span class="min-w-0 text-sm wrap-anywhere">{etichetta(voce)}</span>
							</div>
							{#if voce.t === 'credential'}
								<CredentialFields
									username={voce.username}
									password={voce.password}
									url={voce.url}
									note={voce.note}
									idPrefix="cred-{i}"
								/>
							{:else if voce.t === 'text'}
								<p class="bg-card rounded-card border-border border p-3 font-mono text-sm break-words whitespace-pre-wrap">
									{voce.d}
								</p>
							{:else}
								<p class="text-muted-foreground text-sm">
									I file di una raccolta si salvano nel vault: da lì puoi scaricarli.
								</p>
							{/if}
						</div>
					{/each}
					{@render azioniDestinatario()}
				</div>
			{/if}
		</Ticks>
	</div>
</div>
