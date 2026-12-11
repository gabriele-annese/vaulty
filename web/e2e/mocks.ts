import type { Page } from '@playwright/test';

// Helper di mocking condivisi tra gli scenari E2E (D15, .plan/DECISIONS.md: rete
// intercettata con page.route(), mai uno stack Postgres/Redis/Keycloak reale — quello
// arriva in Fase 4). Ogni funzione registra una singola rotta, componibile liberamente in
// ogni test: evita di dover ripetere lo stesso fetch-mock in più file.

export interface MockUser {
	user_id: string;
	email: string;
	is_company_member: boolean;
	csrf_token: string;
}

export const DEFAULT_USER: MockUser = {
	user_id: '11111111-1111-1111-1111-111111111111',
	email: 'alice@example.com',
	is_company_member: false,
	csrf_token: 'csrf-test-token'
};

/** Mocka GET /api/me: autenticato con `user`, o anonimo (401) se `user` è null. */
export async function mockMe(page: Page, user: MockUser | null): Promise<void> {
	await page.route('**/api/me', async (route) => {
		if (user === null) {
			await route.fulfill({ status: 401, contentType: 'application/json', body: '{}' });
			return;
		}
		await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(user) });
	});
}

/**
 * Mocka GET /api/me/identity: 404 (nessuna identità ancora, flusso "primo accesso") se
 * `identity` è null, altrimenti 200 con quell'identità.
 */
export async function mockIdentity(
	page: Page,
	identity: { public_key: string; encrypted_private_key: string } | null
): Promise<void> {
	await page.route('**/api/me/identity', async (route) => {
		if (route.request().method() !== 'GET') {
			await route.continue();
			return;
		}
		if (identity === null) {
			await route.fulfill({ status: 404, contentType: 'application/json', body: '{}' });
			return;
		}
		await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(identity) });
	});
}

/**
 * Mocka l'intero ciclo di vita di un segreto temporaneo (POST /api/secrets + POST
 * /api/secrets/{id}/reveal), con stato condiviso in chiusura: la creazione salva il
 * payload cifrato ESATTAMENTE come l'ha prodotto il client (cifratura vera, solo il
 * trasporto è finto), e la prima reveal lo consuma per davvero SOLO se il segreto è stato
 * creato con burn_after_read:true (il default, anche quando il campo è assente dal body —
 * stessa interpretazione di internal/api/secrets.go::createReq.BurnAfterRead) — una
 * seconda reveal sullo stesso id risponde 404 in quel caso, esattamente come farebbe il
 * server reale. Con burn_after_read:false il segreto resta leggibile da più reveal.
 */
export async function mockSecretsLifecycle(page: Page): Promise<void> {
	let nextId = 1;
	const store = new Map<string, { payload: string; burn: boolean }>();

	await page.route('**/api/secrets', async (route) => {
		if (route.request().method() !== 'POST') {
			await route.continue();
			return;
		}
		const body = route.request().postDataJSON() as {
			payload: string;
			ttl_seconds: number;
			burn_after_read?: boolean;
		};
		const id = `secret-${nextId++}`;
		store.set(id, { payload: body.payload, burn: body.burn_after_read ?? true });
		await route.fulfill({
			status: 201,
			contentType: 'application/json',
			body: JSON.stringify({
				id,
				expires_at: new Date(Date.now() + body.ttl_seconds * 1000).toISOString()
			})
		});
	});

	await page.route('**/api/secrets/*/reveal', async (route) => {
		const url = new URL(route.request().url());
		const id = url.pathname.split('/')[3]; // /api/secrets/{id}/reveal
		const entry = store.get(id);
		if (entry === undefined) {
			await route.fulfill({ status: 404, contentType: 'application/json', body: '{}' });
			return;
		}
		if (entry.burn) {
			store.delete(id); // consumato: una seconda reveal deve dare 404, come il server reale
		}
		await route.fulfill({
			status: 200,
			contentType: 'application/json',
			body: JSON.stringify({ payload: entry.payload })
		});
	});
}
