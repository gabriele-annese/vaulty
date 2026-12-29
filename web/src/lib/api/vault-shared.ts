// CRUD degli elementi del vault (personale E aziendale: la logica è identica, cambia solo
// la base URL — vedi internal/vault/items.go, che infatti condivide lo stesso nucleo per
// entrambi lato server) più la serializzazione del contenuto applicativo di un elemento
// (D17, .plan/DECISIONS.md: {t:'text',title,d} o {t:'file',title,n,m,d}).
//
// CONTRATTO con il Task D (vault aziendale, routes/vault/aziendale/): questo file è
// pensato per essere condiviso tramite il parametro `base` ('/api/vault/personal' o
// '/api/vault/company') — non duplicare questa logica nel modulo del vault aziendale.
//
// Il modulo crypto (#lib/crypto/vault.ts) cifra/decifra byte grezzi (Uint8Array): non sa
// nulla della forma del contenuto applicativo. Qui si fissa quella forma (encode/decode) e
// si fa da ponte verso il backend, che vede solo ciphertext opachi (vi1.…) e metadati.
import { InvalidPayloadError } from '#lib/crypto/crypto.ts';
import { session } from '#lib/state/session.svelte.ts';

/** Un elemento del vault come lo vede l'app: campi in camelCase, ciphertext ancora opaco (vi1.…). */
export interface VaultItem {
	id: string;
	vaultId: string;
	keyVersion: number;
	ciphertext: string;
	createdBy: string;
	createdAt: string;
	updatedAt: string;
}

/**
 * Un nodo dell'albero di cartelle di UN vault (personale o aziendale hanno ciascuno il
 * proprio, non condiviso). `parentId: null` = cartella di primo livello (figlia della
 * radice virtuale, che non è un FolderNode a sé). Vive dentro l'elemento "registro"
 * nascosto (vedi VaultItemContent.t === 'folders' sotto) — mai sul server come concetto
 * proprio: per lui è un elemento come un altro, solo ciphertext opaco.
 */
export interface FolderNode {
	id: string;
	name: string;
	parentId: string | null;
}

/**
 * Contenuto applicativo in chiaro di un elemento, prima della cifratura/dopo la decifratura.
 * `folderId`/`tags` (D17 esteso): opzionali, assenti su ogni elemento salvato prima di questa
 * aggiunta — decodeItemContent deve continuare a decodificarli con questi campi `undefined`,
 * mai rompersi su un elemento vecchio. `t: 'folders'` è il registro cartelle del vault: un
 * elemento come un altro per il server, ma nascosto dall'elenco normale lato client (vedi
 * routes/vault/{personale,aziendale}). `t: 'credential'` (D37, .plan/DECISIONS.md): una
 * voce stile "password manager" — nome utente/password/URL di un sito, tutti e tre
 * opzionali a parte il titolo (si può salvare anche solo una password senza nome utente, o
 * solo un URL) — cifrata esattamente come ogni altro elemento, nessuna cifratura doppia
 * sulla password: l'intero oggetto JSON finisce dentro lo stesso involucro `vi1.`, ora con
 * una `note` opzionale accanto (D40, vedi il commento sul campo).
 */
export type VaultItemContent =
	| { t: 'text'; title: string; d: string; folderId?: string; tags?: string[] }
	| { t: 'file'; title: string; n: string; m: string; d: string; folderId?: string; tags?: string[] }
	| {
			t: 'credential';
			title: string;
			username: string;
			password: string;
			url: string;
			/**
			 * Nota libera, opzionale (D40). Aggiunta con l'import/export CSV: ogni browser e
			 * ogni gestore di password esporta una colonna note, che senza questo campo si
			 * sarebbe persa in silenzio durante un import. Stesso identico pattern di
			 * folderId/tags: assente da ogni credenziale salvata prima, inclusa nel JSON solo
			 * se non vuota — quindi una credenziale senza nota produce gli stessi byte di
			 * prima, bit per bit.
			 */
			note?: string;
			folderId?: string;
			tags?: string[];
	  }
	| { t: 'folders'; tree: FolderNode[] };

// Messaggio generico mostrato all'utente in caso di errore (stesso principio di
// #lib/api/secrets.go): i dettagli tecnici finiscono solo in console.
const GENERIC_ERROR = 'Non è stato possibile completare la richiesta. Riprova più tardi.';

