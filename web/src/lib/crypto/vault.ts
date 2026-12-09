// Modulo crypto del vault di Sigillo — implementa docs/VAULT_FORMAT.md (pk1./vk1./vi1.).
//
// A differenza di crypto.ts (che non deve importare nulla oltre alla Web Crypto API, perché
// cifra link temporanei con una singola chiave simmetrica scambiata fuori banda), qui la
// cifratura della chiave privata richiede Argon2id: nessun browser lo offre nativamente via
// crypto.subtle, quindi importiamo hash-wasm. Il vincolo "zero dipendenze" di crypto.ts non
// si estende qui per questo motivo — non per trascuratezza, ma perché la primitiva in più è
// strettamente necessaria e non evitabile con la sola Web Crypto API.
//
// Riusiamo da crypto.ts la codifica base64url e gli errori tipizzati: il loro significato
// (versione di prefisso non riconosciuta / payload troppo corto o malformato / tag GCM non
// valido) è identico qui, cambia solo il formato dei blob a cui si applicano.

import {
	b64urlDecode,
	b64urlEncode,
	DecryptionError,
	InvalidPayloadError,
	UnsupportedVersionError
} from './crypto';
import { argon2id } from 'hash-wasm';

const PK1_PREFIX = 'pk1.';
const VK1_PREFIX = 'vk1.';
const VI1_PREFIX = 'vi1.';

const KEY_BYTES = 32; // chiavi X25519 (pubbliche e private) e chiave di vault AES-256
const NONCE_BYTES = 12;
const TAG_BYTES = 16;
const SALT_BYTES = 16; // salt Argon2id

const PK1_AAD = new TextEncoder().encode('sigillo/vault/privatekey/v1');
const VK1_AAD = new TextEncoder().encode('sigillo/vault/wrap/v1');
const VK1_HKDF_INFO = new TextEncoder().encode('sigillo/vault/wrap/v1');
const VI1_AAD_PREFIX = new TextEncoder().encode('sigillo/vault/item/v1');

// Valori "correnti": usati per OGNI nuova cifratura. Il blob pk1.… li porta con sé byte per
// byte (vedi decryptPrivateKey), così un domani si potranno alzare senza invalidare i blob
// già salvati — la cifratura però usa sempre e solo questi, mai valori passati dal chiamante:
// un parametro Argon2id scelto a runtime da codice applicativo è un modo troppo comodo per
// introdurre silenziosamente un indebolimento (es. per velocizzare i test in produzione).
const ARGON2_PARAM_VERSION = 0x01;
const ARGON2_MEMORY_KIB = 65536;
const ARGON2_ITERATIONS = 3;
const ARGON2_PARALLELISM = 1;

const PK1_HEADER_BYTES = 1 + 4 + 1 + 1; // versione + memoria + iterazioni + parallelismo
// pk1 cifra sempre esattamente una chiave privata X25519 (32 byte): a differenza di vi1, la
// lunghezza totale del blob è quindi FISSA, non solo minima — un blob di lunghezza diversa è
// per forza corrotto o non è un pk1 valido, e lo scartiamo prima ancora di toccare Argon2id.
const PK1_TOTAL_BYTES = PK1_HEADER_BYTES + SALT_BYTES + NONCE_BYTES + KEY_BYTES + TAG_BYTES; // 83
// Stesso ragionamento per vk1: si wrappa sempre esattamente una chiave di vault (32 byte).
const VK1_TOTAL_BYTES = KEY_BYTES + NONCE_BYTES + KEY_BYTES + TAG_BYTES; // 92
// vi1 invece cifra un elemento di dimensione variabile: qui si può solo porre un minimo.
const VI1_MIN_BYTES = NONCE_BYTES + TAG_BYTES;

// Copia in un Uint8Array con ArrayBuffer "normale", come richiesto dai tipi di Web Crypto
// (stesso motivo e stessa soluzione di crypto.ts: i subarray che produciamo qui condividono
// il buffer dell'array decodificato, e TypeScript vuole un ArrayBuffer dedicato).
const buf = (u: Uint8Array): Uint8Array<ArrayBuffer> => new Uint8Array(u);

function concat(...parts: Uint8Array[]): Uint8Array<ArrayBuffer> {
	const total = parts.reduce((n, p) => n + p.length, 0);
	const out = new Uint8Array(total);
	let o = 0;
	for (const p of parts) {
		out.set(p, o);
		o += p.length;
	}
	return out;
}

