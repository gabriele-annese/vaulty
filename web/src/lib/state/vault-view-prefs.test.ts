import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// localStorage non esiste in questo ambiente di test (Vitest gira in Node senza jsdom né
// --localstorage-file, verificato: l'identificatore è undefined) — esattamente il caso
// "non disponibile" che questo modulo deve gestire senza lanciare, e la ragione per cui
// ogni test qui sotto fornisce un proprio finto localStorage con vi.stubGlobal.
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

describe('VaultViewPrefs — lettura iniziale', () => {
	it('senza nulla in localStorage, parte da "list" e nessuna cartella ricordata', async () => {
		vi.stubGlobal('localStorage', fakeLocalStorage());
		const { vaultViewPrefs } = await import('./vault-view-prefs.svelte');
		expect(vaultViewPrefs.personalViewMode).toBe('list');
		expect(vaultViewPrefs.companyViewMode).toBe('list');
		expect(vaultViewPrefs.personalLastFolderId).toBeNull();
		expect(vaultViewPrefs.companyLastFolderId).toBeNull();
	});

	it('legge la modalità e la cartella già persistite, separate per vault', async () => {
		vi.stubGlobal(
			'localStorage',
			fakeLocalStorage({
				'vaulty:vault-view:personal:mode': 'grid',
				'vaulty:vault-view:personal:last-folder': 'folder-1',
				'vaulty:vault-view:company:mode': 'list',
				'vaulty:vault-view:company:last-folder': 'folder-2'
			})
		);
		const { vaultViewPrefs } = await import('./vault-view-prefs.svelte');
		expect(vaultViewPrefs.personalViewMode).toBe('grid');
		expect(vaultViewPrefs.personalLastFolderId).toBe('folder-1');
		expect(vaultViewPrefs.companyViewMode).toBe('list');
		expect(vaultViewPrefs.companyLastFolderId).toBe('folder-2');
	});

	it('un valore non riconosciuto per la modalità ricade su "list", mai un errore', async () => {
		vi.stubGlobal('localStorage', fakeLocalStorage({ 'vaulty:vault-view:personal:mode': 'qualcosa-a-caso' }));
		const { vaultViewPrefs } = await import('./vault-view-prefs.svelte');
		expect(vaultViewPrefs.personalViewMode).toBe('list');
	});
});

describe('VaultViewPrefs — scrittura', () => {
	beforeEach(() => {
		vi.stubGlobal('localStorage', fakeLocalStorage());
	});

	it('setPersonalViewMode aggiorna lo stato e persiste, senza toccare companyViewMode', async () => {
		const { vaultViewPrefs } = await import('./vault-view-prefs.svelte');
		vaultViewPrefs.setPersonalViewMode('grid');
		expect(vaultViewPrefs.personalViewMode).toBe('grid');
		expect(vaultViewPrefs.companyViewMode).toBe('list');
		expect(localStorage.getItem('vaulty:vault-view:personal:mode')).toBe('grid');
	});

	it('setPersonalLastFolderId con null rimuove la chiave invece di scrivere la stringa "null"', async () => {
		const { vaultViewPrefs } = await import('./vault-view-prefs.svelte');
		vaultViewPrefs.setPersonalLastFolderId('folder-9');
		expect(localStorage.getItem('vaulty:vault-view:personal:last-folder')).toBe('folder-9');

		vaultViewPrefs.setPersonalLastFolderId(null);
		expect(vaultViewPrefs.personalLastFolderId).toBeNull();
		expect(localStorage.getItem('vaulty:vault-view:personal:last-folder')).toBeNull();
	});

	it('setCompanyViewMode/setCompanyLastFolderId sono indipendenti dal personale', async () => {
		const { vaultViewPrefs } = await import('./vault-view-prefs.svelte');
		vaultViewPrefs.setCompanyViewMode('grid');
		vaultViewPrefs.setCompanyLastFolderId('azienda-1');
		expect(vaultViewPrefs.personalViewMode).toBe('list');
		expect(vaultViewPrefs.personalLastFolderId).toBeNull();
		expect(vaultViewPrefs.companyViewMode).toBe('grid');
		expect(vaultViewPrefs.companyLastFolderId).toBe('azienda-1');
	});
});

describe('VaultViewPrefs — degrado senza localStorage', () => {
	it('con localStorage assente, la lettura iniziale non lancia e usa i default', async () => {
		vi.stubGlobal('localStorage', undefined);
		const { vaultViewPrefs } = await import('./vault-view-prefs.svelte');
		expect(vaultViewPrefs.personalViewMode).toBe('list');
		expect(vaultViewPrefs.personalLastFolderId).toBeNull();
	});

	it('con localStorage che lancia su ogni chiamata, i setter aggiornano comunque lo stato in memoria', async () => {
		vi.stubGlobal('localStorage', {
			getItem: () => {
				throw new Error('non disponibile');
			},
			setItem: () => {
				throw new Error('non disponibile');
			},
			removeItem: () => {
				throw new Error('non disponibile');
			}
		});
		const { vaultViewPrefs } = await import('./vault-view-prefs.svelte');
		expect(() => vaultViewPrefs.setPersonalViewMode('grid')).not.toThrow();
		expect(vaultViewPrefs.personalViewMode).toBe('grid'); // lo stato in memoria vince comunque
	});
});
