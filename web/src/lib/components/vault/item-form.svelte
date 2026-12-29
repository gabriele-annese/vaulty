<script module lang="ts">
	import type { VaultItemContent } from '#lib/api/vault-shared.ts';

	// Il registro cartelle ({t:'folders'}) non è mai un elemento editabile da questo form
	// generico: la pagina chiamante lo esclude sempre dall'elenco prima che l'utente possa
	// arrivare a "modifica". Restringere il tipo qui (invece di controllare `t !== 'folders'`
	// in ogni punto del file) rende impossibile per costruzione passare un registro a questo
	// form — un errore di tipo a compile-time, non un controllo a runtime da ricordarsi.
	export type EditableItemContent = Extract<
		VaultItemContent,
		{ t: 'text' } | { t: 'file' } | { t: 'credential' }
	>;
</script>

<script lang="ts">
	// Form di creazione/modifica di un elemento del vault: testo libero o file, stesso
	// schema applicativo di D17 (.plan/DECISIONS.md), esteso con cartella/tag opzionali —
	// {t:'text',title,d,folderId?,tags?}, {t:'file',title,n,m,d,folderId?,tags?} o
	// {t:'credential',title,username,password,url,note?,folderId?,tags?}.
	// Componente "muto" rispetto alla cifratura e al trasporto di rete: produce solo un
	// VaultItemContent in chiaro e lo passa a onSubmit — cifrare (scegliendo l'ItemContext
	// giusto) e salvare è compito del chiamante. Così lo stesso form è riutilizzabile sia
	// per creazione che per modifica, sia dal vault personale sia da quello aziendale:
	// nessun riferimento qui a "personale"/"aziendale" o a un vaultId.
	import * as Dialog from '#lib/components/ui/dialog/index.ts';
	import { Button } from '#lib/components/ui/button/index.ts';
	import { Input } from '#lib/components/ui/input/index.ts';
	import { Label } from '#lib/components/ui/label/index.ts';
	import { Textarea } from '#lib/components/ui/textarea/index.ts';
	import { Badge } from '#lib/components/ui/badge/index.ts';
	import { Alert, AlertDescription } from '#lib/components/ui/alert/index.ts';
	import SegmentedControl from '#lib/components/segmented-control.svelte';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';
	import UploadIcon from '@lucide/svelte/icons/upload';
	import FileIcon from '@lucide/svelte/icons/file';
	import XIcon from '@lucide/svelte/icons/x';
	import FileTextIcon from '@lucide/svelte/icons/file-text';
	import KeyRoundIcon from '@lucide/svelte/icons/key-round';
	import EyeIcon from '@lucide/svelte/icons/eye';
	import EyeOffIcon from '@lucide/svelte/icons/eye-off';
	import ChevronDownIcon from '@lucide/svelte/icons/chevron-down';
	import { b64urlEncode } from '#lib/crypto/crypto.ts';
	import { cn } from '#lib/utils.ts';
	import type { FolderNode } from '#lib/api/vault-shared.ts';
	import { folderPath } from '#lib/vault/folders.ts';

	// Stessi limiti per elemento di FORMAT.md/VAULT_FORMAT.md (64 KiB testo, 10 MiB file):
	// niente di diverso per il vault.
	const MAX_TEXT_BYTES = 64 * 1024;
	const MAX_FILE_BYTES = 10 * 1024 * 1024;

	interface Props {
		open: boolean;
		mode: 'create' | 'edit';
		/** Contenuto da precompilare in modifica; ignorato (si parte vuoti) in creazione. */
		initial?: EditableItemContent;
		/** Albero cartelle del vault corrente (già sanificato), per il selettore. */
		folders: FolderNode[];
		/** Usata come cartella di default SOLO in creazione (si parte da dove si è navigato). */
		currentFolderId: string | null;
		busy: boolean;
		errorMessage: string | null;
		onSubmit: (content: EditableItemContent) => void;
		onCancel: () => void;
	}

	let {
		open = $bindable(),
		mode,
		initial,
		folders,
		currentFolderId,
		busy,
		errorMessage,
		onSubmit,
		onCancel
	}: Props = $props();

	let title = $state('');
	let kind = $state<'text' | 'file' | 'credential'>('text');
	let text = $state('');
	let fileName = $state('');
	let fileMime = $state('');
	let fileDataB64 = $state('');
	let fileSize = $state(0);
	let username = $state('');
	let password = $state('');
	let showPassword = $state(false);
	let url = $state('');
	let note = $state('');
	let folderId = $state<string | null>(null);
	let tags = $state<string[]>([]);
	let tagInput = $state('');
	let dragOver = $state(false);
	let localError = $state<string | null>(null);

	const kindOptions = [
		{ value: 'text' as const, label: 'Testo', icon: FileTextIcon },
		{ value: 'file' as const, label: 'File', icon: FileIcon },
		{ value: 'credential' as const, label: 'Credenziale', icon: KeyRoundIcon }
	];

	// Opzioni del selettore cartella, con indentazione per profondità: "Lavoro", "— Clienti",
	// "— — Acme". La radice ("nessuna cartella") è sempre la prima opzione.
	const folderOptions = $derived([
		{ id: null as string | null, label: 'Nessuna cartella (livello superiore)' },
		...folders.map((f) => ({
			id: f.id as string | null,
			label: '— '.repeat(folderPath(folders, f.parentId).length) + f.name
		}))
	]);

	// Risincronizza il form ogni volta che si apre: il componente resta montato tra
	// un'apertura e l'altra (è il chiamante a tenerlo nel DOM e a cambiare `open`), quindi
	// senza questo i campi di un elemento precedente resterebbero visibili nel successivo.
	$effect(() => {
		if (!open) return;
		title = initial?.title ?? '';
		kind = initial?.t ?? 'text';
		text = initial?.t === 'text' ? initial.d : '';
		fileName = initial?.t === 'file' ? initial.n : '';
		fileMime = initial?.t === 'file' ? initial.m : '';
		fileDataB64 = initial?.t === 'file' ? initial.d : '';
		fileSize = 0;
		username = initial?.t === 'credential' ? initial.username : '';
		password = initial?.t === 'credential' ? initial.password : '';
		url = initial?.t === 'credential' ? initial.url : '';
		note = initial?.t === 'credential' ? (initial.note ?? '') : '';
		showPassword = false;
		folderId = initial?.folderId ?? (mode === 'create' ? currentFolderId : null);
		tags = initial?.tags ?? [];
		tagInput = '';
		dragOver = false;
		localError = null;
	});

	async function loadFile(file: File) {
		if (file.size > MAX_FILE_BYTES) {
			localError = 'Il file è troppo grande (massimo 10 MB).';
			return;
		}
		const bytes = new Uint8Array(await file.arrayBuffer());
		fileDataB64 = b64urlEncode(bytes);
		fileName = file.name;
		fileMime = file.type || 'application/octet-stream';
		fileSize = file.size;
		localError = null;
	}

	function onFileChange(e: Event) {
		const input = e.currentTarget as HTMLInputElement;
		const file = input.files?.[0];
		if (file) loadFile(file);
	}

	function onDrop(e: DragEvent) {
		e.preventDefault();
		dragOver = false;
		const file = e.dataTransfer?.files?.[0];
		if (file) loadFile(file);
	}

	function removeFile() {
		fileName = '';
		fileMime = '';
		fileDataB64 = '';
		fileSize = 0;
	}

	function humanSize(bytes: number): string {
		if (bytes < 1024) return `${bytes} B`;
		if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
		return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
	}

	function onFolderChange(e: Event) {
		const v = (e.currentTarget as HTMLSelectElement).value;
		folderId = v === '' ? null : v;
	}

	function commitTagInput() {
		const value = tagInput.trim();
		tagInput = '';
		if (value === '' || tags.includes(value)) return;
		tags = [...tags, value];
	}

	function onTagKeydown(e: KeyboardEvent) {
		if (e.key === 'Enter' || e.key === ',') {
			e.preventDefault();
			commitTagInput();
		} else if (e.key === 'Backspace' && tagInput === '' && tags.length > 0) {
			tags = tags.slice(0, -1);
		}
	}

	function removeTag(tag: string) {
		tags = tags.filter((t) => t !== tag);
	}

	function submit() {
		localError = null;
		commitTagInput();
		if (title.trim() === '') {
			localError = 'Il titolo è obbligatorio.';
			return;
		}
		const common = { folderId: folderId ?? undefined, tags: tags.length > 0 ? tags : undefined };
		if (kind === 'file') {
			if (!fileDataB64) {
				localError = 'Scegli un file.';
				return;
			}
			onSubmit({ t: 'file', title: title.trim(), n: fileName, m: fileMime, d: fileDataB64, ...common });
			return;
		}
		if (kind === 'credential') {
			// Nessun campo oltre al titolo è obbligatorio: si può salvare anche solo una
			// password, o solo un URL come segnalibro — niente di più restrittivo del
			// semplice "testo" qui sopra. La password NON viene mai .trim()-ata (a
			// differenza di nome utente/URL): uno spazio iniziale o finale potrebbe essere
			// parte intenzionale della password reale.
			onSubmit({
				t: 'credential',
				title: title.trim(),
				username: username.trim(),
				password,
				url: url.trim(),
				// Come folderId/tags: assente del tutto se vuota, così una credenziale senza
				// nota resta byte-identica a una salvata prima che la nota esistesse (D40).
				note: note.trim() === '' ? undefined : note.trim(),
				...common
			});
			return;
		}
		if (new TextEncoder().encode(text).length > MAX_TEXT_BYTES) {
			localError = 'Il testo è troppo lungo (massimo 64 KB).';
			return;
		}
		onSubmit({ t: 'text', title: title.trim(), d: text, ...common });
	}
