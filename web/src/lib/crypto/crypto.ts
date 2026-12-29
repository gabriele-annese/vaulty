// Modulo crypto di Vaulty — implementa docs/FORMAT.md (v1).
// Regola: questo file non deve importare nulla oltre alla Web Crypto API.

/**
 * Una singola cosa condivisa. `credential` e `bundle` sono arrivate con la condivisione
 * diretta dal vault (D41): l'involucro `v1.` NON cambia — cambia solo il JSON applicativo
 * dentro, esattamente come già successo a `vi1.` in VAULT_FORMAT.md quando è nato il tipo
 * credenziale (D37). Nessuna nuova versione di formato, nessun vecchio link rotto.
 */
export type BundleEntry =
	| { t: 'text'; d: string }
	| { t: 'file'; n: string; m: string; d: string }
	| { t: 'credential'; title: string; username: string; password: string; url: string; note: string };

/** `bundle` raccoglie più voci in un link solo; non può contenere altri bundle. */
export type Plain = BundleEntry | { t: 'bundle'; items: BundleEntry[] };

export const VERSION = 'v1';
const PREFIX = `${VERSION}.`;
const AAD = new TextEncoder().encode('vaulty/v1');
const KEY_BYTES = 32;
const NONCE_BYTES = 12;
const TAG_BYTES = 16;

export class UnsupportedVersionError extends Error {
	constructor() {
		super('versione non supportata');
		this.name = 'UnsupportedVersionError';
	}
}
export class InvalidPayloadError extends Error {
	constructor(msg = 'payload non valido') {
		super(msg);
		this.name = 'InvalidPayloadError';
	}
}
export class DecryptionError extends Error {
	constructor() {
		super('decifratura fallita: chiave errata o dati manomessi');
		this.name = 'DecryptionError';
	}
}

// ---------- base64url (RFC 4648 §5, senza padding) ----------

