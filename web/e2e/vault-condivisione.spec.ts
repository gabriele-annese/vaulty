import { expect, test, type Page } from '@playwright/test';
import {
	creaIdentitaDalGate,
	DEFAULT_USER,
	mockMe,
	mockPersonalVaultSession,
	mockSecretsLifecycle,
	mockUtenteSenzaVault
} from './mocks';

// Condivisione di un elemento del vault tramite link temporaneo, e il lato di chi lo riceve
// (D41). La cifratura è vera in entrambe le direzioni: l'elemento viene decifrato dal vault con
// la chiave del vault e ricifrato con una chiave NUOVA per il link — e il test lo verifica
// aprendo davvero il link e rileggendo il contenuto.

const PASSPHRASE = 'passphrase-di-prova-123456';

async function apriVaultPersonale(page: Page): Promise<void> {
	await mockMe(page, DEFAULT_USER);
	await mockPersonalVaultSession(page);
	await mockSecretsLifecycle(page);
	await page.goto('/vault/personale');
	await expect(page.getByText('Crea la tua chiave di sblocco', { exact: true })).toBeVisible();
	await creaIdentitaDalGate(page, PASSPHRASE);
	await expect(page.getByRole('button', { name: 'Nuovo elemento' })).toBeVisible();
}

async function creaCredenziale(page: Page, titolo: string): Promise<void> {
	await page.getByRole('button', { name: 'Nuovo elemento' }).click();
	await page.getByLabel('Titolo').fill(titolo);
	await page.getByRole('button', { name: 'Credenziale' }).click();
	await page.getByLabel('Nome utente').fill('mario@esempio.it');
	await page.getByLabel('Password', { exact: true }).fill('segretissima-del-vault');
	await page.getByLabel('URL').fill('https://acme.example/login');
	await page.getByLabel('Nota').fill('la nota della credenziale');
	await page.getByRole('button', { name: 'Salva' }).click();
	await expect(page.getByText(titolo)).toBeVisible();
}

/** Condivide dalla riga dell'elenco e restituisce il link completo (chiave nel fragment). */
async function condividiEPrendiLink(page: Page): Promise<string> {
	await expect(page.getByRole('button', { name: 'Crea il link' })).toBeVisible();
	await page.getByRole('button', { name: 'Crea il link' }).click();
	await expect(page.getByRole('heading', { name: 'Il link è pronto' })).toBeVisible();
	const link = await page.getByLabel('Link da condividere').inputValue();
	expect(link).toContain('/s/');
	expect(link).toContain('#');
	await page.getByRole('button', { name: 'Ho copiato il link' }).click();
	return link;
}

test('condivide una credenziale dal vault e chi riceve il link la legge per intero', async ({
	page
}) => {
	await apriVaultPersonale(page);
	await creaCredenziale(page, 'Accesso Acme');

	await page.getByRole('button', { name: 'Condividi' }).first().click();
	const link = await condividiEPrendiLink(page);

	// Aperto nella stessa pagina per non perdere i mock di rete (lo store dei segreti vive
	// nella chiusura di mockSecretsLifecycle, legata a QUESTA pagina).
	await page.goto(link.replace('http://localhost:4317', ''));
	await page.getByRole('button', { name: 'Mostra il segreto' }).click();

	await expect(page.getByText('credenziale decifrata')).toBeVisible();
	await expect(page.getByRole('heading', { name: 'Accesso Acme' })).toBeVisible();
	await expect(page.getByText('mario@esempio.it')).toBeVisible();
	await expect(page.getByText('la nota della credenziale')).toBeVisible();

	await page.getByRole('button', { name: 'Mostra la password' }).click();
	await expect(page.getByText('segretissima-del-vault')).toBeVisible();
});

test('chi riceve può scaricare la credenziale in CSV', async ({ page }) => {
	await apriVaultPersonale(page);
	await creaCredenziale(page, 'Accesso Acme');
	await page.getByRole('button', { name: 'Condividi' }).first().click();
	const link = await condividiEPrendiLink(page);

	await page.goto(link.replace('http://localhost:4317', ''));
	await page.getByRole('button', { name: 'Mostra il segreto' }).click();
	await expect(page.getByText('credenziale decifrata')).toBeVisible();

	const attesaDownload = page.waitForEvent('download', { timeout: 30_000 });
	await page.getByRole('button', { name: 'Scarica CSV' }).click();
	const download = await attesaDownload;

	const fs = await import('node:fs/promises');
	const testo = await fs.readFile(await download.path(), 'utf-8');
	expect(testo).toContain('name,url,username,password,note');
	expect(testo).toContain('segretissima-del-vault');
});

