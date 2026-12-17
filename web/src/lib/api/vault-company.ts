// Wrapper fetch per le rotte HTTP del vault aziendale (GET/POST /api/vault/company/…, vedi
// internal/vault/{company,rotation}.go e .plan/CONTRACTS.md). Nessuna crittografia qui, come
// in #lib/api/secrets.ts e #lib/api/vault-shared.ts: questo modulo si limita a trasportare
// byte già opachi (vk1.…, vi1.…) da e verso il server e a convertire snake_case→camelCase.
// Il CRUD sugli elementi (/items) vive invece in #lib/api/vault-shared.ts, condiviso col
// vault personale: qui restano solo le rotte specifiche del vault aziendale (stato, membri,
// rotazione della chiave).
import { session } from '#lib/state/session.svelte.ts';
import type { VaultItem } from '#lib/api/vault-shared.ts';

const GENERIC_ERROR = 'Non è stato possibile completare la richiesta. Riprova più tardi.';

export interface CompanyVaultStatus {
	id: string;
	keyVersion: number;
}

export type CompanyMemberRole = 'admin' | 'collaborator' | 'reader';

export interface CompanyMember {
	userId: string;
	hasKey: boolean;
	role: CompanyMemberRole;
	email: string;
	displayName: string;
}

export interface CompanyMembersList {
	keyVersion: number;
	members: CompanyMember[];
}

export interface CompanyKey {
	wrappedKey: string;
	keyVersion: number;
}

export interface RotationStatus {
	status: 'started' | 'rotating';
	keyVersion: number;
}

export interface PendingRotationItems {
	keyVersion: number;
	items: VaultItem[];
}

// .text() può lanciare se il corpo è già stato consumato: usato solo per un log diagnostico,
// non deve far esplodere anche il percorso di errore (stesso pattern di secrets.ts).
async function safeText(res: Response): Promise<string> {
	try {
		return await res.text();
	} catch {
		return '';
	}
}

function csrfHeaders(): HeadersInit {
	return {
		'Content-Type': 'application/json',
		'X-Vaulty-CSRF': session.user?.csrf_token ?? ''
	};
}