/**
 * Serializza il contenuto applicativo di un elemento in JSON UTF-8 compatto (senza spazi,
 * campi in ordine fisso), esattamente come richiesto da VAULT_FORMAT.md per il plaintext
 * cifrato da encryptItem. Il risultato è il `plaintext` da passare a encryptItem, non un
 * blob — la cifratura resta compito del chiamante, che conosce l'ItemContext (vaultId,
 * itemId, keyVersion) necessario per l'AAD.
 */
export function encodeItemContent(content: VaultItemContent): Uint8Array {
	if (content.t === 'folders') {
		// Ordine stabile (per id): due salvataggi dello stesso albero non modificato
		// producono lo stesso JSON, quindi lo stesso ciphertext a meno del nonce — niente
		// di sensibile, solo evita diff di debug fuorvianti se mai si ispeziona la size.
		const tree = [...content.tree].sort((a, b) => a.id.localeCompare(b.id));
		return new TextEncoder().encode(JSON.stringify({ t: 'folders', tree }));
	}
	// folderId/tags: inclusi SOLO se effettivamente presenti e non vuoti — mai
	// `tags:[]`/`folderId:""` scritti nel ciphertext, per restare bit-compatibili con un
	// elemento che non li ha mai avuti (stesso JSON, stessa dimensione) quando l'utente
	// non li usa.
	const extra: { folderId?: string; tags?: string[] } = {};
	if (content.folderId) extra.folderId = content.folderId;
	if (content.tags && content.tags.length > 0) extra.tags = content.tags;

	// `note` segue la stessa regola di folderId/tags (inclusa solo se non vuota) ma va PRIMA
	// di extra nell'ordine dei campi, subito dopo `url`: l'ordine è fisso per contratto
	// (VAULT_FORMAT.md), e metterla in coda a folderId/tags cambierebbe i byte di una
	// credenziale che ha sia nota sia cartella rispetto a come li scriverebbe un altro client.
	const credentialNote = content.t === 'credential' && content.note ? { note: content.note } : {};

	const obj =
		content.t === 'text'
			? { t: content.t, title: content.title, d: content.d, ...extra }
			: content.t === 'file'
				? { t: content.t, title: content.title, n: content.n, m: content.m, d: content.d, ...extra }
				: {
						t: content.t,
						title: content.title,
						username: content.username,
						password: content.password,
						url: content.url,
						...credentialNote,
						...extra
					};
	return new TextEncoder().encode(JSON.stringify(obj));
}

/**
 * Deserializza il contenuto applicativo di un elemento dai byte ottenuti da decryptItem.
 * Valida solo la forma minima (campo "t" tra 'text'/'file' e i campi corrispondenti
 * presenti come stringhe): il contenuto non è mai attendibile solo perché AES-GCM lo ha
 * autenticato, l'autenticazione garantisce che è esattamente ciò che è stato cifrato, non
 * che rispetti lo schema applicativo corrente (es. un vecchio formato, un bug di un client
 * diverso).
 */
// isStringArray/optionalFolderTags: helper di validazione condivisi tra i due rami
// text/file sotto — folderId/tags sono opzionali (assenti su ogni elemento salvato prima
// di questa aggiunta), ma se PRESENTI devono avere il tipo giusto: un campo mal tipizzato
// viene rifiutato con un errore, mai scartato in silenzio (stesso rigore del resto di
// questa funzione — "autenticato da AES-GCM" non significa "conforme allo schema").
function isStringArray(v: unknown): v is string[] {
	return Array.isArray(v) && v.every((x) => typeof x === 'string');
}

function optionalFolderAndTags(
	v: Record<string, unknown>
): { folderId?: string; tags?: string[] } | null {
	const out: { folderId?: string; tags?: string[] } = {};
	if ('folderId' in v) {
		if (typeof v.folderId !== 'string') return null;
		out.folderId = v.folderId;
	}
	if ('tags' in v) {
		if (!isStringArray(v.tags)) return null;
		out.tags = v.tags;
	}
	return out;
}