// ---------- X25519: raw <-> CryptoKey ----------
//
// AMBIGUITÀ RISOLTA — leggi prima di toccare queste due funzioni.
// La bozza di specifica WebCrypto per le curve "secure" (X25519/Ed25519) prevede i formati
// di importazione/esportazione "raw" e "raw-seed" anche per la chiave PRIVATA (32 byte nudi,
// esattamente come servirebbe qui). In pratica, al momento di scrivere questo file, l'unica
// implementazione su cui possiamo eseguire i test (Node, dentro vitest) supporta "raw" solo
// per la chiave PUBBLICA e rifiuta "raw-seed"/import "raw" della privata con usi deriveBits
// ("Unsupported key usage for X25519 key" / "Unable to export ... using raw-seed format";
// verificato empiricamente, non da changelog). Non possiamo verificare qui se i browser
// richiesti (Chrome 133+/Firefox 130+/Safari 17+, vedi VAULT_FORMAT.md) implementino già
// l'estensione per intero: non fidarsi e appoggiarsi SOLO ai formati che lo standard
// WebCrypto "base" garantisce per OKP/X25519 in qualunque implementazione conforme — "jwk" e
// "pkcs8" — è la scelta più sicura, non quella di comodo.
//   - In uscita: esportiamo "jwk" e leggiamo il campo "d" (per RFC 7518/8037 è esattamente lo
//     scalare privato a 32 byte, codificato in base64url senza padding: lo stesso identico
//     valore che "raw-seed" esporrebbe, solo con un nome di formato diverso).
//   - In entrata: "pkcs8" si aspetta un DER OneAsymmetricKey completo, ma per X25519 quella
//     struttura è fissa byte per byte a parte gli ultimi 32 byte (RFC 8410: nessun parametro
//     opzionale, lunghezza della chiave fissa) — premettiamo quindi un prefisso costante ai
//     32 byte raw. Non è un trucco fragile: è la struttura ASN.1 minima e totalmente
//     determinata dal tipo di chiave, verificata byte per byte contro l'output reale di
//     crypto.subtle.exportKey('pkcs8', …) prima di congelarla qui.
const X25519_PKCS8_PREFIX = Uint8Array.from([
	0x30, 0x2e, 0x02, 0x01, 0x00, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x6e, 0x04, 0x22, 0x04, 0x20
]);

async function importX25519PrivateRaw(raw: Uint8Array, extractable: boolean): Promise<CryptoKey> {
	if (raw.length !== KEY_BYTES) {
		throw new InvalidPayloadError('chiave privata X25519 di lunghezza errata');
	}
	const pkcs8 = concat(X25519_PKCS8_PREFIX, raw);
	return crypto.subtle.importKey('pkcs8', buf(pkcs8), { name: 'X25519' }, extractable, [
		'deriveBits'
	]);
}

async function exportX25519PrivateRaw(key: CryptoKey): Promise<Uint8Array> {
	const jwk = await crypto.subtle.exportKey('jwk', key);
	if (!jwk.d) throw new InvalidPayloadError('chiave X25519 priva del campo privato');
	return b64urlDecode(jwk.d);
}

async function exportX25519PublicFromPrivate(key: CryptoKey): Promise<Uint8Array> {
	// Il campo "x" del JWK di una chiave privata è la chiave pubblica corrispondente: ci
	// risparmia di dover costruire un secondo CryptoKey "public" solo per esportarne i byte
	// raw (che invece, per la chiave pubblica, crypto.subtle.exportKey('raw', …) sa già fare
	// in ogni implementazione — lì il formato "raw" non è ambiguo).
	const jwk = await crypto.subtle.exportKey('jwk', key);
	if (!jwk.x) throw new InvalidPayloadError('chiave X25519 priva del campo pubblico');
	return b64urlDecode(jwk.x);
}

async function importX25519PublicRaw(raw: Uint8Array): Promise<CryptoKey> {
	if (raw.length !== KEY_BYTES) {
		throw new InvalidPayloadError('chiave pubblica X25519 di lunghezza errata');
	}
	// Nessun uso diretto (serve solo come input di deriveBits insieme a una privata): niente
	// da elencare in keyUsages.
	return crypto.subtle.importKey('raw', buf(raw), { name: 'X25519' }, false, []);
}

// ---------- identità utente ----------

export interface IdentityKeyPair {
	/** 32 byte, non segreti: vanno salvati/condivisi in chiaro (altri la usano per i wrap). */
	publicKey: Uint8Array;
	/** 32 byte, segreti: da cifrare immediatamente con encryptPrivateKey e poi scartare dalla memoria. */
	privateKey: Uint8Array;
}

