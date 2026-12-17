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

describe('VaultIdlePrefs — lettura iniziale', () => {
	it('senza nulla in localStorage, parte dal default di 30 minuti', async () => {
		vi.stubGlobal('localStorage', fakeLocalStorage());
		const { vaultIdlePrefs, DEFAULT_IDLE_TIMEOUT_MINUTES } = await import('./vault-idle-prefs.svelte');
		expect(vaultIdlePrefs.minutes).toBe(30);
		expect(DEFAULT_IDLE_TIMEOUT_MINUTES).toBe(30);
	});

	it('legge il valore già persistito', async () => {
		vi.stubGlobal('localStorage', fakeLocalStorage({ 'vaulty:vault-idle:timeout-minutes': '10' }));
		const { vaultIdlePrefs } = await import('./vault-idle-prefs.svelte');
		expect(vaultIdlePrefs.minutes).toBe(10);
	});

	it('un valore non numerico o < 1 ricade sul default, mai un errore', async () => {
		vi.stubGlobal('localStorage', fakeLocalStorage({ 'vaulty:vault-idle:timeout-minutes': 'qualcosa-a-caso' }));
		const { vaultIdlePrefs } = await import('./vault-idle-prefs.svelte');
		expect(vaultIdlePrefs.minutes).toBe(30);
	});
});

describe('VaultIdlePrefs — scrittura', () => {
	beforeEach(() => {
		vi.stubGlobal('localStorage', fakeLocalStorage());
	});

	it('setMinutes aggiorna lo stato e persiste', async () => {
		const { vaultIdlePrefs } = await import('./vault-idle-prefs.svelte');
		vaultIdlePrefs.setMinutes(5);
		expect(vaultIdlePrefs.minutes).toBe(5);
		expect(localStorage.getItem('vaulty:vault-idle:timeout-minutes')).toBe('5');
	});

	it('setMinutes con un valore non valido (< 1, NaN) non cambia nulla', async () => {
		const { vaultIdlePrefs } = await import('./vault-idle-prefs.svelte');
		vaultIdlePrefs.setMinutes(0);
		expect(vaultIdlePrefs.minutes).toBe(30);
		vaultIdlePrefs.setMinutes(Number.NaN);
		expect(vaultIdlePrefs.minutes).toBe(30);
	});
});

describe('VaultIdlePrefs — degrado senza localStorage', () => {
	it('con localStorage assente, la lettura iniziale non lancia e usa il default', async () => {
		vi.stubGlobal('localStorage', undefined);
		const { vaultIdlePrefs } = await import('./vault-idle-prefs.svelte');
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
		expect(() => vaultIdlePrefs.setMinutes(5)).not.toThrow();
		expect(vaultIdlePrefs.minutes).toBe(5);
	});
});