function isFolderNodeArray(v: unknown): v is FolderNode[] {
	return (
		Array.isArray(v) &&
		v.every(
			(n) =>
				n &&
				typeof n === 'object' &&
				typeof (n as Record<string, unknown>).id === 'string' &&
				typeof (n as Record<string, unknown>).name === 'string' &&
				((n as Record<string, unknown>).parentId === null ||
					typeof (n as Record<string, unknown>).parentId === 'string')
		)
	);
}

export function decodeItemContent(bytes: Uint8Array): VaultItemContent {
	let parsed: unknown;
	try {
		parsed = JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(bytes));
	} catch {
		throw new InvalidPayloadError('contenuto elemento non valido');
	}
	const v = parsed as Record<string, unknown>;
	if (v && v.t === 'folders' && isFolderNodeArray(v.tree)) {
		return { t: 'folders', tree: v.tree };
	}
	if (v && v.t === 'text' && typeof v.title === 'string' && typeof v.d === 'string') {
		const extra = optionalFolderAndTags(v);
		if (extra === null) throw new InvalidPayloadError('contenuto elemento non valido');
		return { t: 'text', title: v.title, d: v.d, ...extra };
	}
	if (
		v &&
		v.t === 'file' &&
		typeof v.title === 'string' &&
		typeof v.n === 'string' &&
		typeof v.m === 'string' &&
		typeof v.d === 'string'
	) {
		const extra = optionalFolderAndTags(v);
		if (extra === null) throw new InvalidPayloadError('contenuto elemento non valido');
		return { t: 'file', title: v.title, n: v.n, m: v.m, d: v.d, ...extra };
	}
	if (
		v &&
		v.t === 'credential' &&
		typeof v.title === 'string' &&
		typeof v.username === 'string' &&
		typeof v.password === 'string' &&
		typeof v.url === 'string'
	) {
		const extra = optionalFolderAndTags(v);
		if (extra === null) throw new InvalidPayloadError('contenuto elemento non valido');
		// Stesso rigore degli altri campi opzionali: assente va bene, presente ma di tipo
		// sbagliato è un errore, mai uno scarto silenzioso.
		if ('note' in v && typeof v.note !== 'string') {
			throw new InvalidPayloadError('contenuto elemento non valido');
		}
		const note = typeof v.note === 'string' && v.note !== '' ? { note: v.note } : {};
		return {
			t: 'credential',
			title: v.title,
			username: v.username,
			password: v.password,
			url: v.url,
			...note,
			...extra
		};
	}
	throw new InvalidPayloadError('contenuto elemento non valido');
}

// Forma esatta della risposta del backend (snake_case) per un elemento — vedi itemView in
// internal/vault/items.go. Resta interna: il resto dell'app usa solo VaultItem (camelCase).
interface ItemViewRaw {
	id: string;
	vault_id: string;
	key_version: number;
	ciphertext: string;
	created_by: string;
	created_at: string;
	updated_at: string;
}

function toVaultItem(raw: ItemViewRaw): VaultItem {
	return {
		id: raw.id,
		vaultId: raw.vault_id,
		keyVersion: raw.key_version,
		ciphertext: raw.ciphertext,
		createdBy: raw.created_by,
		createdAt: raw.created_at,
		updatedAt: raw.updated_at
	};
}

// .text() può lanciare se il corpo è già stato consumato o la connessione si interrompe a
// metà: qui serve solo per un log diagnostico, non deve far esplodere anche il percorso di
// errore (stesso motivo e stessa soluzione di #lib/api/secrets.ts).
async function safeText(res: Response): Promise<string> {
	try {
		return await res.text();
	} catch {
		return '';
	}
}

function mutationHeaders(): Record<string, string> {
	return {
		'Content-Type': 'application/json',
		// Preso dalla sessione corrente (D10): vedi #lib/api/secrets.ts per lo stesso schema.
		'X-Vaulty-CSRF': session.user?.csrf_token ?? ''
	};
}

