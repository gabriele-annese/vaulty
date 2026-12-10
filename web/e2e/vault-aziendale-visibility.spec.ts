import { expect, test } from '@playwright/test';
import { DEFAULT_USER, mockMe } from './mocks';

// Scenario richiesto dal piano di Fase 3: un utente non aziendale non vede la voce "Vault
// aziendale". Requisito esplicito del brief (vedi il commento in +layout.svelte): nascosta
// del tutto dalla navigazione, non solo disabilitata — e la rotta stessa deve rispondere
// 404 a chi ci arriva digitando l'URL a mano (difesa in profondità lato client, vedi
// routes/vault/aziendale/+layout.ts).
test('un utente non aziendale non vede la voce "Vault aziendale" nella navigazione', async ({ page }) => {
	await mockMe(page, { ...DEFAULT_USER, is_company_member: false });

	await page.goto('/condividi');
	const nav = page.getByRole('navigation');
	await expect(nav.getByRole('link', { name: 'Condividi' })).toBeVisible();
	await expect(nav.getByRole('link', { name: 'Vault', exact: true })).toBeVisible();
	await expect(nav.getByRole('link', { name: 'Vault aziendale' })).toHaveCount(0);
});

test('un membro aziendale vede la voce "Vault aziendale"', async ({ page }) => {
	await mockMe(page, { ...DEFAULT_USER, is_company_member: true });

	await page.goto('/condividi');
	const nav = page.getByRole('navigation');
	await expect(nav.getByRole('link', { name: 'Vault aziendale' })).toBeVisible();
});

test('un utente non aziendale che prova a raggiungere /vault/aziendale a mano riceve un 404', async ({
	page
}) => {
	await mockMe(page, { ...DEFAULT_USER, is_company_member: false });

	// Con `ssr = false` (+layout.ts radice) il server risponde sempre 200 con lo shell
	// della SPA: la guardia di +layout.ts gira nel browser DOPO l'hydration, quindi il 404
	// è un risultato CLIENT-SIDE (la pagina di errore predefinita di SvelteKit), non uno
	// status HTTP della navigazione — verificarlo sullo status della risposta di rete
	// darebbe sempre 200 e nasconderebbe una regressione reale.
	await page.goto('/vault/aziendale');
	await expect(page.getByText('404')).toBeVisible();
	await expect(page.getByText('Pagina non trovata')).toBeVisible();
});
