// Preferenza NON sensibile per il blocco automatico per inattività: dopo quanti minuti senza
// attività il vault va ribloccato (vedi routes/+layout.svelte, che legge `minutes` per far
// scattare vaultKeys.lock()). Stesso principio di #lib/state/vault-view-prefs.svelte.ts: qui
// non c'è nulla di derivato da contenuto o chiavi decifrate, solo "dopo quanto controllare" —
// l'enforcement vero resta interamente in memoria, quindi persistere questo numero in
// localStorage non indebolisce in alcun modo la garanzia di sicurezza. Lettura e scrittura
// sono difensive (try/catch): senza localStorage disponibile, si degrada silenziosamente al
// default, mai un errore che romperebbe il caricamento dell'app.
//
// Scoperto in uso (bug reale segnalato dall'utente): la chiave di localStorage NON può essere
// unica per tutto il browser. localStorage è per-ORIGINE, non per-ACCOUNT — due persone che
// condividono lo stesso browser (stesso dominio Vaulty) altrimenti si "passerebbero" a vicenda
// il timeout dell'altra: l'utente 1 lo abbassa a 1 minuto per paranoia su un PC condiviso,
// l'utente 2 fa login subito dopo e si ritrova lo stesso valore, senza averlo mai scelto. La
// preferenza va quindi tenuta per userID, non per dispositivo — serve conoscere l'utente
// corrente, che però è noto solo DOPO che #lib/state/session.svelte.ts ha risolto GET /api/me
// (asincrono), mentre questo modulo è un singleton istanziato subito all'import. Per questo
// `minutes` NON si legge più da localStorage al costruttore: parte dal default e va
// esplicitamente (ri)caricata con loadForUser() ogni volta che l'utente autenticato cambia
// (chiamata da routes/+layout.svelte, reattiva su session.user?.user_id).
const BASE_STORAGE_KEY = 'vaulty:vault-idle:timeout-minutes';

/** Default del progetto: 30 minuti di inattività. */
export const DEFAULT_IDLE_TIMEOUT_MINUTES = 30;

function storageKey(userId: string): string {
	return `${BASE_STORAGE_KEY}:${userId}`;
}

function readMinutes(userId: string): number {
	try {
		const raw = localStorage.getItem(storageKey(userId));
		if (raw === null) return DEFAULT_IDLE_TIMEOUT_MINUTES;
		const n = Number(raw);
		return Number.isFinite(n) && n >= 1 ? n : DEFAULT_IDLE_TIMEOUT_MINUTES;
	} catch {
		return DEFAULT_IDLE_TIMEOUT_MINUTES;
	}
}

function writeMinutes(userId: string, n: number): void {
	try {
		localStorage.setItem(storageKey(userId), String(n));
	} catch {
		// localStorage non disponibile: la preferenza resta solo in memoria per questa sessione
		// del browser, non è un errore da propagare (vedi commento in testa al file).
	}
}

class VaultIdlePrefs {
	minutes: number = $state(DEFAULT_IDLE_TIMEOUT_MINUTES);

	// `minutes` vale DEFAULT finché loadForUser() non ha letto il valore persistito, e quel
	// momento arriva DOPO il body degli script dei componenti (loadForUser è chiamata da un
	// $effect in routes/+layout.svelte, e gli effect girano al flush). Un componente che
	// fotografa `minutes` all'inizializzazione legge quindi sempre 30, mai il valore vero —
	// bug reale: la pagina Impostazioni mostrava 30 dopo ogni ricaricamento e, al salvataggio
	// successivo, riscriveva 30 sopra la scelta dell'utente. `loaded` distingue "non ancora
	// saputo" da "davvero 30": chi mostra il valore aspetta che sia true, chi lo fa solo
	// scattare (il watcher di inattività) può ignorarlo, perché 30 è un default sicuro.
	loaded: boolean = $state(false);

	// `null` finché nessun utente è (ancora) autenticato: in quel caso setMinutes non ha dove
	// persistere, resta solo in memoria (difesa in profondità, non dovrebbe capitare che
	// l'utente tocchi questo controllo prima del login).
	#userId: string | null = null;

	/**
	 * Ricarica `minutes` per l'utente autenticato indicato — va richiamata ogni volta che
	 * cambia session.user?.user_id (incluso il primissimo valore, subito dopo il login):
	 * vedi il commento in testa al file sul perché la preferenza è per-account e non
	 * leggibile al costruttore. `userId = null` (logout) ripristina il default senza
	 * persisterlo da nessuna parte, e riporta `loaded` a false: non c'è nessun utente di cui
	 * conoscere la preferenza.
	 */
	loadForUser(userId: string | null): void {
		this.#userId = userId;
		this.minutes = userId ? readMinutes(userId) : DEFAULT_IDLE_TIMEOUT_MINUTES;
		this.loaded = userId !== null;
	}

	/** Ignora valori non validi (< 1): lo stato in memoria resta quello precedente. */
	setMinutes(n: number): void {
		if (!Number.isFinite(n) || n < 1) return;
		this.minutes = n;
		if (this.#userId) writeMinutes(this.#userId, n);
	}
}

export const vaultIdlePrefs = new VaultIdlePrefs();