/** Genera una nuova coppia di chiavi X25519 per l'identità dell'utente. */
export async function generateIdentityKeyPair(): Promise<IdentityKeyPair> {
	// estraibile=true: a differenza delle chiavi AES "di passaggio" di crypto.ts, questa deve
	// poter uscire da crypto.subtle per essere cifrata con la passphrase (pk1.…) — se fosse
	// non estraibile non potremmo mai salvarla in nessuna forma, nemmeno cifrata.
	const kp = await crypto.subtle.generateKey({ name: 'X25519' }, true, ['deriveBits']);
	const privateKey = await exportX25519PrivateRaw(kp.privateKey);
	const publicKey = await exportX25519PublicFromPrivate(kp.privateKey);
	return { publicKey, privateKey };
}

// ---------- pk1.…: chiave privata cifrata con passphrase ----------

interface Argon2Params {
	memorySize: number;
	iterations: number;
	parallelism: number;
}

/**
 * Esegue Argon2id isolata in questa funzione (non inline in encrypt/decryptPrivateKey) così
 * che, in una fase successiva, si possa spostarla dentro un Web Worker reale senza cambiare
 * l'API pubblica: è un'operazione volutamente lenta (le tabelle qui sopra la vogliono così),
 * e bloccare il thread della UI per 1-2 secondi è un problema di prodotto, non di sicurezza
 * — rimandarlo alla Fase 3 è una scelta esplicita, non una svista: la funzione è già async
 * fin da ora esattamente per rendere il cambio trasparente ai chiamanti.
 */
async function deriveArgon2Key(
	passphrase: string,
	salt: Uint8Array,
	params: Argon2Params
): Promise<Uint8Array> {
	return argon2id({
		password: new TextEncoder().encode(passphrase),
		salt: buf(salt),
		parallelism: params.parallelism,
		iterations: params.iterations,
		memorySize: params.memorySize,
		hashLength: KEY_BYTES,
		outputType: 'binary'
	});
}

async function encryptPrivateKeyInternal(
	privateKey: Uint8Array,
	passphrase: string,
	salt: Uint8Array,
	nonce: Uint8Array
): Promise<string> {
	if (privateKey.length !== KEY_BYTES) {
		throw new InvalidPayloadError('chiave privata di lunghezza errata');
	}
	if (salt.length !== SALT_BYTES) throw new InvalidPayloadError('salt di lunghezza errata');
	if (nonce.length !== NONCE_BYTES) throw new InvalidPayloadError('nonce di lunghezza errata');

	const derived = await deriveArgon2Key(passphrase, salt, {
		memorySize: ARGON2_MEMORY_KIB,
		iterations: ARGON2_ITERATIONS,
		parallelism: ARGON2_PARALLELISM
	});
	// non estraibile: una volta importata, la chiave AES non può essere riletta da altro codice
	const aesKey = await crypto.subtle.importKey('raw', buf(derived), { name: 'AES-GCM' }, false, [
		'encrypt'
	]);
	const ct = new Uint8Array(
		await crypto.subtle.encrypt(
			{ name: 'AES-GCM', iv: buf(nonce), additionalData: PK1_AAD, tagLength: TAG_BYTES * 8 },
			aesKey,
			buf(privateKey)
		)
	);

	const header = new Uint8Array(PK1_HEADER_BYTES);
	header[0] = ARGON2_PARAM_VERSION;
	new DataView(header.buffer).setUint32(1, ARGON2_MEMORY_KIB, false);
	header[5] = ARGON2_ITERATIONS;
	header[6] = ARGON2_PARALLELISM;

	return PK1_PREFIX + b64urlEncode(concat(header, salt, nonce, ct));
}

/** Cifra la chiave privata dell'utente con una chiave derivata dalla sua passphrase (salt e nonce casuali). */
export async function encryptPrivateKey(privateKey: Uint8Array, passphrase: string): Promise<string> {
	return encryptPrivateKeyInternal(
		privateKey,
		passphrase,
		crypto.getRandomValues(new Uint8Array(SALT_BYTES)),
		crypto.getRandomValues(new Uint8Array(NONCE_BYTES))
	);
}

/**
 * SOLO PER I TEST: come encryptPrivateKey, ma con salt e nonce scelti da fuori per riprodurre
 * un vettore di test. Mai usarla nel codice dell'app: un salt o un nonce riusati rompono le
 * garanzie di Argon2id/AES-GCM esattamente come un nonce riusato rompe AES-GCM in crypto.ts.
 */
