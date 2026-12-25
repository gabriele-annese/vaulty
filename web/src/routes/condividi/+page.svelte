<script lang="ts">
	// Schermata "Condividi": compone un segreto (testo o file), lo cifra SOLO nel browser
	// (#lib/crypto/crypto.ts, docs/FORMAT.md) e lo manda al server già cifrato. Il server non
	// vede mai il contenuto in chiaro né la chiave: la chiave finisce solo nel fragment (#) del
	// link finale, che il browser non invia mai in una richiesta HTTP.
	import { Button } from '#lib/components/ui/button/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { Separator } from '#lib/components/ui/separator/index.js';
	import Ticks from '#lib/components/vantage/ticks.svelte';
	import Measure from '#lib/components/vantage/measure.svelte';
	import LiveDot from '#lib/components/vantage/live-dot.svelte';
	import { Alert, AlertTitle, AlertDescription } from '#lib/components/ui/alert/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import SegmentedControl from '#lib/components/segmented-control.svelte';
	import { toast } from 'svelte-sonner';
	import CopyIcon from '@lucide/svelte/icons/copy';
	import CheckIcon from '@lucide/svelte/icons/check';
	import FileTextIcon from '@lucide/svelte/icons/file-text';
	import FileIcon from '@lucide/svelte/icons/file';
	import FlameIcon from '@lucide/svelte/icons/flame';
	import { b64urlEncode, encrypt, exportKey, generateKey, type Plain } from '#lib/crypto/crypto.js';
	import { createSecret } from '#lib/api/secrets.js';

	// Stato a macchina della pagina: 'form' per comporre il segreto, 'pronto' per mostrare il
	// link già generato. Due soli stati: non serve altro che un $state per rappresentarli.
	let stato = $state<'form' | 'pronto'>('form');

	type Tipo = 'text' | 'file';
	let tipo = $state<Tipo>('text');
	const tipoOptions = [
		{ value: 'text' as const, label: 'Testo', icon: FileTextIcon },
		{ value: 'file' as const, label: 'File', icon: FileIcon }
	];
	let testo = $state('');
	let fileList = $state<FileList | null>(null);

	// Preset di scadenza in linguaggio naturale: il brief vieta parole come "TTL" nell'interfaccia.
	// I secondi restano un dettaglio interno, necessario solo per parlare con l'API.
	const PRESET_SCADENZA = [
		{ seconds: 3600, label: '1 ora' },
		{ seconds: 86400, label: '1 giorno' },
		{ seconds: 604800, label: '7 giorni' }
	] as const;
	let ttlSeconds = $state<number>(86400); // "1 giorno" selezionato di default
	const ttlOptions = PRESET_SCADENZA.map((p) => ({ value: p.seconds, label: p.label }));

	// Default true: il link si autodistrugge alla prima lettura (comportamento di sempre).
	// Disattivandolo, il link resta leggibile più volte fino alla scadenza scelta sopra —
	// l'utente lo fa apposta (per condividerlo con più persone o rileggerlo lui stesso), non è
	// mai il comportamento implicito: vedi burnAfterRead in #lib/api/secrets.ts.
	let distruggiAllaLettura = $state(true);

	const MAX_FILE_BYTES = 10 * 1024 * 1024; // 10 MiB — limite dichiarato in docs/FORMAT.md
	const MAX_TEXT_BYTES = 64 * 1024; // 64 KiB di plaintext — idem

	let inCorso = $state(false);
	let erroreForm = $state('');

	// Stato "pronto": linkCompleto contiene la chiave nel fragment. Vive SOLO in questo
	// $state — mai in localStorage/sessionStorage, mai loggato — così sparisce non appena
	// l'utente chiude o ricarica la pagina, ed è esattamente quello che vogliamo: la chiave non
	// deve sopravvivere più a lungo di questa schermata.
	let linkCompleto = $state('');
	let scadenzaScelta = $state('');
	let distruzioneSceltaPerQuestoLink = $state(true); // congelato al momento della creazione, non legato al valore corrente del form
	let copiato = $state(false);

	function presetLabel(seconds: number): string {
		return PRESET_SCADENZA.find((p) => p.seconds === seconds)?.label ?? '';
	}

	async function condividi(e: SubmitEvent) {
		e.preventDefault();
		erroreForm = '';

		let plain: Plain;
		if (tipo === 'text') {
			const d = testo.trim();
			if (!d) {
				erroreForm = 'Scrivi il segreto da condividere.';
				return;
			}
			if (new TextEncoder().encode(d).length > MAX_TEXT_BYTES) {
				erroreForm = 'Il testo è troppo lungo.';
				return;
			}
			plain = { t: 'text', d };
		} else {
			const file = fileList?.[0];
			if (!file) {
				erroreForm = 'Scegli un file da condividere.';
				return;
			}
			if (file.size > MAX_FILE_BYTES) {
				erroreForm = 'Il file è troppo grande: il limite è 10 MB.';
				return;
			}
			const bytes = new Uint8Array(await file.arrayBuffer());
			plain = {
				t: 'file',
				n: file.name,
				m: file.type || 'application/octet-stream',
				d: b64urlEncode(bytes)
			};
		}

		inCorso = true;
		try {
			// La chiave esiste solo dentro questa funzione fino a quando non finisce nel
			// fragment di linkCompleto: non viene mai passata altrove, né loggata.
			const key = generateKey();
			const payload = await encrypt(plain, key);
			const { id } = await createSecret(payload, ttlSeconds, distruggiAllaLettura);

			linkCompleto = `${location.origin}/s/${id}#${exportKey(key)}`;
			scadenzaScelta = presetLabel(ttlSeconds);
			distruzioneSceltaPerQuestoLink = distruggiAllaLettura;
			stato = 'pronto';
		} catch (err) {
			console.error('condividi: creazione del segreto fallita', err);
			erroreForm = err instanceof Error ? err.message : 'Si è verificato un errore imprevisto.';
		} finally {
			inCorso = false;
		}
	}

	function selezionaTutto(e: Event) {
		(e.currentTarget as HTMLInputElement).select();
	}

	async function copiaLink() {
		try {
			await navigator.clipboard.writeText(linkCompleto);
		} catch {
			// Clipboard non disponibile (permessi negati, contesto non sicuro, browser
			// datato): non blocchiamo l'utente, il link resta comunque leggibile e
			// selezionabile a mano nel campo qui sopra.
		}
		copiato = true;
		toast.success('Link copiato.');
		setTimeout(() => (copiato = false), 2000);
	}

	function nuovoSegreto() {
		// Azzeriamo anche linkCompleto: è l'unico posto dove la chiave di questo segreto
		// resta in memoria, e non ha più motivo di esistere una volta passati al prossimo.
		stato = 'form';
		tipo = 'text';
		testo = '';
		fileList = null;
		ttlSeconds = 86400;
		distruggiAllaLettura = true;
		linkCompleto = '';
		scadenzaScelta = '';
		erroreForm = '';
		copiato = false;
	}
