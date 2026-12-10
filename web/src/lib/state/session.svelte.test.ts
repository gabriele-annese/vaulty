import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { session, SessionState, type SessionUser } from './session.svelte';
import { vaultKeys } from './vault-keys.svelte';

const USER: SessionUser = {
	user_id: 'u1',
	email: 'persona@esempio.it',
	is_company_member: false,
	csrf_token: 'il-mio-csrf'
};

// Risposta "duck-typed": il codice sotto test legge solo .status/.ok/.json()/.text(), non ha
// bisogno di un vero oggetto Response del fetch nativo.
function fakeRes(status: number, body?: unknown): Response {
	return {
		status,
		ok: status >= 200 && status < 300,
		json: async () => body,
		text: async () => JSON.stringify(body ?? {})
	} as Response;
}

describe('SessionState.refresh', () => {
	let fetchMock: ReturnType<typeof vi.fn>;

	beforeEach(() => {
		fetchMock = vi.fn();
		vi.stubGlobal('fetch', fetchMock);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it('200 → status authenticated, user popolato da /api/me', async () => {
		fetchMock.mockResolvedValueOnce(fakeRes(200, USER));

		const s = new SessionState();
		await s.refresh();

		expect(s.status).toBe('authenticated');
		expect(s.user).toEqual(USER);
		expect(fetchMock).toHaveBeenCalledWith('/api/me', { credentials: 'same-origin' });
	});

	it('401 → status anonymous, user null (nessun errore lanciato)', async () => {
		fetchMock.mockResolvedValueOnce(fakeRes(401));

		const s = new SessionState();
		await s.refresh();

		expect(s.status).toBe('anonymous');
		expect(s.user).toBeNull();
	});

	it('altro status (es. 500) → lancia, non lo confonde con anonymous', async () => {
		fetchMock.mockResolvedValueOnce(fakeRes(500));

		const s = new SessionState();
		await expect(s.refresh()).rejects.toThrow();
	});

	it('un errore di rete propaga comunque, non diventa silenziosamente anonymous', async () => {
		fetchMock.mockRejectedValueOnce(new Error('rete assente'));

		const s = new SessionState();
		await expect(s.refresh()).rejects.toThrow();
	});
});

describe('SessionState.ensureLoaded', () => {
	let fetchMock: ReturnType<typeof vi.fn>;

	beforeEach(() => {
		fetchMock = vi.fn();
		vi.stubGlobal('fetch', fetchMock);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it('chiama /api/me una sola volta anche con più chiamate sequenziali', async () => {
		fetchMock.mockResolvedValueOnce(fakeRes(401));

		const s = new SessionState();
		await s.ensureLoaded();
		await s.ensureLoaded();
		await s.ensureLoaded();

		expect(fetchMock).toHaveBeenCalledTimes(1);
	});

	it('deduplica chiamate concorrenti: nessuna doppia fetch se partono insieme', async () => {
		fetchMock.mockResolvedValueOnce(fakeRes(200, USER));

		const s = new SessionState();
		await Promise.all([s.ensureLoaded(), s.ensureLoaded(), s.ensureLoaded()]);

		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(s.status).toBe('authenticated');
	});

	it('clear() dopo un caricamento permette un nuovo ensureLoaded() che richiama fetch', async () => {
		fetchMock.mockResolvedValueOnce(fakeRes(200, USER));

		const s = new SessionState();
		await s.ensureLoaded();
		s.clear();

		expect(s.status).toBe('anonymous');
		expect(s.user).toBeNull();

		fetchMock.mockResolvedValueOnce(fakeRes(401));
		await s.ensureLoaded();

		expect(fetchMock).toHaveBeenCalledTimes(2);
	});
});

describe('SessionState.logout', () => {
	let fetchMock: ReturnType<typeof vi.fn>;
	let fakeWindow: { location: { href: string } };

	beforeEach(() => {
		fetchMock = vi.fn();
		vi.stubGlobal('fetch', fetchMock);
		fakeWindow = { location: { href: '' } };
		vi.stubGlobal('window', fakeWindow);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it('manda il CSRF della sessione corrente, azzera lo stato, blocca il vault e naviga a logout_url', async () => {
		fetchMock.mockResolvedValueOnce(fakeRes(200, USER)); // refresh iniziale
		fetchMock.mockResolvedValueOnce(fakeRes(200, { logout_url: 'https://keycloak.esempio.it/logout' }));

		vaultKeys.identityPrivateKey = new Uint8Array([1, 2, 3]);
		vaultKeys.personalVaultKey = new Uint8Array([4, 5, 6]);

		const s = new SessionState();
		await s.ensureLoaded();
		await s.logout();

		expect(fetchMock).toHaveBeenLastCalledWith('/auth/logout', {
			method: 'POST',
			credentials: 'same-origin',
			headers: { 'X-Vaulty-CSRF': USER.csrf_token }
		});
		expect(s.status).toBe('anonymous');
		expect(s.user).toBeNull();
		expect(fakeWindow.location.href).toBe('https://keycloak.esempio.it/logout');
		// Bug corretto (revisione di sicurezza indipendente di Fase 3):
		// logout() non azzerava mai le chiavi del vault in memoria.
		expect(vaultKeys.isUnlocked).toBe(false);
		expect(vaultKeys.identityPrivateKey).toBeNull();
		expect(vaultKeys.personalVaultKey).toBeNull();
	});

	it('se la richiesta di logout fallisce, azzera comunque lo stato, blocca il vault e torna a /login', async () => {
		fetchMock.mockResolvedValueOnce(fakeRes(401)); // refresh iniziale → anonymous
		fetchMock.mockRejectedValueOnce(new Error('rete assente'));
		const consoleErr = vi.spyOn(console, 'error').mockImplementation(() => {});

		vaultKeys.identityPrivateKey = new Uint8Array([1, 2, 3]);

		const s = new SessionState();
		await s.ensureLoaded();
		await s.logout();

		expect(s.status).toBe('anonymous');
		expect(fakeWindow.location.href).toBe('/login');
		expect(vaultKeys.isUnlocked).toBe(false);

		consoleErr.mockRestore();
	});
});

describe('session (singleton esportato)', () => {
	it('parte con status unknown e user null', () => {
		expect(session.status).toBe('unknown');
		expect(session.user).toBeNull();
	});
});
