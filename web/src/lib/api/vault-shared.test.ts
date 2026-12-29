import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// #lib/state/session.svelte.ts importa a sua volta #lib/api/me (Task B, non ancora scritto
// al momento di questo test): lo sostituiamo con uno stub minimo così il test di questo
// modulo non dipende da un file che altri task stanno scrivendo in parallelo. Il contratto
// che ci interessa è solo `session.user?.csrf_token`, usato dalle mutazioni.
vi.mock('#lib/state/session.svelte.ts', () => ({
	session: { user: { csrf_token: 'csrf-test-token' } as { csrf_token: string } | null }
}));

import { InvalidPayloadError } from '#lib/crypto/crypto.ts';
import { session } from '#lib/state/session.svelte.ts';
import {
	createItem,
	createItemWithRealId,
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
		{ t: 'file', title: 'Config', n: 'kubeconfig.yaml', m: 'application/x-yaml', d: 'YWJj' },
		{
			t: 'credential',
			title: 'Sito di prova',
			username: 'mario.rossi',
			password: 'S3gr3t0!',
			url: 'https://example.com/login'
		}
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

	it('round-trip "credential" con username/password/url tutti vuoti (solo il titolo è obbligatorio)', () => {
		const content: VaultItemContent = {
			t: 'credential',
			title: 'Solo titolo',
			username: '',
			password: '',
			url: ''
		};
		const bytes = encodeItemContent(content);
		expect(decodeItemContent(bytes)).toEqual(content);
	});

	it('rifiuta un contenuto "credential" senza i campi richiesti', () => {
		expect(() =>
			decodeItemContent(new TextEncoder().encode('{"t":"credential","title":"x"}'))
		).toThrow();
	});

	it('round-trip con folderId/tags presenti', () => {
		const content: VaultItemContent = {
			t: 'text',
			title: 'Nota',
			d: 'ciao vault',
			folderId: 'folder-1',
			tags: ['lavoro', 'urgente']
		};
		const bytes = encodeItemContent(content);
		expect(decodeItemContent(bytes)).toEqual(content);
	});

	it('round-trip del registro cartelle ("folders")', () => {
		const content: VaultItemContent = {
			t: 'folders',
			tree: [
				{ id: 'b', name: 'Clienti', parentId: 'a' },
				{ id: 'a', name: 'Lavoro', parentId: null }
			]
		};
		const bytes = encodeItemContent(content);
		// L'ordine nel ciphertext è stabile (per id), ma decodeItemContent non deve
		// imporre nessun ordine specifico al chiamante: toEqual su array NON ignora
		// l'ordine, quindi confrontiamo come insieme.
		const decoded = decodeItemContent(bytes);
		expect(decoded.t).toBe('folders');
		if (decoded.t === 'folders') {
			expect(decoded.tree).toEqual(expect.arrayContaining(content.tree));
			expect(decoded.tree).toHaveLength(content.tree.length);
		}
	});

	it('non scrive mai folderId/tags quando assenti o vuoti (retrocompatibilità di dimensione/forma)', () => {
		const bytes = encodeItemContent({ t: 'text', title: 'x', d: 'y', folderId: '', tags: [] });
		expect(new TextDecoder().decode(bytes)).toBe('{"t":"text","title":"x","d":"y"}');
	});

	it('decodifica un elemento salvato PRIMA di folderId/tags (retrocompatibilità)', () => {
		// Esattamente la forma scritta da questo codice prima di questa modifica: nessuna
		// chiave folderId/tags nel JSON. Deve continuare a decodificare, con entrambi i
		// campi undefined — questo è il test che protegge più direttamente gli elementi
		// già salvati nel vault di un utente reale.
		const legacy = '{"t":"text","title":"Vecchio elemento","d":"contenuto"}';
		const decoded = decodeItemContent(new TextEncoder().encode(legacy));
		expect(decoded).toEqual({ t: 'text', title: 'Vecchio elemento', d: 'contenuto' });
		if (decoded.t === 'text') {
			expect(decoded.folderId).toBeUndefined();
			expect(decoded.tags).toBeUndefined();
		}
	});

	it('rifiuta un folderId presente ma non stringa', () => {
		expect(() =>
			decodeItemContent(new TextEncoder().encode('{"t":"text","title":"x","d":"y","folderId":42}'))
		).toThrow();
	});

	it('rifiuta un tags presente ma non array di stringhe', () => {
		expect(() =>
			decodeItemContent(
				new TextEncoder().encode('{"t":"text","title":"x","d":"y","tags":["ok",1]}')
			)
		).toThrow();
	});

	it('rifiuta un registro "folders" con un nodo malformato', () => {
		expect(() =>
			decodeItemContent(
				new TextEncoder().encode('{"t":"folders","tree":[{"id":"a","name":"x"}]}') // parentId mancante
			)
		).toThrow();
	});
});

