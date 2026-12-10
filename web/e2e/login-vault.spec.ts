import { expect, test } from '@playwright/test';
import { DEFAULT_USER, mockIdentity, mockMe } from './mocks';

// Scenario richiesto dal piano di Fase 3: login → vault. Il login reale passa per Keycloak
// (Authorization Code + PKCE), fuori perimetro per il mocking di rete di D15 — qui si
// verifica invece che una sessione già autenticata (indistinguibile, lato client, da una
// appena tornata da Keycloak: entrambe risolvono allo stesso GET /api/me) arrivi
// correttamente all'area del vault, superando le guardie di sessione di +layout.ts.
test('un visitatore anonimo viene rimandato al login', async ({ page }) => {
	await mockMe(page, null);

	await page.goto('/condividi');
	await expect(page).toHaveURL(/\/login$/);
	await expect(page.getByRole('heading', { name: 'Vaulty' })).toBeVisible();
	await expect(page.getByRole('link', { name: 'Accedi' })).toHaveAttribute('href', '/auth/login');
});

test('un utente autenticato al primo accesso raggiunge l’onboarding del vault', async ({ page }) => {
	await mockMe(page, DEFAULT_USER);
	await mockIdentity(page, null); // 404: nessuna identità ancora — primo accesso

	await page.goto('/vault');
	await expect(page).toHaveURL(/\/vault(\/personale)?$/);
	await expect(page.getByText('Crea la tua chiave di sblocco', { exact: true })).toBeVisible();
});
