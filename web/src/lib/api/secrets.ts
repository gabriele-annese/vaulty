// Wrapper fetch per l'unica risorsa server-side che la UI "Condividi" conosce: i segreti
// condivisi (POST /api/secrets, POST /api/secrets/{id}/reveal — vedi internal/api/secrets.go).
// Nessuna crittografia qui: cifratura/decifratura restano in #lib/crypto/crypto.ts, questo
// modulo si limita a trasportare byte già opachi da e verso il server.
import { session } from '#lib/state/session.svelte.ts';

export interface CreateSecretResult {
	id: string;
	expiresAt: string;
}

// Messaggio mostrato all'utente in caso di errore: generico di proposito, i dettagli tecnici
// (status HTTP, corpo della risposta) finiscono solo in console. Un messaggio troppo preciso
// ("401 Unauthorized", "redis: connection refused") non aiuta chi legge e può regalare
// informazioni a chi sta sondando l'API.
const GENERIC_ERROR = "Non è stato possibile completare la richiesta. Riprova più tardi.";

/**
 * Crea un segreto condiviso. Il chiamante deve avere già cifrato il contenuto (payload "v1....")
 * e deciso per quanti secondi deve restare disponibile: il server non applica alcun default se
 * ttlSeconds è assente o zero, quindi la UI deve mandarne sempre uno valido.
 *
 * burnAfterRead decide cosa succede alla prima apertura del link: true (il default, se omesso)
 * distrugge il segreto appena viene letto con successo — ogni apertura successiva vede un
 * errore identico a quella di un link scaduto o mai esistito (internal/api/secrets.go non
 * distingue mai i tre casi). false lo lascia leggibile più volte, fino alla scadenza naturale
 * (ttlSeconds) — comodo per condividerlo con più persone, ma più rischioso: chi intercetta il
 * link può rileggerlo quante volte vuole prima della scadenza.
 *
 * Richiede una sessione autenticata (D10): l'header X-Vaulty-CSRF viene preso da
 * session.user.csrf_token. Se session.user è null la richiesta arriva comunque al server e
 * fallisce con 401 — qui non lo preveniamo, perché è compito della guardia di sessione in
 * +layout.ts impedire di raggiungere questa funzione senza un utente autenticato.
 */
export async function createSecret(
	payload: string,
	ttlSeconds: number,
	burnAfterRead: boolean = true
): Promise<CreateSecretResult> {
	let res: Response;
	try {
		res = await fetch('/api/secrets', {
			method: 'POST',
			credentials: 'same-origin',
			headers: {
				'Content-Type': 'application/json',
				'X-Vaulty-CSRF': session.user?.csrf_token ?? ''
			},
			body: JSON.stringify({ payload, ttl_seconds: ttlSeconds, burn_after_read: burnAfterRead })
		});
	} catch (err) {
		console.error('createSecret: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}

	if (!res.ok) {
		console.error('createSecret: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}

	const body = (await res.json()) as { id: string; expires_at: string };
	return { id: body.id, expiresAt: body.expires_at };
}

/**
 * Rivela (e consuma) un segreto condiviso.
 *
 * Ritorna `null` SOLO per un 404 esplicito: il backend risponde sempre con lo stesso 404
 * qualunque sia il motivo reale (id mai esistito, scaduto, già letto — vedi il commento su
 * reveal in internal/api/secrets.go), quindi qui non proviamo a distinguerli: farlo lato
 * client vanificherebbe quella garanzia di sicurezza.
 *
 * Qualunque altro problema (richiesta di rete fallita, 5xx, risposta malformata) viene
 * propagato come eccezione invece di diventare anch'esso `null`: la UI deve poter offrire
 * "riprova" per questi casi, cosa che non ha senso per un segreto che semplicemente non c'è
 * più.
 */
export async function revealSecret(id: string): Promise<string | null> {
	let res: Response;
	try {
		res = await fetch(`/api/secrets/${encodeURIComponent(id)}/reveal`, {
			method: 'POST',
			credentials: 'same-origin'
		});
	} catch (err) {
		console.error('revealSecret: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}

	if (res.status === 404) return null;

	if (!res.ok) {
		console.error('revealSecret: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}

	const body = (await res.json()) as { payload: string };
	return body.payload;
}

// .text() può lanciare se il corpo è già stato consumato o la connessione si interrompe a metà:
// qui serve solo per un log diagnostico, non deve far esplodere anche il percorso di errore.
async function safeText(res: Response): Promise<string> {
	try {
		return await res.text();
	} catch {
		return '';
	}
}