// toItemView→VaultItem: lo stesso mapping snake_case→camelCase che vault-shared.ts applica
// alla lista normale degli elementi (internal/vault/items.go::itemView ha lo stesso identico
// shape per /items e per /rotate/pending-items — è la stessa struct Go serializzata da due
// handler diversi). Duplicato qui volutamente piccolo: è una funzione pura di 7 righe, non
// uno stato condiviso, quindi non vale la pena introdurre una dipendenza incrociata su un
// dettaglio interno di vault-shared.ts solo per risparmiarla.
function toVaultItem(raw: {
	id: string;
	vault_id: string;
	key_version: number;
	ciphertext: string;
	created_by: string;
	created_at: string;
	updated_at: string;
}): VaultItem {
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

/** GET /api/vault/company — crea il vault aziendale al volo se non esiste ancora. */
export async function getCompanyVaultStatus(): Promise<CompanyVaultStatus> {
	let res: Response;
	try {
		res = await fetch('/api/vault/company', { credentials: 'same-origin' });
	} catch (err) {
		console.error('getCompanyVaultStatus: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}
	if (!res.ok) {
		console.error('getCompanyVaultStatus: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}
	const body = (await res.json()) as { id: string; kind: string; key_version: number };
	return { id: body.id, keyVersion: body.key_version };
}

/**
 * GET /api/vault/company/members — membri logici del vault aziendale, con per ciascuno se ha
 * già una copia crittografica della chiave alla versione corrente (vedi "Rischio accettato: un
 * membro che non esegue il wrap" in docs/VAULT_FORMAT.md).
 */
export async function listCompanyMembers(): Promise<CompanyMembersList> {
	let res: Response;
	try {
		res = await fetch('/api/vault/company/members', { credentials: 'same-origin' });
	} catch (err) {
		console.error('listCompanyMembers: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}
	if (!res.ok) {
		console.error('listCompanyMembers: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}
	const body = (await res.json()) as {
		key_version: number;
		members: {
			user_id: string;
			has_key: boolean;
			role: CompanyMemberRole;
			email: string;
			display_name: string;
		}[];
	};
	return {
		keyVersion: body.key_version,
		members: body.members.map((m) => ({
			userId: m.user_id,
			hasKey: m.has_key,
			role: m.role,
			email: m.email,
			displayName: m.display_name
		}))
	};
}

/**
 * GET /api/vault/company/members/{userId}/public-key — chiave pubblica X25519 di un collega
 * (base64url), necessaria per wrappare per lui la chiave di vault. `null` SOLO su 404: può
 * significare sia "non è un membro" sia "non ha ancora impostato la propria identità" — il
 * chiamante (la pagina) decide come presentarlo, qui ci limitiamo a non distinguerlo con
 * un'eccezione (stesso principio di revealSecret in secrets.ts per i 404 "ambigui").
 */
export async function getMemberPublicKey(userId: string): Promise<string | null> {
	let res: Response;
	try {
		res = await fetch(`/api/vault/company/members/${encodeURIComponent(userId)}/public-key`, {
			credentials: 'same-origin'
		});
	} catch (err) {
		console.error('getMemberPublicKey: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}
	if (res.status === 404) return null;
	if (!res.ok) {
		console.error('getMemberPublicKey: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}
	const body = (await res.json()) as { public_key: string };
	return body.public_key;
}

/**
 * POST /api/vault/company/members/{userId}/key — carica una copia wrappata (vk1.…) della
 * chiave di vault per {userId} alla versione corrente. Stesso endpoint per due usi (vedi
 * internal/vault/company.go::putMemberKey): abilitare un collega, oppure il bootstrap verso se
 * stessi quando non esiste ancora nessuna versione — qui non c'è alcuna differenza di
 * chiamata, è il server a decidere in base a chi è `userId` e allo stato corrente.
 */
export async function putMemberKey(
	userId: string,
	wrappedKey: string
): Promise<{ keyVersion: number }> {
	let res: Response;
	try {
		res = await fetch(`/api/vault/company/members/${encodeURIComponent(userId)}/key`, {
			method: 'POST',
			credentials: 'same-origin',
			headers: csrfHeaders(),
			body: JSON.stringify({ wrapped_key: wrappedKey })
		});
	} catch (err) {
		console.error('putMemberKey: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}
	if (!res.ok) {
		console.error('putMemberKey: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}
	const body = (await res.json()) as { key_version: number };
	return { keyVersion: body.key_version };
}

/**
 * PUT /api/vault/company/members/{userId}/role — cambia il ruolo di un membro (vedi
 * internal/vault/company.go::putMemberRole e .plan/CONTRACTS.md). Solo un Amministratore può
 * chiamarla (403 altrimenti); 409 se il cambio lascerebbe il vault senza Amministratori; 404
 * se {userId} non è un membro logico; 400 se `role` non è uno slug valido — messaggi dedicati
 * per i primi due, generico per il resto (stesso principio di putMemberKey qui sopra).
 */
export async function setMemberRole(userId: string, role: CompanyMemberRole): Promise<void> {
	let res: Response;
	try {
		res = await fetch(`/api/vault/company/members/${encodeURIComponent(userId)}/role`, {
			method: 'PUT',
			credentials: 'same-origin',
			headers: csrfHeaders(),
			body: JSON.stringify({ role })
		});
	} catch (err) {
		console.error('setMemberRole: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}
	if (res.status === 403) {
		throw new Error('Non hai i permessi per cambiare il ruolo di questo membro.');
	}
	if (res.status === 409) {
		throw new Error("Non puoi togliere il ruolo di amministratore all'ultimo amministratore rimasto.");
	}
	if (!res.ok) {
		console.error('setMemberRole: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}
}

/**
 * GET /api/vault/company/key[?version=N] — la propria copia wrappata della chiave di vault.
 * SENZA `version` ritorna quella corrente; CON `version` esplicito permette di leggere una
 * versione PRECEDENTE (serve a decifrare un elemento non ancora migrato durante una
 * rotazione, vedi internal/vault/company.go::getCompanyKey). `null` SOLO su 404: caso
 * normale, non un'anomalia — significa "non hai ancora accesso crittografico a questa
 * versione", non "errore".
 */
export async function getCompanyKey(version?: number): Promise<CompanyKey | null> {
	const qs = version === undefined ? '' : `?version=${encodeURIComponent(String(version))}`;
	let res: Response;
	try {
		res = await fetch(`/api/vault/company/key${qs}`, { credentials: 'same-origin' });
	} catch (err) {
		console.error('getCompanyKey: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}
	if (res.status === 404) return null;
	if (!res.ok) {
		console.error('getCompanyKey: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}
	const body = (await res.json()) as { wrapped_key: string; key_version: number };
	return { wrappedKey: body.wrapped_key, keyVersion: body.key_version };
}

/**
 * POST /api/vault/company/rotate — avvia una nuova rotazione, oppure (idempotente) ritorna lo
 * stato di una già in corso. Non fa nulla con il materiale crittografico: il server non genera
 * mai chiavi (vedi docs/VAULT_FORMAT.md), si limita a far avanzare la versione lato dati. È
 * compito del chiamante (la pagina, non questo modulo) generare la nuova chiave simmetrica
 * QUANDO `status === 'started'` — vedi il commento in +page.svelte sul punto delicato della
 * rotazione.
 */
export async function startOrContinueRotation(): Promise<RotationStatus> {
	let res: Response;
	try {
		res = await fetch('/api/vault/company/rotate', {
			method: 'POST',
			credentials: 'same-origin',
			headers: csrfHeaders()
		});
	} catch (err) {
		console.error('startOrContinueRotation: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}
	if (!res.ok) {
		console.error(
			'startOrContinueRotation: risposta HTTP non ok',
			res.status,
			await safeText(res)
		);
		throw new Error(GENERIC_ERROR);
	}
	const body = (await res.json()) as { status: 'started' | 'rotating'; key_version: number };
	return { status: body.status, keyVersion: body.key_version };
}

/**
 * GET /api/vault/company/rotate/pending-items — elementi ancora cifrati con la versione
 * precedente a quella corrente (lista vuota se non è in corso alcuna rotazione).
 */
export async function listPendingRotationItems(): Promise<PendingRotationItems> {
	let res: Response;
	try {
		res = await fetch('/api/vault/company/rotate/pending-items', { credentials: 'same-origin' });
	} catch (err) {
		console.error('listPendingRotationItems: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}
	if (!res.ok) {
		console.error(
			'listPendingRotationItems: risposta HTTP non ok',
			res.status,
			await safeText(res)
		);
		throw new Error(GENERIC_ERROR);
	}
	const body = (await res.json()) as {
		key_version: number;
		items: {
			id: string;
			vault_id: string;
			key_version: number;
			ciphertext: string;
			created_by: string;
			created_at: string;
			updated_at: string;
		}[];
	};
	return { keyVersion: body.key_version, items: body.items.map(toVaultItem) };
}

/**
 * PATCH /api/vault/company/rotate/items/{id} — carica la versione migrata (ricifrata con la
 * nuova chiave) di un singolo elemento. Il chiamante deve aver già decifrato con la vecchia
 * chiave e ricifrato con la nuova (stesso AAD ricalcolato con la nuova `keyVersion`, vedi
 * encryptItem in #lib/crypto/vault.ts): questo modulo trasporta solo byte già opachi.
 */
export async function migrateRotationItem(
	id: string,
	keyVersion: number,
	ciphertext: string
): Promise<void> {
	let res: Response;
	try {
		res = await fetch(`/api/vault/company/rotate/items/${encodeURIComponent(id)}`, {
			method: 'PATCH',
			credentials: 'same-origin',
			headers: csrfHeaders(),
			body: JSON.stringify({ ciphertext, key_version: keyVersion })
		});
	} catch (err) {
		console.error('migrateRotationItem: richiesta di rete fallita', err);
		throw new Error(GENERIC_ERROR);
	}
	if (!res.ok) {
		console.error('migrateRotationItem: risposta HTTP non ok', res.status, await safeText(res));
		throw new Error(GENERIC_ERROR);
	}
}
