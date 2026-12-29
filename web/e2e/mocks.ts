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

/**
 * Registra tutta la rete necessaria per entrare nel vault PERSONALE e vederlo popolato:
 * identità al primo accesso (la passphrase la digita il test dalla UI, così la cifratura è
 * quella vera del browser — vedi #lib/crypto/vault.ts, non esiste un equivalente lato Node),
 * bootstrap della chiave di vault con "cattura e ripeti" del wrap, e CRUD degli elementi
 * tenuto in memoria qui dentro.
 *
 * È il gemello personale di mockCompanyVaultSession() in vault-aziendale-roles.spec.ts, che
 * non è stato estratto a suo tempo perché serviva a un file solo; questo nasce direttamente
 * qui perché serve a più scenari (overflow del dettaglio, import/export CSV, condivisione).
 */
export async function mockPersonalVaultSession(page: Page): Promise<void> {
	let keyVersion = 0;
	let wrappedKey: string | null = null;
	let nextItemId = 1;
	const items = new Map<
		string,
		{ ciphertext: string; key_version: number; created_at: string; updated_at: string }
	>();

	// "Cattura e ripeti" come per la chiave di vault: la PUT di onboarding porta l'identità
	// cifrata VERA (pk1.…, prodotta dal browser), e da lì in poi le GET la restituiscono tale e
	// quale — esattamente come il server reale. Senza questo, ogni funzionalità che rilegge
	// l'identità dopo l'onboarding (la riverifica della passphrase dell'export CSV, per
	// esempio) troverebbe un 404 invece della propria identità appena creata.
	let identity: { public_key: string; encrypted_private_key: string } | null = null;
	await page.route('**/api/me/identity', async (route) => {
		const method = route.request().method();
		if (method === 'GET') {
			if (identity === null) {
				await route.fulfill({ status: 404, contentType: 'application/json', body: '{}' });
				return;
			}
			await route.fulfill({
				status: 200,
				contentType: 'application/json',
				body: JSON.stringify(identity)
			});
			return;
		}
		if (method === 'PUT') {
			identity = route.request().postDataJSON() as {
				public_key: string;
				encrypted_private_key: string;
			};
			await route.fulfill({ status: 200, contentType: 'application/json', body: '{}' });
			return;
		}
		await route.continue();
	});

	await page.route('**/api/vault/personal', async (route) => {
		if (route.request().method() !== 'GET') return route.continue();
		await route.fulfill({
			status: 200,
			contentType: 'application/json',
			body: JSON.stringify({ id: 'personal-vault-1', kind: 'personal', key_version: keyVersion })
		});
	});

	// Il wrap della chiave di vault lo fa il browser con la chiave pubblica appena generata:
	// qui lo si cattura e lo si restituisce tale e quale a ogni GET successiva, invece di
	// ricalcolarlo in Node (dove la cifratura non esiste, per scelta architetturale).
	await page.route('**/api/vault/personal/key', async (route) => {
		const method = route.request().method();
		if (method === 'PUT') {
			const body = route.request().postDataJSON() as { wrapped_key: string };
			wrappedKey = body.wrapped_key;
			keyVersion = 1;
			await route.fulfill({
				status: 200,
				contentType: 'application/json',
				body: JSON.stringify({ key_version: keyVersion })
			});
			return;
		}
		if (method === 'GET') {
			if (wrappedKey === null) {
				await route.fulfill({ status: 404, contentType: 'application/json', body: '{}' });
				return;
			}
			await route.fulfill({
				status: 200,
				contentType: 'application/json',
				body: JSON.stringify({ wrapped_key: wrappedKey, key_version: keyVersion })
			});
			return;
		}
		await route.continue();
	});

	await page.route('**/api/vault/personal/items', async (route) => {
		const method = route.request().method();
		if (method === 'GET') {
			await route.fulfill({
				status: 200,
				contentType: 'application/json',
				body: JSON.stringify({
					items: [...items.entries()].map(([id, it]) => ({
						id,
						vault_id: 'personal-vault-1',
						key_version: it.key_version,
						ciphertext: it.ciphertext,
						created_by: DEFAULT_USER.user_id,
						created_at: it.created_at,
						updated_at: it.updated_at
					}))
				})
			});
			return;
		}
		if (method === 'POST') {
			const body = route.request().postDataJSON() as { ciphertext: string; key_version: number };
			const id = `item-${nextItemId++}`;
			const now = new Date().toISOString();
			items.set(id, {
				ciphertext: body.ciphertext,
				key_version: body.key_version,
				created_at: now,
				updated_at: now
			});
			await route.fulfill({
				status: 201,
				contentType: 'application/json',
				body: JSON.stringify({
					id,
					vault_id: 'personal-vault-1',
					key_version: body.key_version,
					ciphertext: body.ciphertext,
					created_by: DEFAULT_USER.user_id,
					created_at: now,
					updated_at: now
				})
			});
			return;
		}
		await route.continue();
	});

	await page.route('**/api/vault/personal/items/*', async (route) => {
		const method = route.request().method();
		const id = new URL(route.request().url()).pathname.split('/').pop()!;
		if (method === 'PATCH') {
			const body = route.request().postDataJSON() as { ciphertext: string; key_version: number };
			const existing = items.get(id);
			if (existing) {
				items.set(id, {
					...existing,
					ciphertext: body.ciphertext,
					key_version: body.key_version,
					updated_at: new Date().toISOString()
				});
			}
			await route.fulfill({ status: 200, contentType: 'application/json', body: '{}' });
			return;
		}
		if (method === 'DELETE') {
			items.delete(id);
			await route.fulfill({ status: 200, contentType: 'application/json', body: '{}' });
			return;
		}
		await route.continue();
	});
}

