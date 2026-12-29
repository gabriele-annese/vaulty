import { expect, test, type Page } from '@playwright/test';
import { DEFAULT_USER, mockMe } from './mocks';

// Scenario richiesto dal piano dei ruoli (Amministratore/Collaboratore/Lettore nel vault
// aziendale): dato un ruolo riportato da GET /api/vault/company/members, la UI deve
// mostrare/nascondere le azioni di scrittura (creare elementi, matita/cestino, "Nuova
// cartella") e di gestione (SegmentedControl del ruolo, "Abilita questo membro") di
// conseguenza — mai il contrario (D15, .plan/DECISIONS.md: rete intercettata con
// page.route(), mai uno stack reale).
//
// Qui, a differenza di vault-aziendale-visibility.spec.ts, si entra DAVVERO nella vista a
// tab del vault aziendale: serve quindi passare per il flusso reale di sblocco (creazione
// dell'identità, cifratura vera lato browser) e per il bootstrap del vault aziendale
// (key_version 0 → "Attiva il vault aziendale"), perché è l'unico modo per ottenere una
// companyVaultKey reale senza dover precalcolare materiale crittografico lato Node — la
// cifratura gira SOLO nel browser (vedi #lib/crypto/vault.ts).
//
// Il ruolo riportato da GET /members è invece interamente sotto il nostro controllo (è solo
// un campo JSON): lo decidiamo qui, indipendentemente da "chi ha davvero attivato il
// vault" — il compito di questo test è verificare il gating della UI dato un ruolo, non le
// regole del backend su chi diventa Amministratore (fuori perimetro frontend).

const PASSPHRASE = 'passphrase-di-prova-123456';

interface CompanyVaultMocks {
	/** Cambia il ruolo riportato per `userId` nelle risposte successive di GET /members. */
	setRole(role: 'admin' | 'collaborator' | 'reader'): void;
}

/**
 * Registra tutte le rotte di rete necessarie per entrare nel vault aziendale e vederlo
 * popolato: identità (primo accesso), vault personale (bootstrap silenzioso, mai ispezionato
 * da questi test), e vault aziendale (bootstrap, membri con ruolo controllabile, CRUD
 * elementi in memoria, rinnovo senza nulla in corso).
 */
