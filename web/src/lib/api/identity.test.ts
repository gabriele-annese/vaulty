import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { changePassphrase, getIdentity, putIdentity } from './identity';
import { session } from '#lib/state/session.svelte.ts';

function fakeRes(status: number, body?: unknown): Response {
	return {
		status,
		ok: status >= 200 && status < 300,
		json: async () => body,
		text: async () => JSON.stringify(body ?? {})
	} as Response;
}

describe('getIdentity', () => {
	let fetchMock: ReturnType<typeof vi.fn>;

	beforeEach(() => {
		fetchMock = vi.fn();
		vi.stubGlobal('fetch', fetchMock);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it('200 → mappa public_key/encrypted_private_key in camelCase', async () => {
		fetchMock.mockResolvedValueOnce(
			fakeRes(200, { public_key: 'pub', encrypted_private_key: 'pk1.xxx' })
		);

		const result = await getIdentity();

		expect(result).toEqual({ publicKey: 'pub', encryptedPrivateKey: 'pk1.xxx' });
		expect(fetchMock).toHaveBeenCalledWith('/api/me/identity', { credentials: 'same-origin' });
	});

	it('404 → null (nessuna identità impostata, non è un errore)', async () => {
		fetchMock.mockResolvedValueOnce(fakeRes(404));

		await expect(getIdentity()).resolves.toBeNull();
	});

	it('altro status (es. 500) → lancia un errore generico', async () => {
		fetchMock.mockResolvedValueOnce(fakeRes(500));
		const consoleErr = vi.spyOn(console, 'error').mockImplementation(() => {});

		await expect(getIdentity()).rejects.toThrow();

		consoleErr.mockRestore();
	});

	it('errore di rete → lancia un errore generico', async () => {
		fetchMock.mockRejectedValueOnce(new Error('rete assente'));
		const consoleErr = vi.spyOn(console, 'error').mockImplementation(() => {});

		await expect(getIdentity()).rejects.toThrow();

		consoleErr.mockRestore();
	});
});

describe('putIdentity', () => {
	let fetchMock: ReturnType<typeof vi.fn>;

	beforeEach(() => {
		fetchMock = vi.fn();
		vi.stubGlobal('fetch', fetchMock);
		session.user = {
			user_id: 'u1',
			email: 'persona@esempio.it',
			is_company_member: false,
			csrf_token: 'il-mio-csrf'
		};
	});

	afterEach(() => {
		session.clear();
		vi.unstubAllGlobals();
	});

	it('manda PUT con CSRF e body snake_case, risolve su successo (201)', async () => {
		fetchMock.mockResolvedValueOnce(fakeRes(201, { status: 'ok' }));

		await expect(putIdentity('pub', 'pk1.xxx')).resolves.toBeUndefined();

		expect(fetchMock).toHaveBeenCalledWith('/api/me/identity', {
			method: 'PUT',
			credentials: 'same-origin',
			headers: { 'Content-Type': 'application/json', 'X-Vaulty-CSRF': 'il-mio-csrf' },
			body: JSON.stringify({ public_key: 'pub', encrypted_private_key: 'pk1.xxx' })
		});
	});

	it('409 → messaggio dedicato "identità già impostata", non il generico', async () => {
		fetchMock.mockResolvedValueOnce(fakeRes(409));

		await expect(putIdentity('pub', 'pk1.xxx')).rejects.toThrow(/già/);
	});

	it('altro status non-ok → errore generico', async () => {
		fetchMock.mockResolvedValueOnce(fakeRes(500));
		const consoleErr = vi.spyOn(console, 'error').mockImplementation(() => {});

		await expect(putIdentity('pub', 'pk1.xxx')).rejects.toThrow();

		consoleErr.mockRestore();
	});
});

describe('changePassphrase', () => {
	let fetchMock: ReturnType<typeof vi.fn>;

	beforeEach(() => {
		fetchMock = vi.fn();
		vi.stubGlobal('fetch', fetchMock);
		session.user = {
			user_id: 'u1',
			email: 'persona@esempio.it',
			is_company_member: false,
			csrf_token: 'il-mio-csrf'
		};
	});

	afterEach(() => {
		session.clear();
		vi.unstubAllGlobals();
	});

	it('manda PUT a /api/me/identity/passphrase con CSRF e il solo blob nuovo', async () => {
		fetchMock.mockResolvedValueOnce(fakeRes(200, { status: 'ok' }));

		await expect(changePassphrase('pk1.nuovo')).resolves.toBeUndefined();

		expect(fetchMock).toHaveBeenCalledWith('/api/me/identity/passphrase', {
			method: 'PUT',
			credentials: 'same-origin',
			headers: { 'Content-Type': 'application/json', 'X-Vaulty-CSRF': 'il-mio-csrf' },
			body: JSON.stringify({ encrypted_private_key: 'pk1.nuovo' })
		});
	});

	it('404 → messaggio dedicato "nessun vault configurato", non il generico', async () => {
		fetchMock.mockResolvedValueOnce(fakeRes(404));

		await expect(changePassphrase('pk1.nuovo')).rejects.toThrow(/vault/);
	});

	it('altro status non-ok → errore generico', async () => {
		fetchMock.mockResolvedValueOnce(fakeRes(500));
		const consoleErr = vi.spyOn(console, 'error').mockImplementation(() => {});

		await expect(changePassphrase('pk1.nuovo')).rejects.toThrow();

		consoleErr.mockRestore();
	});
});