</script>

<!-- Banco di lavoro, non una Card: a sinistra si compone il segreto, a destra si decide
     quanto dura e come muore. Prima era una colonna sola larga 512px dentro un contenitore
     largo 896, con i parametri infilati in mezzo al modulo.

     La stessa spiegazione ("il link muore alla prima lettura") compariva QUATTRO volte nello
     stesso schermo: nella descrizione della Card, sotto i preset di scadenza, dentro
     l'etichetta dell'interruttore e di nuovo nella schermata del link pronto. Ora sta una
     volta sola, accanto all'interruttore, cioè dove la decisione si prende davvero. -->
<div class="flex flex-col gap-8">
	{#if stato === 'form'}
		<h1>Condividi un segreto</h1>

		<form class="grid items-start gap-6 md:grid-cols-[minmax(0,1.4fr)_minmax(0,1fr)]" onsubmit={condividi}>
			<div class="flex flex-col gap-4">
				<SegmentedControl options={tipoOptions} bind:value={tipo} ariaLabel="Tipo di contenuto" />

				{#if tipo === 'text'}
					<div class="flex flex-col gap-2">
						<Label for="testo-segreto">Il segreto da condividere</Label>
						<Textarea
							id="testo-segreto"
							bind:value={testo}
							placeholder="Scrivi qui la password, la chiave o il messaggio da condividere…"
							rows={12}
							class="min-h-64"
						/>
					</div>
				{:else}
					<div class="flex flex-col gap-2">
						<Label for="file-segreto">Il file da condividere</Label>
						<Input id="file-segreto" type="file" bind:files={fileList} />
						{#if fileList?.[0]}
							<p class="text-muted-foreground flex items-center gap-2 text-sm">
								<span class="min-w-0 truncate">{fileList[0].name}</span>
								<Measure value={Math.ceil(fileList[0].size / 1024)} unit="KB" size="sm" />
							</p>
						{/if}
						<p class="text-muted-foreground text-sm">
							Dimensione massima: <Measure value="10" unit="MB" size="sm" />
						</p>
					</div>
				{/if}

				{#if erroreForm}
					<Alert variant="destructive">
						<AlertTitle>Non è stato possibile creare il link</AlertTitle>
						<AlertDescription>{erroreForm}</AlertDescription>
					</Alert>
				{/if}
			</div>

			<div class="flex flex-col gap-4">
				<Ticks class="flex flex-col gap-5">
					<fieldset class="flex flex-col gap-2">
						<legend class="mb-2 text-sm">Per quanto tempo il link resta disponibile</legend>
						<SegmentedControl
							options={ttlOptions}
							bind:value={ttlSeconds}
							ariaLabel="Scadenza del link"
						/>
					</fieldset>

					<Separator />

					<!-- L'unico punto dello schermo che spiega la distruzione alla lettura: è anche
					     l'unico in cui si può cambiarla. -->
					<label
						for="distruggi-alla-lettura"
						class="group/field-label hover:bg-secondary -mx-2 -my-1 flex cursor-pointer items-start gap-3 rounded-card px-2 py-1 transition-colors"
					>
						<FlameIcon class="text-muted-foreground mt-0.5 size-4 shrink-0" />
						<div class="flex min-w-0 flex-1 flex-col gap-1">
							<span class="text-foreground text-sm leading-none">Distruggi dopo la prima lettura</span>
							<p class="text-muted-foreground text-sm">
								{#if distruggiAllaLettura}
									Una sola persona potrà aprirlo: subito dopo, il link smette di
									funzionare per sempre, anche per te.
								{:else}
									Chiunque abbia il link potrà rileggerlo quante volte vuole, fino alla
									scadenza.
								{/if}
							</p>
						</div>
						<Switch
							id="distruggi-alla-lettura"
							aria-label="Distruggi dopo la prima lettura"
							bind:checked={distruggiAllaLettura}
						/>
					</label>
				</Ticks>

				<Button type="submit" disabled={inCorso} class="w-full">
					{inCorso ? 'Creazione del link…' : 'Crea il link'}
				</Button>
			</div>
		</form>
	{:else}
		<!-- Il momento lime della schermata: qualcosa è stato creato ed è vivo. Qui la frase
		     NON ripete la regola generale, dice i fatti di QUESTO link. -->
		<div class="flex flex-col gap-3">
			<span class="text-muted-foreground flex items-center gap-2 text-sm">
				<LiveDot label="Stato del link:" />
				attivo
			</span>
			<h1>Il link è pronto</h1>
		</div>

		<Ticks padding="lg" class="flex flex-col gap-6">
			<div class="flex flex-col gap-2">
				<Label for="link-pronto">Link da condividere</Label>
				<div class="flex gap-2">
					<Input id="link-pronto" readonly value={linkCompleto} onclick={selezionaTutto} />
					<Button
						type="button"
						variant="outline"
						size="icon"
						onclick={copiaLink}
						aria-label="Copia il link"
					>
						{#if copiato}
							<CheckIcon />
						{:else}
							<CopyIcon />
						{/if}
					</Button>
				</div>
				{#if copiato}
					<p class="text-muted-foreground text-sm">Copiato.</p>
				{/if}
			</div>

			<Separator />

			<dl class="grid gap-4 sm:grid-cols-2">
				<div class="flex flex-col gap-1">
					<dt class="text-muted-foreground text-sm">Scade fra</dt>
					<dd><Measure value={scadenzaScelta} /></dd>
				</div>
				<div class="flex flex-col gap-1">
					<dt class="text-muted-foreground text-sm">Aperture consentite</dt>
					<dd>
						{#if distruzioneSceltaPerQuestoLink}
							<Measure value="1" unit="sola, poi si distrugge" />
						{:else}
							<Measure value="illimitate" />
						{/if}
					</dd>
				</div>
			</dl>
		</Ticks>

		<div>
			<Button type="button" variant="outline" onclick={nuovoSegreto}>
				Condividi un altro segreto
			</Button>
		</div>
	{/if}
</div>
