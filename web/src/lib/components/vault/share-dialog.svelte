<script lang="ts">
	// Condivisione di uno o più elementi del vault tramite link temporaneo (D41).
	//
	// Fino a qui /condividi e il vault erano due mondi separati: questo componente è il ponte.
	// Prende contenuti GIÀ DECIFRATI (chi lo apre li ha appena letti dal vault), li traduce nel
	// formato dei link temporanei (docs/FORMAT.md) e li cifra con una chiave NUOVA, generata
	// qui e mai riusata — la chiave del vault non entra mai in un link, altrimenti chi riceve
	// il link potrebbe leggere l'intero vault invece della singola voce condivisa.
	//
	// La chiave del link vive solo in `linkCompleto`, dentro il fragment (#): non viene mai
	// inviata al server, mai salvata, mai registrata — stesso identico principio di
	// routes/condividi/+page.svelte, da cui questo componente eredita anche i controlli.
	import * as Dialog from '#lib/components/ui/dialog/index.ts';
	import { Button } from '#lib/components/ui/button/index.ts';
	import { Input } from '#lib/components/ui/input/index.ts';
	import { Label } from '#lib/components/ui/label/index.ts';
	import { Switch } from '#lib/components/ui/switch/index.ts';
	import { Separator } from '#lib/components/ui/separator/index.ts';
	import { Alert, AlertDescription } from '#lib/components/ui/alert/index.ts';
	import SegmentedControl from '#lib/components/segmented-control.svelte';
	import Measure from '#lib/components/vantage/measure.svelte';
	import LiveDot from '#lib/components/vantage/live-dot.svelte';
	import CopyIcon from '@lucide/svelte/icons/copy';
	import CheckIcon from '@lucide/svelte/icons/check';
	import FlameIcon from '@lucide/svelte/icons/flame';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import { toast } from 'svelte-sonner';
	import { encrypt, exportKey, generateKey, type BundleEntry, type Plain } from '#lib/crypto/crypto.ts';
	import { createSecret } from '#lib/api/secrets.ts';
	import type { VaultItemContent } from '#lib/api/vault-shared.ts';

	interface Props {
		open: boolean;
		/** Contenuti già decifrati da condividere. Il registro cartelle non arriva mai qui. */
		items: VaultItemContent[];
		onClose: () => void;
	}

	let { open = $bindable(), items, onClose }: Props = $props();

	// Stesso limite dichiarato in docs/FORMAT.md e già applicato da /condividi e da ItemForm.
	const MAX_PAYLOAD_BYTES = 10 * 1024 * 1024;

	const PRESET_SCADENZA = [
		{ seconds: 3600, label: '1 ora' },
		{ seconds: 86400, label: '1 giorno' },
		{ seconds: 604800, label: '7 giorni' }
	] as const;
	const ttlOptions = PRESET_SCADENZA.map((p) => ({ value: p.seconds, label: p.label }));

	let ttlSeconds = $state<number>(86400);
	let distruggiAllaLettura = $state(true);
	let busy = $state(false);
	let errorMsg = $state<string | null>(null);

	let linkCompleto = $state('');
	let scadenzaScelta = $state('');
	let distruzioneSceltaPerQuestoLink = $state(true);
	let copiato = $state(false);

	// Il componente resta montato fra un'apertura e l'altra (stesso pattern di ItemForm): senza
	// questo, riaprirlo mostrerebbe il link — e quindi la chiave — della condivisione
	// precedente, che non deve sopravvivere alla sua schermata.
	$effect(() => {
		if (!open) return;
		ttlSeconds = 86400;
		distruggiAllaLettura = true;
		busy = false;
		errorMsg = null;
		linkCompleto = '';
		scadenzaScelta = '';
		copiato = false;
	});

	/** Etichetta di una voce nell'elenco di riepilogo. */
	function etichetta(content: VaultItemContent): string {
		switch (content.t) {
			case 'credential':
				return content.title;
			case 'file':
				return content.n;
			case 'text':
				return content.title;
			case 'folders':
				return '';
		}
	}

	function tipoLabel(content: VaultItemContent): string {
		switch (content.t) {
			case 'credential':
				return 'Credenziale';
			case 'file':
				return 'File';
			case 'text':
				return 'Testo';
			case 'folders':
				return '';
		}
	}

	/**
	 * Da contenuto del vault a voce di un link temporaneo.
	 *
	 * Il titolo di un elemento "testo" non viaggia: `{t:'text'}` in FORMAT.md ha il solo campo
	 * `d`, e aggiungergliene uno cambierebbe i byte dei test vector già congelati (e quindi
	 * ogni link mai creato). Per le credenziali il titolo c'è, perché fa parte del tipo. La
	 * `note` di una credenziale diventa sempre una stringa, anche vuota: nel formato dei link
	 * non è opzionale (nessuno storico da rispettare, un link vive al massimo sette giorni).
	 */
	function toEntry(content: VaultItemContent): BundleEntry | null {
		switch (content.t) {
			case 'text':
				return { t: 'text', d: content.d };
			case 'file':
				return { t: 'file', n: content.n, m: content.m, d: content.d };
			case 'credential':
				return {
					t: 'credential',
					title: content.title,
					username: content.username,
					password: content.password,
					url: content.url,
					note: content.note ?? ''
				};
			case 'folders':
				return null;
		}
	}

	function presetLabel(seconds: number): string {
		return PRESET_SCADENZA.find((p) => p.seconds === seconds)?.label ?? '';
	}

	async function crea() {
		errorMsg = null;
		const entries = items.map(toEntry).filter((e): e is BundleEntry => e !== null);
		if (entries.length === 0) {
			errorMsg = 'Non c’è niente da condividere.';
			return;
		}

		// Una voce sola viaggia come se stessa, non dentro una raccolta di uno: così un link a
		// una credenziale condivisa da qui è indistinguibile da uno creato altrove, e chi lo
		// riceve non vede un elenco di un elemento solo.
		const plain: Plain = entries.length === 1 ? entries[0] : { t: 'bundle', items: entries };

		busy = true;
		try {
			// La chiave esiste solo dentro questa funzione finché non finisce nel fragment di
			// linkCompleto: non viene mai passata altrove, né registrata.
			const key = generateKey();
			const payload = await encrypt(plain, key);

			// Controllo DOPO la cifratura: il limite vale sul payload che il server riceverà,
			// non sul contenuto in chiaro (base64 dei file compreso).
			if (payload.length > MAX_PAYLOAD_BYTES) {
				const grosso = items.find((c) => c.t === 'file');
				errorMsg = grosso
					? `La selezione è troppo grande da condividere in un link solo (il limite è 10 MB). Il file "${etichetta(grosso)}" è probabilmente la causa.`
					: 'La selezione è troppo grande da condividere in un link solo (il limite è 10 MB).';
				return;
			}

			const { id } = await createSecret(payload, ttlSeconds, distruggiAllaLettura);
			linkCompleto = `${location.origin}/s/${id}#${exportKey(key)}`;
			scadenzaScelta = presetLabel(ttlSeconds);
			distruzioneSceltaPerQuestoLink = distruggiAllaLettura;
		} catch (err) {
			console.error('condivisione dal vault: creazione del link fallita', err);
			errorMsg = err instanceof Error ? err.message : 'Si è verificato un errore imprevisto.';
		} finally {
			busy = false;
		}
	}

	async function copiaLink() {
		try {
			await navigator.clipboard.writeText(linkCompleto);
		} catch {
			// Appunti non disponibili (permessi negati, contesto non sicuro): non blocchiamo
			// l'utente, il link resta leggibile e selezionabile a mano nel campo qui sopra.
		}
		copiato = true;
		toast.success('Link copiato.');
		setTimeout(() => (copiato = false), 2000);
	}

	function selezionaTutto(e: Event) {
		(e.currentTarget as HTMLInputElement).select();
	}

	function chiudi() {
		// Azzeriamo linkCompleto: è l'unico posto dove la chiave di questo link resta in
		// memoria, e non ha più motivo di esistere.
		linkCompleto = '';
		open = false;
		onClose();
	}