export async function encryptPrivateKeyWithParams(
	privateKey: Uint8Array,
	passphrase: string,
	salt: Uint8Array,
	nonce: Uint8Array
): Promise<string> {
	return encryptPrivateKeyInternal(privateKey, passphrase, salt, nonce);
}

/**
 * Decifra la chiave privata con la passphrase fornita. I parametri Argon2id (memoria,
 * iterazioni, parallelismo, salt) vengono letti dal blob stesso, non dalla configurazione
 * corrente: è così che un futuro innalzamento dei parametri non rompe i blob già salvati.
 */
export async function decryptPrivateKey(blob: string, passphrase: string): Promise<Uint8Array> {
	if (!blob.startsWith(PK1_PREFIX)) throw new UnsupportedVersionError();
	const raw = b64urlDecode(blob.slice(PK1_PREFIX.length));
	if (raw.length !== PK1_TOTAL_BYTES) throw new InvalidPayloadError();

	const paramVersion = raw[0];
	// Solo 0x01 è definita oggi: riusiamo UnsupportedVersionError (stesso significato di "non
	// sappiamo interpretare questo formato", solo che qui il byte sta dentro il blob invece
	// che nel suo prefisso testuale) invece di introdurre un errore gemello.
	if (paramVersion !== ARGON2_PARAM_VERSION) throw new UnsupportedVersionError();

	const memorySize = new DataView(raw.buffer, raw.byteOffset + 1, 4).getUint32(0, false);
	const iterations = raw[5];
	const parallelism = raw[6];
	let o = PK1_HEADER_BYTES;
	const salt = raw.subarray(o, o + SALT_BYTES);
	o += SALT_BYTES;
	const nonce = raw.subarray(o, o + NONCE_BYTES);
	o += NONCE_BYTES;
	const ct = raw.subarray(o);

	const derived = await deriveArgon2Key(passphrase, salt, { memorySize, iterations, parallelism });
	const aesKey = await crypto.subtle.importKey('raw', buf(derived), { name: 'AES-GCM' }, false, [
		'decrypt'
	]);
	try {
		const pt = await crypto.subtle.decrypt(
			{ name: 'AES-GCM', iv: buf(nonce), additionalData: PK1_AAD, tagLength: TAG_BYTES * 8 },
			aesKey,
			buf(ct)
		);
		return new Uint8Array(pt);
	} catch {
		// Una passphrase sbagliata deriva una chiave AES diversa: il tag GCM non verifica, e
		// crypto.subtle.decrypt lancia. Non c'è modo (né bisogno) di distinguere "passphrase
		// sbagliata" da "blob manomesso": in entrambi i casi l'unica risposta onesta è "non si
		// può decifrare", mai un fallback silenzioso su byte spazzatura.
		throw new DecryptionError();
	}
}

// ---------- vk1.…: wrapping della chiave di vault ----------

async function deriveWrapKey(
	shared: ArrayBuffer,
	ephPub: Uint8Array,
	destPub: Uint8Array,
	usage: KeyUsage
): Promise<CryptoKey> {
	const hkdfKey = await crypto.subtle.importKey('raw', shared, 'HKDF', false, ['deriveKey']);
	return crypto.subtle.deriveKey(
		{
			name: 'HKDF',
			hash: 'SHA-256',
			// salt = eph_pub || dest_pub: lega la chiave derivata a QUESTA coppia di chiavi
			// pubbliche, non solo al segreto condiviso. Ridondante col fatto che eph_pub è
			// già fresca per ogni wrap (vedi VAULT_FORMAT.md), ma non costa nulla e protegge
			// anche da eventuali bug futuri nella generazione della coppia effimera.
			salt: buf(concat(ephPub, destPub)),
			info: buf(VK1_HKDF_INFO)
		},
		hkdfKey,
		{ name: 'AES-GCM', length: 256 },
		false,
		[usage]
	);
}

