# Vaulty — Piano delle fasi

Vault self-hosted zero-knowledge per team ≤ 20 persone. Ordine vincolante: backend completo prima del frontend. Dentro ogni fase si parallelizza su file non sovrapposti.

## Fase 1 — Backend: link temporanei (IN CORSO)

Obiettivo: completare l'endpoint di lettura (`reveal`), aggiungere middleware di sicurezza, rate limiting, uno store Redis persistente e un `main.go` production-ready (config da env, timeout, graceful shutdown), con test completi (`-race`, HTTP, test vector del formato).

Criterio di completamento:
- `go build ./...` e `go test -race ./...` verdi su tutto il modulo.
- `create` + `reveal` rispettano `docs/FORMAT.md` e le garanzie T2/T3/T4/T10/T11/T12 di `docs/THREAT_MODEL.md`.
- Store intercambiabile Memory ↔ Redis dietro la stessa interfaccia `store.Store`.
- Test vector di `FORMAT.md` riprodotto anche in Go.
- Revisione di sicurezza indipendente senza punti critici/alti aperti.

Dettaglio task → `TASKS.md`. Decisioni di questa fase → `DECISIONS.md`. Firme condivise → `CONTRACTS.md`.

## Fase 2 — Backend: utenti, sessioni, vault (COMPLETATA)

Auth Keycloak via pattern BFF (Authorization Code + PKCE, sessione server-side in Redis, cookie `HttpOnly; Secure; SameSite=Lax`), provisioning con limite `VAULTY_MAX_USERS` (vedi `DECISIONS.md` D11 sul prefisso), ruolo aziendale dal claim `groups` (gruppo `/azienda`), CSRF, Postgres (utenti/vault/elementi/membership/audit log), crittografia del vault lato client (coppia di chiavi X25519 per utente — D5 —, chiave simmetrica per vault, AES-256-GCM per elemento con AAD legata a vault/item/versione, chiave aziendale cifrata per ciascun membro, rotazione alla rimozione di un membro) — `docs/VAULT_FORMAT.md` (documento separato, D8) da scrivere **prima** del codice. Aggiornamento di `THREAT_MODEL.md` con le nuove minacce T14-T19. `create` dei link temporanei protetta da sessione in questo giro (D10).

Dettaglio task → `TASKS.md` (sezione Fase 2). Decisioni → `DECISIONS.md` D5-D11. Design completo → piano approvato in sessione (riassunto in `PROGRESS.md`).

Criterio di completamento:
- `go build ./...`/`go vet ./...`/`go test -race ./...` verdi su tutto il modulo incluso `internal/auth`, `internal/vault`, `internal/store/pg`.
- `npm test` verde in `web/` incluso `vault.test.ts`.
- Flusso BFF verificato manualmente con Keycloak locale (login → callback → sessione → `/api/me`).
- `create` richiede sessione+CSRF, `reveal` resta senza autenticazione.
- Flusso vault personale e aziendale (onboarding chiave, creazione item, aggiunta membro, rotazione) verificato manualmente end-to-end.
- Revisione di sicurezza indipendente senza punti critici/alti aperti.

## Fase 3 — Frontend (IN CORSO)

SvelteKit + `adapter-static` (`fallback: '200.html'`), build servita da Go via `go:embed` (`internal/webui`). Tailwind v4 + shadcn-svelte (bits-ui ≥2.19.3, CSP-compatibile). Schermate condivisione/apertura segreto, login, sblocco vault, vault personale/aziendale, impostazioni. Budget < 100 KB JS compresso al primo caricamento. Test `vitest` + Playwright (route mocking, D15).

4 correzioni al backend di Fase 2 scoperte durante la progettazione (lacune nel contratto, non scelte di design): `GET /api/vault/personal/key`, `GET /api/vault/company/key`, `GET /api/vault/company/members/{userID}/public-key`, `PUT /api/me/identity/passphrase`.

Dettaglio task → `TASKS.md` (sezione Fase 3). Decisioni → `DECISIONS.md` D12-D18.

Criterio di completamento:
- `go build ./...` compila sempre, anche senza build frontend mai eseguita (placeholder in `internal/webui/dist`).
- `make build`/`make test` verdi (backend+frontend+Playwright).
- Budget JS verificato (~100 KB compressi al primo caricamento).
- CSP rigida applicata al frontend, nessuna regressione sulla CSP dell'API.
- Revisione di sicurezza indipendente senza punti critici/alti aperti.

## Fase 4 — Container, CI/CD, deploy (COMPLETATA)

Dockerfile multi-stage → distroless nonroot (D27). `deploy/compose.dev.yml` e `compose.prod.yml` (D28-D30), con primo login OIDC reale verificato in browser contro Keycloak locale. `deploy/deploy.sh` con rollback automatico su healthcheck, verificato dal vivo con un ciclo completo successo/fallimento/rollback (D31). GitHub Actions `ci.yml` (test+scansione Trivy) e `release.yml` (build multi-arch, firma cosign keyless, deploy SSH gated da approvazione manuale). Vincolo del piano rispettato: nessun server reale né dominio reale toccato — solo placeholder chiaramente marcati (`ghcr.io/gabriele-annese/vaulty`, `${VAULTY_DOMAIN:?}` senza default, segreti di test).

Dettaglio task → `TASKS.md` (sezione Fase 4). Decisioni → `DECISIONS.md` D27-D31.

Criterio di completamento:
- Immagine Docker costruita localmente, healthcheck funzionante, frontend+backend reali serviti correttamente.
- Stack di sviluppo (`compose.dev.yml`) verificato con un login Keycloak reale end-to-end in browser.
- Stack di produzione (`compose.prod.yml`) e `deploy.sh` verificati con un ciclo di deploy reale, incluso un rollback automatico forzato da un'immagine deliberatamente non sana.
- `ci.yml`/`release.yml` validi (parsing YAML), non eseguiti realmente su GitHub (nessun push/tag/secret reale in questa sessione).

## Fase 5 — Documentazione (COMPLETATA)

`docs/API.md`, `docs/ARCHITETTURA.md`, `docs/DEPLOY.md`, `docs/AMMINISTRAZIONE.md`, `docs/DEBUG.md` (nuovi), aggiornamento `docs/SVILUPPO_LOCALE.md` (riferimento a `compose.dev.yml`, milestone login reale), `README.md` (nuovo, non esisteva prima).

Dettaglio task → `TASKS.md` (sezione Fase 5).

Criterio di completamento:
- Tutta la documentazione elencata sopra esiste ed è accurata rispetto allo stato reale del codice (verificata leggendo `cmd/server/main.go`/`config.go`, `internal/vault/routes.go`, `internal/auth/server.go`, `deploy/*`, non scritta a memoria).
- `README.md` esiste e indirizza correttamente a ogni altro documento.
- Nessuna regressione: `go build`/`go vet`/`gofmt -l`/`go test -race` e `npm test`/`npm run check`/`npm run e2e` verdi dopo le modifiche di Fase 4-5 (nessuna delle quali tocca codice Go/TS).