export function b64urlEncode(bytes: Uint8Array): string {
	let bin = '';
	for (const b of bytes) bin += String.fromCharCode(b);
	return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

export function b64urlDecode(s: string): Uint8Array {
	if (!/^[A-Za-z0-9_-]*$/.test(s) || s.length % 4 === 1) {
		throw new InvalidPayloadError('base64url non valido');
	}
	const b64 = s.replace(/-/g, '+').replace(/_/g, '/') + '='.repeat((4 - (s.length % 4)) % 4);
	const bin = atob(b64);
	const out = new Uint8Array(bin.length);
	for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
	return out;
}

// Copia in un Uint8Array con ArrayBuffer "normale", come richiesto dai tipi di Web Crypto.
const buf = (u: Uint8Array): Uint8Array<ArrayBuffer> => new Uint8Array(u);

// ---------- chiavi ----------

/** Genera una nuova chiave casuale da 32 byte. */
export function generateKey(): Uint8Array {
	return crypto.getRandomValues(new Uint8Array(KEY_BYTES));
}

/** Converte la chiave nel formato da mettere dopo il # del link. */
export function exportKey(key: Uint8Array): string {
	return b64urlEncode(key);
}

/** Legge la chiave dal fragment del link e ne verifica la lunghezza. */
export function importKey(fragment: string): Uint8Array {
	const key = b64urlDecode(fragment.replace(/^#/, ''));
	if (key.length !== KEY_BYTES) throw new InvalidPayloadError('chiave di lunghezza errata');
	return key;
}

async function aesKey(raw: Uint8Array, usage: KeyUsage): Promise<CryptoKey> {
	if (raw.length !== KEY_BYTES) throw new InvalidPayloadError('chiave di lunghezza errata');
	// non estraibile: una volta importata, la chiave non può essere riletta da altro codice
	return crypto.subtle.importKey('raw', buf(raw), { name: 'AES-GCM' }, false, [usage]);
}

// ---------- serializzazione del plaintext ----------

// L'ordine dei campi è fisso, così TypeScript e Go producono gli stessi byte.
//
// `credential` porta sempre tutti e cinque i campi, anche vuoti: a differenza di
// VaultItemContent (dove `note` è opzionale per restare bit-compatibile con le credenziali
// salvate prima che esistesse) qui non c'è nessuno storico da rispettare — un link vive al
// massimo sette giorni — e un ordine di campi senza rami condizionali è più facile da
// riprodurre per un'altra implementazione.
function plainObject(p: Plain): unknown {
	switch (p.t) {
		case 'text':
			return { t: p.t, d: p.d };
		case 'file':
			return { t: p.t, n: p.n, m: p.m, d: p.d };
		case 'credential':
			return {
				t: p.t,
				title: p.title,
				username: p.username,
				password: p.password,
				url: p.url,
				note: p.note
			};
		case 'bundle':
			return { t: p.t, items: p.items.map(plainObject) };
	}
}

function serialize(p: Plain): Uint8Array<ArrayBuffer> {
	return new TextEncoder().encode(JSON.stringify(plainObject(p)));
}

/**
 * Valida una voce (mai un bundle: i bundle non si annidano). Come in vault-shared.ts,
 * "autenticato da AES-GCM" non significa "conforme allo schema": il tag garantisce che è
 * esattamente ciò che è stato cifrato, non che rispetti lo schema di questa versione.
 */
function parseEntry(o: unknown): BundleEntry | null {
	const v = o as Record<string, unknown>;
	if (!v) return null;
	if (v.t === 'text' && typeof v.d === 'string') return { t: 'text', d: v.d };
	if (
		v.t === 'file' &&
		typeof v.n === 'string' &&
		typeof v.m === 'string' &&
		typeof v.d === 'string'
	) {
		return { t: 'file', n: v.n, m: v.m, d: v.d };
	}
	if (
		v.t === 'credential' &&
		typeof v.title === 'string' &&
		typeof v.username === 'string' &&
		typeof v.password === 'string' &&
		typeof v.url === 'string' &&
		typeof v.note === 'string'
	) {
		return {
			t: 'credential',
			title: v.title,
			username: v.username,
			password: v.password,
			url: v.url,
			note: v.note
		};
	}
	return null;
}

function parse(bytes: Uint8Array): Plain {
	let o: unknown;
	try {
		o = JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(bytes));
	} catch {
		throw new InvalidPayloadError('contenuto non valido');
	}
	const v = o as Record<string, unknown>;
	if (v && v.t === 'bundle') {
		// Un bundle vuoto è un link che non mostra niente, e un bundle annidato non è
		// previsto dal formato: entrambi sono rifiutati invece di essere resi a vuoto.
		if (!Array.isArray(v.items) || v.items.length === 0) {
			throw new InvalidPayloadError('contenuto non valido');
		}
		const items: BundleEntry[] = [];
		for (const raw of v.items) {
			const entry = parseEntry(raw);
			if (entry === null) throw new InvalidPayloadError('contenuto non valido');
			items.push(entry);
		}
		return { t: 'bundle', items };
	}
	const single = parseEntry(o);
	if (single !== null) return single;
	throw new InvalidPayloadError('contenuto non valido');
}

// ---------- cifratura / decifratura ----------

/** Cifra un segreto. Il nonce è sempre casuale. */
export async function encrypt(plain: Plain, key: Uint8Array): Promise<string> {
	return encryptWithNonce(plain, key, crypto.getRandomValues(new Uint8Array(NONCE_BYTES)));
}

/**
 * SOLO PER I TEST: cifra con un nonce scelto da fuori.
 * Mai usarla nel codice dell'app: riusare un nonce rompe AES-GCM.
 */
export async function encryptWithNonce(
	plain: Plain,
	key: Uint8Array,
	nonce: Uint8Array
): Promise<string> {
	if (nonce.length !== NONCE_BYTES) throw new InvalidPayloadError('nonce di lunghezza errata');
	const k = await aesKey(key, 'encrypt');
	const ct = new Uint8Array(
		await crypto.subtle.encrypt(
			{ name: 'AES-GCM', iv: buf(nonce), additionalData: AAD, tagLength: TAG_BYTES * 8 },
			k,
			serialize(plain)
		)
	);
	const out = new Uint8Array(NONCE_BYTES + ct.length);
	out.set(nonce, 0);
	out.set(ct, NONCE_BYTES);
	return PREFIX + b64urlEncode(out);
}

/** Decifra un payload "v1.…". Lancia un errore tipizzato se qualcosa non va. */
export async function decrypt(payload: string, key: Uint8Array): Promise<Plain> {
	if (!payload.startsWith(PREFIX)) throw new UnsupportedVersionError();
	const raw = b64urlDecode(payload.slice(PREFIX.length));
	if (raw.length < NONCE_BYTES + TAG_BYTES) throw new InvalidPayloadError();

	const k = await aesKey(key, 'decrypt');
	let pt: ArrayBuffer;
	try {
		pt = await crypto.subtle.decrypt(
			{
				name: 'AES-GCM',
				iv: buf(raw.subarray(0, NONCE_BYTES)),
				additionalData: AAD,
				tagLength: TAG_BYTES * 8
			},
			k,
			buf(raw.subarray(NONCE_BYTES))
		);
	} catch {
		throw new DecryptionError();
	}
	return parse(new Uint8Array(pt));
}