<script lang="ts">
	// Vista del vault aziendale: elementi condivisi col gruppo aziendale, membri in attesa
	// di accesso crittografico, rinnovo della chiave. La sezione "Elementi" ricalca
	// deliberatamente lo stesso elenco/apertura/creazione/modifica/eliminazione del vault
	// personale (routes/vault/personale/+page.svelte), riusando gli stessi componenti
	// condivisi (#lib/components/vault/item-form.svelte, confirm-dialog.svelte): la UX deve
	// essere identica, cambia solo quale chiave e quale endpoint si usano.
	//
	// Differenza cruciale rispetto al personale: lì +layout.svelte garantisce già
	// vaultKeys.personalVaultKey prima di arrivare qui. Il vault aziendale NON è coperto da
	// quel gate (non tutti gli utenti sono membri aziendali): lo sblocco è LAZY e vive qui,
	// in inizializzaVault() — vedi anche il commento nel gate generale, +layout.svelte.
	import { onMount } from 'svelte';
	import { SvelteSet } from 'svelte/reactivity';
	import { decryptItem, encryptItem, wrapVaultKey, unwrapVaultKey, type ItemContext } from '#lib/crypto/vault.ts';
	import { b64urlDecode, generateKey } from '#lib/crypto/crypto.ts';
	import { session } from '#lib/state/session.svelte.ts';
	import { vaultKeys } from '#lib/state/vault-keys.svelte.ts';
	import { vaultViewPrefs } from '#lib/state/vault-view-prefs.svelte.ts';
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
	import {
		getCompanyVaultStatus,
		getCompanyKey,
		listCompanyMembers,
		getMemberPublicKey,
		putMemberKey,
		setMemberRole,
		startOrContinueRotation,
		listPendingRotationItems,
		migrateRotationItem,
		type CompanyMember,
		type CompanyMemberRole
	} from '#lib/api/vault-company.ts';
	import { Button } from '#lib/components/ui/button/index.ts';
	import { Alert, AlertTitle, AlertDescription } from '#lib/components/ui/alert/index.ts';
	import { Badge } from '#lib/components/ui/badge/index.ts';
	import * as Tabs from '#lib/components/ui/tabs/index.ts';
	import ItemForm, { type EditableItemContent } from '#lib/components/vault/item-form.svelte';
	import ConfirmDialog from '#lib/components/vault/confirm-dialog.svelte';
	import ItemViewDialog from '#lib/components/vault/item-view-dialog.svelte';
	import VaultToolbar from '#lib/components/vault/vault-toolbar.svelte';
	import Ticks from '#lib/components/vantage/ticks.svelte';
	import StatePanel from '#lib/components/vantage/state-panel.svelte';
	import LiveDot from '#lib/components/vantage/live-dot.svelte';
	import Measure from '#lib/components/vantage/measure.svelte';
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
	import SegmentedControl from '#lib/components/segmented-control.svelte';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';

	const BASE = '/api/vault/company' as const;

	// ---------- sblocco lazy del vault aziendale ----------

	let inizializzazione = $state(true);
	let erroreInizializzazione = $state<string | null>(null);
	// true se nessuno ha ancora mai stabilito una chiave per questo vault (key_version del
	// server è 0): in quel caso l'unica azione sensata è "attiva il vault", non "attendi".
	let vaultDaAttivare = $state(false);
	let attivazioneInCorso = $state(false);

	let vaultId = $state<string | null>(null);
	// La versione della chiave di vault che `vaultKeys.companyVaultKey` rappresenta IN
	// QUESTO MOMENTO. Non è ridondante con `elementiPendentiVersioneNuova` più sotto: durante
	// un rinnovo può restare ferma alla versione vecchia anche se la versione "verso cui si
	// migra" è già avanzata, finché qualcuno non ci abilita alla nuova (vedi "Rinnovo della
	// chiave" più sotto). Serve per sapere con quale numero cifrare un nuovo elemento (fa
	// parte dell'AAD, docs/VAULT_FORMAT.md) e per capire se possiamo aiutare a completare un
	// rinnovo in corso.
	//
	// ATTENZIONE: il confronto giusto per "sono allineato alla versione più recente?" è
	// `keyVersion !== elementiPendentiVersioneNuova`, MAI contro il `key_version` ritornato da
	// GET /api/vault/company/members — quel campo riflette deliberatamente la versione ATTIVA
	// (vecchia) per TUTTA la durata di un rinnovo (vedi il commento su CurrentVersion in
	// internal/store/pg/keys.go), quindi non si allinea mai a `keyVersion` finché il rinnovo
	// non si completa, anche quando l'utente corrente È già abilitato alla nuova chiave: bug
	// trovato testando l'app in un browser vero (il banner "in attesa di accesso" restava
	// visibile per sempre anche subito dopo l'autoabilitazione).
	let keyVersion = $state<number | null>(null);

	onMount(() => {
		inizializzaVault();
	});

	async function inizializzaVault() {
		inizializzazione = true;
		erroreInizializzazione = null;
		try {
			// Rifatta sempre, anche se `vaultKeys.companyVaultKey` è già popolata da una
			// visita precedente a questa pagina nella stessa sessione del browser: a
			// differenza di `vaultKeys` (singleton condiviso), `keyVersion` qui sopra è
			// uno $state LOCALE a questo componente e si azzera a ogni remount — senza
			// questo refetch perderemmo il numero di versione associato alla chiave già in
			// mano. Il costo (un unwrap ECIES in più) è trascurabile, e in cambio
			// recuperiamo gratis anche il caso in cui un collega ci abbia abilitati a una
			// versione più recente mentre eravamo altrove nella SPA.
			const k = await getCompanyKey(); // senza `version`: quella corrente
			if (k) {
				vaultKeys.companyVaultKey = await unwrapVaultKey(k.wrappedKey, vaultKeys.identityPrivateKey!);
				keyVersion = k.keyVersion;
				const status = await getCompanyVaultStatus();
				vaultId = status.id;
				// caricaElementiPendenti() va richiamata insieme a caricaMembri() (non solo
				// da dentro il tab "Rinnovo della chiave"): è l'unica fonte che riporta la
				// versione VERSO cui si sta eventualmente migrando (vedi il commento su
				// `keyVersion` più sopra) — senza questo, chi non visita mai quel tab
				// vedrebbe `elementiPendentiVersioneNuova` restare a 0 per sempre.
				await Promise.all([load(), caricaMembri(), caricaElementiPendenti()]);
			} else {
				// 404: non abbiamo (ancora) una copia crittografica. Il motivo può essere
				// "nessuno ha mai inizializzato la chiave" (key_version===0 lato server)
				// oppure "sei in attesa che un collega ti abiliti" — li distinguiamo con la
				// stessa chiamata che la pagina farebbe comunque per la sezione Membri.
				vaultKeys.companyVaultKey = null;
				const m = await listCompanyMembers();
				vaultDaAttivare = m.keyVersion === 0;
			}
		} catch (err) {
			console.error('inizializzaVault: fallita', err);
			erroreInizializzazione = 'Non è stato possibile verificare il tuo accesso al vault aziendale.';
		} finally {
			inizializzazione = false;
		}
	}

	/**
	 * Bootstrap: il primissimo membro stabilisce la chiave iniziale del vault aziendale,
	 * wrappandola per se stesso. Stesso endpoint (`putMemberKey`) usato per abilitare un
	 * collega: qui il destinatario è semplicemente se stessi, e il server (vedi
	 * internal/vault/company.go::putMemberKey, caso "bootstrapping") riconosce che nessuna
	 * versione esiste ancora e la crea al volo.
	 */
	async function attivaVault() {
		attivazioneInCorso = true;
		erroreInizializzazione = null;
		try {
			const nuovaChiave = generateKey();
			const wrapped = await wrapVaultKey(nuovaChiave, vaultKeys.identityPublicKey!);
			const { keyVersion: v } = await putMemberKey(session.user!.user_id, wrapped);
			// Non serve richiamare getCompanyKey: la chiave appena generata è già quella
			// giusta, l'abbiamo in mano.
			vaultKeys.companyVaultKey = nuovaChiave;
			keyVersion = v;
			const status = await getCompanyVaultStatus();
			vaultId = status.id;
			vaultDaAttivare = false;
			await Promise.all([load(), caricaMembri(), caricaElementiPendenti()]);
		} catch (err) {
			console.error('attivaVault: fallita', err);
			erroreInizializzazione = 'Non è stato possibile attivare il vault aziendale.';
		} finally {
			attivazioneInCorso = false;
		}
	}

	// ---------- elementi ----------
	//
	// Stesso approccio del vault personale (routes/vault/personale/+page.svelte): ricerca,
	// cartelle/sottocartelle, tag, vista lista/griglia — stessa logica condivisa
	// (#lib/vault/browse.ts, #lib/vault/folders.ts), stessi componenti (vault-toolbar,
	// browse-entry, folder-dialog, item-view-dialog). Una riga della lista porta SOLO
	// titolo/tipo/cartella/tag in chiaro (decifrati una volta al caricamento,
	// sequenzialmente — mai in parallelo, e mai il resto del contenuto); il contenuto
	// completo si decifra di nuovo solo quando l'utente apre o modifica quello specifico
	// elemento.
	let entries = $state<ListEntry[]>([]);
	/** L'elemento "registro" nascosto che contiene l'albero delle cartelle, se esiste già. */
	let registryItem = $state<VaultItem | null>(null);
	let folderTree = $state<FolderNode[]>([]);
	let loading = $state(false);
	let loadError = $state<string | null>(null);

	let currentFolderId = $state<string | null>(vaultViewPrefs.companyLastFolderId);
	let search = $state('');
	let selectedTags = new SvelteSet<string>();
	let viewMode = $state(vaultViewPrefs.companyViewMode);

	$effect(() => {
		vaultViewPrefs.setCompanyViewMode(viewMode);
	});
	$effect(() => {
		vaultViewPrefs.setCompanyLastFolderId(currentFolderId);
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

	function itemContext(item: Pick<VaultItem, 'vaultId' | 'id' | 'keyVersion'>): ItemContext {
		return { vaultId: item.vaultId, itemId: item.id, keyVersion: item.keyVersion };
	}

	async function decryptFull(item: VaultItem): Promise<VaultItemContent> {
		const pt = await decryptItem(item.ciphertext, vaultKeys.companyVaultKey!, itemContext(item));
		return decodeItemContent(pt);
	}

	/** Come decryptFull, ma per un elemento che per costruzione non è mai il registro cartelle. */
	async function decryptEditable(item: VaultItem): Promise<EditableItemContent> {
		const content = await decryptFull(item);
		if (content.t === 'folders') {
			throw new Error('elemento inatteso: registro cartelle');
		}
		return content;
	}

	async function load() {
		loading = true;
		loadError = null;
		try {
			const items = await listItems(BASE);
			const out: ListEntry[] = [];
			let foundRegistry: VaultItem | null = null;
			let foundTree: FolderNode[] = [];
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
					console.error('vault aziendale: decifratura elemento fallita per la lista', item.id, err);
					out.push({ item, title: '(elemento illeggibile)', type: 'text', folderId: null, tags: [], broken: true });
				}
			}
			entries = out;
			registryItem = foundRegistry;
			folderTree = sanitizeFolderTree(foundTree);

			if (currentFolderId !== null && !folderTree.some((n) => n.id === currentFolderId)) {
				currentFolderId = null;
			}
		} catch (err) {
			console.error('vault aziendale: caricamento elementi fallito', err);
			loadError = 'Non è stato possibile caricare gli elementi del vault aziendale.';
		} finally {
			loading = false;
		}
	}

	// Persiste l'albero cartelle (crea il registro al volo se non esiste ancora). Non
	// ricarica da solo: i chiamanti fanno `await load()` una volta sola a fine operazione.
	// Stessa logica del vault personale (routes/vault/personale/+page.svelte), qui con
	// companyVaultKey/vaultId/keyVersion aziendali.
	async function saveFolderTree(tree: FolderNode[]) {
		if (vaultId === null || keyVersion === null) {
			throw new Error('vault non ancora pronto');
		}
		const bytes = encodeItemContent({ t: 'folders', tree });
		if (registryItem === null) {
			// Mitigazione della corsa rarissima descritta in D34 (.plan/DECISIONS.md): qui
			// ancora più pertinente che nel personale, essendo un vault condiviso da più
			// persone — rileggiamo l'elenco ADESSO prima di creare un secondo registro.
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
			const ciphertext = await encryptItem(bytes, vaultKeys.companyVaultKey!, itemContext(registryItem));
			await updateItem(BASE, registryItem.id, keyVersion, ciphertext);
			return;
		}
		const vid = vaultId;
		const kv = keyVersion;
		const created = await createItemWithRealId(BASE, kv, (itemId) =>
			encryptItem(bytes, vaultKeys.companyVaultKey!, { vaultId: vid, itemId, keyVersion: kv })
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
			console.error('vault aziendale: apertura in modifica fallita', entry.item.id, err);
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
			console.error('vault aziendale: apertura elemento fallita', entry.item.id, err);
			viewError = 'Non è stato possibile decifrare questo elemento con la chiave che hai in questo momento.';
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
		// Copiati in const: vedi il commento gemello in routes/vault/personale/+page.svelte
		// (la closure passata a createItemWithRealId non conserva il restringimento
		// "non null" fatto sopra su variabili $state reassegnabili).
		const vid = vaultId;
		const kv = keyVersion;
		try {
			const bytes = encodeItemContent(content);

			if (editingItem === null) {
				// Vedi createItemWithRealId in #lib/api/vault-shared.ts per la spiegazione
				// completa della danza placeholder-id (l'AAD lega il ciphertext all'id reale
				// dell'elemento, assegnato solo dal server alla creazione).
				await createItemWithRealId(BASE, kv, (itemId) =>
					encryptItem(bytes, vaultKeys.companyVaultKey!, { vaultId: vid, itemId, keyVersion: kv })
				);
			} else {
				const ciphertext = await encryptItem(bytes, vaultKeys.companyVaultKey!, {
					vaultId,
					itemId: editingItem.id,
					keyVersion
				});
				await updateItem(BASE, editingItem.id, keyVersion, ciphertext);
			}

			formOpen = false;
			await load();
		} catch (err) {
			console.error('vault aziendale: salvataggio elemento fallito', err);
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
			console.error('vault aziendale: eliminazione elemento fallita', err);
			deleteError = "Non è stato possibile eliminare l'elemento. Riprova più tardi.";
		} finally {
			deleteBusy = false;
		}
	}

	// ------------------------------------------- condivisione e selezione ----
	// Stesso cablaggio della pagina personale, su chiave e BASE aziendali.
	let shareOpen = $state(false);
	let shareItems = $state<VaultItemContent[]>([]);
	let selectionMode = $state(false);
	let selectedIds = new SvelteSet<string>();
	let selectionBusy = $state(false);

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

	async function openShare(entry: ListEntry) {
		loadError = null;
		try {
			shareItems = [await decryptEditable(entry.item)];
			shareOpen = true;
		} catch (err) {
			console.error('vault aziendale: lettura per condivisione fallita', entry.item.id, err);
			loadError = 'Non è stato possibile leggere questo elemento per condividerlo.';
		}
	}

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
			console.error('vault aziendale: lettura della selezione fallita', err);
			loadError = 'Non è stato possibile leggere tutti gli elementi selezionati.';
		} finally {
			selectionBusy = false;
		}
	}

	async function exportSelectedCsv() {
		selectionBusy = true;
		try {
			// Nessuna riverifica della passphrase qui: vedi la nota nella pagina personale —
			// protegge l'export in blocco dell'intero vault, non la scelta puntuale di poche
			// voci già aperte sotto gli occhi di chi le ha selezionate.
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

	function shareFromView() {
		if (viewContent === null) return;
		shareItems = [viewContent];
		closeView();
		shareOpen = true;
	}

	function closeShare() {
		shareOpen = false;
		shareItems = [];
	}

	// ---------------------------------------------------------- CSV (D40) ----
	// Stessa identica orchestrazione del vault personale, su BASE/chiave aziendali: la logica
	// vera sta in #lib/vault/csv-flow.ts, qui si cablano solo cifratura e rete di QUESTO vault.
	let importOpen = $state(false);
	let exportOpen = $state(false);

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
					encryptItem(bytes, vaultKeys.companyVaultKey!, { vaultId: vid, itemId, keyVersion: kv })
				);
			},
			saveTree: saveFolderTree,
			stillUnlocked: () => vaultKeys.isUnlocked && vaultKeys.companyVaultKey !== null,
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
				console.error('vault aziendale: salvataggio cartella fallito', err);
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

			for (const entry of affected) {
				const content = await decryptEditable(entry.item);
				const updated = { ...content, folderId: newParentId ?? undefined };
				const bytes = encodeItemContent(updated);
				const ciphertext = await encryptItem(bytes, vaultKeys.companyVaultKey!, itemContext(entry.item));
				await updateItem(BASE, entry.item.id, entry.item.keyVersion, ciphertext);
			}

			await saveFolderTree(tree);
			if (currentFolderId === target.id) currentFolderId = newParentId;
			deleteFolderOpen = false;
			deleteFolderTarget = null;
			await load();
		} catch (err) {
			console.error('vault aziendale: eliminazione cartella fallita', err);
			deleteFolderError = 'Non è stato possibile eliminare la cartella. Riprova più tardi.';
		} finally {
			deleteFolderBusy = false;
		}
	}

	// ---------- membri ----------

	/** Etichetta italiana di un ruolo — responsabilità esclusiva del frontend (vedi il piano). */
	function roleLabel(role: CompanyMemberRole): string {
		if (role === 'admin') return 'Amministratore';
		if (role === 'collaborator') return 'Collaboratore';
		return 'Lettore';
	}

	/** Variante di Badge associata a ciascun ruolo, con le sole varianti già esistenti. */
	function roleBadgeVariant(role: CompanyMemberRole): 'default' | 'secondary' | 'outline' {
		if (role === 'admin') return 'default';
		if (role === 'collaborator') return 'secondary';
		return 'outline';
	}

	/**
	 * Nome da mostrare per un membro: preferisce il nome visualizzato, poi l'email, e solo come
	 * ultima risorsa l'id grezzo (fallback mai peggiore di prima, per un membro senza
	 * anagrafica registrata — vedi internal/vault/company.go::listCompanyMembers).
	 */
	function memberLabel(membro: CompanyMember): string {
		return membro.displayName || membro.email || membro.userId;
	}

	/** Iniziali per l'avatar: dalle prime due lettere dell'etichetta mostrata, non dell'id. */
	function memberInitials(membro: CompanyMember): string {
		return memberLabel(membro).slice(0, 2).toUpperCase();
	}

	let membri = $state<CompanyMember[]>([]);
	let membriCaricamento = $state(false);
	let membriErrore = $state<string | null>(null);
	let abilitazioneInCorsoId = $state<string | null>(null);
	let abilitazioneErrore = $state<Record<string, string>>({});

	// Il proprio ruolo, letto dall'elenco membri già caricato (nessuna chiamata di rete
	// dedicata: lo stesso GET /api/vault/company/members che popola la sezione "Membri"
	// contiene già la riga relativa a se stessi). `null` finché `membri` non è ancora
	// popolato (prima del primo caricaMembri() riuscito) — i derivati sotto trattano quel
	// caso come "nessun permesso", mai come "admin per difetto".
	const myRole = $derived(
		membri.find((m) => m.userId === session.user?.user_id)?.role ?? null
	);
	const canWrite = $derived(myRole === 'admin' || myRole === 'collaborator');
	const canManage = $derived(myRole === 'admin');

	const roleOptions: { value: CompanyMemberRole; label: string }[] = [
		{ value: 'admin', label: 'Amm.' },
		{ value: 'collaborator', label: 'Collab.' },
		{ value: 'reader', label: 'Lett.' }
	];

	let ruoloInCorsoId = $state<string | null>(null);
	let ruoloErrore = $state<Record<string, string>>({});

	async function cambiaRuolo(userId: string, newRole: CompanyMemberRole) {
		ruoloErrore = { ...ruoloErrore, [userId]: '' };
		ruoloInCorsoId = userId;
		try {
			await setMemberRole(userId, newRole);
			await caricaMembri();
		} catch (err) {
			console.error('cambiaRuolo: fallita', err);
			ruoloErrore = {
				...ruoloErrore,
				[userId]: err instanceof Error ? err.message : 'Non è stato possibile cambiare il ruolo.'
			};
		} finally {
			ruoloInCorsoId = null;
		}
	}

	async function caricaMembri() {
		membriCaricamento = true;
		membriErrore = null;
		try {
			const r = await listCompanyMembers();
			membri = r.members;
		} catch (err) {
			console.error('caricaMembri: fallita', err);
			membriErrore = 'Non è stato possibile caricare l’elenco dei membri.';
		} finally {
			membriCaricamento = false;
		}
	}

	/**
	 * Abilita un collega alla versione più recente della chiave (quella attiva in stato
	 * stazionario, quella verso cui si sta migrando se un rinnovo è in corso — vedi
	 * `elementiPendentiVersioneNuova`). Richiede che NOI stessi si possieda già la chiave a
	 * quella stessa versione (`keyVersion === elementiPendentiVersioneNuova`): se siamo
	 * rimasti indietro (es. un rinnovo è in corso e non siamo ancora stati ri-abilitati noi
	 * stessi), wrappare la chiave VECCHIA che abbiamo in mano sotto l'etichetta della versione
	 * NUOVA produrrebbe un blob che nessuno — nemmeno il destinatario — potrà mai decifrare
	 * correttamente. Meglio bloccare qui con un messaggio chiaro piuttosto che scrivere un
	 * dato silenziosamente inutilizzabile.
	 */
	async function abilitaMembro(userId: string) {
		abilitazioneErrore = { ...abilitazioneErrore, [userId]: '' };
		if (vaultKeys.companyVaultKey === null || keyVersion !== elementiPendentiVersioneNuova) {
			abilitazioneErrore = {
				...abilitazioneErrore,
				[userId]:
					'Devi prima avere tu stesso la chiave più recente del vault aziendale: chiedi a un altro collega abilitato di occuparsene, oppure riprova dopo che qualcuno ti avrà abilitato.'
			};
			return;
		}
		abilitazioneInCorsoId = userId;
		try {
			const pub = await getMemberPublicKey(userId);
			if (!pub) {
				abilitazioneErrore = {
					...abilitazioneErrore,
					[userId]: 'Questo collega deve prima accedere e configurare il proprio vault personale.'
				};
				return;
			}
			const wrapped = await wrapVaultKey(vaultKeys.companyVaultKey, b64urlDecode(pub));
			await putMemberKey(userId, wrapped);
			await Promise.all([caricaMembri(), caricaElementiPendenti()]);
		} catch (err) {
			console.error('abilitaMembro: fallita', err);
			abilitazioneErrore = {
				...abilitazioneErrore,
				[userId]: 'Non è stato possibile completare l’abilitazione. Riprova più tardi.'
			};
		} finally {
			abilitazioneInCorsoId = null;
		}
	}

	// ---------- rinnovo della chiave (rotazione) ----------
	//
	// PUNTO DELICATO — chi genera la nuova chiave simmetrica, e quando.
	//
	// Verificato leggendo internal/store/pg/keys.go::StartRotation: l'unica cosa che il
	// server fa è inserire una nuova riga di VERSIONE (vault_key_versions, status=
	// 'rotating'), senza alcun materiale crittografico — il server non genera mai chiavi
	// (non potrebbe nemmeno: non ha mai visto la chiave di vault in chiaro). La nuova
	// chiave simmetrica deve quindi nascere SEMPRE lato client, e sempre nello stesso
	// momento: solo il membro la cui chiamata a startOrContinueRotation riceve
	// `status:'started'` (cioè ha davvero appena fatto avanzare la versione, non uno che si
	// accoda a una già in corso) sa per certo che nessuno conosce ancora quella chiave — è
	// lui a doverla generare e a wrapparla immediatamente per se stesso (altrimenti la
	// versione nuova resterebbe senza NESSUN membro abilitato, nemmeno chi l'ha creata).
	//
	// Se invece la risposta è `status:'rotating'`, la rotazione era già in corso: qualcun
	// altro l'ha avviata e NOI non conosciamo quella chiave. In quel caso proviamo comunque
	// a recuperarla con una GET (potremmo essere già stati abilitati da un collega nel
	// frattempo); se non c'è, restiamo "in attesa" per tutto ciò che richiederebbe la
	// chiave nuova (creare/migrare elementi), ma possiamo ancora aiutare: possiamo abilitare
	// ALTRI membri SOLO se e quando possediamo noi stessi la chiave nuova (vedi
	// abilitaMembro), e possiamo sempre vedere la lista di chi è ancora in attesa.
	//
	// Questa stessa funzione serve sia per AVVIARE sia per RIPRENDERE sia per AGGIORNARE lo
	// stato di un rinnovo già in corso: l'endpoint è idempotente (internal/vault/rotation.go),
	// quindi richiamarla più volte, da chiunque, in qualunque momento, non crea una terza
	// versione né duplica nulla — è esattamente la garanzia che rende sicuro non avere alcun
	// lock lato frontend.

	let rotazioneAttiva = $state(false); // true dopo la prima chiamata: mostra la vista di stato
	let rotazioneCaricamento = $state(false);
	let rotazioneErrore = $state<string | null>(null);

	let elementiPendenti = $state<VaultItem[]>([]);
	let elementiPendentiVersioneNuova = $state(0);
	// Totale iniziale degli elementi da migrare in QUESTO rinnovo, per mostrare un
	// progresso "3 di 7" invece del solo conteggio decrescente di ciò che resta.
	let elementiPendentiTotaleIniziale = $state(0);
	let migrazioneInCorsoId = $state<string | null>(null);
	let migrazioneErrore = $state<Record<string, string>>({});
	let migrazioneTuttoInCorso = $state(false);

	async function avviaORiprendiRinnovo() {
		rotazioneCaricamento = true;
		rotazioneErrore = null;
		try {
			const risposta = await startOrContinueRotation();
			rotazioneAttiva = true;

			if (risposta.status === 'started') {
				// Siamo noi ad aver appena fatto avanzare la versione: vedi il commento
				// sopra la sezione — tocca a noi generare e distribuire a noi stessi la
				// nuova chiave.
				const nuovaChiave = generateKey();
				await putMemberKey(
					session.user!.user_id,
					await wrapVaultKey(nuovaChiave, vaultKeys.identityPublicKey!)
				);
				vaultKeys.companyVaultKey = nuovaChiave;
				keyVersion = risposta.keyVersion;
			} else if (keyVersion !== risposta.keyVersion) {
				// Una rotazione già in corso, avviata da altri: proviamo a recuperare la
				// nostra copia nel caso qualcuno ci abbia già abilitati nel frattempo.
				const mia = await getCompanyKey(risposta.keyVersion);
				if (mia) {
					vaultKeys.companyVaultKey = await unwrapVaultKey(mia.wrappedKey, vaultKeys.identityPrivateKey!);
					keyVersion = risposta.keyVersion;
				}
			}

			elementiPendentiTotaleIniziale = 0; // ricalcolato al primo caricamento sotto
			await Promise.all([caricaMembri(), caricaElementiPendenti()]);
		} catch (err) {
			console.error('avviaORiprendiRinnovo: fallita', err);
			rotazioneErrore = 'Non è stato possibile avviare o riprendere il rinnovo della chiave.';
		} finally {
			rotazioneCaricamento = false;
		}
	}

	async function caricaElementiPendenti() {
		try {
			const r = await listPendingRotationItems();
			elementiPendentiVersioneNuova = r.keyVersion;
			elementiPendenti = r.items;
			if (elementiPendentiTotaleIniziale === 0 && r.items.length > 0) {
				elementiPendentiTotaleIniziale = r.items.length;
			}
		} catch (err) {
			console.error('caricaElementiPendenti: fallita', err);
			rotazioneErrore = 'Non è stato possibile caricare gli elementi ancora da aggiornare.';
		}
	}

	/**
	 * Migra un singolo elemento dalla vecchia versione della chiave alla nuova. Richiede di
	 * possedere ENTRAMBE le versioni: quella vecchia (per decifrare — garantita se eravamo
	 * membri abilitati prima del rinnovo) e quella nuova (per ricifrare — garantita solo se
	 * `keyVersion` è già stata aggiornata, vedi avviaORiprendiRinnovo).
	 */
	async function migraElemento(item: VaultItem) {
		migrazioneErrore = { ...migrazioneErrore, [item.id]: '' };
		if (keyVersion !== elementiPendentiVersioneNuova) {
			migrazioneErrore = {
				...migrazioneErrore,
				[item.id]:
					'Non hai ancora la chiave più recente: lascia che se ne occupi un altro collega, o riprova dopo essere stato abilitato.'
			};
			return;
		}
		migrazioneInCorsoId = item.id;
		try {
			const vecchia = await getCompanyKey(item.keyVersion);
			if (!vecchia) {
				migrazioneErrore = {
					...migrazioneErrore,
					[item.id]:
						'Non hai una copia della chiave precedente per questo elemento: lascia che se ne occupi un altro collega che era già abilitato prima del rinnovo.'
				};
				return;
			}
			const chiaveVecchia = await unwrapVaultKey(vecchia.wrappedKey, vaultKeys.identityPrivateKey!);
			const pt = await decryptItem(item.ciphertext, chiaveVecchia, {
				vaultId: item.vaultId,
				itemId: item.id,
				keyVersion: item.keyVersion
			});
			const nuovoCiphertext = await encryptItem(pt, vaultKeys.companyVaultKey!, {
				vaultId: item.vaultId,
				itemId: item.id,
				keyVersion
			});
			await migrateRotationItem(item.id, keyVersion, nuovoCiphertext);
			await caricaElementiPendenti();
		} catch (err) {
			console.error('migraElemento: fallita', err);
			migrazioneErrore = { ...migrazioneErrore, [item.id]: 'Non è stato possibile aggiornare questo elemento.' };
		} finally {
			migrazioneInCorsoId = null;
		}
	}

	async function migraTutti() {
		migrazioneTuttoInCorso = true;
		try {
			// Uno alla volta, non in parallelo: ogni migrazione è già atomica sul server, ma
			// farle in sequenza mantiene il progresso testuale ("3 di 7") leggibile e
			// coerente con `elementiPendenti`, che si aggiorna a ogni passo.
			for (const item of [...elementiPendenti]) {
				if (keyVersion !== elementiPendentiVersioneNuova) break;
				await migraElemento(item);
			}
		} finally {
			migrazioneTuttoInCorso = false;
		}
	}

	const membriInAttesa = $derived(membri.filter((m) => !m.hasKey));
	const elementiMigrati = $derived(Math.max(0, elementiPendentiTotaleIniziale - elementiPendenti.length));