describe('createItemWithRealId', () => {
	beforeEach(() => {
		vi.stubGlobal('fetch', vi.fn());
	});
	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it('se il server assegna lo stesso id del placeholder, non ri-cifra né aggiorna', async () => {
		const encryptFor = vi.fn(async (itemId: string) => `vi1.enc-${itemId}`);
		// L'id placeholder è generato da crypto.randomUUID() dentro createItemWithRealId,
		// quindi non possiamo conoscerlo in anticipo per scrivere una risposta statica:
		// questa implementazione rilegge il body appena ricevuto e rispecchia SEMPRE
		// l'id placeholder usato davvero da questa chiamata — l'unico modo corretto di
		// simulare "il server conferma lo stesso id" senza indovinare un UUID a mano.
		vi.mocked(fetch).mockImplementation(async (_url, init) => {
			const body = JSON.parse(init!.body as string) as { ciphertext: string };
			const id = body.ciphertext.replace('vi1.enc-', '');
			return jsonResponse(
				{
					id,
					vault_id: 'vault-1',
					key_version: 1,
					ciphertext: body.ciphertext,
					created_by: 'user-1',
					created_at: '2026-01-01T00:00:00Z',
					updated_at: '2026-01-01T00:00:00Z'
				},
				201
			);
		});

		const result = await createItemWithRealId('/api/vault/personal', 1, encryptFor);
		expect(encryptFor).toHaveBeenCalledTimes(1); // niente seconda cifratura
		expect(result.id).toBe(encryptFor.mock.calls[0][0]);
	});

	it('se il server assegna un id diverso, ri-cifra con quello vero e chiama updateItem', async () => {
		const encryptFor = vi.fn(async (itemId: string) => `vi1.enc-${itemId}`);
		vi.mocked(fetch)
			// createItem: il server risponde con un id DIVERSO dal placeholder, sempre.
			.mockResolvedValueOnce(
				jsonResponse(
					{
						id: 'server-assigned-id',
						vault_id: 'vault-1',
						key_version: 1,
						ciphertext: 'vi1.enc-placeholder',
						created_by: 'user-1',
						created_at: '2026-01-01T00:00:00Z',
						updated_at: '2026-01-01T00:00:00Z'
					},
					201
				)
			)
			// updateItem: la seconda cifratura con l'id reale.
			.mockResolvedValueOnce(jsonResponse({ status: 'ok' }));

		const result = await createItemWithRealId('/api/vault/personal', 1, encryptFor);

		expect(encryptFor).toHaveBeenCalledTimes(2); // placeholder + id reale
		expect(encryptFor.mock.calls[1][0]).toBe('server-assigned-id');
		expect(result.id).toBe('server-assigned-id');
		expect(result.ciphertext).toBe('vi1.enc-server-assigned-id');

		const [updateUrl, updateInit] = vi.mocked(fetch).mock.calls[1];
		expect(updateUrl).toBe('/api/vault/personal/items/server-assigned-id');
		expect(updateInit?.method).toBe('PATCH');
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

// --- D40: campo `note` opzionale sulle credenziali (import/export CSV) ---------------
describe('credenziale con nota', () => {
	it('fa il giro completo conservando la nota', () => {
		const content: VaultItemContent = {
			t: 'credential',
			title: 'Posta',
			username: 'mario',
			password: 'segreta',
			url: 'https://esempio.it',
			note: 'Domanda di sicurezza: il nome del gatto'
		};
		expect(decodeItemContent(encodeItemContent(content))).toEqual(content);
	});

	it('una credenziale senza nota produce gli stessi byte di prima: nessun campo in più', () => {
		const senzaNota: VaultItemContent = {
			t: 'credential',
			title: 'Posta',
			username: 'mario',
			password: 'segreta',
			url: 'https://esempio.it'
		};
		const json = new TextDecoder().decode(encodeItemContent(senzaNota));
		expect(json).toBe('{"t":"credential","title":"Posta","username":"mario","password":"segreta","url":"https://esempio.it"}');
		expect(json).not.toContain('note');
	});

	it('una nota vuota non finisce nel ciphertext', () => {
		const json = new TextDecoder().decode(
			encodeItemContent({
				t: 'credential',
				title: 'x',
				username: '',
				password: 'p',
				url: '',
				note: ''
			})
		);
		expect(json).not.toContain('note');
	});

	it('la nota sta fra url e folderId, nell’ordine fisso dei campi', () => {
		const json = new TextDecoder().decode(
			encodeItemContent({
				t: 'credential',
				title: 'x',
				username: 'u',
				password: 'p',
				url: 'https://esempio.it',
				note: 'n',
				folderId: 'f1',
				tags: ['a']
			})
		);
		expect(json).toBe(
			'{"t":"credential","title":"x","username":"u","password":"p","url":"https://esempio.it","note":"n","folderId":"f1","tags":["a"]}'
		);
	});

	it('legge una credenziale vecchia, salvata prima che la nota esistesse', () => {
		const vecchia = new TextEncoder().encode(
			'{"t":"credential","title":"Posta","username":"mario","password":"segreta","url":"https://esempio.it"}'
		);
		const decoded = decodeItemContent(vecchia);
		expect(decoded).toEqual({
			t: 'credential',
			title: 'Posta',
			username: 'mario',
			password: 'segreta',
			url: 'https://esempio.it'
		});
		expect('note' in decoded).toBe(false);
	});

	it('rifiuta una nota di tipo sbagliato invece di scartarla in silenzio', () => {
		const rotta = new TextEncoder().encode(
			'{"t":"credential","title":"x","username":"u","password":"p","url":"","note":42}'
		);
		expect(() => decodeItemContent(rotta)).toThrow(InvalidPayloadError);
	});
});
