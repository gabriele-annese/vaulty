# Sviluppo locale e test

Questo documento spiega come lanciare la suite di test e come avviare il server
completo in locale, nello stato attuale del progetto (Fasi 1-4 completate: link
temporanei, autenticazione/vault, frontend SvelteKit reale servito dallo stesso
binario Go, e `docker compose` sia per lo sviluppo sia per la produzione — vedi
`deploy/`). Per la procedura di deploy in produzione vedi `docs/DEPLOY.md`;
questo documento riguarda solo la macchina di sviluppo.

## Prerequisiti

- Go (la versione richiesta è in `go.mod`, oggi 1.27).
- Node.js + npm (per il frontend in `web/`).
- Docker, **solo** se vuoi far girare i test di integrazione con Postgres
  reale o avviare il server completo con Postgres/Redis veri. Senza Docker
  puoi comunque lanciare tutta la suite di test automatica (i test che
  richiedono Postgres si saltano da soli, vedi sotto).

## Backend Go

Dalla radice del repo:

```bash
go build ./...                    # compila tutto
go vet ./...                      # analisi statica
gofmt -l .                        # deve stampare nulla (nessun file da formattare)
go test -race -count=1 ./...      # tutti i test, con rilevamento delle race condition
```

`-count=1` disabilita la cache dei test (altrimenti `go test` potrebbe
ripresentare un risultato vecchio senza rieseguire nulla); `-race` è
obbligatorio per i test che toccano stato condiviso (store, rate limiter,
sessioni) — è lo stesso standard usato in tutto il progetto, non solo
un'opzione facoltativa.

### Test che richiedono Postgres reale

La maggior parte dei test Go gira su fake in-memoria e non ha bisogno di
nulla. Un piccolo gruppo di test (in `internal/store/pg`) verifica invece i
repository **contro un Postgres vero**, perché un fake non riproduce vincoli
come le foreign key o il comportamento di `FOR UPDATE` sotto concorrenza —
esattamente il tipo di dettaglio su cui un revisore di sicurezza ha trovato
bug reali in passato. Questi test si attivano solo se è impostata
`VAULTY_TEST_POSTGRES_DSN`, e si saltano da soli (non falliscono) se la
variabile è assente o se Postgres non risponde:

```bash
docker run -d --name vaulty-pg-test -e POSTGRES_PASSWORD=vaulty -e POSTGRES_DB=vaulty -p 15432:5432 postgres:17-alpine

VAULTY_TEST_POSTGRES_DSN="postgres://postgres:vaulty@localhost:15432/vaulty?sslmode=disable" \
  go test -race -count=1 ./...

docker rm -f vaulty-pg-test   # quando hai finito
```

Questi test creano ed eliminano database temporanei dedicati (uno per
esecuzione, per non interferire tra loro) all'interno dello stesso Postgres:
non serve preparare schema o migrazioni a mano, le migrazioni (`goose`) le
eseguono i test stessi.

## Frontend (`web/`)

```bash
cd web
npm install        # solo la prima volta, o dopo che package.json cambia
npm test            # esegue tutti i test (vitest): crypto dei link + crypto del vault
npm run check        # type-check completo (svelte-check + TypeScript)
```

`npm test` lancia `vitest run` una sola volta e termina (adatto a CI/verifica
rapida); per lavorarci con i test che si rieseguono a ogni modifica usa
`npm run test:watch`.

### Build e avvio insieme al backend

La build di produzione del frontend (`adapter-static`) non scrive in `web/build`
ma direttamente dentro `internal/webui/dist` (vedi il commento in
`web/vite.config.ts`): una direttiva `//go:embed` non può referenziare `..`,
quindi la build deve finire nell'albero del package Go che la imbeddà. Per
questo esiste un `Makefile` alla radice del repo, che incapsula la sequenza
corretta:

```bash
make frontend   # npm ci + npm run build dentro web/, scrive in internal/webui/dist
make build      # come sopra, poi go build -o bin/vaulty ./cmd/server
make run        # come sopra, poi go run ./cmd/server
make test       # go test -race -count=1 ./... + npm --prefix web test
```

`go build ./...`/`go run ./cmd/server` **da soli** (senza prima `make
frontend`) compilano comunque: `internal/webui/dist/200.html` è committato
come placeholder apposta per questo (vedi il commento su `dist` in
`internal/webui/webui.go`) — ma in quel caso il server serve il placeholder,
non l'app reale. Per vedere l'app vera in un browser serve sempre aver
eseguito `make frontend` (o equivalente) almeno una volta.