</script>

<!-- Contenitore annidato rimosso (era max-w-2xl + p-4 dentro il contenitore del layout):
     vale la ricetta unica di routes/+layout.svelte, come su ogni altra schermata. Lo script
     di questa pagina (righe 1-863) non è stato toccato: qui cambia solo la composizione. -->
<div class="flex flex-col gap-6">
	{#if inizializzazione}
		<StatePanel kind="loading" title="Verifica del tuo accesso in corso…" />
	{:else if erroreInizializzazione}
		<Alert variant="destructive">
			<AlertTitle>Non è stato possibile aprire il vault aziendale</AlertTitle>
			<AlertDescription>{erroreInizializzazione}</AlertDescription>
		</Alert>
	{:else if vaultKeys.companyVaultKey === null}
		{#if vaultDaAttivare}
			<Ticks padding="lg" class="flex max-w-xl flex-col gap-5">
				<div class="flex flex-col gap-2">
					<span class="text-muted-foreground flex items-center gap-2 text-sm">
						<LiveDot on={false} label="Stato del vault aziendale:" />
						non ancora attivo
					</span>
					<h1 class="text-section">Attiva il vault aziendale</h1>
					<p class="text-muted-foreground text-sm">
						Nessun collega ha ancora attivato il vault aziendale. Puoi farlo tu ora:
						diventerai il primo membro abilitato, e potrai poi abilitare i tuoi colleghi
						dalla sezione «Membri».
					</p>
				</div>
				<div>
					<Button onclick={attivaVault} disabled={attivazioneInCorso}>
						{#if attivazioneInCorso}
							<LoaderCircleIcon class="animate-spin" />
						{/if}
						Attiva il vault aziendale
					</Button>
				</div>
			</Ticks>
		{:else}
			<Ticks padding="lg" class="flex max-w-xl flex-col gap-2">
				<span class="text-muted-foreground flex items-center gap-2 text-sm">
					<LiveDot on={false} label="Stato del tuo accesso:" />
					in attesa
				</span>
				<h1 class="text-section">In attesa di accesso</h1>
				<p class="text-muted-foreground text-sm">
					Il tuo accesso al vault aziendale è stato approvato, ma nessun collega ha ancora
					completato la tua abilitazione. Chiedi a un collega con accesso di aprire questa
					pagina: vedrà il tuo nome tra i membri in attesa, nella sezione «Membri».
				</p>
			</Ticks>
		{/if}
	{:else}
		<div class="flex flex-col gap-1.5">
			<h1>Vault aziendale</h1>
		</div>

		<Tabs.Root value="elementi">
			<Tabs.List>
				<Tabs.Trigger value="elementi">Elementi</Tabs.Trigger>
				<Tabs.Trigger value="membri">Membri</Tabs.Trigger>
				<Tabs.Trigger value="rinnovo">Rinnovo della chiave</Tabs.Trigger>
			</Tabs.List>

			<Tabs.Content value="elementi" class="flex flex-col gap-6 pt-6">
				<div class="flex flex-wrap items-end justify-between gap-4">
					<p class="text-muted-foreground text-sm">
						Visibili a tutti i colleghi abilitati nel vault aziendale.
					</p>
					{#if canWrite}
						<Button onclick={openCreate}>
							<PlusIcon />
							Nuovo elemento
						</Button>
					{/if}
				</div>

				<VaultToolbar
					bind:search
					bind:viewMode
					{allTags}
					{selectedTags}
					{breadcrumb}
					onNavigate={navigateFolder}
					onNewFolder={openNewFolder}
					onImportCsv={canWrite ? () => (importOpen = true) : undefined}
					onExportCsv={() => (exportOpen = true)}
					onToggleSelection={toggleSelectionMode}
					{selectionMode}
					canCreateFolder={canWrite}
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
							title="Non c'è ancora nulla di condiviso"
							description={canWrite
								? 'Il vault aziendale è attivo ma vuoto: usa «Nuovo elemento» qui sopra per aggiungere la prima voce.'
								: 'Il vault aziendale è attivo ma vuoto. Il tuo ruolo è di sola lettura.'}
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
										canEdit={canWrite}
										canDelete={canWrite}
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
										canEdit={canWrite}
										canDelete={canWrite}
										onShareItem={openShare}
										selectable={selectionMode}
										selected={entry.kind === 'item' && selectedIds.has(entry.entry.item.id)}
										onToggleSelect={toggleSelected}
									/>
								{/each}
					</div>
				{/if}
			</Tabs.Content>

			<Tabs.Content value="membri" class="flex flex-col gap-6 pt-6">
				<p class="text-muted-foreground text-sm">
					I membri aziendali e il loro stato di accesso crittografico al vault.
				</p>
				{#if membriErrore}
					<Alert variant="destructive"><AlertDescription>{membriErrore}</AlertDescription></Alert>
				{:else if membriCaricamento}
					<StatePanel kind="loading" />
				{:else}
					<Ticks padding="sm">
						<ul class="divide-border flex flex-col divide-y">
								{#each membri as membro (membro.userId)}
									{@const isSelf = membro.userId === session.user?.user_id}
									<li class="flex flex-col gap-1.5 py-3">
										<div class="flex items-center gap-2">
											<div
												class="bg-muted flex size-6 shrink-0 items-center justify-center rounded-full text-xs font-medium"
											>
												{isSelf ? 'Tu' : memberInitials(membro)}
											</div>
											<span class="text-sm">{isSelf ? 'Tu' : memberLabel(membro)}</span>
											<Badge variant={roleBadgeVariant(membro.role)}>{roleLabel(membro.role)}</Badge>
											{#if membro.hasKey}
												<Badge variant="secondary">Pronto</Badge>
											{:else}
												<Badge variant="outline">In attesa di accesso</Badge>
											{/if}
										</div>
										{#if canManage}
											<div class="flex flex-wrap items-center gap-2 pl-8">
												<SegmentedControl
													options={roleOptions}
													value={membro.role}
													disabled={ruoloInCorsoId === membro.userId || isSelf}
													ariaLabel={`Ruolo di ${isSelf ? 'te stesso' : memberLabel(membro)}`}
													onchange={(v) => cambiaRuolo(membro.userId, v)}
												/>
												{#if !isSelf && !membro.hasKey}
													<Button
														size="sm"
														variant="outline"
														disabled={abilitazioneInCorsoId === membro.userId}
														onclick={() => abilitaMembro(membro.userId)}
													>
														{#if abilitazioneInCorsoId === membro.userId}
															<LoaderCircleIcon class="animate-spin" />
														{/if}
														Abilita questo membro
													</Button>
												{/if}
											</div>
											{#if isSelf}
												<p class="text-muted-foreground pl-8 text-xs">
													Non puoi cambiare il tuo stesso ruolo: chiedi a un altro amministratore.
												</p>
											{/if}
											{#if ruoloErrore[membro.userId]}
												<p class="text-destructive pl-8 text-xs">{ruoloErrore[membro.userId]}</p>
											{/if}
											{#if abilitazioneErrore[membro.userId]}
												<p class="text-destructive pl-8 text-xs">{abilitazioneErrore[membro.userId]}</p>
											{/if}
										{/if}
									</li>
							{/each}
						</ul>
					</Ticks>
				{/if}
			</Tabs.Content>

			<Tabs.Content value="rinnovo" class="pt-6">
				<div class="flex flex-col gap-4">
					<Ticks padding="lg" class="flex flex-col gap-5">
						<div class="flex flex-col gap-2">
							<h2 class="text-title">Rinnovo della chiave del vault aziendale</h2>
							<p class="text-muted-foreground text-sm">
								Usalo dopo aver rimosso un collega dal gruppo aziendale, per impedirgli di
								leggere i contenuti aggiunti in futuro. Lo stesso pulsante serve anche per
								riprendere un rinnovo già avviato da un collega: può essere completato da
								chiunque abbia accesso, in qualunque momento, senza bisogno di coordinarsi.
							</p>
						</div>
						<div class="flex flex-col items-start gap-2">
							<Button
								onclick={avviaORiprendiRinnovo}
								disabled={rotazioneCaricamento || (!rotazioneAttiva && !canManage)}
							>
								{#if rotazioneCaricamento}
									<LoaderCircleIcon class="animate-spin" />
								{/if}
								{rotazioneAttiva ? 'Aggiorna lo stato del rinnovo' : 'Rinnova la chiave del vault aziendale'}
							</Button>
							{#if !rotazioneAttiva && !canManage}
								<p class="text-muted-foreground text-xs">
									Solo un amministratore può avviare un nuovo rinnovo della chiave.
								</p>
							{/if}
						</div>
					</Ticks>

					{#if rotazioneErrore}
						<Alert variant="destructive"><AlertDescription>{rotazioneErrore}</AlertDescription></Alert>
					{/if}

					{#if rotazioneAttiva}
						{#if keyVersion !== elementiPendentiVersioneNuova}
							<Alert>
								<AlertTitle>In attesa di accesso alla chiave rinnovata</AlertTitle>
								<AlertDescription>
									Un collega ha avviato il rinnovo, ma nessuno ti ha ancora abilitato alla
									nuova chiave. Chiedi a un collega già abilitato di aprire questa pagina e
									abilitarti dalla sezione «Membri» qui sopra, poi torna qui e aggiorna lo
									stato.
								</AlertDescription>
							</Alert>
						{/if}

						<Ticks class="flex flex-col gap-4">
							<div class="flex flex-col gap-1.5">
								<h2 class="text-title">Membri da ri-abilitare</h2>
								<p class="text-muted-foreground text-sm">
									Chi non ha ancora accesso alla chiave rinnovata. Puoi abilitarli da qui o
									dalla sezione «Membri».
								</p>
							</div>
							<div>
								{#if membriInAttesa.length === 0}
									<p class="text-muted-foreground text-sm">
										Tutti i membri hanno già accesso alla chiave attuale.
									</p>
								{:else}
									<ul class="flex flex-col divide-y divide-border">
										{#each membriInAttesa as membro (membro.userId)}
											{@const isSelf = membro.userId === session.user?.user_id}
											<li class="flex flex-col gap-1.5 py-2">
												<div class="flex items-center gap-2">
													<div
														class="bg-muted flex size-6 shrink-0 items-center justify-center rounded-full text-xs font-medium"
													>
														{isSelf ? 'Tu' : memberInitials(membro)}
													</div>
													<span class="text-sm">{isSelf ? 'Tu' : memberLabel(membro)}</span>
													<Badge variant={roleBadgeVariant(membro.role)}>{roleLabel(membro.role)}</Badge>
													<Badge variant="outline">In attesa di accesso</Badge>
												</div>
												{#if canManage}
													<div class="flex flex-wrap items-center gap-2 pl-8">
														<SegmentedControl
															options={roleOptions}
															value={membro.role}
															disabled={ruoloInCorsoId === membro.userId || isSelf}
															ariaLabel={`Ruolo di ${isSelf ? 'te stesso' : memberLabel(membro)}`}
															onchange={(v) => cambiaRuolo(membro.userId, v)}
														/>
														{#if !isSelf}
															<Button
																size="sm"
																variant="outline"
																disabled={abilitazioneInCorsoId === membro.userId}
																onclick={() => abilitaMembro(membro.userId)}
															>
																{#if abilitazioneInCorsoId === membro.userId}
																	<LoaderCircleIcon class="animate-spin" />
																{/if}
																Abilita questo membro
															</Button>
														{/if}
													</div>
													{#if isSelf}
														<p class="text-muted-foreground pl-8 text-xs">
															Non puoi cambiare il tuo stesso ruolo: chiedi a un altro amministratore.
														</p>
													{/if}
													{#if ruoloErrore[membro.userId]}
														<p class="text-destructive pl-8 text-xs">{ruoloErrore[membro.userId]}</p>
													{/if}
													{#if abilitazioneErrore[membro.userId]}
														<p class="text-destructive pl-8 text-xs">{abilitazioneErrore[membro.userId]}</p>
													{/if}
												{/if}
											</li>
										{/each}
									</ul>
								{/if}
							</div>
						</Ticks>

						<Ticks class="flex flex-col gap-4">
							<div class="flex flex-col gap-1.5">
								<h2 class="text-title">Elementi da aggiornare</h2>
								<!-- L'avanzamento come MISURA, in cifre tabulari: il numero cambia a ogni
								     elemento migrato e, incolonnato, non fa ballare la riga sotto. -->
								{#if elementiPendentiTotaleIniziale > 0}
									<p class="text-muted-foreground flex items-baseline gap-2 text-sm">
										<Measure
											value={`${elementiMigrati}/${elementiPendentiTotaleIniziale}`}
											unit="aggiornati"
										/>
									</p>
								{:else}
									<p class="text-muted-foreground text-sm">
										Nessun elemento da aggiornare al momento.
									</p>
								{/if}
							</div>
							{#if elementiPendenti.length > 0}
								<div class="flex flex-col gap-3">
									<Button
										size="sm"
										disabled={migrazioneTuttoInCorso || keyVersion !== elementiPendentiVersioneNuova}
										onclick={migraTutti}
									>
										{#if migrazioneTuttoInCorso}
											<LoaderCircleIcon class="animate-spin" />
										{/if}
										Aggiorna tutti gli elementi
									</Button>
									<ul class="flex flex-col divide-y divide-border">
										{#each elementiPendenti as item (item.id)}
											<li class="flex items-center justify-between gap-2 py-2">
												<span class="text-muted-foreground text-xs">
													Elemento creato il {new Date(item.createdAt).toLocaleString('it-IT')}
												</span>
												<div class="flex flex-col items-end gap-1">
													<Button
														size="sm"
														variant="outline"
														disabled={migrazioneInCorsoId === item.id}
														onclick={() => migraElemento(item)}
													>
														{#if migrazioneInCorsoId === item.id}
															<LoaderCircleIcon class="animate-spin" />
														{/if}
														Aggiorna ora
													</Button>
													{#if migrazioneErrore[item.id]}
														<p class="text-destructive text-xs">{migrazioneErrore[item.id]}</p>
													{/if}
												</div>
											</li>
										{/each}
									</ul>
								</div>
							{/if}
						</Ticks>
					{/if}
				</div>
			</Tabs.Content>
		</Tabs.Root>
	{/if}
</div>

<ShareDialog bind:open={shareOpen} items={shareItems} onClose={closeShare} />

<CsvImportDialog
	bind:open={importOpen}
	folderOptions={[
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