/** Elenca gli elementi di un vault (personale o aziendale). Nessuna decifratura qui. */
export async function listItems(base: '/api/vault/personal' | '/api/vault/company'): Promise<VaultItem[]> {
	let res: Response;
	try {
		res = await fetch(`${base}/items`, { credentials: 'same-origin' });
	} catch (err) {
		console.error('listItems: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}
	if (!res.ok) {
		console.error('listItems: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}
	const body = (await res.json()) as { items: ItemViewRaw[] };
	return body.items.map(toVaultItem);
}

/** Legge un singolo elemento. Ritorna `null` SOLO su 404 (elemento mai esistito o non tuo). */
export async function getItem(base: string, id: string): Promise<VaultItem | null> {
	let res: Response;
	try {
		res = await fetch(`${base}/items/${encodeURIComponent(id)}`, { credentials: 'same-origin' });
	} catch (err) {
		console.error('getItem: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}
	if (res.status === 404) return null;
	if (!res.ok) {
		console.error('getItem: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}
	return toVaultItem((await res.json()) as ItemViewRaw);
}

/**
 * Crea un elemento. Il chiamante deve avere già cifrato `ciphertext` (vi1.…): vedi la nota
 * sul problema dell'id placeholder nel commento di routes/vault/personale/+page.svelte —
 * l'id reale dell'elemento (necessario per l'AAD) esiste solo DOPO questa chiamata.
 */
export async function createItem(base: string, keyVersion: number, ciphertext: string): Promise<VaultItem> {
	let res: Response;
	try {
		res = await fetch(`${base}/items`, {
			method: 'POST',
			credentials: 'same-origin',
			headers: mutationHeaders(),
			body: JSON.stringify({ ciphertext, key_version: keyVersion })
		});
	} catch (err) {
		console.error('createItem: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}
	if (!res.ok) {
		console.error('createItem: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}
	return toVaultItem((await res.json()) as ItemViewRaw);
}

/** Sostituisce il ciphertext (e la versione di chiave) di un elemento esistente. */
export async function updateItem(
	base: string,
	id: string,
	keyVersion: number,
	ciphertext: string
): Promise<void> {
	let res: Response;
	try {
		res = await fetch(`${base}/items/${encodeURIComponent(id)}`, {
			method: 'PATCH',
			credentials: 'same-origin',
			headers: mutationHeaders(),
			body: JSON.stringify({ ciphertext, key_version: keyVersion })
		});
	} catch (err) {
		console.error('updateItem: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}
	if (!res.ok) {
		console.error('updateItem: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}
}

/** Elimina un elemento. */
export async function deleteItem(base: string, id: string): Promise<void> {
	let res: Response;
	try {
		res = await fetch(`${base}/items/${encodeURIComponent(id)}`, {
			method: 'DELETE',
			credentials: 'same-origin',
			headers: { 'X-Vaulty-CSRF': session.user?.csrf_token ?? '' }
		});
	} catch (err) {
		console.error('deleteItem: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}
	if (!res.ok) {
		console.error('deleteItem: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}
}

/**
 * Crea un elemento quando l'id reale è conosciuto solo DOPO la POST — estrazione della
 * danza "cifra con un id placeholder, poi ricifra con quello vero se differisce" scritta
 * per la prima volta in routes/vault/personale/+page.svelte::submitForm (vedi quel
 * commento per la spiegazione completa del problema: l'AAD di un elemento lega il
 * ciphertext al suo item_id esatto, ma il server lo assegna solo alla creazione).
 * Generalizzata qui perché ora serve in tre punti: creazione di un elemento normale nel
 * vault personale, nel vault aziendale, e del registro cartelle nascosto.
 *
 * `encryptFor` chiude, lato chiamante, su vaultKey/vaultId/keyVersion/plaintext — questo
 * file resta senza alcuna dipendenza da #lib/crypto (confine già esistente, documentato
 * in testa al file: qui si fissa solo forma e trasporto, mai la cifratura).
 */
export async function createItemWithRealId(
	base: '/api/vault/personal' | '/api/vault/company',
	keyVersion: number,
	encryptFor: (itemId: string) => Promise<string>
): Promise<VaultItem> {
	const placeholderId = crypto.randomUUID();
	const placeholderCiphertext = await encryptFor(placeholderId);
	const created = await createItem(base, keyVersion, placeholderCiphertext);
	if (created.id === placeholderId) return created;

	const realCiphertext = await encryptFor(created.id);
	await updateItem(base, created.id, keyVersion, realCiphertext);
	return { ...created, ciphertext: realCiphertext };
}
