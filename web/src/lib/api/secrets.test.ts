import { afterEach, describe, expect, it, vi } from 'vitest';

// #lib/state/session.svelte.ts è responsabilità di un altro task in scrittura in parallelo
// (vedi .plan/CONTRACTS.md, Fase 3): qui ci basta un oggetto `session` che esponga
// `user.csrf_token`, cioè l'unica cosa che secrets.ts legge da quel modulo.
let csrfToken: string | undefined = 'il-token-csrf';
vi.mock('#lib/state/session.svelte.ts', () => ({
	get session() {
		return { user: csrfToken === undefined ? null : { csrf_token: csrfToken } };
	}
}));

const { createSecret, revealSecret } = await import('./secrets');

describe('createSecret', () => {
	afterEach(() => {
		vi.unstubAllGlobals();
		csrfToken = 'il-token-csrf';
	});

	it('manda il body e l’header CSRF corretti, e interpreta la risposta 201', async () => {
		const fetchMock = vi.fn(async (_url: string, init?: RequestInit) => {
			expect(init?.method).toBe('POST');
			expect(init?.credentials).toBe('same-origin');
			const headers = init?.headers as Record<string, string>;
			expect(headers['Content-Type']).toBe('application/json');
			expect(headers['X-Vaulty-CSRF']).toBe('il-token-csrf');
			expect(JSON.parse(init!.body as string)).toEqual({
				payload: 'v1.abc',
				ttl_seconds: 86400,
				burn_after_read: true
			});
			return new Response(JSON.stringify({ id: 'xyz', expires_at: '2026-01-01T00:00:00Z' }), {
				status: 201
			});
		});
		vi.stubGlobal('fetch', fetchMock);

		const result = await createSecret('v1.abc', 86400);

		expect(result).toEqual({ id: 'xyz', expiresAt: '2026-01-01T00:00:00Z' });
		expect(fetchMock).toHaveBeenCalledWith('/api/secrets', expect.any(Object));
	});

	it('manda burn_after_read:false quando richiesto esplicitamente', async () => {
		const fetchMock = vi.fn(async (_url: string, init?: RequestInit) => {
			expect(JSON.parse(init!.body as string)).toEqual({
				payload: 'v1.abc',
				ttl_seconds: 86400,
				burn_after_read: false
			});
			return new Response(JSON.stringify({ id: 'xyz', expires_at: '2026-01-01T00:00:00Z' }), {
				status: 201
			});
		});
		vi.stubGlobal('fetch', fetchMock);

		await createSecret('v1.abc', 86400, false);
	});

	it('manda una stringa vuota come header CSRF se non c’è una sessione', async () => {
		csrfToken = undefined;
		const fetchMock = vi.fn(async (_url: string, init?: RequestInit) => {
			const headers = init?.headers as Record<string, string>;
			expect(headers['X-Vaulty-CSRF']).toBe('');
			return new Response(JSON.stringify({ error: 'non autenticato' }), { status: 401 });
		});
		vi.stubGlobal('fetch', fetchMock);

		await expect(createSecret('v1.abc', 86400)).rejects.toThrow();
	});

	it('propaga un errore leggibile su risposta non ok (es. 400 TTL non valido)', async () => {
		vi.stubGlobal(
			'fetch',
			vi.fn(async () => new Response(JSON.stringify({ error: 'TTL non valido' }), { status: 400 }))
		);

		await expect(createSecret('v1.abc', 0)).rejects.toThrow();
	});

	it('propaga un errore se la richiesta di rete fallisce', async () => {
		vi.stubGlobal(
			'fetch',
			vi.fn(async () => {
				throw new TypeError('network error');
			})
		);

		await expect(createSecret('v1.abc', 86400)).rejects.toThrow();
	});
});

describe('revealSecret', () => {
	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it('ritorna il payload su 200', async () => {
		vi.stubGlobal(
			'fetch',
			vi.fn(async (url: string, init?: RequestInit) => {
				expect(url).toBe('/api/secrets/abc123/reveal');
				expect(init?.method).toBe('POST');
				expect(init?.credentials).toBe('same-origin');
				return new Response(JSON.stringify({ payload: 'v1.segreto' }), { status: 200 });
			})
		);

		await expect(revealSecret('abc123')).resolves.toBe('v1.segreto');
	});

	it('ritorna null su 404 (segreto non disponibile, qualunque sia il motivo)', async () => {
		vi.stubGlobal(
			'fetch',
			vi.fn(async () => new Response(JSON.stringify({ error: 'non trovato' }), { status: 404 }))
		);

		await expect(revealSecret('abc123')).resolves.toBeNull();
	});

	it('propaga un errore su 500, per permettere un "riprova" distinto da "non c’è più"', async () => {
		vi.stubGlobal(
			'fetch',
			vi.fn(async () => new Response(JSON.stringify({ error: 'errore interno' }), { status: 500 }))
		);

		await expect(revealSecret('abc123')).rejects.toThrow();
	});

	it('propaga un errore se la richiesta di rete fallisce', async () => {
		vi.stubGlobal(
			'fetch',
			vi.fn(async () => {
				throw new TypeError('network error');
			})
		);

		await expect(revealSecret('abc123')).rejects.toThrow();
	});
});