</script>

<Dialog.Root bind:open onOpenChange={(o) => { if (!o) { linkCompleto = ''; onClose(); } }}>
	<Dialog.Content class="sm:max-w-lg">
		<Dialog.Header>
			<Dialog.Title>
				{linkCompleto ? 'Il link è pronto' : items.length === 1 ? 'Condividi questo elemento' : `Condividi ${items.length} elementi`}
			</Dialog.Title>
			{#if !linkCompleto}
				<Dialog.Description>
					Il contenuto viene ricifrato in questo browser con una chiave nuova, valida solo per
					questo link. La chiave del tuo vault non ci finisce mai dentro.
				</Dialog.Description>
			{/if}
		</Dialog.Header>

		{#if !linkCompleto}
			<div class="flex flex-col gap-5">
				<!-- Riepilogo di cosa sta per uscire dal vault: è l'ultima occasione per accorgersi
				     di aver selezionato una voce di troppo. -->
				<ul class="flex flex-col gap-1 text-sm">
					{#each items as content, i (i)}
						<li class="flex min-w-0 items-baseline gap-2">
							<span class="text-muted-foreground shrink-0 text-xs">{tipoLabel(content)}</span>
							<span class="min-w-0 wrap-anywhere">{etichetta(content)}</span>
						</li>
					{/each}
				</ul>

				<Separator />

				<fieldset class="flex flex-col gap-2">
					<legend class="mb-2 text-sm">Per quanto tempo il link resta disponibile</legend>
					<SegmentedControl options={ttlOptions} bind:value={ttlSeconds} ariaLabel="Scadenza del link" />
				</fieldset>

				<!-- Stessa formulazione e stesso unico punto di decisione di /condividi: la regola
				     si spiega dove la si cambia, non quattro volte nello stesso schermo. -->
				<label
					for="condividi-distruggi"
					class="hover:bg-secondary -mx-2 -my-1 flex cursor-pointer items-start gap-3 rounded-card px-2 py-1 transition-colors"
				>
					<FlameIcon class="text-muted-foreground mt-0.5 size-4 shrink-0" />
					<div class="flex min-w-0 flex-1 flex-col gap-1">
						<span class="text-foreground text-sm leading-none">Distruggi dopo la prima lettura</span>
						<p class="text-muted-foreground text-sm">
							{#if distruggiAllaLettura}
								Una sola persona potrà aprirlo: subito dopo, il link smette di funzionare per
								sempre, anche per te.
							{:else}
								Chiunque abbia il link potrà rileggerlo quante volte vuole, fino alla scadenza.
							{/if}
						</p>
					</div>
					<Switch
						id="condividi-distruggi"
						aria-label="Distruggi dopo la prima lettura"
						bind:checked={distruggiAllaLettura}
					/>
				</label>

				<p class="text-muted-foreground text-sm">
					L'elemento resta nel tuo vault: il link ne condivide una copia, e cancellarlo dal
					vault non revoca il link.
				</p>
			</div>
		{:else}
			<div class="flex flex-col gap-5">
				<span class="text-muted-foreground flex items-center gap-2 text-sm">
					<LiveDot label="Stato del link:" />
					attivo
				</span>

				<div class="flex flex-col gap-2">
					<Label for="vault-link-pronto">Link da condividere</Label>
					<div class="flex gap-2">
						<Input id="vault-link-pronto" readonly value={linkCompleto} onclick={selezionaTutto} />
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

				<p class="text-muted-foreground text-sm">
					Copia il link adesso: la sua chiave vive solo in questa schermata, e chiudendola non
					è più recuperabile da nessuno, nemmeno da te.
				</p>
			</div>
		{/if}

		{#if errorMsg}
			<Alert variant="destructive"><AlertDescription>{errorMsg}</AlertDescription></Alert>
		{/if}

		<Dialog.Footer>
			{#if linkCompleto}
				<Button onclick={chiudi}>Ho copiato il link</Button>
			{:else}
				<Button variant="outline" disabled={busy} onclick={chiudi}>Annulla</Button>
				<Button disabled={busy || items.length === 0} onclick={crea}>
					{#if busy}
						<LoaderCircleIcon class="animate-spin" />
						Creazione del link…
					{:else}
						Crea il link
					{/if}
				</Button>
			{/if}
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
