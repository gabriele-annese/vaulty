// Stato di sessione condiviso da tutta l'app. Vaulty è una SPA pura (vedi +layout.ts radice,
// ssr = false): l'unica fonte di verità sull'autenticazione è GET /api/me, non c'è nessun dato
// di sessione iniettato dal server al caricamento della pagina.
//
// Contratto fissato in .plan/CONTRACTS.md (sezione "Frontend — stato client-side"): Task A
// (#lib/api/secrets.ts), C e D (vault) importano `session` da qui e si aspettano ESATTAMENTE
// `SessionUser`, `SessionState.user`, `SessionState.status`, `ensureLoaded()` con questi nomi
// e tipi — non rinominare senza passare dall'orchestratore. `refresh()`, `clear()` e
// `logout()` sono dettagli aggiuntivi, non nel contratto minimo, ma usati da questo stesso
// task (layout globale, Impostazioni).

import { fetchMe, postLogout, type SessionUser } from '#lib/api/me.ts';
import { vaultKeys } from '#lib/state/vault-keys.svelte.ts';

export type { SessionUser };

export class SessionState {
	user: SessionUser | null = $state(null);
	status: 'unknown' | 'authenticated' | 'anonymous' = $state('unknown');

	// Non è $state: è un dettaglio interno ("il primo caricamento è già avvenuto"), non
	// qualcosa a cui un componente deve poter reagire — i componenti reagiscono a `status`.
	private loaded = false;

	// Deduplica chiamate concorrenti a ensureLoaded(): più guardie di sessione (+layout.ts di
	// /condividi, /impostazioni, …) e l'effetto del layout radice possono tutte chiamarla
	// pressoché nello stesso istante durante una singola navigazione. Senza questo, ognuna
	// partirebbe con una propria fetch a /api/me prima che la prima abbia fatto in tempo a
	// impostare `loaded = true`.
	private pending: Promise<void> | null = null;

	/**
	 * Carica la sessione UNA sola volta per tutta la vita della pagina (finché non interviene
	 * `clear()`). Le guardie di sessione dei vari `+layout.ts` chiamano tutte questa funzione:
	 * non deve rifare la fetch ogni volta che l'utente naviga tra le aree autenticate.
	 */
	async ensureLoaded(): Promise<void> {
		if (this.loaded) return;
		if (this.pending) return this.pending;
		this.pending = this.refresh().finally(() => {
			this.pending = null;
		});
		return this.pending;
	}

	/** Rilegge sempre /api/me, anche se è già stata caricata (es. dopo un login completato). */
	async refresh(): Promise<void> {
		try {
			const result = await fetchMe();
			if (result.status === 'anonymous') {
				this.user = null;
				this.status = 'anonymous';
			} else {
				this.user = result.user;
				this.status = 'authenticated';
			}
		} finally {
			// loaded=true anche in caso di errore: un throw qui non deve far ritentare
			// ensureLoaded() a ogni singolo componente che monta — chi vuole ritentare chiama
			// refresh() esplicitamente (es. un pulsante "riprova").
			this.loaded = true;
		}
	}

	/** Azzera lo stato locale senza toccare il server. Usato da logout() sotto e, in futuro,
	 *  da qualunque altro punto che scopra che la sessione lato server non è più valida. */
	clear(): void {
		this.user = null;
		this.status = 'anonymous';
		this.loaded = false;
	}

	/**
	 * Logout completo: POST /auth/logout (CSRF-protetta), azzera lo stato locale E le chiavi
	 * del vault in memoria, poi naviga DAVVERO il browser verso logout_url (Keycloak
	 * RP-Initiated Logout — vedi internal/auth/server.go::buildLogoutURL). Centralizzato qui
	 * invece che duplicato nel layout globale e in Impostazioni: la sequenza è identica nei
	 * due punti, e un logout non deve mai lasciare l'utente bloccato — anche se la richiesta
	 * di rete fallisce, azzeriamo comunque lo stato locale e torniamo a /login (il cookie di
	 * sessione lato server scadrà comunque al suo TTL).
	 *
	 * vaultKeys.lock() è OBBLIGATORIO qui, non solo un'aggiunta prudente: senza di esso, la
	 * chiave privata dell'identità e le chiavi simmetriche dei vault restano resident in
	 * memoria JS anche dopo il logout — specialmente rilevante con più schede dello stesso
	 * browser aperte sulla stessa app (il logout avviato da una scheda non tocca lo stato
	 * `vaultKeys` di un'ALTRA scheda già sbloccata, ma DEVE sempre azzerare quello della
	 * propria, dove invece prima di questa correzione restava vivo indefinitamente finché la
	 * navigazione verso logout_url non smontava la pagina — una finestra non necessaria in
	 * cui le chiavi restano leggibili da qualunque altro codice in esecuzione in quella
	 * stessa pagina). Trovato in revisione di sicurezza indipendente di Fase 3.
	 */
	async logout(): Promise<void> {
		let logoutUrl = '';
		try {
			const result = await postLogout(this.user?.csrf_token ?? '');
			logoutUrl = result.logoutUrl;
		} catch (err) {
			console.error('logout: richiesta fallita', err);
		}
		vaultKeys.lock();
		this.clear();
		window.location.href = logoutUrl || '/login';
	}
}

export const session = new SessionState();
