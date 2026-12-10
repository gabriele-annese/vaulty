// Wrapper fetch per lo stato e la chiave del vault personale (vedi
// internal/vault/personal.go). Il CRUD degli elementi è condiviso con il vault aziendale:
// vedi #lib/api/vault-shared.ts, che entrambi i vault usano passando la propria `base`.
import { session } from '#lib/state/session.svelte.ts';

const GENERIC_ERROR = 'Non è stato possibile completare la richiesta. Riprova più tardi.';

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
		'X-Vaulty-CSRF': session.user?.csrf_token ?? ''
	};
}

/**
 * GET /api/vault/personal: crea il vault al volo lato server se è la prima visita.
 * keyVersion 0 significa "nessuna versione di chiave ancora inizializzata" — il gate di
 * sblocco (routes/vault/+layout.svelte) lo interpreta come "devo generare e wrappare la
 * chiave di questo vault per me stesso".
 */
export async function getPersonalVaultStatus(): Promise<{ id: string; keyVersion: number }> {
	let res: Response;
	try {
		res = await fetch('/api/vault/personal', { credentials: 'same-origin' });
	} catch (err) {
		console.error('getPersonalVaultStatus: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}
	if (!res.ok) {
		console.error('getPersonalVaultStatus: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}
	const body = (await res.json()) as { id: string; kind: string; key_version: number };
	return { id: body.id, keyVersion: body.key_version };
}

/** PUT /api/vault/personal/key: bootstrap o ri-wrap della propria copia, idempotente. */
export async function putPersonalKey(wrappedKey: string): Promise<{ keyVersion: number }> {
	let res: Response;
	try {
		res = await fetch('/api/vault/personal/key', {
			method: 'PUT',
			credentials: 'same-origin',
			headers: mutationHeaders(),
			body: JSON.stringify({ wrapped_key: wrappedKey })
		});
	} catch (err) {
		console.error('putPersonalKey: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}
	if (!res.ok) {
		console.error('putPersonalKey: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}
	const body = (await res.json()) as { key_version: number };
	return { keyVersion: body.key_version };
}

/** GET /api/vault/personal/key: la propria copia wrappata alla versione corrente, o `null` su 404. */
export async function getPersonalKey(): Promise<{ wrappedKey: string; keyVersion: number } | null> {
	let res: Response;
	try {
		res = await fetch('/api/vault/personal/key', { credentials: 'same-origin' });
	} catch (err) {
		console.error('getPersonalKey: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}
	if (res.status === 404) return null;
	if (!res.ok) {
		console.error('getPersonalKey: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}
	const body = (await res.json()) as { wrapped_key: string; key_version: number };
	return { wrappedKey: body.wrapped_key, keyVersion: body.key_version };
}

