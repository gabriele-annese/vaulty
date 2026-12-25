import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// Stesso motivo di vault-view-prefs.test.ts: localStorage non esiste in questo ambiente di
// test (Vitest in Node senza jsdom), quindi ogni test fornisce un proprio finto localStorage.
function fakeLocalStorage(initial: Record<string, string> = {}): Storage {
	const data = new Map(Object.entries(initial));
	return {
		getItem: (key: string) => data.get(key) ?? null,
		setItem: (key: string, value: string) => void data.set(key, value),
		removeItem: (key: string) => void data.delete(key),
		clear: () => data.clear(),
		get length() {
			return data.size;
		},
		key: (i: number) => [...data.keys()][i] ?? null
	};
}

afterEach(() => {
	vi.unstubAllGlobals();
	vi.resetModules();
});

describe('VaultIdlePrefs — prima di loadForUser', () => {
	it('parte dal default di 30 minuti, senza leggere nulla da localStorage', async () => {
		vi.stubGlobal('localStorage', fakeLocalStorage());
		const { vaultIdlePrefs, DEFAULT_IDLE_TIMEOUT_MINUTES } = await import('./vault-idle-prefs.svelte');
		expect(vaultIdlePrefs.minutes).toBe(30);
		expect(DEFAULT_IDLE_TIMEOUT_MINUTES).toBe(30);
	});

	// Regressione: senza questo flag `minutes` vale 30 sia perché è il default sia perché il
	// valore vero non è ancora stato letto, e chi mostra il numero non può distinguere i due
	// casi. La pagina Impostazioni fotografava quel 30 e, al salvataggio successivo, lo
	// riscriveva sopra la scelta dell'utente.
	it('dichiara di non aver ancora caricato nulla', async () => {
		vi.stubGlobal(
			'localStorage',
			fakeLocalStorage({ 'vaulty:vault-idle:timeout-minutes:user-1': '5' })
		);
		const { vaultIdlePrefs } = await import('./vault-idle-prefs.svelte');
		expect(vaultIdlePrefs.loaded).toBe(false);
		expect(vaultIdlePrefs.minutes).toBe(30);

		vaultIdlePrefs.loadForUser('user-1');
		expect(vaultIdlePrefs.loaded).toBe(true);
		expect(vaultIdlePrefs.minutes).toBe(5);
	});

	it('torna a "non caricato" al logout, senza persistere il default', async () => {
		vi.stubGlobal(
			'localStorage',
			fakeLocalStorage({ 'vaulty:vault-idle:timeout-minutes:user-1': '5' })
		);
		const { vaultIdlePrefs } = await import('./vault-idle-prefs.svelte');
		vaultIdlePrefs.loadForUser('user-1');
		vaultIdlePrefs.loadForUser(null);

		expect(vaultIdlePrefs.loaded).toBe(false);
		expect(vaultIdlePrefs.minutes).toBe(30);
		// La preferenza dell'utente 1 resta intatta sul disco: il logout non la cancella.
		expect(localStorage.getItem('vaulty:vault-idle:timeout-minutes:user-1')).toBe('5');
	});

	// Il percorso esatto del bug segnalato: ricaricamento della pagina, il valore vero arriva
	// dopo, l'utente salva senza toccare il campo. Il valore persistito non deve cambiare.
	it('un salvataggio che non tocca il campo non riscrive il default sopra la scelta dell\'utente', async () => {
		vi.stubGlobal(
			'localStorage',
			fakeLocalStorage({ 'vaulty:vault-idle:timeout-minutes:user-1': '5' })
		);
		const { vaultIdlePrefs } = await import('./vault-idle-prefs.svelte');
		vaultIdlePrefs.loadForUser('user-1');

		// Quello che la pagina Impostazioni rimanda indietro ora è il valore dello store, non
		// più una fotografia presa prima di loadForUser().
		vaultIdlePrefs.setMinutes(Number(String(vaultIdlePrefs.minutes)));

		expect(localStorage.getItem('vaulty:vault-idle:timeout-minutes:user-1')).toBe('5');
	});
});

