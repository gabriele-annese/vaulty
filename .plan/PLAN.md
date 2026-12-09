# Sigillo — Piano delle fasi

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

## Fase 3 — Frontend (DA PIANIFICARE)

SvelteKit + `adapter-static`, build servita da Go via `go:embed`. Schermate condivisione/apertura segreto, login, sblocco vault, vault personale/aziendale, impostazioni. Budget < 100 KB JS compresso al primo caricamento. Test `vitest` + Playwright.

## Fase 4 — Container, CI/CD, deploy (DA PIANIFICARE)

Dockerfile multi-stage → distroless nonroot. `deploy/compose.dev.yml` e `compose.prod.yml`. GitHub Actions (`ci.yml`, `release.yml`) con scansioni, firma cosign, deploy SSH con approvazione manuale e rollback automatico. **Richiede conferma dell'utente prima di toccare server reali o scegliere il dominio.**

## Fase 5 — Documentazione (DA PIANIFICARE, aggiornata via via)

`docs/api/`, `ARCHITETTURA.md`, `SVILUPPO_LOCALE.md`, `DEBUG.md`, `DEPLOY.md`, `AMMINISTRAZIONE.md`, aggiornamento `README.md`.