Due modi per lavorarci durante lo sviluppo:

- **`npm --prefix web run dev`** (hot reload, proxy verso un backend Go reale
  in ascolto su `:8080` già configurato in `vite.config.ts` per `/api`,
  `/auth`, `/healthz`): il modo più rapido per iterare sull'interfaccia.
- **`make run`** (build reale + `go run ./cmd/server`, nessun hot reload):
  l'unico modo per verificare DAVVERO quello che un utente vedrà, incluso
  l'enforcement della CSP (il server calcola e applica gli header di
  sicurezza reali — vedi D21 in `.plan/DECISIONS.md`; `vite dev` non lo fa).
  **Importante**: alcuni bug critici di questa fase (CSP che bloccava
  l'intero bootstrap dell'app, `'wasm-unsafe-eval'` mancante per
  `hash-wasm`/Argon2id, una rotta API che cadeva silenziosamente sul
  fallback SPA) erano invisibili a `go build`/`go vet`/`npm run
  check`/`npm run build`/`vitest`/`playwright` con rete intercettata, e sono
  stati scoperti SOLO aprendo l'app così, in un browser vero, contro
  un'istanza reale del server. Prima di considerare un cambiamento
  frontend/CSP/routing finito, verificalo sempre in questo modo, non solo
  con i test automatici.

### Test end-to-end (Playwright)

```bash
cd web
npx playwright install chromium          # solo la prima volta
npm run e2e                               # playwright test
```

Scenari coperti (D15, .plan/DECISIONS.md: rete intercettata con
`page.route()`, non uno stack Postgres/Redis/Keycloak reale — quello arriva
in Fase 4): crea un segreto → lo legge → una seconda lettura fallisce;
login → raggiunge l'area del vault; un utente non aziendale non vede (né può
raggiungere) la voce "Vault aziendale". `playwright.config.ts` avvia da solo
`vite dev` su una porta dedicata (nessun bisogno di un backend Go in
ascolto: tutte le chiamate di rete sono mockate).

## Avviare il server completo in locale

Dalla Fase 2, il server richiede **sempre** Postgres e Redis (non solo per lo
store dei segreti: le sessioni di login vivono sempre in Redis), e un client
OIDC configurato per Keycloak. Dalla Fase 3, lo stesso server serve anche il
frontend reale (vedi sopra: esegui `make frontend` prima, o usa `make run`,
altrimenti vedrai solo il placeholder di bootstrap). Dalla Fase 4 i tre
servizi di supporto (Postgres, Redis, **e Keycloak con un realm già pronto**)
si avviano con un solo comando, invece dei `docker run` manuali usati nelle
fasi precedenti:

```bash
docker compose -f deploy/compose.dev.yml up -d
```

`deploy/compose.dev.yml` importa `deploy/keycloak/vaulty-realm.json`: un
realm `vaulty` con un client *confidential* `vaulty-bff` già configurato
(redirect URI `http://localhost:8080/auth/callback`, secret
`dev-secret-change-me` — SOLO per sviluppo) e due utenti di prova — `alice`
(nessun gruppo) e `bob` (membro di `/azienda`, quindi `is_company_member`).
Le password di questi utenti sono nel file del realm stesso. Questo file
**non include il server applicativo**: resta deliberatamente `go run`/`make
run` sull'host per iterazione rapida (debugger collegabile, nessuna build
Docker per ogni modifica) — `deploy/compose.prod.yml` è l'equivalente "con
l'app dentro", pensato per un deploy reale (vedi `docs/DEPLOY.md`).

Con lo stack su, avvia il server:

```bash
VAULTY_STORE=memory \
VAULTY_POSTGRES_DSN="postgres://postgres:vaulty@localhost:5432/vaulty?sslmode=disable" \
VAULTY_REDIS_URL="redis://localhost:6379" \
VAULTY_KEYCLOAK_ISSUER_URL="http://localhost:9999/realms/vaulty" \
VAULTY_KEYCLOAK_CLIENT_ID="vaulty-bff" \
VAULTY_KEYCLOAK_CLIENT_SECRET="dev-secret-change-me" \
VAULTY_PUBLIC_BASE_URL="http://localhost:8080" \
  make run
```

