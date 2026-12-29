// Creazione e sblocco dell'identità e del vault personale, estratti da
// routes/vault/+layout.svelte perché servono in due posti: il gate di /vault e la pagina
// pubblica di un link condiviso (/s/[id]), dove "Salva nel mio vault" deve poter sia sbloccare
// sia — per chi un vault non ce l'ha ancora — crearlo, pur stando fuori dal gate.
//
// Non è una copia: il gate importa da qui, così l'ordine corretto delle operazioni resta
// scritto una volta sola (vedi il commento su unlockWithPassphrase: è il fix di D36, non un
// dettaglio di stile).
import { b64urlDecode, b64urlEncode, DecryptionError, generateKey } from '#lib/crypto/crypto.ts';
import {
	decryptPrivateKey,
	encryptPrivateKey,
	generateIdentityKeyPair,
	unwrapVaultKey,
	wrapVaultKey
} from '#lib/crypto/vault.ts';
import { getIdentity, putIdentity } from '#lib/api/identity.ts';
import { getPersonalKey, getPersonalVaultStatus, putPersonalKey } from '#lib/api/vault-personal.ts';
import { vaultKeys } from '#lib/state/vault-keys.svelte.ts';

/**
 * Lunghezza minima della passphrase di sblocco. Non un misuratore di robustezza complesso: il
 * bene protetto è una chiave privata permanente (vedi i parametri Argon2id in
 * docs/VAULT_FORMAT.md), e una soglia di lunghezza è già un buon filtro contro gli errori più
 * comuni. Vive qui perché la usano due interfacce diverse — il gate di /vault e /s/[id] — e un
 * valore diverso fra le due sarebbe un difetto silenzioso.
 */
export const MIN_PASSPHRASE_LENGTH = 12;

/** Lo sblocco è fallito perché la passphrase è sbagliata, non per un guasto. */
export class WrongPassphraseError extends Error {
	constructor() {
		super('Passphrase errata.');
		this.name = 'WrongPassphraseError';
	}
}

/** Nessuna identità crittografica: l'utente non ha mai fatto l'onboarding del vault. */
export class NoIdentityError extends Error {
	constructor() {
		super('Nessuna identità crittografica.');
		this.name = 'NoIdentityError';
	}
}

/**
 * Dopo aver ottenuto la chiave privata (appena generata o appena decifrata), risolve la
 * chiave del vault personale: se non è mai stata inizializzata (key_version 0) la genera e la
 * mette al sicuro per l'utente stesso, altrimenti recupera e decifra la propria copia già
 * salvata. Il caso "key_version 0" è il percorso comune al primo accesso ma resta possibile
 * anche dopo (es. una corsa fra due schede al primissimo sblocco), quindi è gestito qui una
 * volta per tutte.
 */
export async function ensurePersonalVaultKey(
	privateKey: Uint8Array,
	publicKey: Uint8Array
): Promise<void> {
	const status = await getPersonalVaultStatus();
	if (status.keyVersion === 0) {
		const newVaultKey = generateKey();
		const wrapped = await wrapVaultKey(newVaultKey, publicKey);
		await putPersonalKey(wrapped);
		vaultKeys.personalVaultKey = newVaultKey;
		return;
	}
	const k = await getPersonalKey();
	if (k) {
		vaultKeys.personalVaultKey = await unwrapVaultKey(k.wrappedKey, privateKey);
	}
	// k === null con key_version > 0 non dovrebbe succedere (anomalia server-side, vedi il
	// commento su getPersonalKey in internal/vault/personal.go): non blocchiamo lo sblocco per
	// questo — chi chiama mostrerà semplicemente che non può leggere nulla, non è compito di
	// questa funzione inventare un recupero.
}

