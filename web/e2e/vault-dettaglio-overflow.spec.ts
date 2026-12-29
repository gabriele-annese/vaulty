import { expect, test, type Page } from '@playwright/test';
import { creaIdentitaDalGate, DEFAULT_USER, mockMe, mockPersonalVaultSession } from './mocks';

// Regressione del bug riportato dall'utente: "se inserisco una credenziale con un URL lungo,
// quando la visualizzo mi appare lo scroll orizzontale ANCHE su desktop".
//
// Perché serve un test E2E e non uno unitario: il difetto non sta nel markup né in una
// funzione, sta nel LAYOUT calcolato dal browser — la colonna implicita `auto` di
// Dialog.Content prendeva come base size la min-content contribution dell'item, che con
// `white-space: nowrap` (portato da `truncate`) è la larghezza intera dell'URL. L'unico modo
// di verificarlo è misurare scrollWidth/clientWidth in un browser vero.
//
// Perché web/shot.mjs non lo ha mai intercettato: controlla
// documentElement.scrollWidth > innerWidth, ma la PAGINA non scorre — base.css ha
// `overflow-x: clip` su html/body. La barra era dentro il modale.

const PASSPHRASE = 'passphrase-di-prova-123456';

// ~300 caratteri senza spazi: il caso che l'utente ha descritto (un URL di redirect OAuth con
// la query string intera è normalmente più lungo di così).
const URL_LUNGO =
	'https://accounts.esempio.it/o/oauth2/v2/auth?client_id=1234567890-abcdefghijklmnopqrstuvwxyz.apps.esempio.it&redirect_uri=https%3A%2F%2Fapp.esempio.it%2Fcallback%2Fauth%2Fgoogle&response_type=code&scope=openid%20email%20profile&state=Zm9vYmFyYmF6cXV4MTIzNDU2Nzg5MA&access_type=offline&prompt=consent';

async function apriVaultPersonale(page: Page): Promise<void> {
	await mockMe(page, DEFAULT_USER);
	await mockPersonalVaultSession(page);
	await page.goto('/vault/personale');
	await expect(page.getByText('Crea la tua chiave di sblocco', { exact: true })).toBeVisible();
	await creaIdentitaDalGate(page, PASSPHRASE);
	await expect(page.getByRole('button', { name: 'Nuovo elemento' })).toBeVisible();
}

async function creaCredenziale(page: Page, titolo: string, url: string): Promise<void> {
	await page.getByRole('button', { name: 'Nuovo elemento' }).click();
	await page.getByLabel('Titolo').fill(titolo);
	// Il selettore di tipo è role="group" + aria-pressed, non un radiogroup (vedi
	// segmented-control.svelte: è così per la CSP, niente toggle group di bits-ui).
	await page.getByRole('button', { name: 'Credenziale' }).click();
	await page.getByLabel('Nome utente').fill('mario.rossi@esempio.it');
	await page.getByLabel('Password', { exact: true }).fill('una-password-lunghissima-che-non-sta-in-riga-1234567890');
	await page.getByLabel('URL').fill(url);
	await page.getByRole('button', { name: 'Salva' }).click();
	await expect(page.getByText(titolo)).toBeVisible();
}

/** Misura l'overflow orizzontale REALE del modale, non quello della pagina. */
async function overflowDelModale(page: Page): Promise<{ scroll: number; client: number }> {
	const dialog = page.locator('[data-slot="dialog-content"]');
	await expect(dialog).toBeVisible();
	return dialog.evaluate((el) => ({ scroll: el.scrollWidth, client: el.clientWidth }));
}

for (const viewport of [
	{ name: 'desktop', width: 1280, height: 900 },
	{ name: 'telefono', width: 360, height: 740 }
]) {
	test(`il dettaglio di una credenziale con URL lungo non scorre in orizzontale (${viewport.name})`, async ({
		page
	}) => {
		await page.setViewportSize({ width: viewport.width, height: viewport.height });
		await apriVaultPersonale(page);
		await creaCredenziale(page, 'Accesso con URL lungo', URL_LUNGO);

		await page.getByText('Accesso con URL lungo').click();
		await expect(page.getByRole('heading', { name: 'Accesso con URL lungo' })).toBeVisible();

		const { scroll, client } = await overflowDelModale(page);
		expect(scroll).toBeLessThanOrEqual(client);

		// E l'URL non è solo "non scrollabile": è leggibile per intero, cioè va a capo invece
		// di essere troncato con i puntini (era `truncate`, ora `wrap-anywhere`).
		await expect(page.getByRole('link', { name: URL_LUNGO })).toBeVisible();
	});
}

test('su desktop la maschera del dettaglio si allarga oltre la misura predefinita dei dialoghi', async ({
	page
}) => {
	await page.setViewportSize({ width: 1280, height: 900 });
	await apriVaultPersonale(page);
	await creaCredenziale(page, 'Credenziale larga', URL_LUNGO);

	await page.getByText('Credenziale larga').click();
	const dialog = page.locator('[data-slot="dialog-content"]');
	await expect(dialog).toBeVisible();

	// 448px (sm:max-w-md) è la misura predefinita di ogni altro dialogo: il dettaglio, che
	// mostra valori lunghi e non modificabili, su desktop deve avere più spazio di così.
	const larghezza = await dialog.evaluate((el) => el.getBoundingClientRect().width);
	expect(larghezza).toBeGreaterThan(448);
});

test('la password mascherata non rivela la propria lunghezza', async ({ page }) => {
	await apriVaultPersonale(page);
	await creaCredenziale(page, 'Password lunga', 'https://esempio.it');

	await page.getByText('Password lunga').click();
	// La maschera è a lunghezza fissa (12 punti), non `password.length`: due password di
	// lunghezza diversa devono apparire identiche a chi guarda lo schermo.
	await expect(page.getByText('•'.repeat(12), { exact: true })).toBeVisible();
});
