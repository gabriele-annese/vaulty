// Preferenza NON sensibile per il blocco automatico per inattività: dopo quanti minuti senza
// attività il vault va ribloccato (vedi routes/+layout.svelte, che legge `minutes` per far
// scattare vaultKeys.lock()). Stesso principio di #lib/state/vault-view-prefs.svelte.ts: qui
// non c'è nulla di derivato da contenuto o chiavi decifrate, solo "dopo quanto controllare" —
// l'enforcement vero resta interamente in memoria, quindi persistere questo numero in
// localStorage non indebolisce in alcun modo la garanzia di sicurezza. Lettura e scrittura
// sono difensive (try/catch): senza localStorage disponibile, si degrada silenziosamente al
// default, mai un errore che romperebbe il caricamento dell'app.
const STORAGE_KEY = 'vaulty:vault-idle:timeout-minutes';

/** Default del progetto: 30 minuti di inattività. */
export const DEFAULT_IDLE_TIMEOUT_MINUTES = 30;

function readMinutes(): number {
	try {
		const raw = localStorage.getItem(STORAGE_KEY);
		if (raw === null) return DEFAULT_IDLE_TIMEOUT_MINUTES;
		const n = Number(raw);
		return Number.isFinite(n) && n >= 1 ? n : DEFAULT_IDLE_TIMEOUT_MINUTES;
	} catch {
		return DEFAULT_IDLE_TIMEOUT_MINUTES;
	}
}

function writeMinutes(n: number): void {
	try {
		localStorage.setItem(STORAGE_KEY, String(n));
	} catch {
		// localStorage non disponibile: la preferenza resta solo in memoria per questa sessione
		// del browser, non è un errore da propagare (vedi commento in testa al file).
	}
}

class VaultIdlePrefs {
	minutes: number = $state(readMinutes());

	/** Ignora valori non validi (< 1): lo stato in memoria resta quello precedente. */
	setMinutes(n: number): void {
		if (!Number.isFinite(n) || n < 1) return;
		this.minutes = n;
		writeMinutes(n);
	}
}

export const vaultIdlePrefs = new VaultIdlePrefs();
