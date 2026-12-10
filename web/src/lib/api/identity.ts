// Wrapper fetch per l'identità crittografica dell'utente: GET/PUT /api/me/identity, PUT
// /api/me/identity/passphrase (internal/vault/identity.go). SOLO queste tre chiamate — il
// flusso di sblocco del vault (decifrare/ricifrare la chiave privata in memoria, lo stato
// condiviso vaultKeys) è di competenza di un altro task. Qui c'è solo il trasporto HTTP di
// blob già opachi (pk1.…, o la chiave pubblica X25519 grezza in base64url): nessuna
// crittografia in questo file, esattamente come #lib/api/secrets.ts non cifra nulla.
import { session } from '#lib/state/session.svelte.ts';

export interface Identity {
	publicKey: string;
	encryptedPrivateKey: string;
}

// Stesso principio di GENERIC_ERROR in #lib/api/secrets.ts: messaggio generico di proposito,
// i dettagli tecnici (status HTTP, corpo della risposta) finiscono solo in console.
const GENERIC_ERROR = 'Non è stato possibile completare la richiesta. Riprova più tardi.';

/**
 * GET /api/me/identity. Ritorna `null` SOLO per un 404 esplicito: è il caso normale per chi
 * non ha ancora fatto l'onboarding del vault, non un errore da segnalare come tale.
 */
export async function getIdentity(): Promise<Identity | null> {
	let res: Response;
	try {
		res = await fetch('/api/me/identity', { credentials: 'same-origin' });
	} catch (err) {
		console.error('getIdentity: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}

	if (res.status === 404) return null;

	if (!res.ok) {
		console.error('getIdentity: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}

	const body = (await res.json()) as { public_key: string; encrypted_private_key: string };
	return { publicKey: body.public_key, encryptedPrivateKey: body.encrypted_private_key };
}

/**
 * PUT /api/me/identity: onboarding dell'identità, UNA sola volta (vedi il commento su
 * putIdentity in internal/vault/identity.go — è deliberatamente non ripetibile: una seconda
 * chiamata risponde 409, non sovrascrive). Chi la richiama una seconda volta per sbaglio
 * riceve un messaggio dedicato invece del generico, per non far pensare a un problema di rete.
 */
export async function putIdentity(publicKey: string, encryptedPrivateKey: string): Promise<void> {
	let res: Response;
	try {
		res = await fetch('/api/me/identity', {
			method: 'PUT',
			credentials: 'same-origin',
			headers: {
				'Content-Type': 'application/json',
				'X-Vaulty-CSRF': session.user?.csrf_token ?? ''
			},
			body: JSON.stringify({ public_key: publicKey, encrypted_private_key: encryptedPrivateKey })
		});
	} catch (err) {
		console.error('putIdentity: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}

	if (res.status === 409) {
		throw new Error('Hai già un’identità del vault impostata.');
	}
	if (!res.ok) {
		console.error('putIdentity: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}
}

/**
 * PUT /api/me/identity/passphrase: cambia SOLO la chiave privata cifrata. La chiave pubblica
 * resta fissa (D18, .plan/DECISIONS.md — tutti i "vk1.…" già wrappati per questo utente sono
 * legati a quella chiave pubblica, cambiarla romperebbe l'accesso a tutto il resto). Il
 * chiamante deve aver già decifrato la vecchia chiave privata con la vecchia passphrase e
 * ri-cifrata con la nuova (#lib/crypto/vault.ts): qui arriva solo il blob finale, già opaco.
 */
export async function changePassphrase(newEncryptedPrivateKey: string): Promise<void> {
	let res: Response;
	try {
		res = await fetch('/api/me/identity/passphrase', {
			method: 'PUT',
			credentials: 'same-origin',
			headers: {
				'Content-Type': 'application/json',
				'X-Vaulty-CSRF': session.user?.csrf_token ?? ''
			},
			body: JSON.stringify({ encrypted_private_key: newEncryptedPrivateKey })
		});
	} catch (err) {
		console.error('changePassphrase: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}

	if (res.status === 404) {
		throw new Error('Devi prima configurare il tuo vault personale da "Vault".');
	}
	if (!res.ok) {
		console.error('changePassphrase: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}

	// Verifica che la risposta sia DAVVERO quella dell'endpoint atteso, non solo "200 OK":
	// un bug di routing lato server (una rotta che non trova corrispondenza sul mux esterno,
	// vedi cmd/server/main.go) può far ricadere silenziosamente la richiesta sul fallback
	// SPA, che risponde comunque 200 con lo shell HTML dell'app — senza questo controllo il
	// cambio di passphrase sembrerebbe riuscito mentre in realtà non ha mai raggiunto il
	// server applicativo (bug reale trovato testando questo flusso in un browser vero).
	let body: unknown;
	try {
		body = await res.json();
	} catch {
		console.error('changePassphrase: risposta non JSON (probabile bug di routing lato server)');
		throw new Error(GENERIC_ERROR);
	}
	if ((body as { status?: string })?.status !== 'ok') {
		console.error('changePassphrase: corpo della risposta inatteso', body);
		throw new Error(GENERIC_ERROR);
	}
}

// .text() può lanciare se il corpo è già stato consumato o la connessione si interrompe a
// metà: qui serve solo per un log diagnostico, non deve far esplodere anche il percorso di
// errore (stessa funzione, duplicata di proposito, in #lib/api/secrets.ts).
async function safeText(res: Response): Promise<string> {
	try {
		return await res.text();
	} catch {
		return '';
	}
}
