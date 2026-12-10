/// <reference types="vitest/config" />
import tailwindcss from '@tailwindcss/vite';
import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vite';

export default defineConfig({
	plugins: [
		tailwindcss(),
		sveltekit({
			compilerOptions: {
				// Force runes mode for the project, except for libraries. Can be removed in svelte 6.
				runes: ({ filename }) =>
					filename.split(/[/\\]/).includes('node_modules') ? undefined : true
			},

			// Vaulty è una SPA pura dietro autenticazione (vedi +layout.ts,
			// `ssr = false`): adapter-static con `fallback` genera lo shell
			// dell'app usato per il routing lato client, invece di
			// pre-renderizzare pagine che richiedono una sessione. `fallback`
			// NON si chiama 'index.html' per scelta esplicita della doc
			// ufficiale di adapter-static (evita conflitti con un'eventuale
			// pagina prerenderizzata che si chiamasse così).
			//
			// `pages`/`assets` puntano DENTRO l'albero Go (`internal/webui/dist`,
			// relativo a questa cartella `web/`): una direttiva `//go:embed` non
			// può referenziare `..`, quindi la build deve uscire direttamente
			// nella directory del package Go che la embedda, non in `web/build`
			// (da cui andrebbe poi copiata con un passo aggiuntivo).
			adapter: adapter({
				pages: '../internal/webui/dist',
				assets: '../internal/webui/dist',
				fallback: '200.html',
				precompress: false, // la compressione la farà Caddy in Fase 4
				strict: true
			})
		})
	],
	server: {
		// Solo per `vite dev`: in produzione tutto è servito dallo stesso
		// processo Go (vedi internal/webui), questo proxy non esiste più.
		proxy: {
			'/api': 'http://localhost:8080',
			'/auth': 'http://localhost:8080',
			'/healthz': 'http://localhost:8080'
		}
	},
	test: {
		// Senza questa esclusione, Vitest raccoglie anche i file
		// `e2e/*.spec.ts` (Playwright, D15) con il suo pattern di default
		// per "*.spec.ts" — e falliscono tutti con "Playwright Test did not
		// expect test() to be called here", dato che quei file usano l'API
		// di @playwright/test, non quella di Vitest. I due pattern elencati
		// qui sotto sono gli stessi esclusi di default da Vitest
		// (node_modules, build, dist, ecc.) PIÙ `e2e/**`: `exclude` li
		// SOSTITUISCE, non li somma, quindi vanno ripetuti esplicitamente.
		exclude: [
			'**/node_modules/**',
			'**/dist/**',
			'**/.{idea,git,cache,output,temp}/**',
			'**/.svelte-kit/**',
			'e2e/**'
		]
	}
});