async function wrapVaultKeyInternal(
	vaultKey: Uint8Array,
	destPublicKey: Uint8Array,
	ephPriv: CryptoKey,
	ephPub: Uint8Array,
	nonce: Uint8Array
): Promise<string> {
	if (vaultKey.length !== KEY_BYTES) throw new InvalidPayloadError('chiave di vault di lunghezza errata');
	if (nonce.length !== NONCE_BYTES) throw new InvalidPayloadError('nonce di lunghezza errata');

	const destPub = await importX25519PublicRaw(destPublicKey);
	const shared = await crypto.subtle.deriveBits({ name: 'X25519', public: destPub }, ephPriv, 256);
	const aesKey = await deriveWrapKey(shared, ephPub, destPublicKey, 'encrypt');
	const ct = new Uint8Array(
		await crypto.subtle.encrypt(
			{ name: 'AES-GCM', iv: buf(nonce), additionalData: VK1_AAD, tagLength: TAG_BYTES * 8 },
			aesKey,
			buf(vaultKey)
		)
	);
	return VK1_PREFIX + b64urlEncode(concat(ephPub, nonce, ct));
}

/** Wrappa (cifra) una chiave di vault per un destinatario, con una coppia effimera fresca generata qui. */
export async function wrapVaultKey(vaultKey: Uint8Array, destPublicKey: Uint8Array): Promise<string> {
	// estraibile=true: dobbiamo poter leggere ephPub per metterlo in chiaro nel blob (vedi
	// commento sui formati X25519 raw più sopra — lo leggiamo via JWK, non via "raw" diretto).
	const ephKp = await crypto.subtle.generateKey({ name: 'X25519' }, true, ['deriveBits']);
	const ephPub = await exportX25519PublicFromPrivate(ephKp.privateKey);
	return wrapVaultKeyInternal(
		vaultKey,
		destPublicKey,
		ephKp.privateKey,
		ephPub,
		crypto.getRandomValues(new Uint8Array(NONCE_BYTES))
	);
}

/**
 * SOLO PER I TEST: come wrapVaultKey, ma con coppia effimera e nonce scelti da fuori per
 * riprodurre un vettore di test. Mai usarla nel codice dell'app: riusare una coppia effimera
 * tra due wrap distinti rompe la garanzia che ogni wrap sia indipendente dagli altri.
 */
export async function wrapVaultKeyWithEphemeral(
	vaultKey: Uint8Array,
	destPublicKey: Uint8Array,
	ephPrivateKey: Uint8Array,
	nonce: Uint8Array
): Promise<string> {
	const ephPriv = await importX25519PrivateRaw(ephPrivateKey, true);
	const ephPub = await exportX25519PublicFromPrivate(ephPriv);
	return wrapVaultKeyInternal(vaultKey, destPublicKey, ephPriv, ephPub, nonce);
}

/** Unwrappa (decifra) una chiave di vault usando la propria chiave privata X25519. */
export async function unwrapVaultKey(blob: string, destPrivateKey: Uint8Array): Promise<Uint8Array> {
	if (!blob.startsWith(VK1_PREFIX)) throw new UnsupportedVersionError();
	const raw = b64urlDecode(blob.slice(VK1_PREFIX.length));
	if (raw.length !== VK1_TOTAL_BYTES) throw new InvalidPayloadError();

	const ephPub = raw.subarray(0, KEY_BYTES);
	const nonce = raw.subarray(KEY_BYTES, KEY_BYTES + NONCE_BYTES);
	const ct = raw.subarray(KEY_BYTES + NONCE_BYTES);

	// estraibile=true SOLO per poter ricalcolare la nostra chiave pubblica (serve al salt
	// HKDF, vedi deriveWrapKey): non è un indebolimento, perché il chiamante possiede già i
	// byte raw di questa chiave privata — stiamo solo rileggendo un dato che già ha in mano,
	// non esponendo nulla che crypto.subtle teneva segreto.
	const destPriv = await importX25519PrivateRaw(destPrivateKey, true);
	const destPub = await exportX25519PublicFromPrivate(destPriv);
	const ephPubKey = await importX25519PublicRaw(ephPub);
	const shared = await crypto.subtle.deriveBits({ name: 'X25519', public: ephPubKey }, destPriv, 256);
	const aesKey = await deriveWrapKey(shared, ephPub, destPub, 'decrypt');

	try {
		const pt = await crypto.subtle.decrypt(
			{ name: 'AES-GCM', iv: buf(nonce), additionalData: VK1_AAD, tagLength: TAG_BYTES * 8 },
			aesKey,
			buf(ct)
		);
		return new Uint8Array(pt);
	} catch {
		throw new DecryptionError();
	}
}

// ---------- vi1.…: elementi del vault ----------