/** Primo accesso: crea l'identità dal gate di sblocco del vault, con cifratura vera. */
export async function creaIdentitaDalGate(page: Page, passphrase: string): Promise<void> {
	await page.getByLabel('Passphrase', { exact: true }).fill(passphrase);
	await page.getByLabel('Conferma passphrase').fill(passphrase);
	await page.getByRole('button', { name: 'Crea e sblocca il vault' }).click();
}

/**
 * Trasforma la sessione corrente in quella di un utente che ha un account Vaulty ma **non ha
 * mai creato il proprio vault**: `GET /api/me/identity` torna 404 e il vault personale torna a
 * `key_version: 0`, con la PUT di onboarding catturata come fa mockPersonalVaultSession.
 *
 * Da chiamare DOPO aver preparato tutto ciò che richiede un vault (creare un elemento,
 * generare un link da condividere): le rotte registrate per ultime vincono in Playwright,
 * quindi da quel momento in poi la pagina si comporta come se fosse un destinatario diverso,
 * senza bisogno di un secondo contesto di pagina — lo store dei segreti vive nella chiusura dei
 * mock di QUESTA pagina, e un altro contesto non lo vedrebbe.
 *
 * È una simulazione, non due utenti reali: serve a esercitare il percorso "nessuna identità →
 * crea il vault da /s/[id]" (D43), non le regole del backend su chi possiede cosa.
 */
export async function mockUtenteSenzaVault(page: Page): Promise<void> {
	let identity: { public_key: string; encrypted_private_key: string } | null = null;
	let keyVersion = 0;
	let wrappedKey: string | null = null;

	await page.route('**/api/me/identity', async (route) => {
		const method = route.request().method();
		if (method === 'GET') {
			if (identity === null) {
				await route.fulfill({ status: 404, contentType: 'application/json', body: '{}' });
				return;
			}
			await route.fulfill({
				status: 200,
				contentType: 'application/json',
				body: JSON.stringify(identity)
			});
			return;
		}
		if (method === 'PUT') {
			identity = route.request().postDataJSON() as {
				public_key: string;
				encrypted_private_key: string;
			};
			await route.fulfill({ status: 200, contentType: 'application/json', body: '{}' });
			return;
		}
		await route.continue();
	});

	await page.route('**/api/vault/personal', async (route) => {
		if (route.request().method() !== 'GET') return route.continue();
		await route.fulfill({
			status: 200,
			contentType: 'application/json',
			body: JSON.stringify({ id: 'personal-vault-1', kind: 'personal', key_version: keyVersion })
		});
	});

	await page.route('**/api/vault/personal/key', async (route) => {
		const method = route.request().method();
		if (method === 'PUT') {
			wrappedKey = (route.request().postDataJSON() as { wrapped_key: string }).wrapped_key;
			keyVersion = 1;
			await route.fulfill({
				status: 200,
				contentType: 'application/json',
				body: JSON.stringify({ key_version: keyVersion })
			});
			return;
		}
		if (method === 'GET') {
			if (wrappedKey === null) {
				await route.fulfill({ status: 404, contentType: 'application/json', body: '{}' });
				return;
			}
			await route.fulfill({
				status: 200,
				contentType: 'application/json',
				body: JSON.stringify({ wrapped_key: wrappedKey, key_version: keyVersion })
			});
			return;
		}
		await route.continue();
	});
}
