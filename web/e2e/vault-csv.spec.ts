import { expect, test, type Page } from '@playwright/test';
import { creaIdentitaDalGate, DEFAULT_USER, mockMe, mockPersonalVaultSession } from './mocks';

// Import/export CSV del vault personale (D40). La cifratura qui è VERA: i mock sostituiscono
// solo il trasporto (page.route), quindi quello che finisce nel corpo delle POST è davvero il
// `vi1.…` prodotto da #lib/crypto/vault.ts — ed è proprio ciò che un test di import deve
// verificare, oltre al fatto che le righe arrivino.

const PASSPHRASE = 'passphrase-di-prova-123456';

const CSV_CHROME = `name,url,username,password,note
Google,https://accounts.google.com/signin,mario@esempio.it,segretissima1,la mia nota
GitHub,https://github.com/login,mariorossi,segretissima2,
`;

async function apriVaultPersonale(page: Page): Promise<void> {
	await mockMe(page, DEFAULT_USER);
	await mockPersonalVaultSession(page);
	await page.goto('/vault/personale');
	await expect(page.getByText('Crea la tua chiave di sblocco', { exact: true })).toBeVisible();
	await creaIdentitaDalGate(page, PASSPHRASE);
	await expect(page.getByRole('button', { name: 'Nuovo elemento' })).toBeVisible();
}

async function importaCsv(page: Page, contenuto: string, nome = 'password.csv'): Promise<void> {
	await page.getByRole('button', { name: 'Importa CSV' }).click();
	await page.getByLabel('File CSV').setInputFiles({
		name: nome,
		mimeType: 'text/csv',
		buffer: Buffer.from(contenuto, 'utf-8')
	});
}

test('importa un CSV di Chrome: le credenziali arrivano nel vault, cifrate', async ({ page }) => {
	await apriVaultPersonale(page);

	// Raccogliamo i corpi delle POST per controllare che il server non veda mai una password.
	const corpiInviati: string[] = [];
	page.on('request', (req) => {
		if (req.method() === 'POST' && req.url().includes('/api/vault/personal/items')) {
			corpiInviati.push(req.postData() ?? '');
		}
	});

	await importaCsv(page, CSV_CHROME);

	// Passo 2: formato riconosciuto e conteggio corretto.
	await expect(page.getByText('Formato Chrome, Edge, Brave')).toBeVisible();
	await page.getByRole('button', { name: 'Importa 2 credenziali' }).click();

	await expect(page.getByText('Importazione completata.')).toBeVisible();
	await page.getByRole('button', { name: 'Chiudi' }).click();

	await expect(page.getByText('Google')).toBeVisible();
	await expect(page.getByText('GitHub')).toBeVisible();

	// Il punto dell'intera feature: niente in chiaro ha lasciato il browser.
	expect(corpiInviati.length).toBeGreaterThan(0);
	for (const corpo of corpiInviati) {
		expect(corpo).toContain('vi1.');
		expect(corpo).not.toContain('segretissima1');
		expect(corpo).not.toContain('segretissima2');
		expect(corpo).not.toContain('mario@esempio.it');
	}
});

test('la credenziale importata si riapre con tutti i suoi campi, nota compresa', async ({ page }) => {
	await apriVaultPersonale(page);
	await importaCsv(page, CSV_CHROME);
	await page.getByRole('button', { name: 'Importa 2 credenziali' }).click();
	await expect(page.getByText('Importazione completata.')).toBeVisible();
	await page.getByRole('button', { name: 'Chiudi' }).click();

	await page.getByText('Google').click();
	await expect(page.getByRole('heading', { name: 'Google' })).toBeVisible();
	await expect(page.getByText('mario@esempio.it')).toBeVisible();
	await expect(page.getByText('la mia nota')).toBeVisible();

	// La password si vede solo rivelandola: il giro completo CSV → cifratura → decifratura.
	await page.getByRole('button', { name: 'Mostra la password' }).click();
	await expect(page.getByText('segretissima1')).toBeVisible();
});