/**
 * Il contesto che lega un ciphertext al suo posto esatto nel vault. VAULT_FORMAT.md lo
 * motiva così: più elementi condividono la stessa chiave simmetrica di vault, quindi un AAD
 * fisso (come quello di crypto.ts, dove la chiave È il segreto univoco per blob) non basta —
 * senza questo binding, chi scrive sul database (un restore sbagliato, un admin malevolo)
 * potrebbe scambiare il ciphertext di due elementi e il client lo decifrerebbe "con successo"
 * nel posto sbagliato, perché chiave e tag sarebbero comunque validi.
 */
export interface ItemContext {
	vaultId: string;
	itemId: string;
	keyVersion: number;
}

function itemAad(ctx: ItemContext): Uint8Array {
	const enc = new TextEncoder();
	const sep = Uint8Array.of(0);
	return concat(
		VI1_AAD_PREFIX,
		sep,
		enc.encode(ctx.vaultId),
		sep,
		enc.encode(ctx.itemId),
		sep,
		enc.encode(String(ctx.keyVersion))
	);
}

async function encryptItemInternal(
	plaintext: Uint8Array,
	vaultKey: Uint8Array,
	ctx: ItemContext,
	nonce: Uint8Array
): Promise<string> {
	if (vaultKey.length !== KEY_BYTES) throw new InvalidPayloadError('chiave di vault di lunghezza errata');
	if (nonce.length !== NONCE_BYTES) throw new InvalidPayloadError('nonce di lunghezza errata');

	const aesKey = await crypto.subtle.importKey('raw', buf(vaultKey), { name: 'AES-GCM' }, false, [
		'encrypt'
	]);
	const ct = new Uint8Array(
		await crypto.subtle.encrypt(
			{
				name: 'AES-GCM',
				iv: buf(nonce),
				additionalData: buf(itemAad(ctx)),
				tagLength: TAG_BYTES * 8
			},
			aesKey,
			buf(plaintext)
		)
	);
	return VI1_PREFIX + b64urlEncode(concat(nonce, ct));
}

/**
 * Cifra il contenuto di un elemento del vault (nonce casuale). Il plaintext è una sequenza di
 * byte qualsiasi: lo schema applicativo esatto (testo semplice, credenziali, …) non è fissato
 * qui — VAULT_FORMAT.md lo lascia esplicitamente alla Fase 3 — questo modulo fissa solo
 * l'involucro di cifratura, non il contenuto.
 */
export async function encryptItem(
	plaintext: Uint8Array,
	vaultKey: Uint8Array,
	ctx: ItemContext
): Promise<string> {
	return encryptItemInternal(
		plaintext,
		vaultKey,
		ctx,
		crypto.getRandomValues(new Uint8Array(NONCE_BYTES))
	);
}

/**
 * SOLO PER I TEST: cifra con un nonce scelto da fuori. Mai usarla nel codice dell'app: riusare
 * un nonce rompe AES-GCM.
 */
export async function encryptItemWithNonce(
	plaintext: Uint8Array,
	vaultKey: Uint8Array,
	ctx: ItemContext,
	nonce: Uint8Array
): Promise<string> {
	return encryptItemInternal(plaintext, vaultKey, ctx, nonce);
}

/** Decifra un elemento del vault. Il contesto DEVE essere lo stesso usato per cifrarlo. */
export async function decryptItem(
	blob: string,
	vaultKey: Uint8Array,
	ctx: ItemContext
): Promise<Uint8Array> {
	if (!blob.startsWith(VI1_PREFIX)) throw new UnsupportedVersionError();
	const raw = b64urlDecode(blob.slice(VI1_PREFIX.length));
	if (raw.length < VI1_MIN_BYTES) throw new InvalidPayloadError();

	const nonce = raw.subarray(0, NONCE_BYTES);
	const ct = raw.subarray(NONCE_BYTES);
	const aesKey = await crypto.subtle.importKey('raw', buf(vaultKey), { name: 'AES-GCM' }, false, [
		'decrypt'
	]);
	try {
		const pt = await crypto.subtle.decrypt(
			{
				name: 'AES-GCM',
				iv: buf(nonce),
				additionalData: buf(itemAad(ctx)),
				tagLength: TAG_BYTES * 8
			},
			aesKey,
			buf(ct)
		);
		return new Uint8Array(pt);
	} catch {
		// Stessa funzione per "contesto sbagliato" (AAD non combacia: vedi commento su
		// ItemContext) e "chiave sbagliata" o "ciphertext manomesso": AES-GCM non distingue
		// questi casi, e va bene così — l'importante è che nessuno di essi decifri "a metà".
		throw new DecryptionError();
	}
}