(`make run` invece di `go run ./cmd/server` diretto, se vuoi vedere anche il
frontend reale — vedi sopra.) Il server **si avvia correttamente** anche
senza Keycloak in piedi: la connessione a Keycloak è "lazy" (avviene solo
alla prima richiesta a `/auth/login`), così puoi testare `/healthz`,
`reveal` e le rotte del vault (che rispondono 401 senza sessione) senza
Keycloak. `/auth/login` risponderà invece 500 se Keycloak non è
raggiungibile — è il comportamento corretto, non un bug.

Prova manualmente:

```bash
curl http://localhost:8080/healthz
curl -i http://localhost:8080/api/vault/personal
# → 401, create/i percorsi del vault richiedono una sessione autenticata
```

Quando hai finito:

```bash
docker compose -f deploy/compose.dev.yml down -v
```

### Testare il login vero (milestone raggiunta in Fase 4)

Con `deploy/compose.dev.yml` su, il flusso OIDC completo è testabile
end-to-end in un browser vero, non solo nei test automatici: apri
`http://localhost:8080/login`, clicca il link di login, autenticati su
Keycloak come `alice` o `bob` (vedi il realm per le password), verifica il
redirect di ritorno e `GET /api/me` (`email`, `is_company_member` corretto
per ciascuno dei due). Prima della Fase 4 questo passaggio non era
testabile senza preparare un Keycloak a mano; ora è il modo standard di
verificare qualunque cambiamento a `internal/auth` prima di considerarlo
finito — gli stessi principi di "verifica in un browser vero, non solo nei
test" già visti per CSP/routing in Fase 3 valgono anche qui.

## Variabili d'ambiente del server

| Variabile | Obbligatoria? | Default | Note |
|---|---|---|---|
| `VAULTY_ADDR` | no | `:8080` | |
| `VAULTY_STORE` | no | `memory` | `memory` oppure `redis` (store dei segreti di Fase 1) |
| `VAULTY_REDIS_URL` | **sì** | — | serve sempre, anche con `VAULTY_STORE=memory` (sessioni BFF) |
| `VAULTY_POSTGRES_DSN` | **sì** | — | |
| `VAULTY_KEYCLOAK_ISSUER_URL` | **sì** | — | es. `https://keycloak.example/realms/vaulty` |
| `VAULTY_KEYCLOAK_CLIENT_ID` | **sì** | — | client *confidential* |
| `VAULTY_KEYCLOAK_CLIENT_SECRET` | **sì** | — | mai loggata |
| `VAULTY_PUBLIC_BASE_URL` | **sì** | — | senza slash finale, es. `https://vaulty.example` |
| `VAULTY_LOG_LEVEL` | no | `info` | `debug`/`info`/`warn`/`error` |
| `VAULTY_HSTS` | no | `false` | va acceso solo dietro TLS reale |
| `VAULTY_MAX_USERS` | no | `20` | limite di provisioning (brief: `SIGILLO_MAX_USERS` — qui `VAULTY_*` per coerenza, vedi `.plan/DECISIONS.md` D11) |
| `VAULTY_SESSION_TTL` | no | `24h` | |
| `VAULTY_DEFAULT_TTL` / `VAULTY_MIN_TTL` / `VAULTY_MAX_TTL` | no | 24h / 1m / 7d | TTL dei link temporanei |
| `VAULTY_RL_CREATE_RPM` / `VAULTY_RL_CREATE_BURST` | no | `5` / `3` | rate limit su `create` |
| `VAULTY_RL_REVEAL_RPM` / `VAULTY_RL_REVEAL_BURST` | no | `20` / `10` | rate limit su `reveal` |

Una variabile obbligatoria assente, o una presente ma scritta in modo
malformato (es. `VAULTY_HSTS=forse`), fa fallire l'avvio con un errore
chiaro: non esiste un "default silenzioso" per un valore sbagliato, per
scelta di sicurezza (vedi i commenti in `cmd/server/config.go`).

## Checklist rapida "ho rotto qualcosa?"

```bash
go build ./... && go vet ./... && gofmt -l . && go test -race -count=1 ./...
cd web && npm test && npm run check && npm run e2e
```

Se queste righe non stampano errori, lo stato del repo è quello verde
descritto in `.plan/PROGRESS.md` — ma vedi anche l'avvertenza sopra
("Build e avvio insieme al backend"): questi comandi non sostituiscono una
verifica manuale in un browser vero per un cambiamento a CSP, routing, o
qualunque altra cosa che dipenda dal comportamento reale del server servito
da `cmd/server`, non da un fake o da una rete mockata.