test('un CSV con intestazioni sconosciute si mappa a mano', async ({ page }) => {
	await apriVaultPersonale(page);
	await importaCsv(page, 'alfa,beta,gamma\nAcme,mario,segretissima3\n', 'strano.csv');

	await expect(page.getByText('Formato non riconosciuto')).toBeVisible();
	// Nessuna intestazione riconoscibile: niente da importare finché non si mappa.
	await expect(page.getByRole('button', { name: /^Importa 0 credenziali$/ })).toBeDisabled();

	await page.getByLabel('Titolo', { exact: true }).selectOption({ label: 'alfa' });
	await page.getByLabel('Nome utente').selectOption({ label: 'beta' });
	await page.getByLabel('Password', { exact: true }).selectOption({ label: 'gamma' });

	await page.getByRole('button', { name: 'Importa 1 credenziale' }).click();
	await expect(page.getByText('Importazione completata.')).toBeVisible();
	await page.getByRole('button', { name: 'Chiudi' }).click();
	await expect(page.getByText('Acme')).toBeVisible();
});

test('le colonne che Vaulty non sa rappresentare vengono dichiarate, non perse in silenzio', async ({
	page
}) => {
	await apriVaultPersonale(page);
	await importaCsv(
		page,
		'folder,favorite,type,name,notes,fields,reprompt,login_uri,login_username,login_password,login_totp\n' +
			'Lavoro,,login,Acme,nota,,,https://acme.example,mario,segreta,JBSWY3DPEHPK3PXP\n',
		'bitwarden.csv'
	);

	await expect(page.getByText('Formato Bitwarden')).toBeVisible();
	await expect(page.locator('dd').filter({ hasText: 'login_totp' })).toBeVisible();
	await expect(page.getByText(/Vaulty non ha un campo per queste colonne/)).toBeVisible();
});

test('l’export chiede la passphrase e rifiuta quella sbagliata', async ({ page }) => {
	await apriVaultPersonale(page);
	await importaCsv(page, CSV_CHROME);
	await page.getByRole('button', { name: 'Importa 2 credenziali' }).click();
	await expect(page.getByText('Importazione completata.')).toBeVisible();
	await page.getByRole('button', { name: 'Chiudi' }).click();

	await page.getByRole('button', { name: 'Esporta CSV' }).click();
	await expect(page.getByText('Le password usciranno in chiaro')).toBeVisible();

	await page.getByLabel('Passphrase del vault').fill('questa-non-e-quella-giusta');
	await page.getByRole('button', { name: 'Esporta le credenziali' }).click();
	await expect(page.getByText('Passphrase errata.')).toBeVisible();
});

test('con la passphrase giusta l’export scarica un CSV che si rilegge in Vaulty', async ({ page }) => {
	await apriVaultPersonale(page);
	await importaCsv(page, CSV_CHROME);
	await page.getByRole('button', { name: 'Importa 2 credenziali' }).click();
	await expect(page.getByText('Importazione completata.')).toBeVisible();
	await page.getByRole('button', { name: 'Chiudi' }).click();

	await page.getByRole('button', { name: 'Esporta CSV' }).click();
	await page.getByLabel('Passphrase del vault').fill(PASSPHRASE);

	// L'ascolto va registrato PRIMA del click: fra il click e il download c'è una verifica
	// Argon2id vera (64 MiB), quindi il download non è immediato.
	const attesaDownload = page.waitForEvent('download', { timeout: 30_000 });
	await page.getByRole('button', { name: 'Esporta le credenziali' }).click();
	const download = await attesaDownload;

	expect(download.suggestedFilename()).toMatch(/^vaulty-credenziali-\d{4}-\d{2}-\d{2}\.csv$/);

	const fs = await import('node:fs/promises');
	const testo = await fs.readFile(await download.path(), 'utf-8');

	// Il file è il nostro formato (Chrome più cartella e tag) e contiene davvero le password:
	// è esattamente il motivo per cui l'export chiede la passphrase.
	expect(testo).toContain('name,url,username,password,note,folder,tags');
	expect(testo).toContain('segretissima1');
	expect(testo).toContain('la mia nota');
});
