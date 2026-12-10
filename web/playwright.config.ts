import { defineConfig, devices } from '@playwright/test';

// D15 (.plan/DECISIONS.md): questi test intercettano la rete con page.route() invece di
// parlare con uno stack reale (Postgres/Redis/Keycloak) — quello stack arriva in Fase 4, e
// costruirlo due volte (qui e lì) non avrebbe senso. `vite dev` serve il routing client-side
// della SPA esattamente come in produzione (ssr = false ovunque, vedi +layout.ts radice):
// l'unica differenza con `internal/webui` è che qui non c'è bisogno della build statica
// finale, solo del routing, che `vite dev` fornisce nativamente.
export default defineConfig({
	testDir: './e2e',
	fullyParallel: true,
	forbidOnly: !!process.env.CI,
	retries: process.env.CI ? 2 : 0,
	reporter: 'list',
	use: {
		baseURL: 'http://localhost:4317',
		trace: 'on-first-retry'
	},
	projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
	webServer: {
		command: 'npm run dev -- --port 4317 --strictPort',
		url: 'http://localhost:4317',
		reuseExistingServer: !process.env.CI,
		timeout: 30_000
	}
});