test('chi riceve senza sessione non vede "Salva nel mio vault"', async ({ page }) => {
	await apriVaultPersonale(page);
	await creaCredenziale(page, 'Accesso Acme');
	await page.getByRole('button', { name: 'Condividi' }).first().click();
	const link = await condividiEPrendiLink(page);

	// La sessione sparisce DOPO la creazione del link: la rotta registrata per ultima vince,
	// quindi da qui in poi GET /api/me risponde 401 come per un visitatore anonimo.
	await mockMe(page, null);

	await page.goto(link.replace('http://localhost:4317', ''));
	await page.getByRole('button', { name: 'Mostra il segreto' }).click();
	await expect(page.getByText('credenziale decifrata')).toBeVisible();

	// Copia e CSV restano: è il salvataggio nel vault a richiedere un account.
	await expect(page.getByRole('button', { name: 'Scarica CSV' })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Salva nel mio vault' })).toHaveCount(0);
	await expect(page.getByText(/Accedi .*prima.* di aprire un link/)).toBeVisible();
});

test('chi riceve con una sessione salva la credenziale nel proprio vault', async ({ page }) => {
	await apriVaultPersonale(page);
	await creaCredenziale(page, 'Accesso Acme');
	await page.getByRole('button', { name: 'Condividi' }).first().click();
	const link = await condividiEPrendiLink(page);

	await page.goto(link.replace('http://localhost:4317', ''));
	await page.getByRole('button', { name: 'Mostra il segreto' }).click();
	await expect(page.getByText('credenziale decifrata')).toBeVisible();

	// Navigando via dal vault le chiavi in memoria sono sparite (sono solo $state, mai
	// persistite): la pagina chiede la passphrase, come deve.
	await page.getByRole('button', { name: 'Salva nel mio vault' }).click();
	await page.getByLabel('Passphrase del tuo vault').fill(PASSPHRASE);
	await page.getByRole('button', { name: 'Sblocca e salva' }).click();

	const apriIlVault = page.getByRole('link', { name: 'Aprilo' });
	await expect(apriIlVault).toBeVisible({ timeout: 30_000 });
	await apriIlVault.click();

	// Nel vault ci sono ora DUE credenziali con lo stesso titolo: l'originale e quella appena
	// salvata dal link.
	await expect(page.getByText('Accesso Acme')).toHaveCount(2);
});

test('la passphrase sbagliata non salva niente', async ({ page }) => {
	await apriVaultPersonale(page);
	await creaCredenziale(page, 'Accesso Acme');
	await page.getByRole('button', { name: 'Condividi' }).first().click();
	const link = await condividiEPrendiLink(page);

	await page.goto(link.replace('http://localhost:4317', ''));
	await page.getByRole('button', { name: 'Mostra il segreto' }).click();
	await page.getByRole('button', { name: 'Salva nel mio vault' }).click();
	await page.getByLabel('Passphrase del tuo vault').fill('non-e-questa-la-passphrase');
	await page.getByRole('button', { name: 'Sblocca e salva' }).click();

	await expect(page.getByText('Passphrase errata.')).toBeVisible({ timeout: 30_000 });
	// Il contenuto resta sotto gli occhi: il link è già consumato, perderlo sarebbe definitivo.
	await expect(page.getByText('credenziale decifrata')).toBeVisible();
});

test('condivide più elementi in un link solo', async ({ page }) => {
	await apriVaultPersonale(page);
	await creaCredenziale(page, 'Accesso Acme');

	// Un secondo elemento, di tipo diverso, per verificare una raccolta mista.
	await page.getByRole('button', { name: 'Nuovo elemento' }).click();
	await page.getByLabel('Titolo').fill('Appunto riservato');
	await page.getByPlaceholder('Scrivi qui il contenuto da proteggere').fill('il contenuto dell’appunto');
	await page.getByRole('button', { name: 'Salva' }).click();
	await expect(page.getByText('Appunto riservato')).toBeVisible();

	await page.getByRole('button', { name: 'Seleziona' }).click();
	await page.getByRole('checkbox', { name: 'Seleziona Accesso Acme' }).check();
	await page.getByRole('checkbox', { name: 'Seleziona Appunto riservato' }).check();
	await expect(page.getByText('2 elementi selezionati')).toBeVisible();

	await page.getByRole('button', { name: 'Condividi' }).first().click();
	const link = await condividiEPrendiLink(page);

	await page.goto(link.replace('http://localhost:4317', ''));
	await page.getByRole('button', { name: 'Mostra il segreto' }).click();

	await expect(page.getByText('2 elementi decifrati')).toBeVisible();
	await expect(page.getByText('mario@esempio.it')).toBeVisible();
	await expect(page.getByText('il contenuto dell’appunto')).toBeVisible();
});

test('una seconda apertura dello stesso link fallisce sempre', async ({ page }) => {
	await apriVaultPersonale(page);
	await creaCredenziale(page, 'Accesso Acme');
	await page.getByRole('button', { name: 'Condividi' }).first().click();
	const link = await condividiEPrendiLink(page);

	const percorso = link.replace('http://localhost:4317', '');
	await page.goto(percorso);
	await page.getByRole('button', { name: 'Mostra il segreto' }).click();
	await expect(page.getByText('credenziale decifrata')).toBeVisible();

	await page.goto('/informazioni');
	await page.goto(percorso);
	await page.getByRole('button', { name: 'Mostra il segreto' }).click();
	await expect(page.getByText('Questo link non è più disponibile')).toBeVisible();
});


// --- D43: chi ha un account ma non ha ancora un vault --------------------------------
//
// Prima di questo lavoro il percorso era un vicolo cieco: la pagina mostrava il modulo di
// sblocco senza controllare se un'identità esistesse, l'utente digitava una passphrase e
// riceveva un errore — dopo aver già consumato un link a lettura unica, quindi senza una
// seconda possibilità. Ora il controllo avviene PRIMA del modulo.

async function apriLinkSenzaVault(page: Page): Promise<void> {
	await apriVaultPersonale(page);
	await creaCredenziale(page, 'Accesso Acme');
	await page.getByRole('button', { name: 'Condividi' }).first().click();
	const link = await condividiEPrendiLink(page);

	// Da qui in poi la sessione è quella di chi un vault non ce l'ha ancora.
	await mockUtenteSenzaVault(page);

	await page.goto(link.replace('http://localhost:4317', ''));
	await page.getByRole('button', { name: 'Mostra il segreto' }).click();
	await expect(page.getByText('credenziale decifrata')).toBeVisible();
}

test('chi non ha ancora un vault vede come crearlo, non il modulo di sblocco', async ({ page }) => {
	await apriLinkSenzaVault(page);

	await page.getByRole('button', { name: 'Salva nel mio vault' }).click();

	await expect(page.getByText('Non hai ancora un vault')).toBeVisible();
	await expect(page.getByText(/Nessuno, nemmeno chi gestisce il server/)).toBeVisible();
	await expect(page.getByLabel('Conferma passphrase')).toBeVisible();
	// Il modulo di sblocco non deve comparire: non c'è niente da sbloccare.
	await expect(page.getByLabel('Passphrase del tuo vault')).toHaveCount(0);
});

test('la creazione del vault dal link rifiuta una passphrase troppo corta o non confermata', async ({
	page
}) => {
	await apriLinkSenzaVault(page);
	await page.getByRole('button', { name: 'Salva nel mio vault' }).click();

	await page.getByLabel('Passphrase', { exact: true }).fill('corta');
	await page.getByLabel('Conferma passphrase').fill('corta');
	await page.getByRole('button', { name: 'Crea il vault e salva' }).click();
	await expect(page.getByText('La passphrase deve avere almeno 12 caratteri.')).toBeVisible();

	await page.getByLabel('Passphrase', { exact: true }).fill(PASSPHRASE);
	await page.getByLabel('Conferma passphrase').fill('qualcosa-di-diverso-123456');
	await page.getByRole('button', { name: 'Crea il vault e salva' }).click();
	await expect(page.getByText('Le due passphrase non coincidono.')).toBeVisible();

	// Nessun vault è stato creato: il modulo è ancora lì.
	await expect(page.getByText('Non hai ancora un vault')).toBeVisible();
});

test('creato il vault dal link, la credenziale finisce davvero dentro', async ({ page }) => {
	await apriLinkSenzaVault(page);
	await page.getByRole('button', { name: 'Salva nel mio vault' }).click();

	await page.getByLabel('Passphrase', { exact: true }).fill(PASSPHRASE);
	await page.getByLabel('Conferma passphrase').fill(PASSPHRASE);
	await page.getByRole('button', { name: 'Crea il vault e salva' }).click();

	const apriIlVault = page.getByRole('link', { name: 'Aprilo' });
	await expect(apriIlVault).toBeVisible({ timeout: 30_000 });
	await apriIlVault.click();

	// Il vault è quello appena creato: contiene SOLO la credenziale arrivata dal link.
	await expect(page.getByText('Accesso Acme')).toHaveCount(1);
	await page.getByText('Accesso Acme').click();
	// Attendere PRIMA il dialogo: l'elemento si decifra all'apertura (il dialogo mostra
	// "Decifratura in corso…"), e cercare subito il nome utente è una corsa che si perde
	// quando la macchina è carica — test instabile osservato 2 volte su 10.
	await expect(page.getByRole('heading', { name: 'Accesso Acme' })).toBeVisible();
	await expect(page.getByText('mario@esempio.it')).toBeVisible();
});
