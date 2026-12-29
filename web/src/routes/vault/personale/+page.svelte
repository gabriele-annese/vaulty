<script lang="ts">
	// Vista del vault personale: elenco (con ricerca, cartelle/sottocartelle, tag, vista
	// lista/griglia), apertura (decifratura on-demand), creazione, modifica ed eliminazione
	// degli elementi. A questo punto +layout.svelte garantisce che vaultKeys.isUnlocked sia
	// vero e che vaultKeys.personalVaultKey sia la chiave simmetrica già decifrata di QUESTO
	// vault — se fosse null (anomalia, vedi commento nel gate) lo segnaliamo invece di
	// tentare operazioni che falliranno comunque.
	import { onMount } from 'svelte';
	import { SvelteSet } from 'svelte/reactivity';
	import { decryptItem, encryptItem, type ItemContext } from '#lib/crypto/vault.ts';
	import { b64urlDecode } from '#lib/crypto/crypto.ts';
	import { vaultKeys } from '#lib/state/vault-keys.svelte.ts';
	import { vaultViewPrefs } from '#lib/state/vault-view-prefs.svelte.ts';
	import { getPersonalVaultStatus } from '#lib/api/vault-personal.ts';
	import {
		createItemWithRealId,
		deleteItem,
		encodeItemContent,
		decodeItemContent,
		listItems,
		updateItem,
		type FolderNode,
		type VaultItem,
		type VaultItemContent
	} from '#lib/api/vault-shared.ts';
	import { browse, unionOfTags, type ListEntry } from '#lib/vault/browse.ts';
	import {
		createFolder,
		deleteFolderFlattenUp,
		descendantIds,
		folderPath,
		moveFolder,
		renameFolder,
		sanitizeFolderTree,
		FolderCycleError
	} from '#lib/vault/folders.ts';
	import { Button } from '#lib/components/ui/button/index.ts';
	import { Alert, AlertDescription } from '#lib/components/ui/alert/index.ts';
	import ItemForm, { type EditableItemContent } from '#lib/components/vault/item-form.svelte';
	import ConfirmDialog from '#lib/components/vault/confirm-dialog.svelte';
	import ItemViewDialog from '#lib/components/vault/item-view-dialog.svelte';
	import VaultToolbar from '#lib/components/vault/vault-toolbar.svelte';
	import Ticks from '#lib/components/vantage/ticks.svelte';
	import StatePanel from '#lib/components/vantage/state-panel.svelte';
	import FolderDialog, { type ParentOption } from '#lib/components/vault/folder-dialog.svelte';
	import BrowseEntry from '#lib/components/vault/browse-entry.svelte';
	import CsvImportDialog, { type ImportOptions } from '#lib/components/vault/csv-import-dialog.svelte';
	import CsvExportDialog from '#lib/components/vault/csv-export-dialog.svelte';
	import ShareDialog from '#lib/components/vault/share-dialog.svelte';
	import SelectionBar from '#lib/components/vault/selection-bar.svelte';
	import {
		collectCredentials,
		downloadCsv,
		duplicateKey,
		exportCredentialsCsv,
		exportFileName,
		folderNameResolver,
		importCredentials,
		type ImportOutcome
	} from '#lib/vault/csv-flow.ts';
	import { credentialsToCsv } from '#lib/csv/credentials.ts';
	import type { CredentialDraft } from '#lib/csv/credentials.ts';
	import { toast } from 'svelte-sonner';
	import PlusIcon from '@lucide/svelte/icons/plus';

	const BASE = '/api/vault/personal';

	let vaultId = $state<string | null>(null);
	let keyVersion = $state<number | null>(null);
	let entries = $state<ListEntry[]>([]);
	/** L'elemento "registro" nascosto che contiene l'albero delle cartelle, se esiste già. */
	let registryItem = $state<VaultItem | null>(null);
	let folderTree = $state<FolderNode[]>([]);
	let loading = $state(true);
	let loadError = $state<string | null>(null);

	// Navigazione/ricerca/vista: lette una volta da vaultViewPrefs, poi sincronizzate indietro
	// via $effect sotto — mai in localStorage direttamente qui, è compito di quel modulo.
	let currentFolderId = $state<string | null>(vaultViewPrefs.personalLastFolderId);
	let search = $state('');
	let selectedTags = new SvelteSet<string>();
	let viewMode = $state(vaultViewPrefs.personalViewMode);

	$effect(() => {
		vaultViewPrefs.setPersonalViewMode(viewMode);
	});
	$effect(() => {
		vaultViewPrefs.setPersonalLastFolderId(currentFolderId);
	});

	const allTags = $derived(unionOfTags(entries));
	const breadcrumb = $derived(folderPath(folderTree, currentFolderId));
	const browsed = $derived(
		browse({ entries, tree: folderTree, currentFolderId, query: search, selectedTags })
	);

	let formOpen = $state(false);
	let formMode = $state<'create' | 'edit'>('create');
	let formInitial = $state<EditableItemContent | undefined>(undefined);
	let formBusy = $state(false);
	let formError = $state<string | null>(null);
	let editingItem = $state<VaultItem | null>(null);

	let viewOpen = $state(false);
	let viewTitle = $state('');
	let viewPathLabel = $state<string | undefined>(undefined);
	let viewContent = $state<EditableItemContent | null>(null);
	let viewFileUrl = $state<string | null>(null);
	let viewError = $state<string | null>(null);

	let deleteOpen = $state(false);
	let deleteTarget = $state<VaultItem | null>(null);
	let deleteBusy = $state(false);
	let deleteError = $state<string | null>(null);

	let folderDialogOpen = $state(false);
	let folderDialogMode = $state<'create' | 'rename'>('create');
	let folderDialogInitialName = $state('');
	let folderDialogInitialParentId = $state<string | null>(null);
	let folderDialogParentOptions = $state<ParentOption[]>([]);
	let folderDialogBusy = $state(false);
	let folderDialogError = $state<string | null>(null);
	let folderDialogTarget = $state<FolderNode | null>(null);

	let deleteFolderOpen = $state(false);
	let deleteFolderTarget = $state<FolderNode | null>(null);
	let deleteFolderBusy = $state(false);
	let deleteFolderError = $state<string | null>(null);

	onMount(load);

	function itemContext(item: Pick<VaultItem, 'vaultId' | 'id' | 'keyVersion'>): ItemContext {
		return { vaultId: item.vaultId, itemId: item.id, keyVersion: item.keyVersion };
	}

	async function decryptFull(item: VaultItem): Promise<VaultItemContent> {
		const pt = await decryptItem(item.ciphertext, vaultKeys.personalVaultKey!, itemContext(item));
		return decodeItemContent(pt);
	}

	/** Come decryptFull, ma per un elemento che per costruzione non è mai il registro cartelle. */
	async function decryptEditable(item: VaultItem): Promise<EditableItemContent> {
		const content = await decryptFull(item);
		if (content.t === 'folders') {
			// Non dovrebbe mai succedere: gli elementi passati qui vengono sempre da
			// `entries`, da cui il registro è già escluso in load(). Se succede comunque
			// (bug altrove, o un elemento corrotto che finge di essere il registro), è
			// meglio un errore esplicito che un comportamento indefinito.
			throw new Error('elemento inatteso: registro cartelle');
		}
		return content;
	}

	async function load() {
		loading = true;
		loadError = null;
		try {
			const status = await getPersonalVaultStatus();
			vaultId = status.id;
			keyVersion = status.keyVersion;

			const items = await listItems(BASE);
			const out: ListEntry[] = [];
			let foundRegistry: VaultItem | null = null;
			let foundTree: FolderNode[] = [];
			// Sequenziale di proposito (stesso motivo di sempre: mai più di un contenuto
			// decifrato in memoria contemporaneamente): un elemento alla volta.
			for (const item of items) {
				try {
					const content = await decryptFull(item);
					if (content.t === 'folders') {
						foundRegistry = item;
						foundTree = content.tree;
						continue;
					}
					out.push({
						item,
						title: content.title,
						type: content.t,
						folderId: content.folderId ?? null,
						tags: content.tags ?? [],
						broken: false
					});
				} catch (err) {
					console.error('vault personale: decifratura elemento fallita per la lista', item.id, err);
					out.push({ item, title: '(elemento illeggibile)', type: 'text', folderId: null, tags: [], broken: true });
				}
			}
			entries = out;
			registryItem = foundRegistry;
			folderTree = sanitizeFolderTree(foundTree);

			// Una cartella aperta l'ultima volta che potrebbe non esistere più (eliminata,
			// anche da un refresh precedente non andato a buon fine): ricadiamo sulla radice
			// in silenzio, mai un errore per questo.
			if (currentFolderId !== null && !folderTree.some((n) => n.id === currentFolderId)) {
				currentFolderId = null;
			}
		} catch (err) {
			console.error('vault personale: caricamento fallito', err);
			loadError = 'Non è stato possibile caricare gli elementi del vault. Riprova più tardi.';
		} finally {
			loading = false;
		}
	}

	// Persiste l'albero cartelle (crea il registro al volo se non esiste ancora). Non
	// ricarica da solo: i chiamanti fanno `await load()` una volta sola a fine operazione,
	// anche quando l'operazione tocca anche altri elementi (vedi confirmDeleteFolder).
	async function saveFolderTree(tree: FolderNode[]) {
		if (vaultId === null || keyVersion === null) {
			throw new Error('vault non ancora pronto');
		}
		const bytes = encodeItemContent({ t: 'folders', tree });
		if (registryItem === null) {
			// Mitigazione della corsa rarissima descritta in D34 (.plan/DECISIONS.md):
			// rileggiamo l'elenco ADESSO, non fidandoci di quello caricato all'apertura
			// della pagina, nel caso un'altra sessione abbia già creato il registro nel
			// frattempo. Se esiste già, lo usiamo (perdendo silenziosamente l'albero che
			// stavamo per scrivere noi — un doppione non viene mai cancellato in automatico,
			// ma non lo creiamo nemmeno se possiamo evitarlo).
			const fresh = await listItems(BASE);
			for (const item of fresh) {
				try {
					const content = await decryptFull(item);
					if (content.t === 'folders') {
						registryItem = item;
						break;
					}
				} catch {
					// elemento illeggibile: non è comunque il registro, si continua.
				}
			}
		}
		if (registryItem !== null) {
			const ciphertext = await encryptItem(bytes, vaultKeys.personalVaultKey!, itemContext(registryItem));
			await updateItem(BASE, registryItem.id, keyVersion, ciphertext);
			return;
		}
		const created = await createItemWithRealId(BASE, keyVersion, (itemId) =>
			encryptItem(bytes, vaultKeys.personalVaultKey!, { vaultId: vaultId!, itemId, keyVersion: keyVersion! })
		);
		registryItem = created;
	}

	function navigateFolder(id: string | null) {
		currentFolderId = id;
	}

	function openCreate() {
		formMode = 'create';
		formInitial = undefined;
		formError = null;
		editingItem = null;
		formOpen = true;
	}

	async function openEdit(entry: ListEntry) {
		formError = null;
		try {
			const content = await decryptEditable(entry.item);
			formMode = 'edit';
			formInitial = content;
			editingItem = entry.item;
			formOpen = true;
		} catch (err) {
			console.error('vault personale: apertura in modifica fallita', entry.item.id, err);
			loadError = 'Non è stato possibile leggere questo elemento per modificarlo.';
		}
	}

	async function openView(entry: ListEntry, pathLabel?: string) {
		viewError = null;
		viewContent = null;
		if (viewFileUrl) {
			URL.revokeObjectURL(viewFileUrl);
			viewFileUrl = null;
		}
		viewOpen = true;
		viewTitle = entry.title;
		viewPathLabel = pathLabel;
		try {
			const content = await decryptEditable(entry.item);
			viewContent = content;
			if (content.t === 'file') {
				const bytes = b64urlDecode(content.d);
				const blob = new Blob([new Uint8Array(bytes)], { type: content.m || 'application/octet-stream' });
				viewFileUrl = URL.createObjectURL(blob);
			}
		} catch (err) {
			console.error('vault personale: apertura elemento fallita', entry.item.id, err);
			viewError = 'Non è stato possibile decifrare questo elemento.';
		}
	}

	function closeView() {
		viewOpen = false;
		viewContent = null;
		if (viewFileUrl) {
			URL.revokeObjectURL(viewFileUrl);
			viewFileUrl = null;
		}
	}

	async function submitForm(content: EditableItemContent) {
		if (vaultId === null || keyVersion === null) {
			formError = 'Il vault non è ancora pronto. Riprova più tardi.';
			return;
		}
		formBusy = true;
		formError = null;
		// Copiati in const: dentro la closure passata a createItemWithRealId sotto, TS non
		// conserva il restringimento "non null" fatto sopra su variabili reassegnabili
		// (vaultId/keyVersion sono $state, quindi `let` sotto il cofano) — una const invece
		// resta per costruzione quella catturata qui.
		const vid = vaultId;
		const kv = keyVersion;
		try {
			const bytes = encodeItemContent(content);

			if (editingItem === null) {
				// Vedi createItemWithRealId in #lib/api/vault-shared.ts per la spiegazione
				// completa della danza placeholder-id (l'AAD lega il ciphertext all'id reale
				// dell'elemento, assegnato solo dal server alla creazione).
				await createItemWithRealId(BASE, kv, (itemId) =>
					encryptItem(bytes, vaultKeys.personalVaultKey!, { vaultId: vid, itemId, keyVersion: kv })
				);
			} else {
				const ciphertext = await encryptItem(bytes, vaultKeys.personalVaultKey!, {
					vaultId,
					itemId: editingItem.id,
					keyVersion
				});
				await updateItem(BASE, editingItem.id, keyVersion, ciphertext);
			}

			formOpen = false;
			await load();
		} catch (err) {
			console.error('vault personale: salvataggio elemento fallito', err);
			formError = "Non è stato possibile salvare l'elemento. Riprova più tardi.";
		} finally {
			formBusy = false;
		}
	}

	function askDelete(entry: ListEntry) {
		deleteTarget = entry.item;
		deleteError = null;
		deleteOpen = true;
	}

	async function confirmDelete() {
		if (!deleteTarget) return;
		deleteBusy = true;
		deleteError = null;
		try {
			await deleteItem(BASE, deleteTarget.id);
			deleteOpen = false;
			deleteTarget = null;
			await load();
		} catch (err) {
			console.error('vault personale: eliminazione elemento fallita', err);
			deleteError = "Non è stato possibile eliminare l'elemento. Riprova più tardi.";
		} finally {
			deleteBusy = false;
		}
	}

	// ------------------------------------------- condivisione e selezione ----
	let shareOpen = $state(false);
	let shareItems = $state<VaultItemContent[]>([]);
	let selectionMode = $state(false);
	let selectedIds = new SvelteSet<string>();
	let selectionBusy = $state(false);

	/** Le voci attualmente selezionate, nell'ordine in cui compaiono nell'elenco. */
	const selectedEntries = $derived(entries.filter((e) => selectedIds.has(e.item.id)));
	const selectedCredentialCount = $derived(
		selectedEntries.filter((e) => e.type === 'credential').length
	);

	function toggleSelectionMode() {
		selectionMode = !selectionMode;
		if (!selectionMode) selectedIds.clear();
	}

	function toggleSelected(entry: ListEntry) {
		if (selectedIds.has(entry.item.id)) selectedIds.delete(entry.item.id);
		else selectedIds.add(entry.item.id);
	}

	/** Condivide un solo elemento, dal dettaglio o dalla sua riga. */
	async function openShare(entry: ListEntry) {
		loadError = null;
		try {
			shareItems = [await decryptEditable(entry.item)];
			shareOpen = true;
		} catch (err) {
			console.error('vault personale: lettura per condivisione fallita', entry.item.id, err);
			loadError = 'Non è stato possibile leggere questo elemento per condividerlo.';
		}
	}

	/** Condivide tutte le voci selezionate in un unico link. */
	async function shareSelected() {
		selectionBusy = true;
		loadError = null;
		try {
			const contents: VaultItemContent[] = [];
			for (const entry of selectedEntries) {
				contents.push(await decryptEditable(entry.item));
			}
			shareItems = contents;
			shareOpen = true;
		} catch (err) {
			console.error('vault personale: lettura della selezione fallita', err);
			loadError = 'Non è stato possibile leggere tutti gli elementi selezionati.';
		} finally {
			selectionBusy = false;
		}
	}

	/** Esporta in CSV le sole credenziali selezionate, senza passare dalla riverifica. */
	async function exportSelectedCsv() {
		selectionBusy = true;
		try {
			// Nessuna passphrase richiesta qui: l'utente ha appena selezionato a mano queste
			// voci una per una, il che è già un'azione deliberata — la riverifica protegge
			// l'export in blocco dell'INTERO vault da una sessione lasciata aperta, non la
			// scelta puntuale di tre credenziali che si stanno guardando in quel momento.
			const { credentials, failed } = await collectCredentials(selectedEntries, decryptEditable);
			if (credentials.length === 0) {
				toast.error('Nessuna credenziale leggibile fra quelle selezionate.');
				return;
			}
			downloadCsv(exportFileName(), credentialsToCsv(credentials, folderNameResolver(folderTree)));
			if (failed > 0) {
				toast.error(
					failed === 1
						? 'Una credenziale selezionata non è stata inclusa: non è stato possibile decifrarla.'
						: `${failed} credenziali selezionate non sono state incluse: non è stato possibile decifrarle.`
				);
				return;
			}
			toast.success(
				credentials.length === 1 ? 'Esportata 1 credenziale.' : `Esportate ${credentials.length} credenziali.`
			);
		} finally {
			selectionBusy = false;
		}
	}

	/**
	 * Condivide l'elemento aperto nel dettaglio. Il contenuto è già decifrato lì dentro
	 * (viewContent): non serve rileggerlo dal vault, e il dettaglio si chiude per non lasciare
	 * due dialoghi sovrapposti.
	 */
	function shareFromView() {
		// viewContent è un EditableItemContent: il registro cartelle non può finirci dentro
		// (decryptEditable lo rifiuta), quindi basta il controllo sul null.
		if (viewContent === null) return;
		shareItems = [viewContent];
		closeView();
		shareOpen = true;
	}

	function closeShare() {
		shareOpen = false;
		// I contenuti in chiaro non restano in memoria più a lungo della schermata che li usa.
		shareItems = [];
	}

	// ---------------------------------------------------------- CSV (D40) ----
	let importOpen = $state(false);
	let exportOpen = $state(false);

	/**
	 * Chiavi delle credenziali già nel vault, per il controllo dei duplicati dell'import.
	 * Costruita dai soli metadati già in memoria (titolo) più i campi che servono: username e
	 * url NON sono in ListEntry, quindi vanno letti decifrando. Lo facciamo una volta sola
	 * all'avvio dell'import, non a ogni riga.
	 */
	async function existingCredentialKeys(): Promise<Set<string>> {
		const keys = new Set<string>();
		for (const entry of entries) {
			if (entry.type !== 'credential' || entry.broken) continue;
			try {
				const content = await decryptEditable(entry.item);
				if (content.t === 'credential') keys.add(duplicateKey(content));
			} catch {
				// Illeggibile: non possiamo confrontarlo, quindi non blocca nessun import.
			}
		}
		return keys;
	}

	async function runImport(
		drafts: CredentialDraft[],
		options: ImportOptions,
		onProgress: (done: number, total: number) => void
	): Promise<ImportOutcome> {
		if (vaultId === null || keyVersion === null) throw new Error('vault non ancora pronto');
		const vid = vaultId;
		const kv = keyVersion;
		const existing = options.skipDuplicates ? await existingCredentialKeys() : new Set<string>();

		const outcome = await importCredentials({
			drafts,
			destinationFolderId: options.destinationFolderId,
			useCsvFolders: options.useCsvFolders,
			skipDuplicates: options.skipDuplicates,
			existing,
			tree: folderTree,
			save: async (content) => {
				const bytes = encodeItemContent(content);
				await createItemWithRealId(BASE, kv, (itemId) =>
					encryptItem(bytes, vaultKeys.personalVaultKey!, { vaultId: vid, itemId, keyVersion: kv })
				);
			},
			saveTree: saveFolderTree,
			// Il timeout di inattività può scattare durante un import lungo: da lì in poi ogni
			// cifratura fallirebbe, quindi il ciclo si ferma invece di accumulare errori.
			stillUnlocked: () => vaultKeys.isUnlocked && vaultKeys.personalVaultKey !== null,
			onProgress
		});

		await load();
		return outcome;
	}

	async function runExport() {
		const { credentials, failed } = await exportCredentialsCsv(entries, folderTree, decryptEditable);
		if (failed > 0) {
			toast.error(
				failed === 1
					? 'Una credenziale non è stata inclusa: non è stato possibile decifrarla.'
					: `${failed} credenziali non sono state incluse: non è stato possibile decifrarle.`
			);
			return;
		}
		toast.success(
			credentials.length === 1 ? 'Esportata 1 credenziale.' : `Esportate ${credentials.length} credenziali.`
		);
	}

	const credentialCount = $derived(entries.filter((e) => e.type === 'credential' && !e.broken).length);
	const nonCredentialCount = $derived(entries.filter((e) => e.type !== 'credential').length);

	function folderOptionsExcluding(excludeId: string | null): ParentOption[] {
		const excluded = excludeId === null ? new Set<string>() : descendantIds(folderTree, excludeId);
		return [
			{ id: null, label: 'Tutti (livello superiore)' },
			...folderTree
				.filter((n) => n.id !== excludeId && !excluded.has(n.id))
				.map((n) => ({ id: n.id, label: '— '.repeat(folderPath(folderTree, n.parentId).length) + n.name }))
		];
	}

	function openNewFolder() {
		folderDialogMode = 'create';
		folderDialogTarget = null;
		folderDialogInitialName = '';
		folderDialogInitialParentId = currentFolderId;
		folderDialogParentOptions = folderOptionsExcluding(null);
		folderDialogError = null;
		folderDialogOpen = true;
	}

	function openRenameFolder(node: FolderNode) {
		folderDialogMode = 'rename';
		folderDialogTarget = node;
		folderDialogInitialName = node.name;
		folderDialogInitialParentId = node.parentId;
		folderDialogParentOptions = folderOptionsExcluding(node.id);
		folderDialogError = null;
		folderDialogOpen = true;
	}

	async function submitFolder(name: string, parentId: string | null) {
		folderDialogBusy = true;
		folderDialogError = null;
		try {
			let tree: FolderNode[];
			if (folderDialogMode === 'create') {
				tree = createFolder(folderTree, name, parentId);
			} else {
				const target = folderDialogTarget!;
				tree = renameFolder(folderTree, target.id, name);
				if (parentId !== target.parentId) {
					tree = moveFolder(tree, target.id, parentId);
				}
			}
			await saveFolderTree(tree);
			folderDialogOpen = false;
			await load();
		} catch (err) {
			if (err instanceof FolderCycleError) {
				folderDialogError = err.message;
			} else {
				console.error('vault personale: salvataggio cartella fallito', err);
				folderDialogError = 'Non è stato possibile salvare la cartella. Riprova più tardi.';
			}
		} finally {
			folderDialogBusy = false;
		}
	}

	function askDeleteFolder(node: FolderNode) {
		deleteFolderTarget = node;
		deleteFolderError = null;
		deleteFolderOpen = true;
	}

	const deleteFolderCounts = $derived(
		deleteFolderTarget
			? {
					items: entries.filter((e) => e.folderId === deleteFolderTarget!.id).length,
					subfolders: folderTree.filter((n) => n.parentId === deleteFolderTarget!.id).length
				}
			: { items: 0, subfolders: 0 }
	);

	async function confirmDeleteFolder() {
		const target = deleteFolderTarget;
		if (!target || vaultId === null || keyVersion === null) return;
		deleteFolderBusy = true;
		deleteFolderError = null;
		try {
			const affected = entries.filter((e) => e.folderId === target.id);
			const { tree, newParentId } = deleteFolderFlattenUp(folderTree, target.id);

			// Ogni elemento diretto della cartella eliminata va ri-cifrato con il nuovo
			// folderId: il registro conosce solo l'albero delle cartelle, non quali
			// elementi ci sono dentro (vedi deleteFolderFlattenUp in #lib/vault/folders.ts).
			for (const entry of affected) {
				const content = await decryptEditable(entry.item);
				const updated = { ...content, folderId: newParentId ?? undefined };
				const bytes = encodeItemContent(updated);
				const ciphertext = await encryptItem(bytes, vaultKeys.personalVaultKey!, itemContext(entry.item));
				await updateItem(BASE, entry.item.id, entry.item.keyVersion, ciphertext);
			}

			await saveFolderTree(tree);
			if (currentFolderId === target.id) currentFolderId = newParentId;
			deleteFolderOpen = false;
			deleteFolderTarget = null;
			await load();
		} catch (err) {
			console.error('vault personale: eliminazione cartella fallita', err);
			deleteFolderError = 'Non è stato possibile eliminare la cartella. Riprova più tardi.';
		} finally {
			deleteFolderBusy = false;
		}
	}
