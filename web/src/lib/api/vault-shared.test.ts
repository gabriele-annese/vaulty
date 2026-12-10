import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// #lib/state/session.svelte.ts importa a sua volta #lib/api/me (Task B, non ancora scritto
// al momento di questo test): lo sostituiamo con uno stub minimo così il test di questo
// modulo non dipende da un file che altri task stanno scrivendo in parallelo. Il contratto
// che ci interessa è solo `session.user?.csrf_token`, usato dalle mutazioni.
vi.mock('#lib/state/session.svelte.ts', () => ({
	session: { user: { csrf_token: 'csrf-test-token' } as { csrf_token: string } | null }
}));

import { session } from '#lib/state/session.svelte.ts';
import {
	createItem,
	decodeItemContent,
	deleteItem,
	encodeItemContent,
	getItem,
	listItems,
	updateItem,
	type VaultItemContent
} from './vault-shared';

function jsonResponse(body: unknown, status = 200): Response {
	return new Response(JSON.stringify(body), {
		status,
		headers: { 'Content-Type': 'application/json' }
	});
}

describe('encodeItemContent / decodeItemContent', () => {
	const vectors: VaultItemContent[] = [
		{ t: 'text', title: 'Nota', d: 'ciao vault' },
		{ t: 'file', title: 'Config', n: 'kubeconfig.yaml', m: 'application/x-yaml', d: 'YWJj' }
	];

	it.each(vectors)('round-trip per $t', (content) => {
		const bytes = encodeItemContent(content);
		expect(decodeItemContent(bytes)).toEqual(content);
	});

	it('serializza in JSON compatto (senza spazi)', () => {
		const bytes = encodeItemContent({ t: 'text', title: 'x', d: 'y' });
		const json = new TextDecoder().decode(bytes);
		expect(json).toBe('{"t":"text","title":"x","d":"y"}');
	});

	it('rifiuta un JSON malformato', () => {
		expect(() => decodeItemContent(new TextEncoder().encode('{non json'))).toThrow();
	});

	it('rifiuta un contenuto con "t" non riconosciuto', () => {
		expect(() => decodeItemContent(new TextEncoder().encode('{"t":"credenziale"}'))).toThrow();
	});

	it('rifiuta un contenuto "text" senza i campi richiesti', () => {
		expect(() => decodeItemContent(new TextEncoder().encode('{"t":"text"}'))).toThrow();
	});
});

describe('CRUD elementi (fetch mockata)', () => {
	const RAW_ITEM = {
		id: 'item-1',
		vault_id: 'vault-1',
		key_version: 2,
		ciphertext: 'vi1.AAAA',
		created_by: 'user-1',
		created_at: '2026-01-01T00:00:00Z',
		updated_at: '2026-01-02T00:00:00Z'
	};
	const MAPPED_ITEM = {
		id: 'item-1',
		vaultId: 'vault-1',
		keyVersion: 2,
		ciphertext: 'vi1.AAAA',
		createdBy: 'user-1',
		createdAt: '2026-01-01T00:00:00Z',
		updatedAt: '2026-01-02T00:00:00Z'
	};

	beforeEach(() => {
		vi.stubGlobal('fetch', vi.fn());
	});

	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it('listItems mappa snake_case -> camelCase', async () => {
		vi.mocked(fetch).mockResolvedValueOnce(jsonResponse({ items: [RAW_ITEM] }));
		const items = await listItems('/api/vault/personal');
		expect(items).toEqual([MAPPED_ITEM]);
		expect(fetch).toHaveBeenCalledWith(
			'/api/vault/personal/items',
			expect.objectContaining({ credentials: 'same-origin' })
		);
	});

	it('getItem ritorna null su 404', async () => {
		vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 404 }));
		expect(await getItem('/api/vault/personal', 'missing')).toBeNull();
	});

	it('getItem propaga un elemento trovato', async () => {
		vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(RAW_ITEM));
		expect(await getItem('/api/vault/personal', 'item-1')).toEqual(MAPPED_ITEM);
	});

	it('createItem manda key_version e ciphertext, con l\'header CSRF', async () => {
		vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(RAW_ITEM, 201));
		const created = await createItem('/api/vault/personal', 2, 'vi1.AAAA');
		expect(created).toEqual(MAPPED_ITEM);

		const [, init] = vi.mocked(fetch).mock.calls[0];
		expect(init?.method).toBe('POST');
		expect(init?.headers).toMatchObject({ 'X-Vaulty-CSRF': 'csrf-test-token' });
		expect(JSON.parse(init?.body as string)).toEqual({ ciphertext: 'vi1.AAAA', key_version: 2 });
	});

	it('updateItem manda una PATCH con CSRF e non ritorna nulla', async () => {
		vi.mocked(fetch).mockResolvedValueOnce(jsonResponse({ status: 'ok' }));
		await expect(updateItem('/api/vault/personal', 'item-1', 3, 'vi1.BBBB')).resolves.toBeUndefined();
		const [url, init] = vi.mocked(fetch).mock.calls[0];
		expect(url).toBe('/api/vault/personal/items/item-1');
		expect(init?.method).toBe('PATCH');
	});

	it('deleteItem manda una DELETE con CSRF', async () => {
		vi.mocked(fetch).mockResolvedValueOnce(jsonResponse({ status: 'ok' }));
		await deleteItem('/api/vault/personal', 'item-1');
		const [, init] = vi.mocked(fetch).mock.calls[0];
		expect(init?.method).toBe('DELETE');
		expect(init?.headers).toMatchObject({ 'X-Vaulty-CSRF': 'csrf-test-token' });
	});

	it('una risposta HTTP non ok diventa un errore generico (nessun dettaglio tecnico)', async () => {
		vi.mocked(fetch).mockResolvedValueOnce(new Response('boom', { status: 500 }));
		await expect(listItems('/api/vault/personal')).rejects.toThrow(
			/Non è stato possibile completare la richiesta/
		);
	});

	it('un fallimento di rete diventa lo stesso errore generico', async () => {
		vi.mocked(fetch).mockRejectedValueOnce(new Error('network down'));
		await expect(listItems('/api/vault/personal')).rejects.toThrow(
			/Non è stato possibile completare la richiesta/
		);
	});

	it('usa un csrf_token vuoto se la sessione non ha un utente', async () => {
		// Ripristina lo stub di sessione per questo singolo caso, poi lo rimette a posto.
		const original = session.user;
		session.user = null;
		vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(RAW_ITEM, 201));
		await createItem('/api/vault/personal', 1, 'vi1.CCCC');
		const [, init] = vi.mocked(fetch).mock.calls[0];
		expect(init?.headers).toMatchObject({ 'X-Vaulty-CSRF': '' });
		session.user = original;
	});
});