/**
 * Sblocca l'identità dell'utente e, di conseguenza, il vault personale.
 *
 * ORDINE VINCOLANTE (è il fix di D36, .plan/DECISIONS.md — non semplificare):
 * `vaultKeys.identityPrivateKey` va impostata SOLO dopo che `ensurePersonalVaultKey` si è
 * risolta. `vaultKeys.isUnlocked` dipende solo da quel campo: impostarlo prima farebbe
 * montare subito le pagine del vault, il cui onMount chiama `GET /api/vault/personal` in
 * corsa con la `PUT .../key` di bootstrap eseguita qui dentro. Se la GET vince la corsa, la
 * pagina mette in cache `key_version: 0` per sempre e ogni creazione successiva fallisce in
 * silenzio.
 *
 * @throws WrongPassphraseError  passphrase sbagliata (il solo errore da mostrare come tale)
 * @throws NoIdentityError       nessuna identità sul server
 */
export async function unlockWithPassphrase(passphrase: string): Promise<void> {
	const identity = await getIdentity();
	if (!identity) throw new NoIdentityError();

	let privateKey: Uint8Array;
	try {
		privateKey = await decryptPrivateKey(identity.encryptedPrivateKey, passphrase);
	} catch (err) {
		if (err instanceof DecryptionError) throw new WrongPassphraseError();
		throw err;
	}

	const publicKey = b64urlDecode(identity.publicKey);
	try {
		await ensurePersonalVaultKey(privateKey, publicKey);
	} catch (err) {
		privateKey.fill(0);
		throw err;
	}
	vaultKeys.identityPrivateKey = privateKey;
	vaultKeys.identityPublicKey = publicKey;
}

/**
 * Primo accesso: genera la coppia di chiavi dell'utente, cifra la privata con `passphrase`, la
 * registra sul server e sblocca — in un colpo solo. Dopo questa chiamata il vault è sbloccato
 * esattamente come dopo `unlockWithPassphrase`.
 *
 * ORDINE VINCOLANTE, identico a `unlockWithPassphrase` e per lo stesso motivo (D36,
 * .plan/DECISIONS.md — non semplificare): `vaultKeys.identityPrivateKey` va impostata SOLO dopo
 * che `ensurePersonalVaultKey` si è risolta. `vaultKeys.isUnlocked` dipende solo da quel campo,
 * e impostarlo prima fa montare subito le pagine del vault, il cui `onMount` chiama
 * `GET /api/vault/personal` in corsa con la `PUT .../key` di bootstrap eseguita qui dentro. Se
 * la GET vince la corsa, la pagina mette in cache `key_version: 0` per sempre e ogni creazione
 * successiva fallisce in silenzio finché non si ricarica.
 *
 * La validazione della passphrase (lunghezza minima, conferma che coincide) resta a chi chiama:
 * le due interfacce che la usano hanno testi e disposizioni proprie. Qui si condivide la
 * soglia (`MIN_PASSPHRASE_LENGTH`), non il modulo.
 */
export async function createIdentityAndUnlock(passphrase: string): Promise<void> {
	const { publicKey, privateKey } = await generateIdentityKeyPair();
	const pk1 = await encryptPrivateKey(privateKey, passphrase);
	await putIdentity(b64urlEncode(publicKey), pk1);

	try {
		await ensurePersonalVaultKey(privateKey, publicKey);
	} catch (err) {
		privateKey.fill(0);
		throw err;
	}
	vaultKeys.identityPrivateKey = privateKey;
	vaultKeys.identityPublicKey = publicKey;
}

/**
 * Verifica che `passphrase` sia davvero quella dell'utente, SENZA cambiare nulla: nessuna
 * chiave finisce in `vaultKeys`, la chiave privata derivata viene azzerata subito.
 *
 * Serve all'export CSV, dove il vault è già sbloccato e la passphrase non servirebbe a
 * decifrare niente: la si richiede perché l'export scrive password in chiaro su disco, e una
 * sessione lasciata aperta su un computer condiviso non deve bastare a portarle via. È una
 * verifica reale (Argon2id sul blob `pk1.` vero), non un controllo di facciata.
 *
 * @throws NoIdentityError se l'utente non ha un'identità crittografica
 */
export async function verifyPassphrase(passphrase: string): Promise<boolean> {
	const identity = await getIdentity();
	if (!identity) throw new NoIdentityError();
	try {
		const privateKey = await decryptPrivateKey(identity.encryptedPrivateKey, passphrase);
		privateKey.fill(0);
		return true;
	} catch (err) {
		if (err instanceof DecryptionError) return false;
		throw err;
	}
}
