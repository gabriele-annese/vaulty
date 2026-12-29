<script lang="ts">
	// Importazione di credenziali da un CSV (D40), in tre passi dentro un solo dialogo:
	// scelta del file → riconoscimento e mappatura → esecuzione con riepilogo.
	//
	// Componente "muto" rispetto a cifratura e rete, come ItemForm: analizza il CSV (tutto in
	// questo browser: il file non viene mai caricato da nessuna parte) e, a conferma, passa le
	// credenziali in chiaro a onImport — cifrare e salvare è del chiamante, che conosce
	// l'ItemContext e la base URL del vault.
	import * as Dialog from '#lib/components/ui/dialog/index.ts';
	import { Button } from '#lib/components/ui/button/index.ts';
	import { Input } from '#lib/components/ui/input/index.ts';
	import { Label } from '#lib/components/ui/label/index.ts';
	import { Switch } from '#lib/components/ui/switch/index.ts';
	import { Alert, AlertDescription, AlertTitle } from '#lib/components/ui/alert/index.ts';
	import { Badge } from '#lib/components/ui/badge/index.ts';
	import { Separator } from '#lib/components/ui/separator/index.ts';
	import Measure from '#lib/components/vantage/measure.svelte';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import CheckIcon from '@lucide/svelte/icons/check';
	import TriangleAlertIcon from '@lucide/svelte/icons/triangle-alert';
	import {
		analyzeCsv,
		FIELD_LABELS,
		FIELDS,
		rowsToCredentials,
		type ColumnMapping,
		type CredentialDraft,
		type CsvAnalysis,
		type Field
	} from '#lib/csv/credentials.ts';
	import type { ImportOutcome } from '#lib/vault/csv-flow.ts';

	export interface ImportOptions {
		destinationFolderId: string | null;
		useCsvFolders: boolean;
		skipDuplicates: boolean;
	}

	interface Props {
		open: boolean;
		/** Stesse opzioni del selettore cartella di ItemForm (radice inclusa come prima voce). */
		folderOptions: { id: string | null; label: string }[];
		onImport: (
			drafts: CredentialDraft[],
			options: ImportOptions,
			onProgress: (done: number, total: number) => void
		) => Promise<ImportOutcome>;
		onClose: () => void;
	}

	let { open = $bindable(), folderOptions, onImport, onClose }: Props = $props();

	type Step = 'file' | 'mappa' | 'esecuzione' | 'fatto';
	let step = $state<Step>('file');
	let fileName = $state('');
	let analysis = $state<CsvAnalysis | null>(null);
	let mapping = $state<ColumnMapping | null>(null);
	let errorMsg = $state<string | null>(null);

	let destinationFolderId = $state<string | null>(null);
	let useCsvFolders = $state(true);
	let skipDuplicates = $state(true);

	let done = $state(0);
	let total = $state(0);
	let outcome = $state<ImportOutcome | null>(null);

	// Il componente resta montato fra un'apertura e l'altra (stesso pattern di ItemForm):
	// senza questo, riaprirlo mostrerebbe il riepilogo dell'import precedente.
	$effect(() => {
		if (!open) return;
		step = 'file';
		fileName = '';
		analysis = null;
		mapping = null;
		errorMsg = null;
		destinationFolderId = null;
		useCsvFolders = true;
		skipDuplicates = true;
		done = 0;
		total = 0;
		outcome = null;
	});

	// Le righe tradotte secondo la mappatura CORRENTE: cambiando una colonna a mano, conteggi
	// e anteprima si aggiornano subito, senza rileggere il file.
	const mapped = $derived.by(() => {
		if (!analysis || !mapping) return null;
		return rowsToCredentials(analysis.header, analysis.dataRows, mapping);
	});

	const hasFolderColumn = $derived(mapping?.folder !== null && mapping?.folder !== undefined);

	async function onFileChange(e: Event) {
		const file = (e.currentTarget as HTMLInputElement).files?.[0];
		if (!file) return;
		errorMsg = null;
		fileName = file.name;
		try {
			// Letto e analizzato interamente qui: nessuna richiesta di rete, il file non lascia
			// mai questo browser.
			const text = await file.text();
			const a = analyzeCsv(text);
			analysis = a;
			mapping = { ...a.mapping };
			useCsvFolders = a.mapping.folder !== null;
			step = 'mappa';
		} catch (err) {
			console.error('import CSV: analisi fallita', err);
			errorMsg = err instanceof Error ? err.message : 'Non è stato possibile leggere il file.';
			analysis = null;
		}
	}

	/** Assegna una colonna a un campo, togliendola a chi la aveva: due campi non possono condividerla. */
	function assign(field: Field, value: string) {
		if (!mapping) return;
		const index = value === '' ? null : Number(value);
		const next: ColumnMapping = { ...mapping, [field]: index };
		if (index !== null) {
			for (const other of FIELDS) {
				if (other !== field && next[other] === index) next[other] = null;
			}
		}
		mapping = next;
	}

	async function run() {
		if (!mapped || mapped.items.length === 0) return;
		step = 'esecuzione';
		done = 0;
		total = mapped.items.length;
		errorMsg = null;
		try {
			outcome = await onImport(
				mapped.items,
				{ destinationFolderId, useCsvFolders: useCsvFolders && hasFolderColumn, skipDuplicates },
				(d, t) => {
					done = d;
					total = t;
				}
			);
			step = 'fatto';
		} catch (err) {
			console.error('import CSV: importazione fallita', err);
			errorMsg = 'Non è stato possibile completare l’importazione. Riprova più tardi.';
			step = 'mappa';
		}
	}

	function close() {
		open = false;
		onClose();
	}