describe('VaultIdlePrefs — loadForUser', () => {
	it('legge il valore già persistito per quello specifico utente', async () => {
		vi.stubGlobal(
			'localStorage',
			fakeLocalStorage({ 'vaulty:vault-idle:timeout-minutes:user-1': '10' })
		);
		const { vaultIdlePrefs } = await import('./vault-idle-prefs.svelte');
		vaultIdlePrefs.loadForUser('user-1');
		expect(vaultIdlePrefs.minutes).toBe(10);
	});

	it('due utenti diversi sullo stesso browser hanno preferenze indipendenti (bug reale corretto)', async () => {
		vi.stubGlobal('localStorage', fakeLocalStorage());
		const { vaultIdlePrefs } = await import('./vault-idle-prefs.svelte');

		vaultIdlePrefs.loadForUser('user-1');
		vaultIdlePrefs.setMinutes(1);
		expect(vaultIdlePrefs.minutes).toBe(1);

		// Switch a un secondo utente sullo stesso browser: non deve vedere il valore di user-1.
		vaultIdlePrefs.loadForUser('user-2');
		expect(vaultIdlePrefs.minutes).toBe(30);

		// Tornando a user-1, il suo valore resta quello che aveva scelto.
		vaultIdlePrefs.loadForUser('user-1');
		expect(vaultIdlePrefs.minutes).toBe(1);
	});

	it('con userId null (nessun login) ricade sul default', async () => {
		vi.stubGlobal('localStorage', fakeLocalStorage());
		const { vaultIdlePrefs } = await import('./vault-idle-prefs.svelte');
		vaultIdlePrefs.loadForUser('user-1');
		vaultIdlePrefs.setMinutes(5);
		vaultIdlePrefs.loadForUser(null);
		expect(vaultIdlePrefs.minutes).toBe(30);
	});

	it('un valore non numerico o < 1 persistito ricade sul default, mai un errore', async () => {
		vi.stubGlobal(
			'localStorage',
			fakeLocalStorage({ 'vaulty:vault-idle:timeout-minutes:user-1': 'qualcosa-a-caso' })
		);
		const { vaultIdlePrefs } = await import('./vault-idle-prefs.svelte');
		vaultIdlePrefs.loadForUser('user-1');
		expect(vaultIdlePrefs.minutes).toBe(30);
	});
});

describe('VaultIdlePrefs — scrittura', () => {
	beforeEach(() => {
		vi.stubGlobal('localStorage', fakeLocalStorage());
	});

	it('setMinutes aggiorna lo stato e persiste sotto la chiave dell\'utente corrente', async () => {
		const { vaultIdlePrefs } = await import('./vault-idle-prefs.svelte');
		vaultIdlePrefs.loadForUser('user-1');
		vaultIdlePrefs.setMinutes(5);
		expect(vaultIdlePrefs.minutes).toBe(5);
		expect(localStorage.getItem('vaulty:vault-idle:timeout-minutes:user-1')).toBe('5');
	});

	it('senza un utente caricato, setMinutes aggiorna solo lo stato in memoria (nessuna chiave da scrivere)', async () => {
		const { vaultIdlePrefs } = await import('./vault-idle-prefs.svelte');
		vaultIdlePrefs.setMinutes(5);
		expect(vaultIdlePrefs.minutes).toBe(5);
		expect(localStorage.length).toBe(0);
	});

	it('setMinutes con un valore non valido (< 1, NaN) non cambia nulla', async () => {
		const { vaultIdlePrefs } = await import('./vault-idle-prefs.svelte');
		vaultIdlePrefs.loadForUser('user-1');
		vaultIdlePrefs.setMinutes(0);
		expect(vaultIdlePrefs.minutes).toBe(30);
		vaultIdlePrefs.setMinutes(Number.NaN);
		expect(vaultIdlePrefs.minutes).toBe(30);
	});
});

describe('VaultIdlePrefs — degrado senza localStorage', () => {
	it('con localStorage assente, loadForUser non lancia e usa il default', async () => {
		vi.stubGlobal('localStorage', undefined);
		const { vaultIdlePrefs } = await import('./vault-idle-prefs.svelte');
		expect(() => vaultIdlePrefs.loadForUser('user-1')).not.toThrow();
		expect(vaultIdlePrefs.minutes).toBe(30);
	});

	it('con localStorage che lancia su ogni chiamata, setMinutes aggiorna comunque lo stato in memoria', async () => {
		vi.stubGlobal('localStorage', {
			getItem: () => {
				throw new Error('non disponibile');
			},
			setItem: () => {
				throw new Error('non disponibile');
			}
		});
		const { vaultIdlePrefs } = await import('./vault-idle-prefs.svelte');
		vaultIdlePrefs.loadForUser('user-1');
		expect(() => vaultIdlePrefs.setMinutes(5)).not.toThrow();
		expect(vaultIdlePrefs.minutes).toBe(5);
	});
});
