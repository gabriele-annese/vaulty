<script lang="ts">
	// Vista del vault personale: elenco, apertura (decifratura on-demand), creazione,
	// modifica ed eliminazione degli elementi. A questo punto +layout.svelte garantisce
	// che vaultKeys.isUnlocked sia vero e che vaultKeys.personalVaultKey sia la chiave
	// simmetrica già decifrata di QUESTO vault — se fosse null (anomalia, vedi commento nel
	// gate) lo segnaliamo invece di tentare operazioni che falliranno comunque.
	import { onMount } from 'svelte';
	import { decryptItem, encryptItem, type ItemContext } from '#lib/crypto/vault.ts';
	import { b64urlDecode } from '#lib/crypto/crypto.ts';
	import { vaultKeys } from '#lib/state/vault-keys.svelte.ts';
	import { getPersonalVaultStatus } from '#lib/api/vault-personal.ts';
	import {
		createItem,
		deleteItem,
		encodeItemContent,
		decodeItemContent,
		listItems,
		updateItem,
		type VaultItem,
		type VaultItemContent
	} from '#lib/api/vault-shared.ts';
	import * as Card from '#lib/components/ui/card/index.ts';
	import { Button } from '#lib/components/ui/button/index.ts';
	import { Alert, AlertDescription } from '#lib/components/ui/alert/index.ts';
	import * as Dialog from '#lib/components/ui/dialog/index.ts';
	import ItemForm from '#lib/components/vault/item-form.svelte';
	import ConfirmDialog from '#lib/components/vault/confirm-dialog.svelte';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import PencilIcon from '@lucide/svelte/icons/pencil';
	import TrashIcon from '@lucide/svelte/icons/trash';
	import FileTextIcon from '@lucide/svelte/icons/file-text';
	import FileIcon from '@lucide/svelte/icons/file';
	import LoaderCircleIcon from '@lucide/svelte/icons/loader-circle';

	const BASE = '/api/vault/personal';

	// Una riga della lista: SOLO titolo e tipo in chiaro (estratti decifrando l'elemento una
	// volta, in fase di caricamento — vedi loadList), mai il resto del contenuto ('d', il
	// payload vero e proprio): quello si decifra di nuovo, da capo, solo quando l'utente
	// apre o modifica questo specifico elemento. "titolo in chiaro nella lista" è un
	// compromesso esplicito: VAULT_FORMAT.md non separa un campo "titolo" non cifrato
	// dal resto (è tutto dentro lo stesso vi1.…), quindi mostrarlo richiede comunque una
	// decifratura — ma non manteniamo mai il contenuto di PIÙ elementi in chiaro
	// contemporaneamente: il ciclo in loadList è sequenziale (un await per elemento, non
	// Promise.all), non parallelo.
	interface ListEntry {
		item: VaultItem;
		title: string;
		type: 'text' | 'file';
		/** true se la decifratura per questa riga è fallita (chiave/versione/AAD non combacia). */
		broken: boolean;
	}

	let vaultId = $state<string | null>(null);
	let keyVersion = $state<number | null>(null);
	let entries = $state<ListEntry[]>([]);
	let loading = $state(true);
	let loadError = $state<string | null>(null);

	let formOpen = $state(false);
	let formMode = $state<'create' | 'edit'>('create');
	let formInitial = $state<VaultItemContent | undefined>(undefined);
	let formBusy = $state(false);
	let formError = $state<string | null>(null);
	let editingItem = $state<VaultItem | null>(null);

	let viewOpen = $state(false);
	let viewTitle = $state('');
	let viewContent = $state<VaultItemContent | null>(null);
	let viewFileUrl = $state<string | null>(null);
	let viewError = $state<string | null>(null);

	let deleteOpen = $state(false);
	let deleteTarget = $state<VaultItem | null>(null);
	let deleteBusy = $state(false);
	let deleteError = $state<string | null>(null);

	onMount(load);

	function itemContext(item: Pick<VaultItem, 'vaultId' | 'id' | 'keyVersion'>): ItemContext {
		return { vaultId: item.vaultId, itemId: item.id, keyVersion: item.keyVersion };
	}

	async function decryptFull(item: VaultItem): Promise<VaultItemContent> {
		const pt = await decryptItem(item.ciphertext, vaultKeys.personalVaultKey!, itemContext(item));
		return decodeItemContent(pt);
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
			// Sequenziale di proposito (vedi commento su ListEntry sopra): un elemento alla
			// volta, mai in parallelo.
			for (const item of items) {
				try {
					const content = await decryptFull(item);
					out.push({ item, title: content.title, type: content.t, broken: false });
				} catch (err) {
					console.error('vault personale: decifratura elemento fallita per la lista', item.id, err);
					out.push({ item, title: '(elemento illeggibile)', type: 'text', broken: true });
				}
			}
			entries = out;
		} catch (err) {
			console.error('vault personale: caricamento fallito', err);
			loadError = 'Non è stato possibile caricare gli elementi del vault. Riprova più tardi.';
		} finally {
			loading = false;
		}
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
			const content = await decryptFull(entry.item);
			formMode = 'edit';
			formInitial = content;
			editingItem = entry.item;
			formOpen = true;
		} catch (err) {
			console.error('vault personale: apertura in modifica fallita', entry.item.id, err);
			loadError = "Non è stato possibile leggere questo elemento per modificarlo.";
		}
	}

	async function openView(entry: ListEntry) {
		viewError = null;
		viewContent = null;
		if (viewFileUrl) {
			URL.revokeObjectURL(viewFileUrl);
			viewFileUrl = null;
		}
		viewOpen = true;
		viewTitle = entry.title;
		try {
			const content = await decryptFull(entry.item);
			viewContent = content;
			if (content.t === 'file') {
				const bytes = b64urlDecode(content.d);
				// new Uint8Array(bytes) invece di `bytes` diretto: stesso motivo di `buf()` in
				// #lib/crypto/crypto.ts — il tipo generico di Uint8Array che TypeScript inferisce
				// qui è ArrayBufferLike (compatibile anche con SharedArrayBuffer), ma Blob vuole
				// un ArrayBufferView<ArrayBuffer>; una copia con un ArrayBuffer "normale" soddisfa
				// il tipo senza cambiare il contenuto dei byte.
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

	async function submitForm(content: VaultItemContent) {
		if (vaultId === null || keyVersion === null) {
			formError = 'Il vault non è ancora pronto. Riprova più tardi.';
			return;
		}
		formBusy = true;
		formError = null;
		try {
			const bytes = encodeItemContent(content);

			if (editingItem === null) {
				// PROBLEMA: l'AAD di un elemento lega il ciphertext al suo item_id esatto
				// (VAULT_FORMAT.md), ma l'id lo assegna SOLO il server alla creazione —
				// internal/store/pg/items.go::Create non accetta un id scelto dal client
				// (usa gen_random_uuid() internamente), quindi non possiamo conoscerlo PRIMA
				// di cifrare. Soluzione: cifriamo con un id "placeholder" generato qui
				// (crypto.randomUUID()) solo per poter chiamare createItem — il server non
				// guarda dentro il ciphertext, per lui è un blob opaco, quindi accetta questo
				// primo giro senza problemi — poi, appena arriva l'id VERO nella risposta,
				// ricifriamo immediatamente con quello e correggiamo con una updateItem.
				// L'elemento non passa mai per uno stato "finale" con l'AAD sbagliato: il
				// giro con il placeholder esiste solo per il tempo di una chiamata di rete,
				// e viene sempre corretto prima che questa funzione ritorni.
				const placeholderId = crypto.randomUUID();
				const placeholderCiphertext = await encryptItem(bytes, vaultKeys.personalVaultKey!, {
					vaultId,
					itemId: placeholderId,
					keyVersion
				});
				const created = await createItem(BASE, keyVersion, placeholderCiphertext);
				if (created.id !== placeholderId) {
					const realCiphertext = await encryptItem(bytes, vaultKeys.personalVaultKey!, {
						vaultId,
						itemId: created.id,
						keyVersion
					});
					await updateItem(BASE, created.id, keyVersion, realCiphertext);
				}
			} else {
				// Modifica: stesso vaultId, stesso item.id esistente, keyVersion corrente —
				// qui l'id è già noto da subito, nessun placeholder necessario.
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
</script>

<div class="mx-auto flex max-w-2xl flex-col gap-4 p-4">
	<Card.Root>
		<Card.Header>
			<Card.Title>Vault personale</Card.Title>
			<Card.Description>
				I testi e i file che salvi qui sono cifrati in questo browser: solo tu puoi
				leggerli.
			</Card.Description>
			<Card.Action>
				<Button size="sm" onclick={openCreate}>
					<PlusIcon />
					Nuovo elemento
				</Button>
			</Card.Action>
		</Card.Header>
		<Card.Content>
			{#if loadError}
				<Alert variant="destructive"><AlertDescription>{loadError}</AlertDescription></Alert>
			{:else if loading}
				<div class="flex items-center justify-center gap-2 py-8 text-sm text-muted-foreground">
					<LoaderCircleIcon class="size-4 animate-spin" />
					Caricamento in corso…
				</div>
			{:else if entries.length === 0}
				<p class="text-muted-foreground py-8 text-center text-sm">
					Non hai ancora salvato nulla. Usa "Nuovo elemento" per iniziare.
				</p>
			{:else}
				<ul class="flex flex-col divide-y divide-border">
					{#each entries as entry (entry.item.id)}
						<li class="flex items-center gap-3 py-3">
							{#if entry.type === 'file'}
								<FileIcon class="text-muted-foreground size-4 shrink-0" />
							{:else}
								<FileTextIcon class="text-muted-foreground size-4 shrink-0" />
							{/if}
							<button
								type="button"
								class="min-w-0 flex-1 truncate text-left text-sm hover:underline disabled:no-underline disabled:cursor-default"
								disabled={entry.broken}
								onclick={() => openView(entry)}
							>
								{entry.title}
							</button>
							<div class="flex shrink-0 gap-1">
								<Button
									variant="ghost"
									size="icon-sm"
									disabled={entry.broken}
									onclick={() => openEdit(entry)}
								>
									<PencilIcon />
									<span class="sr-only">Modifica</span>
								</Button>
								<Button variant="ghost" size="icon-sm" onclick={() => askDelete(entry)}>
									<TrashIcon />
									<span class="sr-only">Elimina</span>
								</Button>
							</div>
						</li>
					{/each}
				</ul>
			{/if}
		</Card.Content>
	</Card.Root>
</div>

<ItemForm
	bind:open={formOpen}
	mode={formMode}
	initial={formInitial}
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
	onConfirm={confirmDelete}
	onCancel={() => (deleteOpen = false)}
/>

<Dialog.Root bind:open={viewOpen} onOpenChange={(o) => { if (!o) closeView(); }}>
	<Dialog.Content>
		<Dialog.Header>
			<Dialog.Title>{viewTitle}</Dialog.Title>
		</Dialog.Header>
		{#if viewError}
			<Alert variant="destructive"><AlertDescription>{viewError}</AlertDescription></Alert>
		{:else if viewContent === null}
			<div class="flex items-center justify-center gap-2 py-6 text-sm text-muted-foreground">
				<LoaderCircleIcon class="size-4 animate-spin" />
				Decifratura in corso…
			</div>
		{:else if viewContent.t === 'text'}
			<pre class="bg-muted max-h-96 overflow-auto rounded-md p-3 text-sm whitespace-pre-wrap">{viewContent.d}</pre>
		{:else if viewFileUrl}
			<p class="text-sm">
				<a href={viewFileUrl} download={viewContent.n} class="text-primary underline underline-offset-4">
					Scarica {viewContent.n}
				</a>
			</p>
		{/if}
		<Dialog.Footer>
			<Button variant="outline" onclick={closeView}>Chiudi</Button>
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
