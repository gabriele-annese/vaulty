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

/** Contenuto applicativo in chiaro di un elemento, prima della cifratura/dopo la decifratura. */
export type VaultItemContent =
	| { t: 'text'; title: string; d: string }
	| { t: 'file'; title: string; n: string; m: string; d: string };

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
	const obj =
		content.t === 'text'
			? { t: content.t, title: content.title, d: content.d }
			: { t: content.t, title: content.title, n: content.n, m: content.m, d: content.d };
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
export function decodeItemContent(bytes: Uint8Array): VaultItemContent {
	let parsed: unknown;
	try {
		parsed = JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(bytes));
	} catch {
		throw new InvalidPayloadError('contenuto elemento non valido');
	}
	const v = parsed as Record<string, unknown>;
	if (v && v.t === 'text' && typeof v.title === 'string' && typeof v.d === 'string') {
		return { t: 'text', title: v.title, d: v.d };
	}
	if (
		v &&
		v.t === 'file' &&
		typeof v.title === 'string' &&
		typeof v.n === 'string' &&
		typeof v.m === 'string' &&
		typeof v.d === 'string'
	) {
		return { t: 'file', title: v.title, n: v.n, m: v.m, d: v.d };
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
