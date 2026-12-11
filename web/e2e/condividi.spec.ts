import { expect, test } from '@playwright/test';
import { DEFAULT_USER, mockMe, mockSecretsLifecycle } from './mocks';

// Scenario richiesto dal piano di Fase 3 (.plan/TASKS.md, Task E): crea un segreto, leggilo,
// verifica che una seconda lettura fallisca. Copre l'intero percorso reale (cifratura client
// vera in #lib/crypto/crypto.ts, solo il trasporto HTTP è intercettato — D15) attraverso le
// due pagine pubbliche/autenticate coinvolte: /condividi e /s/[id].
test('crea un segreto, lo legge, una seconda lettura fallisce', async ({ page }) => {
	await mockMe(page, DEFAULT_USER);
	await mockSecretsLifecycle(page);

	await page.goto('/condividi');
	await expect(page.getByText('Condividi un segreto', { exact: true })).toBeVisible();

	const segreto = 'ciao playwright, questo è un segreto di prova';
	await page.getByLabel('Il segreto da condividere').fill(segreto);
	await page.getByRole('button', { name: 'Crea il link' }).click();

	await expect(page.getByText('Il link è pronto', { exact: true })).toBeVisible();
	const link = await page.getByLabel('Link da condividere').inputValue();
	expect(link).toContain('/s/secret-1#');

	// Prima lettura: naviga davvero sul link generato (stessa pagina, nuova navigazione del
	// browser — il link non dipende da alcuno stato client rimasto in memoria).
	await page.goto(link);
	await expect(page.getByText('Apri il segreto', { exact: true })).toBeVisible();
	await page.getByRole('button', { name: 'Mostra il segreto' }).click();
	await expect(page.getByText(segreto)).toBeVisible();

	// Seconda lettura dello STESSO link: il server (qui il mock, con la stessa garanzia di
	// quello reale) deve rifiutarla — il segreto è già stato consumato.
	//
	// L'app toglie il fragment dalla barra degli indirizzi con history.replaceState() subito
	// dopo la prima lettura (onMount in routes/s/[id]/+page.svelte): il browser è quindi già
	// su "/s/secret-1" SENZA fragment. Un secondo page.goto(link) che differisse dall'URL
	// corrente SOLO per il fragment sarebbe una navigazione "same-document" (puro cambio di
	// hash), che non rimonta il componente Svelte — passaremmo quindi a questa riga con lo
	// stato client ANCORA "testo" (già rivelato) invece di ripartire da "pronto", un falso
	// positivo del test, non un comportamento reale dell'app. Una navigazione intermedia
	// verso una pagina diversa forza un reload vero quando si torna sul link.
	await page.goto('/condividi');
	await page.goto(link);
	await page.getByRole('button', { name: 'Mostra il segreto' }).click();
	await expect(page.getByText('Questo link non è più disponibile', { exact: true })).toBeVisible();
});

// Nuova opzione: disattivando "Distruggi dopo la prima lettura" il link deve restare
// leggibile più di una volta, a differenza del comportamento di default verificato sopra.
test('con "distruggi dopo la prima lettura" disattivato, il link si legge più volte', async ({
	page
}) => {
	await mockMe(page, DEFAULT_USER);
	await mockSecretsLifecycle(page);

	await page.goto('/condividi');
	await expect(page.getByText('Condividi un segreto', { exact: true })).toBeVisible();

	const segreto = 'questo link deve restare leggibile più volte';
	await page.getByLabel('Il segreto da condividere').fill(segreto);
	await page.getByRole('switch', { name: 'Distruggi dopo la prima lettura' }).click();
	await page.getByRole('button', { name: 'Crea il link' }).click();

	await expect(page.getByText('Il link è pronto', { exact: true })).toBeVisible();
	const link = await page.getByLabel('Link da condividere').inputValue();

	await page.goto(link);
	await page.getByRole('button', { name: 'Mostra il segreto' }).click();
	await expect(page.getByText(segreto)).toBeVisible();

	// Seconda lettura dello stesso link (stessa cautela sulla navigazione same-document
	// descritta sopra): deve riuscire di nuovo, non dare "non più disponibile".
	await page.goto('/condividi');
	await page.goto(link);
	await page.getByRole('button', { name: 'Mostra il segreto' }).click();
	await expect(page.getByText(segreto)).toBeVisible();
});

test('un link senza la chiave nel fragment mostra un errore chiaro, senza consumare nulla', async ({
	page
}) => {
	await mockMe(page, DEFAULT_USER);
	await mockSecretsLifecycle(page);

	// Nessun fragment dopo l'id: simula un link incollato male (troncato).
	await page.goto('/s/qualunque-id');
	await expect(page.getByText('Link incompleto', { exact: true })).toBeVisible();
});
