# Architettura

Panoramica di come i pezzi di Vaulty si incastrano. Per il "perché" di ogni
scelta non ovvia vedi `.plan/DECISIONS.md` (D1-D31); per le minacce e i
confini di fiducia in dettaglio vedi `docs/THREAT_MODEL.md`; per il formato
esatto dei dati cifrati vedi `docs/FORMAT.md`/`docs/VAULT_FORMAT.md`.

## Vista d'insieme

Un singolo binario Go (`cmd/server/vaulty`) serve tutto: l'API dei link
temporanei, il BFF di autenticazione, l'API del vault, **e** la build
statica del frontend SvelteKit (`//go:embed`). Non ci sono microservizi: per
un team ≤20 persone un solo processo, orizzontalmente scalabile dietro
Postgres/Redis condivisi, è la scelta più semplice che soddisfa i requisiti.

```
                         ┌─────────────────────────────┐
  browser  ───HTTPS───▶  │        Caddy (edge)         │
                         └─────────────┬───────────────┘
                                        │ rete "backend" (interna)
                         ┌──────────────┴───────────────┐
                         │                               │
                 ┌───────▼────────┐            ┌─────────▼────────┐
                 │   app (Go)      │            │     Keycloak      │
                 │  (questo repo)  │◀──OIDC────▶│   (IdP, gruppi)    │
                 └───┬─────────┬───┘            └─────────┬─────────┘
                     │         │                           │
              ┌──────▼──┐  ┌───▼────┐                ┌─────▼─────┐
              │ Postgres │  │ Redis  │                │ Postgres   │
              │ (utenti, │  │(sessio-│                │(DB separato│
              │  vault)  │  │ni, link│                │ "keycloak")│
              └──────────┘  │tempora-│                └────────────┘
                            │  nei)  │
                            └────────┘
```

`deploy/compose.prod.yml` è la forma eseguibile esatta di questo diagramma
(reti `edge`/`backend`, quest'ultima `internal: true` — Postgres/Redis/
Keycloak non sono MAI raggiungibili dall'host, nemmeno per un errore di
configurazione che aggiungesse una riga `ports:` a uno di quei servizi).

## Il principio centrale: zero-knowledge

Il server **non ha mai, in nessun momento, la capacità di leggere** il
contenuto di un link temporaneo o di un elemento del vault. Non è una
promessa a parole: è una conseguenza strutturale di dove vivono le chiavi.

- **Link temporanei**: la chiave di cifratura vive nel fragment dell'URL
  (`#...`), che per definizione del protocollo HTTP **non viene mai inviato
  al server** (`docs/FORMAT.md`). Il server salva e restituisce solo un
  blob opaco `v1.…`.