async function mockCompanyVaultSession(
	page: Page,
	opts: { userId: string; initialRole: 'admin' | 'collaborator' | 'reader' }
): Promise<CompanyVaultMocks> {
	let role = opts.initialRole;
	let activated = false;
	let companyKeyVersion = 0;
	let selfWrappedKey: string | null = null;
	let nextItemId = 1;
	const items = new Map<
		string,
		{ ciphertext: string; key_version: number; created_by: string; created_at: string; updated_at: string }
	>();

	// Primo accesso: il test crea l'identità dalla UI (passphrase). A differenza di
	// mockIdentity() in mocks.ts (pensato per i test che si fermano al solo GET 404),
	// qui serve gestire anche la PUT di creazione — altrimenti cadrebbe sul proxy reale
	// di `vite dev` verso un backend che non esiste in questi test (D15).
	await page.route('**/api/me/identity', async (route) => {
		if (route.request().method() === 'GET') {
			await route.fulfill({ status: 404, contentType: 'application/json', body: '{}' });
			return;
		}
		if (route.request().method() === 'PUT') {
			await route.fulfill({ status: 200, contentType: 'application/json', body: '{}' });
			return;
		}
		await route.continue();
	});

	// ---------- vault personale: bootstrap silenzioso, mai controllato da questi test ----------
	await page.route('**/api/vault/personal', async (route) => {
		if (route.request().method() !== 'GET') return route.continue();
		await route.fulfill({
			status: 200,
			contentType: 'application/json',
			body: JSON.stringify({ id: 'personal-vault-1', kind: 'personal', key_version: 0 })
		});
	});
	await page.route('**/api/vault/personal/key', async (route) => {
		if (route.request().method() !== 'PUT') return route.continue();
		await route.fulfill({
			status: 200,
			contentType: 'application/json',
			body: JSON.stringify({ key_version: 1 })
		});
	});
	await page.route('**/api/vault/personal/items', async (route) => {
		if (route.request().method() !== 'GET') return route.continue();
		await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ items: [] }) });
	});

	// ---------- vault aziendale ----------
	await page.route('**/api/vault/company', async (route) => {
		if (route.request().method() !== 'GET') return route.continue();
		await route.fulfill({
			status: 200,
			contentType: 'application/json',
			body: JSON.stringify({ id: 'company-vault-1', kind: 'company', key_version: companyKeyVersion })
		});
	});

	await page.route('**/api/vault/company/key', async (route) => {
		if (route.request().method() !== 'GET') return route.continue();
		if (!activated || selfWrappedKey === null) {
			await route.fulfill({ status: 404, contentType: 'application/json', body: '{}' });
			return;
		}
		await route.fulfill({
			status: 200,
			contentType: 'application/json',
			body: JSON.stringify({ wrapped_key: selfWrappedKey, key_version: companyKeyVersion })
		});
	});

	// Bootstrap (attivaVault) e "Abilita questo membro" passano dallo stesso endpoint
	// (putMemberKey): qui ci interessa solo catturare il wrap fatto per SE STESSI, per
	// poterlo restituire tale e quale da GET .../key — stesso principio di "cattura e
	// ripeti" usato altrove in questi mock, invece di ricalcolare la cifratura in Node.
	await page.route(`**/api/vault/company/members/${opts.userId}/key`, async (route) => {
		const body = route.request().postDataJSON() as { wrapped_key: string };
		selfWrappedKey = body.wrapped_key;
		activated = true;
		companyKeyVersion = 1;
		await route.fulfill({
			status: 200,
			contentType: 'application/json',
			body: JSON.stringify({ key_version: companyKeyVersion })
		});
	});

	await page.route('**/api/vault/company/members', async (route) => {
		if (route.request().method() !== 'GET') return route.continue();
		if (!activated) {
			await route.fulfill({
				status: 200,
				contentType: 'application/json',
				body: JSON.stringify({ key_version: 0, members: [] })
			});
			return;
		}
		await route.fulfill({
			status: 200,
			contentType: 'application/json',
			body: JSON.stringify({
				key_version: companyKeyVersion,
				members: [{ user_id: opts.userId, has_key: true, role }]
			})
		});
	});

	await page.route('**/api/vault/company/items', async (route) => {
		const method = route.request().method();
		if (method === 'GET') {
			await route.fulfill({
				status: 200,
				contentType: 'application/json',
				body: JSON.stringify({
					items: [...items.entries()].map(([id, it]) => ({
						id,
						vault_id: 'company-vault-1',
						key_version: it.key_version,
						ciphertext: it.ciphertext,
						created_by: it.created_by,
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
				created_by: opts.userId,
				created_at: now,
				updated_at: now
			});
			await route.fulfill({
				status: 201,
				contentType: 'application/json',
				body: JSON.stringify({
					id,
					vault_id: 'company-vault-1',
					key_version: body.key_version,
					ciphertext: body.ciphertext,
					created_by: opts.userId,
					created_at: now,
					updated_at: now
				})
			});
			return;
		}
		await route.continue();
	});

	await page.route('**/api/vault/company/items/*', async (route) => {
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

	await page.route('**/api/vault/company/rotate/pending-items', async (route) => {
		await route.fulfill({
			status: 200,
			contentType: 'application/json',
			body: JSON.stringify({ key_version: companyKeyVersion, items: [] })
		});
	});

	return {
		setRole(newRole) {
			role = newRole;
		}
	};
}

/** Primo accesso: crea l'identità (passphrase) dalla UI del gate di sblocco del vault. */
async function creaIdentita(page: Page): Promise<void> {
	await expect(page.getByText('Crea la tua chiave di sblocco', { exact: true })).toBeVisible();
	await page.getByLabel('Passphrase', { exact: true }).fill(PASSPHRASE);
	await page.getByLabel('Conferma passphrase').fill(PASSPHRASE);
	await page.getByRole('button', { name: 'Crea e sblocca il vault' }).click();
}

/** Attiva il vault aziendale (bootstrap, key_version 0 → prima versione). */
async function attivaVaultAziendale(page: Page): Promise<void> {
	const bottone = page.getByRole('button', { name: 'Attiva il vault aziendale' });
	await expect(bottone).toBeVisible();
	await bottone.click();
	await expect(page.getByRole('tab', { name: 'Elementi' })).toBeVisible();
}

/** Crea un elemento di testo minimale tramite il form reale (richiede canWrite). */
async function creaElementoDiTesto(page: Page, titolo: string): Promise<void> {
	await page.getByRole('button', { name: 'Nuovo elemento' }).click();
	await page.getByLabel('Titolo').fill(titolo);
	await page.getByPlaceholder('Scrivi qui il contenuto da proteggere').fill('contenuto di prova');
	await page.getByRole('button', { name: 'Salva' }).click();
	await expect(page.getByText(titolo)).toBeVisible();
}

test('un Lettore non vede "Nuovo elemento" né matita/cestino su un elemento esistente', async ({ page }) => {
	await mockMe(page, { ...DEFAULT_USER, is_company_member: true });
	const mocks = await mockCompanyVaultSession(page, { userId: DEFAULT_USER.user_id, initialRole: 'admin' });

	await page.goto('/vault/aziendale');
	await creaIdentita(page);
	await attivaVaultAziendale(page);

	// Mentre siamo ancora (simulati) Amministratori, creiamo un elemento: serve una riga
	// reale da verificare "senza matita/cestino" una volta retrocessi a Lettore — un
	// Lettore non potrebbe crearlo da solo (il bottone è nascosto), quindi la fixture va
	// preparata PRIMA del cambio di ruolo.
	await creaElementoDiTesto(page, 'Appunto di prova');

	// Retrocessione a Lettore: cambiamo solo il ruolo riportato dal mock, poi rimontiamo
	// la pagina con una navigazione client-side (via nav bar) — mai un reload completo,
	// altrimenti perderemmo identità e chiave di vault già sbloccate in memoria.
	mocks.setRole('reader');
	await page.getByRole('link', { name: 'Vault', exact: true }).click();
	await page.getByRole('link', { name: 'Vault aziendale' }).click();
	await expect(page.getByRole('tab', { name: 'Elementi' })).toBeVisible();

	await expect(page.getByRole('button', { name: 'Nuovo elemento' })).toHaveCount(0);
	await expect(page.getByText('Appunto di prova')).toBeVisible();
	await expect(page.getByRole('button', { name: 'Modifica' })).toHaveCount(0);
	await expect(page.getByRole('button', { name: 'Elimina' })).toHaveCount(0);
	await expect(page.getByRole('button', { name: 'Nuova cartella' })).toHaveCount(0);

	await page.getByRole('tab', { name: 'Membri' }).click();
	await expect(page.getByText('Lettore', { exact: true })).toBeVisible();
	await expect(page.getByRole('group', { name: /Ruolo di/ })).toHaveCount(0);
	await expect(page.getByRole('button', { name: 'Abilita questo membro' })).toHaveCount(0);
});

test('un Collaboratore scrive elementi ma non vede il selettore di ruolo né "Abilita questo membro"', async ({
	page
}) => {
	await mockMe(page, { ...DEFAULT_USER, is_company_member: true });
	await mockCompanyVaultSession(page, { userId: DEFAULT_USER.user_id, initialRole: 'collaborator' });

	await page.goto('/vault/aziendale');
	await creaIdentita(page);
	await attivaVaultAziendale(page);

	await expect(page.getByRole('button', { name: 'Nuovo elemento' })).toBeVisible();
	await creaElementoDiTesto(page, 'Nota del collaboratore');
	await expect(page.getByRole('button', { name: 'Modifica' })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Elimina' })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Nuova cartella' })).toBeVisible();

	await page.getByRole('tab', { name: 'Membri' }).click();
	await expect(page.getByText('Collaboratore', { exact: true })).toBeVisible();
	await expect(page.getByRole('group', { name: /Ruolo di/ })).toHaveCount(0);
	await expect(page.getByRole('button', { name: 'Abilita questo membro' })).toHaveCount(0);
});

test('un Amministratore vede tutto, con la propria riga disabilitata nel selettore di ruolo', async ({
	page
}) => {
	await mockMe(page, { ...DEFAULT_USER, is_company_member: true });
	await mockCompanyVaultSession(page, { userId: DEFAULT_USER.user_id, initialRole: 'admin' });

	await page.goto('/vault/aziendale');
	await creaIdentita(page);
	await attivaVaultAziendale(page);

	await expect(page.getByRole('button', { name: 'Nuovo elemento' })).toBeVisible();
	await creaElementoDiTesto(page, 'Nota dell’amministratore');
	await expect(page.getByRole('button', { name: 'Modifica' })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Elimina' })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Nuova cartella' })).toBeVisible();

	await page.getByRole('tab', { name: 'Membri' }).click();
	await expect(page.getByText('Amministratore', { exact: true })).toBeVisible();

	const ruolo = page.getByRole('group', { name: /Ruolo di te stesso/ });
	await expect(ruolo).toBeVisible();
	for (const btn of await ruolo.getByRole('button').all()) {
		await expect(btn).toBeDisabled();
	}
	await expect(
		page.getByText('Non puoi cambiare il tuo stesso ruolo: chiedi a un altro amministratore.')
	).toBeVisible();
});

// --- D40: import/export CSV nel vault aziendale ------------------------------------
//
// Importare è una scrittura, quindi segue canWrite come "Nuovo elemento". Esportare NO: un
// Lettore legge e decifra già ogni credenziale del vault, negargli l'export sarebbe una
// finta — gli basterebbe aprirle una per una e copiarle a mano.

test('un Lettore può esportare in CSV ma non importare', async ({ page }) => {
	await mockMe(page, { ...DEFAULT_USER, is_company_member: true });
	await mockCompanyVaultSession(page, { userId: DEFAULT_USER.user_id, initialRole: 'reader' });

	await page.goto('/vault/aziendale');
	await creaIdentita(page);
	await attivaVaultAziendale(page);

	await expect(page.getByRole('button', { name: 'Esporta CSV' })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Importa CSV' })).toHaveCount(0);
	// Controprova che il gating sia davvero quello dei ruoli e non un errore di render:
	// un Lettore non vede nemmeno le altre azioni di scrittura.
	await expect(page.getByRole('button', { name: 'Nuovo elemento' })).toHaveCount(0);
});

test('un Collaboratore vede sia Importa sia Esporta', async ({ page }) => {
	await mockMe(page, { ...DEFAULT_USER, is_company_member: true });
	await mockCompanyVaultSession(page, { userId: DEFAULT_USER.user_id, initialRole: 'collaborator' });

	await page.goto('/vault/aziendale');
	await creaIdentita(page);
	await attivaVaultAziendale(page);

	await expect(page.getByRole('button', { name: 'Importa CSV' })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Esporta CSV' })).toBeVisible();
});
