<script lang="ts">
	// Schermata "Condividi": compone un segreto (testo o file), lo cifra SOLO nel browser
	// (#lib/crypto/crypto.ts, docs/FORMAT.md) e lo manda al server già cifrato. Il server non
	// vede mai il contenuto in chiaro né la chiave: la chiave finisce solo nel fragment (#) del
	// link finale, che il browser non invia mai in una richiesta HTTP.
	import { Button } from '#lib/components/ui/button/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import {
		Card,
		CardContent,
		CardHeader,
		CardTitle,
		CardDescription,
		CardFooter
	} from '#lib/components/ui/card/index.js';
	import { Alert, AlertTitle, AlertDescription } from '#lib/components/ui/alert/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import SegmentedControl from '#lib/components/segmented-control.svelte';
	import Mascot from '#lib/components/mascot.svelte';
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

<div class="mx-auto flex max-w-lg flex-col gap-4 p-4">
	{#if stato === 'form'}
		<Card>
			<CardHeader>
				<CardTitle>Condividi un segreto</CardTitle>
				<CardDescription>
					{#if distruggiAllaLettura}
						Crea un link che si autodistrugge dopo la prima lettura: non appena qualcuno lo apre
						e ne vede il contenuto, il link smette di funzionare per sempre, anche per te.
					{:else}
						Crea un link che resta leggibile più volte, finché non scade.
					{/if}
				</CardDescription>
			</CardHeader>
			<CardContent>
				<form class="flex flex-col gap-4" onsubmit={condividi}>
					<SegmentedControl options={tipoOptions} bind:value={tipo} ariaLabel="Tipo di contenuto" />

					{#if tipo === 'text'}
						<div class="flex flex-col gap-2">
							<Label for="testo-segreto">Il segreto da condividere</Label>
							<Textarea
								id="testo-segreto"
								bind:value={testo}
								placeholder="Scrivi qui la password, la chiave o il messaggio da condividere…"
								rows={5}
							/>
						</div>
					{:else}
						<div class="flex flex-col gap-2">
							<Label for="file-segreto">Il file da condividere</Label>
							<Input id="file-segreto" type="file" bind:files={fileList} />
							{#if fileList?.[0]}
								<p class="text-muted-foreground text-sm">
									{fileList[0].name} · {Math.ceil(fileList[0].size / 1024)} KB
								</p>
							{/if}
							<p class="text-muted-foreground text-sm">Dimensione massima: 10 MB.</p>
						</div>
					{/if}

					<fieldset class="flex flex-col gap-2">
						<legend class="text-sm font-medium"
							>Per quanto tempo il link deve restare disponibile</legend
						>
						<SegmentedControl options={ttlOptions} bind:value={ttlSeconds} ariaLabel="Scadenza del link" />
						<p class="text-muted-foreground text-sm">
							{#if distruggiAllaLettura}
								In ogni caso, il link smette di funzionare non appena qualcuno lo apre e ne vede
								il contenuto — non serve aspettare la scadenza.
							{:else}
								Con "distruggi dopo la prima lettura" disattivato, il link resta leggibile più
								volte fino a questa scadenza.
							{/if}
						</p>
					</fieldset>

					<label
						for="distruggi-alla-lettura"
						class="group/field-label hover:bg-muted -mx-2 -my-1 flex cursor-pointer items-center gap-2 rounded-md px-2 py-1 transition-colors"
					>
						<FlameIcon class="text-muted-foreground size-4 shrink-0" />
						<div class="flex min-w-0 flex-1 flex-col gap-0.5">
							<span class="text-sm leading-none font-medium">Distruggi dopo la prima lettura</span>
							<p class="text-muted-foreground text-sm">
								{#if distruggiAllaLettura}
									Attivo: una sola persona potrà aprire il link.
								{:else}
									Disattivato: il link resterà consultabile da chiunque lo abbia, fino alla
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

					{#if erroreForm}
						<Alert variant="destructive">
							<AlertTitle>Non è stato possibile creare il link</AlertTitle>
							<AlertDescription>{erroreForm}</AlertDescription>
						</Alert>
					{/if}

					<Button type="submit" disabled={inCorso}>
						{inCorso ? 'Creazione del link…' : 'Crea il link'}
					</Button>
				</form>
			</CardContent>
		</Card>
	{:else}
		<Card>
			<CardHeader>
				<div class="flex items-center gap-2">
					<Mascot variant="bust" class="size-8" />
					<CardTitle>Il link è pronto</CardTitle>
				</div>
				<CardDescription>
					{#if distruzioneSceltaPerQuestoLink}
						Il link funziona una sola volta: appena viene aperto e il contenuto viene mostrato,
						smette di funzionare per chiunque, incluso tu se lo riapri. Resterà disponibile al
						massimo per {scadenzaScelta}, ma solo se nessuno lo apre prima.
					{:else}
						Il link resterà consultabile più volte, da chiunque lo abbia, per {scadenzaScelta}.
					{/if}
				</CardDescription>
			</CardHeader>
			<CardContent>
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
			</CardContent>
			<CardFooter>
				<Button type="button" variant="secondary" onclick={nuovoSegreto}>
					Condividi un altro segreto
				</Button>
			</CardFooter>
		</Card>
	{/if}
</div>