- **Vault**: ogni utente ha una coppia di chiavi X25519 (`pk1.…` pubblica,
  privata cifrata con una passphrase che solo l'utente conosce — **mai
  trasmessa né derivabile dal server**). La chiave simmetrica di un vault
  (personale o aziendale) è generata nel browser, mai dal server, e
  wrappata per ciascun membro con la sua chiave pubblica — per questo un
  vault aziendale resta leggibile da membri con passphrase tutte diverse
  tra loro (vedi `docs/VAULT_FORMAT.md` §"Perché passphrase diverse non
  impediscono un vault condiviso" per il meccanismo per esteso). Ogni
  elemento è cifrato (AES-256-GCM, AAD legata a vault/elemento/versione —
  `vi1.…`) con quella chiave simmetrica, sempre lato client
  (`web/src/lib/crypto/`).

Conseguenza pratica, non solo teorica: **una passphrase persa è
irrecuperabile per progettazione** — non esiste un percorso di reset lato
server, perché il server non ha nulla da cui derivare la chiave privata.
Vedi `docs/AMMINISTRAZIONE.md` per cosa fare (e cosa NON si può fare)
quando succede.

## I quattro package applicativi

| Package | Responsabilità | Non fa |
|---|---|---|
| `internal/api` | Link temporanei (`create`/`reveal`), middleware trasversali riusati anche da `cmd/server` (header di sicurezza, logging, recovery, rate limit). | Non sa nulla di Keycloak/vault. |
| `internal/auth` | BFF OIDC verso Keycloak (Authorization Code + PKCE), sessioni server-side in Redis, CSRF, provisioning utenti (`VAULTY_MAX_USERS`), rilettura del claim `groups`. | Non emette né verifica alcuna chiave crittografica del vault — l'identità Keycloak e l'identità crittografica (X25519) sono concetti separati, collegati solo da `user_id`. |
| `internal/vault` | Tutte le rotte di vault personale/aziendale, identità crittografica, membership, rotazione della chiave aziendale. Programma solo contro interfacce (`VaultRepo`, `UserKeyRepo`, `KeyRepo`, ...) — mai contro Postgres direttamente. | Non si auto-protegge con `RequireSession`/`RequireCompanyMember`: è compito di `cmd/server/main.go` comporli (vedi `docs/API.md` per le guardie effettive), per non far conoscere a questo package la configurazione di sessioni/CSRF solo per cablare la propria catena. |
| `internal/webui` | Serve la build statica del frontend (`//go:embed all:dist`): asset con hash → cache lunga, tutto il resto (incluse le rotte client-side di SvelteKit) → `200.html`. | Zero conoscenza di CSP o altra policy di sicurezza (D16) — puro file serving, la CSP la decide `cmd/server` passandola come configurazione. |

`internal/store/pg` implementa le interfacce dei repository sopra (nessuna
route HTTP propria); `internal/store/redisstore` e `store.Memory`
implementano `store.Store` per i link temporanei, intercambiabili dietro la
stessa interfaccia (`VAULTY_STORE=memory|redis`).

`cmd/server/main.go` è l'unico punto che conosce tutti i pezzi insieme:
costruisce i repository Postgres reali, assembla le tre catene di
middleware (API pubblica, vault personale, vault aziendale — quest'ultima
con `RequireCompanyMember` in più), e cabla il mux radice (`buildRootMux`,
`cmd/server/main.go`) in ordine di specificità di path.

## Frontend

SvelteKit 5 (`adapter-static`, SPA pura: `ssr = false`, nessuna rotta ha
bisogno di essere pre-renderizzata lato server). La build esce direttamente
in `internal/webui/dist` (non in `web/build`): una direttiva `//go:embed`
non può referenziare `..`, quindi deve finire dentro l'albero del package Go
che la imbedda. Tutto lo stato sensibile (chiave privata, chiavi di vault
decifrate) vive **solo in memoria** (`web/src/lib/state/vault-keys.svelte.ts`,
rune Svelte 5) — mai in `localStorage`/`sessionStorage`/IndexedDB: un
refresh della pagina azzera tutto e richiede di nuovo la passphrase, per
design.

## Dove sono i confini di fiducia

Riassunto da `docs/THREAT_MODEL.md` §3 (lì il dettaglio completo):

- **Keycloak** è fidato per l'identità (chi è l'utente, a quali gruppi
  appartiene) e per la disponibilità, **mai per la riservatezza** del vault
  — non ha e non può ricostruire alcuna chiave crittografica.
  Un amministratore Keycloak malevolo può creare/cancellare utenti e
  gruppi, non leggere un solo byte di contenuto cifrato.
- **Il processo Go** (questo repo) è fidato per instradare correttamente le
  richieste, applicare le guardie di autenticazione/autorizzazione, e
  servire il codice JavaScript corretto (se quel codice fosse manomesso,
  l'intera garanzia zero-knowledge cadrebbe — da cui la CSP rigida sul
  frontend, T6/T20 in `THREAT_MODEL.md`). Non è fidato, e non ha bisogno di
  esserlo, per la riservatezza: vede solo ciphertext.
- **Postgres/Redis** sono fidati per la disponibilità e l'integrità dei
  dati persistiti, mai per la riservatezza (contengono solo blob cifrati e
  sessioni opache) — un dump del database non espone alcun contenuto.

## Perché questo ordine di fasi

Il progetto è stato costruito backend-prima (link temporanei → auth+vault →
frontend → container/CI-CD → documentazione), non perché sia l'unico ordine
possibile ma perché ogni fase successiva aveva bisogno di un contratto HTTP
già stabile su cui scrivere test reali (vedi `.plan/PLAN.md` e
`.plan/CONTRACTS.md` per i contratti fissati prima di ogni fase). Diverse
lacune nel contratto sono state scoperte progettando la fase successiva
(non scelte di design mancate, vedi D22/D24/D25 in `.plan/DECISIONS.md`) —
tutte risolte come piccole aggiunte additive, mai come riscritture.