</script>

<!-- Il registro degli elementi È la firma di questo strumento: non sta dentro una Card con
     un'intestazione sopra, è il contenuto della schermata. Il contenitore annidato
     (max-w-2xl + p-4 dentro il contenitore del layout) è sparito: una sola ricetta, nel
     layout radice. -->
<div class="flex flex-col gap-6">
	<div class="flex flex-wrap items-end justify-between gap-4">
		<div class="flex flex-col gap-1.5">
			<h1>Vault personale</h1>
			<p class="text-muted-foreground text-sm">
				I testi e i file che salvi qui sono cifrati in questo browser: solo tu puoi leggerli.
			</p>
		</div>
		<Button onclick={openCreate}>
			<PlusIcon />
			Nuovo elemento
		</Button>
	</div>

	<VaultToolbar
		bind:search
		bind:viewMode
		{allTags}
		{selectedTags}
		{breadcrumb}
		onNavigate={navigateFolder}
		onNewFolder={openNewFolder}
		onImportCsv={() => (importOpen = true)}
		onExportCsv={() => (exportOpen = true)}
		onToggleSelection={toggleSelectionMode}
		{selectionMode}
		resultCount={browsed.length}
	/>

	{#if selectionMode}
		<SelectionBar
			count={selectedEntries.length}
			credentialCount={selectedCredentialCount}
			busy={selectionBusy}
			onShare={shareSelected}
			onExportCsv={exportSelectedCsv}
			onClear={() => selectedIds.clear()}
		/>
	{/if}

	{#if loadError}
		<Alert variant="destructive"><AlertDescription>{loadError}</AlertDescription></Alert>
	{:else if loading}
		<StatePanel kind="loading" />
	{:else if browsed.length === 0}
		{#if search.trim() !== ''}
			<StatePanel
				kind="empty"
				title="Nessun risultato"
				description="Nessuna voce corrisponde a questa ricerca."
			/>
		{:else if currentFolderId !== null}
			<StatePanel kind="empty" title="Questa cartella è vuota" />
		{:else}
			<StatePanel
				kind="empty"
				title="Il vault è vuoto"
				description={'Non hai ancora salvato nulla: usa «Nuovo elemento» qui sopra per cominciare.'}
			/>
		{/if}
	{:else if viewMode === 'list'}
		<Ticks padding="sm">
			<ul class="flex flex-col">
				{#each browsed as entry (entry.kind === 'folder' ? entry.node.id : entry.entry.item.id)}
					<BrowseEntry
						mode="list"
						{entry}
						onOpenItem={(e) => openView(e, entry.kind === 'item' ? entry.pathLabel : undefined)}
						onNavigateFolder={navigateFolder}
						onEditItem={openEdit}
						onDeleteItem={askDelete}
						onRenameFolder={openRenameFolder}
						onDeleteFolder={askDeleteFolder}
						onShareItem={openShare}
						selectable={selectionMode}
						selected={entry.kind === 'item' && selectedIds.has(entry.entry.item.id)}
						onToggleSelect={toggleSelected}
					/>
				{/each}
			</ul>
		</Ticks>
	{:else}
		<div class="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4">
			{#each browsed as entry (entry.kind === 'folder' ? entry.node.id : entry.entry.item.id)}
				<BrowseEntry
					mode="grid"
					{entry}
					onOpenItem={(e) => openView(e, entry.kind === 'item' ? entry.pathLabel : undefined)}
					onNavigateFolder={navigateFolder}
					onEditItem={openEdit}
					onDeleteItem={askDelete}
					onRenameFolder={openRenameFolder}
					onDeleteFolder={askDeleteFolder}
					onShareItem={openShare}
					selectable={selectionMode}
					selected={entry.kind === 'item' && selectedIds.has(entry.entry.item.id)}
					onToggleSelect={toggleSelected}
				/>
			{/each}
		</div>
	{/if}
</div>

<ShareDialog bind:open={shareOpen} items={shareItems} onClose={closeShare} />

<CsvImportDialog
	bind:open={importOpen}
	folderOptions={[
		// Stessa lista del selettore cartella, con la prima voce riformulata: qui non si
		// "naviga fra tutti", si sceglie dove far finire le credenziali importate.
		{ id: null, label: 'Nessuna cartella (livello superiore)' },
		...folderOptionsExcluding(null).slice(1)
	]}
	onImport={runImport}
	onClose={() => (importOpen = false)}
/>

<CsvExportDialog
	bind:open={exportOpen}
	{credentialCount}
	excludedCount={nonCredentialCount}
	onConfirm={runExport}
	onClose={() => (exportOpen = false)}
/>

<ItemForm
	bind:open={formOpen}
	mode={formMode}
	initial={formInitial}
	folders={folderTree}
	{currentFolderId}
	busy={formBusy}
	errorMessage={formError}
	onSubmit={submitForm}
	onCancel={() => (formOpen = false)}
/>

<ConfirmDialog
	bind:open={deleteOpen}
	title="Eliminare questo elemento?"
	description="L'operazione non può essere annullata."
	busy={deleteBusy}
	errorMessage={deleteError}
	onConfirm={confirmDelete}
	onCancel={() => (deleteOpen = false)}
/>

<FolderDialog
	bind:open={folderDialogOpen}
	mode={folderDialogMode}
	initialName={folderDialogInitialName}
	initialParentId={folderDialogInitialParentId}
	parentOptions={folderDialogParentOptions}
	busy={folderDialogBusy}
	errorMessage={folderDialogError}
	onSubmit={submitFolder}
	onCancel={() => (folderDialogOpen = false)}
/>

<ConfirmDialog
	bind:open={deleteFolderOpen}
	title={`Eliminare "${deleteFolderTarget?.name}"?`}
	description={`${deleteFolderCounts.items} elementi e ${deleteFolderCounts.subfolders} sottocartelle verranno spostati nella cartella superiore. Nulla viene cancellato, solo la cartella in sé scompare.`}
	busy={deleteFolderBusy}
	errorMessage={deleteFolderError}
	onConfirm={confirmDeleteFolder}
	onCancel={() => (deleteFolderOpen = false)}
/>

<ItemViewDialog
	bind:open={viewOpen}
	title={viewTitle}
	content={viewContent}
	fileUrl={viewFileUrl}
	error={viewError}
	pathLabel={viewPathLabel}
	onShare={shareFromView}
	onClose={closeView}
/>