</script>

<Dialog.Root bind:open>
	<Dialog.Content>
		<Dialog.Header>
			<Dialog.Title>{mode === 'create' ? 'Nuovo elemento' : 'Modifica elemento'}</Dialog.Title>
			<Dialog.Description>
				Il contenuto viene cifrato in questo browser prima di essere salvato: nessuno
				oltre a te può leggerlo.
			</Dialog.Description>
		</Dialog.Header>

		<div class="flex flex-col gap-4">
			<div class="flex flex-col gap-1.5">
				<Label for="item-title">Titolo</Label>
				<Input id="item-title" bind:value={title} disabled={busy} placeholder="Es. Password Wi-Fi ufficio" />
			</div>

			<SegmentedControl options={kindOptions} bind:value={kind} disabled={busy} ariaLabel="Tipo di contenuto" />

			{#if kind === 'text'}
				<Textarea
					bind:value={text}
					disabled={busy}
					rows={6}
					placeholder="Scrivi qui il contenuto da proteggere"
				/>
			{:else if kind === 'credential'}
				<div class="flex flex-col gap-4">
					<div class="flex flex-col gap-1.5">
						<Label for="item-username">Nome utente</Label>
						<Input
							id="item-username"
							bind:value={username}
							disabled={busy}
							autocomplete="off"
							placeholder="mario.rossi@esempio.it"
						/>
					</div>
					<div class="flex flex-col gap-1.5">
						<Label for="item-password">Password</Label>
						<div class="relative">
							<Input
								id="item-password"
								type={showPassword ? 'text' : 'password'}
								bind:value={password}
								disabled={busy}
								autocomplete="new-password"
								class="pr-10 font-mono"
							/>
							<button
								type="button"
								aria-label={showPassword ? 'Nascondi la password' : 'Mostra la password'}
								disabled={busy}
								class="text-muted-foreground hover:text-foreground absolute right-1 top-1/2 flex size-9 -translate-y-1/2 items-center justify-center disabled:opacity-50 sm:size-7"
								onclick={() => (showPassword = !showPassword)}
							>
								{#if showPassword}
									<EyeOffIcon class="size-4" />
								{:else}
									<EyeIcon class="size-4" />
								{/if}
							</button>
						</div>
					</div>
					<div class="flex flex-col gap-1.5">
						<Label for="item-url">URL</Label>
						<Input
							id="item-url"
							type="text"
							bind:value={url}
							disabled={busy}
							placeholder="https://esempio.it/login"
						/>
					</div>
					<div class="flex flex-col gap-1.5">
						<Label for="item-note">Nota</Label>
						<Textarea
							id="item-note"
							bind:value={note}
							disabled={busy}
							rows={3}
							placeholder="Domanda di sicurezza, codici di recupero, a cosa serve questo accesso…"
						/>
					</div>
				</div>
			{:else if fileName}
				<div class="rounded-card border-border bg-card flex items-center gap-3 border p-3">
					<FileIcon class="text-muted-foreground size-5 shrink-0" />
					<div class="min-w-0 flex-1">
						<p class="truncate text-sm">{fileName}</p>
						{#if fileSize > 0}
							<p class="text-muted-foreground text-xs">{humanSize(fileSize)}</p>
						{/if}
					</div>
					<Button type="button" variant="ghost" size="icon-sm" disabled={busy} onclick={removeFile}>
						<XIcon />
						<span class="sr-only">Rimuovi file</span>
					</Button>
				</div>
			{:else}
				<label
					for="item-file"
					ondragover={(e) => { e.preventDefault(); dragOver = true; }}
					ondragleave={() => (dragOver = false)}
					ondrop={onDrop}
					class={cn(
						'flex cursor-pointer flex-col items-center gap-2 rounded-card border border-dashed p-6 text-center transition-colors',
						dragOver ? 'border-primary bg-card' : 'border-[var(--color-rule-2)] hover:bg-card'
					)}
				>
					<UploadIcon class="text-muted-foreground size-6" />
					<span class="text-sm">Scegli un file o trascinalo qui</span>
					<span class="text-muted-foreground text-xs">Massimo 10 MB</span>
					<input id="item-file" type="file" onchange={onFileChange} disabled={busy} class="sr-only" />
				</label>
			{/if}

			<div class="flex flex-col gap-1.5">
				<Label for="item-folder">Cartella</Label>
				<div class="relative">
					<select
						id="item-folder"
						value={folderId ?? ''}
						onchange={onFolderChange}
						disabled={busy}
						class="border-input focus-visible:ring-ring/50 h-11 sm:h-9 w-full appearance-none rounded-card border bg-card px-3 pr-8 text-sm outline-none focus-visible:ring-3 disabled:opacity-50"
					>
						{#each folderOptions as option (option.id ?? 'root')}
							<option value={option.id ?? ''}>{option.label}</option>
						{/each}
					</select>
					<ChevronDownIcon class="text-muted-foreground pointer-events-none absolute right-2.5 top-1/2 size-4 -translate-y-1/2" />
				</div>
			</div>

			<div class="flex flex-col gap-1.5">
				<Label for="item-tags">Tag</Label>
				<div class="border-input focus-within:ring-ring/50 rounded-card bg-card flex flex-wrap items-center gap-1.5 border px-2 py-1.5 focus-within:ring-3">
					{#each tags as tag (tag)}
						<Badge variant="secondary">
							{tag}
							<button
								type="button"
								aria-label={`Rimuovi tag ${tag}`}
								class="-m-1 p-1"
								onclick={() => removeTag(tag)}
							>
								<XIcon class="size-3" />
							</button>
						</Badge>
					{/each}
					<input
						id="item-tags"
						bind:value={tagInput}
						onkeydown={onTagKeydown}
						onblur={commitTagInput}
						disabled={busy}
						placeholder={tags.length === 0 ? 'Aggiungi un tag e premi invio' : ''}
						class="min-w-24 flex-1 bg-transparent text-sm outline-none placeholder:text-muted-foreground disabled:opacity-50"
					/>
				</div>
			</div>

			{#if localError || errorMessage}
				<Alert variant="destructive">
					<AlertDescription>{localError ?? errorMessage}</AlertDescription>
				</Alert>
			{/if}
		</div>

		<Dialog.Footer>
			<Button variant="outline" onclick={onCancel} disabled={busy}>Annulla</Button>
			<Button onclick={submit} disabled={busy}>
				{#if busy}
					<LoaderCircleIcon class="animate-spin" />
				{/if}
				Salva
			</Button>
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
