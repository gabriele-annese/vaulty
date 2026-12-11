// Preferenze NON sensibili dell'interfaccia del vault (modalità lista/griglia, ultima
// cartella aperta) — separate per vault personale/aziendale, perché sono due spazi
// indipendenti con le proprie cartelle. A differenza di #lib/state/vault-keys.svelte.ts,
// qui la persistenza in localStorage è ESPLICITAMENTE ammessa: non c'è nulla di derivato
// da contenuto o chiavi decifrate, solo una scelta di presentazione (stesso principio già
// seguito per il tema, gestito da "mode-watcher" — vedi D19 in .plan/DECISIONS.md). Letture
// e scritture sono difensive (try/catch): in navigazione privata, o con localStorage
// disabilitato dal browser, questo modulo deve degradare silenziosamente a "nessuna
// preferenza ricordata", mai lanciare un errore che romperebbe il caricamento del vault.
export type VaultViewMode = 'list' | 'grid';

const KEYS = {
	personalViewMode: 'vaulty:vault-view:personal:mode',
	companyViewMode: 'vaulty:vault-view:company:mode',
	personalLastFolderId: 'vaulty:vault-view:personal:last-folder',
	companyLastFolderId: 'vaulty:vault-view:company:last-folder'
} as const;

function readString(key: string): string | null {
	try {
		return localStorage.getItem(key);
	} catch {
		return null;
	}
}

function writeString(key: string, value: string | null): void {
	try {
		if (value === null) localStorage.removeItem(key);
		else localStorage.setItem(key, value);
	} catch {
		// localStorage non disponibile: la preferenza semplicemente non viene ricordata,
		// non è un errore da propagare (vedi commento in testa al file).
	}
}

function readViewMode(key: string): VaultViewMode {
	return readString(key) === 'grid' ? 'grid' : 'list';
}

class VaultViewPrefs {
	personalViewMode: VaultViewMode = $state(readViewMode(KEYS.personalViewMode));
	companyViewMode: VaultViewMode = $state(readViewMode(KEYS.companyViewMode));
	personalLastFolderId: string | null = $state(readString(KEYS.personalLastFolderId));
	companyLastFolderId: string | null = $state(readString(KEYS.companyLastFolderId));

	setPersonalViewMode(mode: VaultViewMode): void {
		this.personalViewMode = mode;
		writeString(KEYS.personalViewMode, mode);
	}

	setCompanyViewMode(mode: VaultViewMode): void {
		this.companyViewMode = mode;
		writeString(KEYS.companyViewMode, mode);
	}

	/** `id = null` → radice (il valore persistito viene rimosso, non scritto come "null"). */
	setPersonalLastFolderId(id: string | null): void {
		this.personalLastFolderId = id;
		writeString(KEYS.personalLastFolderId, id);
	}

	setCompanyLastFolderId(id: string | null): void {
		this.companyLastFolderId = id;
		writeString(KEYS.companyLastFolderId, id);
	}
}

export const vaultViewPrefs = new VaultViewPrefs();
