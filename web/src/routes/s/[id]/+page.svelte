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
	import { decrypt, importKey, type Plain } from '#lib/crypto/crypto.js';
	import { revealSecret } from '#lib/api/secrets.js';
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
		| 'file';

	let stato = $state<Stato>('pronto');
	let plain = $state<Plain | null>(null);
	let fileUrl = $state<string | null>(null);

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
			if (plain.t === 'file') {
				const bytes = base64urlToBytes(plain.d);
				fileUrl = URL.createObjectURL(new Blob([bytes], { type: plain.m }));
				stato = 'file';
			} else {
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
				</div>
			{/if}
		</Ticks>
	</div>
</div>
