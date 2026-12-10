// Wrapper fetch per GET /api/me (internal/auth/server.go::handleMe) e POST /auth/logout
// (internal/auth/server.go::handleLogout). Separato da session.svelte.ts per lo stesso
// principio di #lib/api/secrets.ts: la logica di rete/parsing HTTP resta isolata dallo stato
// osservabile ($state) che i componenti leggono. session.svelte.ts diventa un consumatore
// sottile di questo modulo — più facile testare entrambi in isolamento (qui senza reactivity
// Svelte, lì senza dover rifare il mock di fetch per ogni singolo test).
//
// Nessuna dipendenza da session.svelte.ts in questo file (in nessuna direzione): è
// session.svelte.ts che importa da qui, mai il contrario, per evitare un ciclo di import.

/**
 * Forma esatta della risposta di GET /api/me — SOLO questi quattro campi. Verificato
 * leggendo internal/auth/server.go::handleMe: non esiste un campo `has_vault_identity` (una
 * versione precedente di .plan/CONTRACTS.md lo elencava, ma il codice reale non lo manda — la
 * UI non deve aspettarselo).
 */
export interface SessionUser {
	user_id: string;
	email: string;
	is_company_member: boolean;
	csrf_token: string;
}

export type MeResult = { status: 'authenticated'; user: SessionUser } | { status: 'anonymous' };

/**
 * GET /api/me. Ritorna 'anonymous' SOLO per un 401 esplicito (nessuna sessione, o scaduta):
 * è l'unico esito che session.svelte.ts interpreta come "serve il login". Qualunque altro
 * esito non-ok (5xx, risposta malformata) o un errore di rete viene propagato come eccezione,
 * mai silenziosamente trattato come anonimo — altrimenti un problema temporaneo del server
 * manderebbe tutti al login invece di mostrare un errore vero.
 */
export async function fetchMe(): Promise<MeResult> {
	const res = await fetch('/api/me', { credentials: 'same-origin' });
	if (res.status === 401) return { status: 'anonymous' };
	if (!res.ok) throw new Error(`GET /api/me: status ${res.status}`);
	const user = (await res.json()) as SessionUser;
	return { status: 'authenticated', user };
}

export interface LogoutResult {
	/** URL di RP-Initiated Logout di Keycloak, o stringa vuota se il server non è riuscito a
	 *  costruirlo (vedi buildLogoutURL in internal/auth/server.go — la sessione locale è
	 *  comunque già distrutta in quel caso). */
	logoutUrl: string;
}

/**
 * POST /auth/logout (CSRF-protetta). Il chiamante fornisce il token CSRF corrente: questo
 * modulo non legge session.user.csrf_token direttamente (vedi nota sul ciclo di import sopra).
 */
export async function postLogout(csrfToken: string): Promise<LogoutResult> {
	const res = await fetch('/auth/logout', {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'X-Vaulty-CSRF': csrfToken }
	});
	if (!res.ok) throw new Error(`POST /auth/logout: status ${res.status}`);
	const body = (await res.json()) as { logout_url: string };
	return { logoutUrl: body.logout_url };
}