</script>

<Dialog.Root bind:open onOpenChange={(o) => { if (!o) onClose(); }}>
	<!-- Più larga della misura predefinita: la tabella di mappatura ha una riga per campo con
	     un selettore accanto, e a 448px le etichette andrebbero a capo una per una. -->
	<Dialog.Content class="sm:max-w-lg lg:max-w-2xl">
		<Dialog.Header>
			<Dialog.Title>Importa credenziali da CSV</Dialog.Title>
			<Dialog.Description>
				Il file viene letto e cifrato in questo browser: non viene caricato da nessuna parte,
				e il server riceve solo credenziali già cifrate.
			</Dialog.Description>
		</Dialog.Header>

		{#if step === 'file'}
			<div class="flex flex-col gap-2">
				<Label for="csv-file">File CSV</Label>
				<Input id="csv-file" type="file" accept=".csv,text/csv" onchange={onFileChange} />
				<p class="text-muted-foreground text-sm">
					Vanno bene i file esportati da Chrome, Edge, Firefox, Bitwarden, LastPass, KeePass e
					1Password. Un file con intestazioni diverse si può mappare a mano al passo
					successivo.
				</p>
			</div>
		{:else if step === 'mappa' && analysis && mapping && mapped}
			<div class="flex flex-col gap-5">
				<div class="flex flex-wrap items-center gap-2 text-sm">
					<span class="text-muted-foreground">{fileName}</span>
					{#if analysis.format}
						<Badge variant="secondary">Formato {analysis.format.label}</Badge>
					{:else}
						<Badge variant="secondary">Formato non riconosciuto</Badge>
					{/if}
				</div>

				{#if !analysis.format}
					<Alert>
						<AlertTitle>Controlla la mappatura delle colonne</AlertTitle>
						<AlertDescription>
							Questo file non corrisponde a nessun formato noto: le colonne qui sotto sono una
							proposta, basata sui nomi delle intestazioni.
						</AlertDescription>
					</Alert>
				{/if}

				<!-- La mappatura è sempre modificabile, anche quando il formato è stato riconosciuto:
				     un export può essere stato ritoccato a mano prima di arrivare qui. -->
				<div class="flex flex-col gap-3">
					<p class="text-sm">Quale colonna del file alimenta quale campo</p>
					{#each FIELDS as field (field)}
						<div class="grid items-center gap-2 sm:grid-cols-[10rem_minmax(0,1fr)]">
							<Label for="map-{field}">{FIELD_LABELS[field]}</Label>
							<select
								id="map-{field}"
								value={mapping[field] === null ? '' : String(mapping[field])}
								onchange={(e) => assign(field, e.currentTarget.value)}
								class="border-input focus-visible:ring-ring/50 h-11 w-full appearance-none rounded-card border bg-card px-3 pr-8 text-sm outline-none focus-visible:ring-3 sm:h-9"
							>
								<option value="">— nessuna colonna —</option>
								{#each analysis.header as name, i (i)}
									<option value={String(i)}>{name.trim() === '' ? `Colonna ${i + 1}` : name}</option>
								{/each}
							</select>
						</div>
					{/each}
				</div>

				<Separator />

				<dl class="grid gap-4 sm:grid-cols-3">
					<div class="flex flex-col gap-1">
						<dt class="text-muted-foreground text-sm">Da importare</dt>
						<dd><Measure value={mapped.items.length} /></dd>
					</div>
					{#if mapped.skipped.length > 0}
						<div class="flex flex-col gap-1">
							<dt class="text-muted-foreground text-sm">Righe scartate</dt>
							<dd><Measure value={mapped.skipped.length} /></dd>
						</div>
					{/if}
					{#if mapped.ignoredColumns.length > 0}
						<div class="flex min-w-0 flex-col gap-1">
							<dt class="text-muted-foreground text-sm">Colonne ignorate</dt>
							<dd class="text-sm wrap-anywhere">{mapped.ignoredColumns.join(', ')}</dd>
						</div>
					{/if}
				</dl>

				{#if mapped.ignoredColumns.length > 0}
					<p class="text-muted-foreground text-sm">
						Vaulty non ha un campo per queste colonne (i codici a tempo del 2FA, per esempio):
						il loro contenuto non viene importato.
					</p>
				{/if}

				{#if mapped.skipped.length > 0}
					<details class="text-sm">
						<summary class="text-muted-foreground cursor-pointer">
							Perché {mapped.skipped.length === 1 ? 'una riga è stata scartata' : 'alcune righe sono state scartate'}
						</summary>
						<ul class="text-muted-foreground mt-2 flex flex-col gap-1">
							{#each mapped.skipped.slice(0, 10) as s (s.line)}
								<li>Riga {s.line}: {s.reason}</li>
							{/each}
							{#if mapped.skipped.length > 10}
								<li>…e altre {mapped.skipped.length - 10}.</li>
							{/if}
						</ul>
					</details>
				{/if}

				{#if mapped.items.length > 0}
					<!-- Anteprima con la password mascherata: serve a riconoscere una mappatura
					     sbagliata (la password finita nella colonna del nome utente si vede subito),
					     non a leggere le password. -->
					<div class="flex flex-col gap-2">
						<p class="text-sm">Anteprima delle prime righe</p>
						<div class="overflow-x-auto">
							<table class="w-full text-left text-sm">
								<thead class="text-muted-foreground">
									<tr>
										<th class="py-1 pr-3 font-normal">Titolo</th>
										<th class="py-1 pr-3 font-normal">Nome utente</th>
										<th class="py-1 pr-3 font-normal">Password</th>
										<th class="py-1 font-normal">URL</th>
									</tr>
								</thead>
								<tbody>
									{#each mapped.items.slice(0, 3) as c, i (i)}
										<tr class="border-border border-t">
											<td class="max-w-40 truncate py-1 pr-3">{c.title}</td>
											<td class="max-w-40 truncate py-1 pr-3">{c.username}</td>
											<td class="py-1 pr-3 font-mono">{c.password === '' ? '—' : '•'.repeat(12)}</td>
											<td class="max-w-40 truncate py-1">{c.url}</td>
										</tr>
									{/each}
								</tbody>
							</table>
						</div>
					</div>
				{/if}

				<Separator />

				<div class="flex flex-col gap-4">
					{#if hasFolderColumn}
						<label
							for="usa-cartelle-csv"
							class="hover:bg-secondary -mx-2 -my-1 flex cursor-pointer items-start gap-3 rounded-card px-2 py-1 transition-colors"
						>
							<div class="flex min-w-0 flex-1 flex-col gap-1">
								<span class="text-foreground text-sm leading-none">Usa le cartelle del file</span>
								<p class="text-muted-foreground text-sm">
									Ogni credenziale va nella cartella indicata dal file. Le cartelle che non
									esistono ancora vengono create.
								</p>
							</div>
							<Switch id="usa-cartelle-csv" aria-label="Usa le cartelle del file" bind:checked={useCsvFolders} />
						</label>
					{/if}

					{#if !(hasFolderColumn && useCsvFolders)}
						<div class="flex flex-col gap-1.5">
							<Label for="csv-destinazione">Importa nella cartella</Label>
							<select
								id="csv-destinazione"
								value={destinationFolderId ?? ''}
								onchange={(e) => (destinationFolderId = e.currentTarget.value === '' ? null : e.currentTarget.value)}
								class="border-input focus-visible:ring-ring/50 h-11 w-full appearance-none rounded-card border bg-card px-3 pr-8 text-sm outline-none focus-visible:ring-3 sm:h-9"
							>
								{#each folderOptions as option (option.id ?? 'root')}
									<option value={option.id ?? ''}>{option.label}</option>
								{/each}
							</select>
						</div>
					{/if}

					<label
						for="salta-duplicati"
						class="hover:bg-secondary -mx-2 -my-1 flex cursor-pointer items-start gap-3 rounded-card px-2 py-1 transition-colors"
					>
						<div class="flex min-w-0 flex-1 flex-col gap-1">
							<span class="text-foreground text-sm leading-none">Salta i duplicati</span>
							<p class="text-muted-foreground text-sm">
								Non importa una credenziale se nel vault ce n'è già una con lo stesso titolo,
								nome utente e URL.
							</p>
						</div>
						<Switch id="salta-duplicati" aria-label="Salta i duplicati" bind:checked={skipDuplicates} />
					</label>
				</div>
			</div>
		{:else if step === 'esecuzione'}
			<div class="flex flex-col gap-3 py-4">
				<div class="flex items-center gap-2 text-sm">
					<LoaderCircleIcon class="size-4 animate-spin" />
					Cifratura e salvataggio in corso…
				</div>
				<!-- Barra di avanzamento con <progress>: niente attributo style= (la CSP è
				     style-src 'self'), e il valore è leggibile anche da uno screen reader. -->
				<progress class="h-1 w-full" value={done} max={total || 1} aria-label="Avanzamento dell’importazione"
				></progress>
				<p class="text-muted-foreground text-sm">
					<Measure value={done} unit="di {total}" size="sm" />
				</p>
				<p class="text-muted-foreground text-sm">
					Non chiudere questa scheda: ogni credenziale viene cifrata qui prima di partire.
				</p>
			</div>
		{:else if step === 'fatto' && outcome}
			<div class="flex flex-col gap-4">
				{#if outcome.interrupted}
					<Alert variant="destructive">
						<TriangleAlertIcon />
						<AlertTitle>Importazione interrotta</AlertTitle>
						<AlertDescription>
							Il vault si è bloccato durante l'importazione. Le credenziali già salvate restano
							nel vault: sblocca di nuovo e riprendi dallo stesso file — con "salta i duplicati"
							attivo non verranno importate due volte.
						</AlertDescription>
					</Alert>
				{:else}
					<div class="flex items-center gap-2 text-sm">
						<CheckIcon class="text-primary size-4" />
						Importazione completata.
					</div>
				{/if}

				<dl class="grid gap-4 sm:grid-cols-3">
					<div class="flex flex-col gap-1">
						<dt class="text-muted-foreground text-sm">Importate</dt>
						<dd><Measure value={outcome.created} /></dd>
					</div>
					{#if outcome.duplicates > 0}
						<div class="flex flex-col gap-1">
							<dt class="text-muted-foreground text-sm">Già presenti</dt>
							<dd><Measure value={outcome.duplicates} /></dd>
						</div>
					{/if}
					{#if outcome.failures.length > 0}
						<div class="flex flex-col gap-1">
							<dt class="text-muted-foreground text-sm">Non riuscite</dt>
							<dd><Measure value={outcome.failures.length} /></dd>
						</div>
					{/if}
				</dl>

				{#if outcome.failures.length > 0}
					<ul class="text-muted-foreground flex flex-col gap-1 text-sm">
						{#each outcome.failures.slice(0, 10) as f (f.title)}
							<li class="wrap-anywhere">{f.title}: {f.reason}</li>
						{/each}
						{#if outcome.failures.length > 10}
							<li>…e altre {outcome.failures.length - 10}.</li>
						{/if}
					</ul>
				{/if}
			</div>
		{/if}

		{#if errorMsg}
			<Alert variant="destructive"><AlertDescription>{errorMsg}</AlertDescription></Alert>
		{/if}

		<Dialog.Footer>
			{#if step === 'fatto'}
				<Button onclick={close}>Chiudi</Button>
			{:else if step === 'esecuzione'}
				<Button variant="outline" disabled>Importazione in corso…</Button>
			{:else}
				<Button variant="outline" onclick={close}>Annulla</Button>
				{#if step === 'mappa'}
					<Button disabled={!mapped || mapped.items.length === 0} onclick={run}>
						Importa {mapped?.items.length ?? 0}
						{(mapped?.items.length ?? 0) === 1 ? 'credenziale' : 'credenziali'}
					</Button>
				{/if}
			{/if}
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
