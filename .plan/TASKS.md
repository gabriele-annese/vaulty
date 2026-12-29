# Task — Fase 1

Stato: `[ ]` da fare, `[~]` in corso, `[x]` fatto.

- [x] **0 — Pin dipendenze** (owner: orchestratore, sequenziale, prima di tutto)
  - File: `go.mod`, `go.sum`
  - `go get github.com/redis/go-redis/v9@v9.24.1 && go get golang.org/x/time@v0.16.0 && go get github.com/alicebob/miniredis/v2@v2.41.0 && go mod tidy`
  - Nessuna dipendenza da altri task.

- [x] **1 — Endpoint reveal + /healthz + wiring Routes()** (owner: sotto-agente A)
  - File: `internal/api/secrets.go`, `internal/api/health.go` (nuovo), `internal/api/secrets_test.go` (nuovo)
  - Dipende da: task 0 (per compilare con `Options` se già presenti i file di task 2/3 — altrimenti compila comunque usando firme vuote/placeholder fino all'integrazione)
  - Fatto quando: `POST /api/secrets/{id}/reveal` consuma lo store, 404 uniforme; `/healthz` 200; test HTTP di happy path, doppia lettura, id inesistente, payload invalido, Content-Type errato, TTL fuori range, body troppo grande — tutti verdi con `-race`.

- [x] **2 — Middleware** (owner: sotto-agente B)
  - File: `internal/api/middleware.go` (nuovo), `internal/api/middleware_test.go` (nuovo)
  - Dipende da: nessuno (nessun import da task 1/3)
  - Fatto quando: `SecurityHeaders`, `RequestLogger` (basato su `r.Pattern`), `Recover` implementati secondo `CONTRACTS.md`; test su headers, assenza id nei log, niente crash su panic.

- [x] **3 — Rate limiting per IP** (owner: sotto-agente C)
  - File: `internal/api/ratelimit.go` (nuovo), `internal/api/ratelimit_test.go` (nuovo)
  - Dipende da: task 0 (import `x/time/rate`)
  - Fatto quando: limiter per IP separato create/reveal, cleanup periodico, 429 + `Retry-After`; test su 429 e recupero.

- [x] **4 — internal/store/redisstore** (owner: sotto-agente D)
  - File: `internal/store/redisstore/*.go` (nuova cartella)
  - Dipende da: task 0 (import go-redis, miniredis)
  - Fatto quando: `Put`/`Take` con semantica identica a `Memory`, test con `miniredis` equivalenti a `memory_test.go`.

- [x] **5 — main.go hardening** (owner: sotto-agente E)
  - File: `cmd/server/main.go`, `cmd/server/config.go` (nuovo)
  - Dipende da: task 0; usa solo le firme di `CONTRACTS.md` (non serve il codice reale di 1/2/3/4 per scrivere questo task, solo per l'integrazione finale)
  - Fatto quando: config da env, `http.Server` con timeout espliciti, graceful shutdown, store selezionabile memory/redis.

- [x] **6 — Test vector FORMAT.md in Go** (owner: sotto-agente F)
  - File: `internal/cryptofmt/*_test.go` (nuova cartella, solo test, nessuna API esportata)
  - Dipende da: nessuno (stdlib pura)
  - Fatto quando: i due vettori e i 4 casi negativi di `FORMAT.md` sono riprodotti e verdi.

- [x] **7 — Integrazione** (owner: orchestratore)
  - Dopo 1-6: merge, `go build ./...`, `go test -race ./...`, risoluzione scostamenti dalle firme concordate.

- [x] **8 — Aggiornamento minimo THREAT_MODEL.md** (owner: orchestratore)
  - Aggiungere ai punti T4/T9 i parametri di rate limiting effettivi; chiudere la voce "TTL default" come decisa (vedi `DECISIONS.md` D1).

- [x] **9 — Revisione di sicurezza indipendente** (owner: sotto-agente revisore, sola lettura, non ha scritto il codice)
  - Confronto con `THREAT_MODEL.md` (T2,T3,T4,T9,T10,T11,T12) e principi di sicurezza del brief.
  - Trovati 1 HIGH, 1 MEDIUM, 3 LOW, 1 nota per la Fase 3. Tutti risolti dall'orchestratore (vedi sotto), tranne la nota (già corretta per come stanno le cose, solo da ricordare in Fase 3).

- [x] **9a — Fix findings revisione** (owner: orchestratore)
  - HIGH: `newID()` ignorava l'errore di `crypto/rand.Read` → ora propaga l'errore, `create` risponde 500 se il CSPRNG fallisce (`internal/api/secrets.go`).
  - MEDIUM: `store.Memory` non rimuoveva mai attivamente le entry scadute e mai lette → aggiunta `cleanupLoop`/`sweep` periodica (`internal/store/memory.go`).
  - LOW: `reveal` non controllava la lunghezza esatta dell'id (solo il charset) → ora `len(id) != idLen` è rifiutato prima di interrogare lo store.
  - LOW: `reveal` non applicava `http.MaxBytesReader` al body → aggiunto limite di 1024 byte.
  - LOW: log di `reveal` passava `err.Error()` grezzo del client Redis → ora logga solo `%T` (tipo dell'errore), mai il messaggio.
  - Nota (non bug): T12 (file sempre come allegato) dipende interamente dal frontend non ancora scritto — promemoria per la Fase 3, non un'azione per questo giro.
  - Dopo i fix: `go build ./...`, `go vet ./...`, `go test -race -count=1 ./...` di nuovo tutti verdi; `gofmt -l .` pulito.

# Task — Fase 2 (auth BFF + vault)

Stato: `[ ]` da fare, `[~]` in corso, `[x]` fatto.

- [x] **0 — Pin dipendenze** (owner: orchestratore, sequenziale, prima di tutto)
  - Go: `coreos/go-oidc/v3@v3.21.0`, `golang.org/x/oauth2@v0.38.0`, `jackc/pgx/v5@v5.13.0`, `pressly/goose/v3@v3.30.2` (senza `go mod tidy` finché non importate).
  - npm: `hash-wasm@4.13.0` in `web/`.

- [x] **1 — docs/VAULT_FORMAT.md + estensione CONTRACTS.md** (owner: orchestratore, gate prima dei task paralleli)
  - Formato `pk1.`/`vk1.`/`vi1.`, parametri Argon2id, flusso di rotazione, test vector (solo TS, vedi D9).
  - Firme esatte di `internal/auth`/`internal/vault` in `.plan/CONTRACTS.md` (append, sezione Fase 2).

- [ ] **A — internal/auth** (owner: sotto-agente, dopo 0+1)
  - OIDC/BFF (`/auth/login`, `/auth/callback`, `/auth/logout`, `/api/me`), sessioni Redis, CSRF, middleware `RequireSession`/`RequireCompanyMember`/`RequireCSRF`.

- [ ] **B — Postgres: migrazioni + repository** (owner: sotto-agente, dopo 0+1)
  - `internal/store/pg/migrations/*.sql` (goose) + repository users/vault/items/member_keys/key_versions/audit. Nessuna route HTTP.

- [ ] **C — internal/vault: route HTTP** (owner: sotto-agente, dopo 0+1, integrazione reale con B a fine onda)
  - Vault/elementi/membership/rotazione, contro l'interfaccia di repository fissata nei contratti.

- [ ] **D — web/src/lib/crypto/vault.ts** (owner: sotto-agente, dopo 0+1)
  - X25519, Argon2id via `hash-wasm` in Web Worker, wrap/unwrap, cifratura elementi — implementa esattamente VAULT_FORMAT.md.

- [x] **E — Collegamento internal/api ↔ sessione** (owner: sotto-agente, dopo A)
  - `RequireSession`+`RequireCSRF` su `POST /api/secrets`; `Options.Sessions`/`PublicBaseURL` resi OBBLIGATORI (fail loud, `New` va in panic se assenti) — scelta deliberatamente più severa di CONTRACTS.md, documentata in `secrets.go`.
  - `secrets_test.go` aggiornato con sessione finta; `reveal` verificato esplicitamente continuare a funzionare senza sessione.

- [x] **F — Test vector VAULT_FORMAT.md in TS** (già prodotto dentro il Task D: `vault.test.ts` contiene i vettori fissi calcolati dall'implementazione reale, round-trip e casi negativi — nessun task separato necessario)

- [x] **G — Integrazione** (owner: orchestratore, dopo tutto)
  - Cablaggio di `cmd/server/main.go`: Postgres (migrazioni+pool), Redis condiviso (sessioni sempre, store segreti se `VAULTY_STORE=redis`), `internal/auth`/`internal/vault` assemblati e avvolti con `Recover`/`RequestLogger`/`SecurityHeaders` (non si auto-avvolgono, per contratto) + `RequireSession`/`RequireCSRF` (quest'ultimo solo su metodi mutanti, `csrfOnMutatingMethods`).
  - Bug trovato e corretto durante il wiring: `/auth/login` rispondeva senza header di sicurezza (mancava l'avvolgimento di `internal/auth.Routes()`) — risolto.
  - `go build`/`go vet`/`gofmt -l`/`go test -race -count=1` verdi su tutto il modulo; `npm test`+`tsc --noEmit` verdi sul frontend.
  - Verifica manuale con Postgres+Redis reali via Docker: migrazioni eseguite, `/healthz` 200, `create`/vault senza sessione → 401, `/auth/login` fallisce con 500 pulito (Keycloak finto, atteso) con header di sicurezza presenti anche sull'errore.
  - `docs/THREAT_MODEL.md` aggiornato: T14-T19, confini di fiducia, attori, non-garanzie (passphrase irrecuperabile), decisioni aperte chiuse/chiarite.

- [x] **H — Revisione di sicurezza indipendente Fase 2** (owner: sotto-agente revisore, sola lettura, non ha scritto il codice)
  - Trovati 2 bug CRITICI e 1 scostamento moderato dal contratto:
    1. Il vault **personale** non aveva alcuna rotta per inizializzare la propria chiave di vault → `createItem` falliva sempre con 500 (violazione FK `vault_items.key_version → vault_key_versions`) contro Postgres reale. **Causa**: i test del package `vault` usano solo un fake in-memoria che non applica vincoli FK.
    2. Il bootstrap della chiave **aziendale** (primo membro) chiamava `StartRotation` ma mai `CompleteRotation`: la versione restava per sempre `status='rotating'`, `CurrentVersion` restava 0, e **nessun secondo membro poteva mai ricevere la chiave** — rompeva la funzione centrale del vault aziendale.
    3. `RequireCompanyMember` non era composto in `cmd/server/main.go` per le rotte company (mitigato da un controllo equivalente dentro ogni handler, ma non al livello di middleware previsto da `CONTRACTS.md`).

- [x] **H.a — Fix dei findings** (owner: orchestratore)
  - Aggiunta `PUT /api/vault/personal/key` (bootstrap della chiave del vault personale, analogo al bootstrap aziendale) — `internal/vault/personal.go`/`routes.go`.
  - `putMemberKey` (company.go) ora chiama `CompleteRotation` subito dopo il bootstrap (nessun elemento da migrare alla primissima versione, quindi può completarsi nello stesso momento in cui si crea).
  - `cmd/server/main.go`: `/api/vault/personal*`/`/api/me/identity` e `/api/vault/company*` ora hanno due catene di middleware distinte; solo la seconda compone `auth.RequireCompanyMember()`, come richiesto da `CONTRACTS.md`.
  - **Verifica reale, non solo unit test con fake**: nuovo file `internal/store/pg/vault_http_integration_test.go` (gated da `VAULTY_TEST_POSTGRES_DSN`, con isolamento per-test tramite un database Postgres dedicato creato/distrutto a ogni esecuzione, per il vincolo di singleton del vault aziendale) che esercita `vault.Server` REALE sopra repository Postgres REALI attraverso gli stessi percorsi HTTP di un client vero. Eseguito contro un Postgres via Docker: entrambi gli scenari (bootstrap personale → creazione item; bootstrap aziendale → secondo membro → rotazione) passano, ripetutamente (`-count=2`) e insieme al resto della suite.
  - `go build`/`go vet`/`gofmt -l`/`go test -race -count=1` (e `-count=2`) verdi su tutto il modulo, sia con Postgres reale disponibile sia senza (skip pulito).

# Task — Fase 3 (frontend)

Stato: `[ ]` da fare, `[~]` in corso, `[x]` fatto.

- [x] **0 — Correzioni backend + toolchain** (owner: orchestratore, sequenziale, gate per tutto il resto)
  - 4 correzioni al contratto di Fase 2 (vedi `CONTRACTS.md`): `GET /api/vault/personal/key`, `GET /api/vault/company/key[?version=N]`, `GET /api/vault/company/members/{userID}/public-key`, `PUT /api/me/identity/passphrase` — tutte testate con fake E contro Postgres reale (`vault_http_integration_test.go` estesa).
  - Tailwind v4 (`@tailwindcss/vite`) + shadcn-svelte (preset "vega", bits-ui 2.24.0 — ≥2.19.3 richiesto per compatibilità CSP). Componenti installati: button, input, label, textarea, dialog, switch, tabs, sonner, separator, alert, badge, card. Dipendenza mancante dall'installer (`cn@0.5.2`) aggiunta a mano.
  - `web/vite.config.ts`: `adapter-auto` → `adapter-static` (`fallback: '200.html'`, output `../internal/webui/dist`), proxy dev verso `:8080`. `+layout.ts`: `ssr = false`. `app.css`: palette Tailwind v4 (`@theme inline`) con arancio (orange-700/500 chiaro/scuro) e neutri, font di sistema (D12), rispetto di `prefers-reduced-motion`.
  - Nuovo package `internal/webui` (`//go:embed all:dist`, fallback SPA, cache lunga sugli asset con hash). **Bug trovato e corretto durante l'implementazione**: `//go:embed dist` SENZA il prefisso `all:` esclude in silenzio le cartelle che iniziano per `_` — e SvelteKit mette tutti gli asset sotto `_app/`, quindi l'intera build veniva imbeddata vuota senza alcun errore di compilazione. Scoperto solo testando la risposta HTTP reale di un asset, non dal solo `go build`. Corretto e aggiunto un test di regressione (`internal/webui/webui_test.go`) verificato fallire davvero (non solo skippare) con il bug reintrodotto a mano.
  - `internal/api/middleware.go`: `SecurityHeadersConfig.CSP` (vuoto → comportamento invariato) + `DefaultUICSP`. `cmd/server/main.go`: wiring di `/` con `internal/webui`, avvolto come auth/vault (non si auto-avvolge).
  - `Makefile` (`frontend`/`build`/`test`/`run`). `.gitignore` di radice: `internal/webui/dist/*` tranne `200.html` (placeholder di bootstrap — necessario perché `go:embed` richiede che la cartella esista con ≥1 file a compile-time).
  - Verificato manualmente: `go build` compila su un checkout simulato senza build frontend mai eseguita (solo placeholder); con Postgres+Redis reali via Docker, `/` serve l'app con la CSP nuova, un asset con hash riceve cache lunga, una rotta client-side (`/vault/aziendale`) riceve il fallback, `/healthz`/`/api/secrets` restano invariati con la CSP vecchia.

- [x] **A — Condividi + Link pronto + Apri segreto** (owner: sotto-agente, dopo 0)
  - `web/src/lib/api/secrets.ts`, `/condividi` (form + vista "Link pronto" interna, mai in cronologia separata), `/s/[id]` (hash letto al mount, `history.replaceState` immediato, reveal solo al click, mai una GET). 50/50 test verdi, verificato in browser: crea→link→apri→decifra→seconda lettura 404.

- [x] **B — Login + layout globale + tema + Impostazioni** (owner: sotto-agente, dopo 0)
  - `/login`, `+layout.svelte` (nav Condividi/Vault/Vault aziendale se membro/Impostazioni/Esci, `ModeWatcher`+`Toaster`), `/impostazioni` (tema tre stati, cambio passphrase). Bug minore di sotto-agente corretto a mano: import di sottopercorso senza estensione esplicita (`#lib/api/me` → `#lib/api/me.ts`) non risolti da `svelte-check` sotto `moduleResolution: "bundler"`.
  - **Bug CRITICO trovato testando il cambio passphrase in un browser vero** (vedi D24 in `DECISIONS.md`): `cmd/server/main.go` registrava `/api/me/identity` SENZA il pattern-prefisso gemello `/api/me/identity/` (a differenza di `/api/vault/personal[/]` due righe sotto) — `PUT /api/me/identity/passphrase` cadeva quindi silenziosamente sul fallback SPA (sempre 200, HTML dello shell), e il client, che controllava solo `res.ok`, mostrava "Passphrase cambiata" senza che la richiesta avesse mai raggiunto `internal/vault`. Corretto: aggiunta la riga mancante, estratto il cablaggio del mux radice in `buildRootMux` (prima inline e non testabile) con un test di regressione (`cmd/server/routes_test.go`, verificato fallire davvero col bug reintrodotto), e aggiunto un controllo difensivo in `changePassphrase` (`web/src/lib/api/identity.ts`) che verifica il corpo JSON della risposta invece di fidarsi del solo status 200. Verificato end-to-end in browser: cambio passphrase, nuovo sblocco con la nuova passphrase, elemento del vault personale decifrato correttamente.

- [x] **C — Vault personale + flusso sblocco** (owner: sotto-agente, dopo 0)
  - `vault-keys.svelte.ts` (chiavi SOLO in memoria, mai storage persistito), `vault-shared.ts` (CRUD comune testo/file), `/vault`, `/vault/personale`. Risolto il problema "id dell'elemento serve nell'AAD ma non esiste finché il server non risponde alla creazione" con un placeholder `crypto.randomUUID()` lato client, poi re-cifrato/aggiornato col vero id.

- [x] **D — Vault aziendale + membership + rotazione** (owner: sotto-agente, dopo 0, dipende dalle firme di C)
  - `vault-company.ts`, `/vault/aziendale` (tab Elementi/Membri/Rinnovo della chiave).
  - **Bug CRITICO trovato SOLO testando il rinnovo della chiave in un browser vero contro Postgres reale** (vedi D22 in `DECISIONS.md`): `CurrentVersion` resta sulla versione attiva vecchia per tutta la durata di un rinnovo (comportamento corretto e voluto), ma `startOrContinueRotation`/`pendingRotationItems`/`migrateRotationItem`/`putMemberKey` la usavano come se fosse la versione verso cui si migra — risultato, `POST /rotate` ripetuto creava all'infinito versioni orfane mai distribuite, e ogni migrazione reale di un elemento falliva con 409. Invisibile ai test unitari esistenti: il fake in memoria (`internal/vault/fakes_test.go::memStore`) non modellava affatto la distinzione di stato `active`/`rotating`.
  - **Corretto**: nuovo `KeyRepo.RotatingVersion`, i quattro handler derivano ora la versione target da lì (se >0) invece che da `CurrentVersion`; nuova autorizzazione in `putMemberKey` per l'autoabilitazione alla versione in rinnovo (con guardia contro due membri che generano indipendentemente due chiavi diverse per la stessa versione). Bug frontend collegato corretto in `+page.svelte` (banner "in attesa di accesso" confrontava `keyVersion` con il campo sbagliato, restando bloccato per sempre anche dopo l'autoabilitazione).
  - `memStore` riscritto per modellare correttamente `active`/`rotating`; nuovo test `TestCompanyRotation_MultiMemberFlow` (fake) e `TestVaultHTTP_CompanyBootstrapThenSecondMemberAndRotation` esteso con un rinnovo vero contro Postgres reale — entrambi verdi. Verificato end-to-end in browser: avvio rinnovo, autoabilitazione, migrazione di un elemento reale, completamento automatico (v1 retired/v2 active), un collega non ancora riabilitato mostrato correttamente in "Membri da ri-abilitare".

- [x] **E — Playwright** (owner: orchestratore, dopo A-D, D15: route mocking)
  - `web/playwright.config.ts` (webServer = `vite dev` su porta dedicata, nessun backend Go reale necessario: D15), `web/e2e/mocks.ts` (helper di `page.route()` condivisi), 3 file di scenario: crea→leggi→seconda lettura fallisce + link senza chiave nel fragment; login→vault (anonimo rimandato al login, autenticato raggiunge l'onboarding); utente non aziendale non vede (né può raggiungere) "Vault aziendale". 7 scenari, tutti verdi.
  - Due intoppi risolti durante la scrittura (entrambi del banco di prova, non bug dell'app): `shadcn-svelte`'s `Card.Title` renderizza un `<div>`, non un heading semantico — `getByRole('heading', ...)` non trovava nulla, sostituito con `getByText(..., {exact:true})`; una seconda navigazione allo STESSO link (per testare "seconda lettura fallisce") senza una navigazione intermedia è un cambio di solo-fragment (same-document), che non rimonta il componente Svelte — richiesta una navigazione verso un'altra pagina in mezzo.
  - `web/vite.config.ts` ha dovuto escludere `e2e/**` da Vitest (altrimenti raccoglieva anche gli spec di Playwright, falliti tutti con un errore non correlato — trovato dalla revisione di sicurezza indipendente, vedi D26).

- [x] **F — Integrazione + revisione di sicurezza + documentazione** (owner: orchestratore, dopo tutto)
  - **Revisione di sicurezza indipendente** (sotto-agente che non ha scritto il codice): confermato indipendentemente il bug di rotazione concorrente (D25, già in correzione in parallelo dall'orchestratore con lo stesso test di concorrenza) + 3 nuovi finding, tutti corretti: chiavi del vault non azzerate al logout (D26, MEDIO/ALTO), duplicazione mai convergente di `getIdentity`/`putIdentity` (D26, BASSO), `npm test` che raccoglieva per sbaglio gli spec Playwright (D26, BASSO). Nessun altro finding oltre questi e i bug già noti/corretti in D22/D24/D25.
  - **Documentazione aggiornata** (promemoria esplicito dell'utente, vedi `[[feedback-update-docs-every-phase]]`): `docs/THREAT_MODEL.md` (versione 0.3 — T6 da promessa a verificabile con la CSP reale, T12 confermato responsabilità del frontend, T16 aggiornato con la correzione D22/D25, nuovo T20 sulla classe di bug "rotta che cade sul fallback SPA", diagramma dei confini di fiducia aggiornato per il frontend servito dallo stesso processo); `docs/SVILUPPO_LOCALE.md` (sezione build/avvio frontend+backend insieme, `make frontend`/`build`/`run`/`test`, comandi Playwright, avvertenza esplicita su quali bug di questa fase erano invisibili a qualunque test automatico); `.plan/CONTRACTS.md` (aggiunto `KeyRepo.RotatingVersion` alla firma dell'interfaccia).
  - `go build`/`go vet`/`gofmt -l`/`go test -race -count=1 ./...` (con e senza Postgres reale) e `npm test`/`npm run check`/`npm run e2e` tutti verdi come stato finale di fase.
  - **Budget JS** (sezione dedicata del piano): lo shell "eager" (tutto ciò che `200.html` precarica con `modulepreload`/`<link rel=stylesheet>`, uguale per ogni rotta) pesa ~95 KB gzip; la rotta più pesante aggiunge ~7,5 KB di codice proprio (vault aziendale) sopra quello, per un totale di prima-vista di ~100-103 KB — in linea con il riferimento informale di ~100 KB del piano, non uno sforamento da investigare ulteriormente. `hash-wasm`/Argon2id (~12,4 KB gzip) confermato NON nello shell eager: caricato lazy solo quando si sblocca davvero un vault, come richiesto.

# Task — Fase 4 (container, CI/CD, deploy)

Stato: `[ ]` da fare, `[~]` in corso, `[x]` fatto. Eseguita in autonomia su istruzione esplicita dell'utente ("continua, se hai dubbi prendi la soluzione migliore non chiedere a me"), rispettando il solo vincolo esplicito del piano: nessun server reale né dominio reale toccato (placeholder chiaramente marcati ovunque: `ghcr.io/gabriele-annese/vaulty`, `${VAULTY_DOMAIN:?}` senza default, segreti `dev-secret-change-me`/di test).

- [x] **A — `Dockerfile` multi-stage + `.dockerignore`** (owner: orchestratore)
  - Stage frontend (`node:24-alpine`, `npm ci && npm run build`) → stage build (`golang:1.27-alpine`, `CGO_ENABLED=0`, `-trimpath -ldflags="-s -w"`, `ARG TARGETOS TARGETARCH` per supportare build multi-arch da `release.yml`) → stage runtime (`gcr.io/distroless/static-debian12:nonroot`, vedi D27). `HEALTHCHECK CMD ["/vaulty", "--healthcheck"]`.
  - Nuovo sottocomando `cmd/server/healthcheck.go` (`runHealthcheckAndExit`, intercettato in `main()` prima di `loadConfig()`) perché l'immagine distroless non ha `curl`/shell per un healthcheck convenzionale.
  - Verificato con una build reale locale: 29,2 MB, healthcheck funzionante, frontend servito correttamente, avvio riuscito contro Postgres/Redis reali via Docker.

- [x] **B — `deploy/compose.dev.yml`** (owner: orchestratore)
  - Solo i 3 servizi non fakeable (Postgres, Redis, Keycloak con import di `deploy/keycloak/vaulty-realm.json`) — il server applicativo resta `go run`/`make run` sull'host per iterazione rapida (deliberato, non un'omissione).
  - **Keycloak — scoperto e corretto un bug reale** (D28): un'importazione di realm scritta a mano non crea gli scope-client built-in (`profile`/`email`/`roles`/...) — verificato interrogando le API Admin REST prima/dopo il fix. Scope `profile`/`email`/`groups` definiti esplicitamente nel realm JSON.
  - **Healthcheck Keycloak — scoperto e corretto un bug reale**: Keycloak 26 espone gli endpoint di health SOLO sull'interfaccia di management (porta 9000), mai sulla 8080 — verificato dal log di avvio reale del container.
  - **Verificato manualmente (milestone): primo login OIDC reale dell'intera storia del progetto**, in browser, contro questo stack — login→callback→sessione→`/api/me` con `email`/`is_company_member` corretti per entrambi gli utenti di test (alice senza gruppo, bob in `/azienda`).

- [x] **C — `deploy/compose.prod.yml` + `Caddyfile` + supporto** (owner: orchestratore)
  - `compose.prod.yml`: `caddy` (edge, TLS automatico, dipende da `app` sano) → `app` (immagine da `Dockerfile`, `read_only`, `cap_drop: [ALL]`, `no-new-privileges`, healthcheck via `--healthcheck`) → `postgres`/`redis`/`keycloak`, questi ultimi tre SOLO sulla rete `backend` (`internal: true`, mai raggiungibile dall'host anche per errore di configurazione). Tutte le variabili sensibili con `${VAR:?messaggio}`, nessun default silenzioso per nulla che riguardi un dominio o segreto reale.
  - `deploy/postgres-init/01-keycloak-db.sql` (seconda database nello stesso Postgres, scelta dimensionale ragionevole per un team ≤20 persone), `deploy/.env.example` (documenta tutti i segreti richiesti), `deploy/Caddyfile` (routing path-based, validato con `caddy validate`).
  - **Scoperto e corretto prima di ogni test live** (D30): Keycloak pianificato su `/auth/` collideva direttamente con le rotte BFF dell'app stessa (`/auth/login`, `/auth/callback`, `/auth/logout`) — spostato su `/idp/` (`KC_HOSTNAME` e `handle_path` sincronizzati, commentati a vicenda).
  - **Scoperto e corretto durante un test manuale** (D29): `compose.dev.yml`/`compose.prod.yml` condividevano per default lo stesso nome di progetto Compose (nome della cartella) con servizi omonimi — aggiunto `name: vaulty-dev`/`name: vaulty-prod` esplicito a entrambi.

- [x] **D — `deploy/deploy.sh` (rollback automatico su healthcheck)** (owner: orchestratore)
  - Legge il tag attualmente in esecuzione da `docker inspect` (mai da un file separato, per definizione sempre sincronizzato con la realtà), distribuisce il nuovo tag, attende fino a 60s che l'healthcheck Docker di `app` riporti `healthy`, in caso di fallimento torna automaticamente al tag precedente e verifica di nuovo.
  - **Bug reale, significativo, trovato SOLO con un test dal vivo** (D31): `docker compose up -d` può fallire sincronamente quando una dipendenza con `condition: service_healthy` non è mai soddisfatta (qui, `caddy` verso `app`) — con `set -euo pipefail` attivo, questo saltava INTERAMENTE la logica di attesa/rollback, vanificando lo scopo stesso dello script. Corretto con `|| true` mirato sulle due invocazioni di `up -d` (non con la rimozione di `set -e`), con commento esteso sul perché.
  - Bug cosmetico collegato corretto (`failed_tag` catturato prima della riassegnazione della variabile di rollback).
  - **Verificato dal vivo, ciclo completo**: build di un'immagine `:test-good` reale dal `Dockerfile` e di una `:test-bad` deliberatamente non sana (da un binario Go di scarto che non risponde mai `/healthz`) — deploy di `test-good` riuscito direttamente; deploy di `test-bad` rilevato come mai sano dopo 60s, rollback automatico a `test-good` verificato di nuovo sano, uscita 1. Tutte le risorse Docker di test rimosse a fine verifica (container/reti/volumi, incluso un residuo dal progetto Compose "deploy" pre-D29).

- [x] **E — `.github/workflows/ci.yml`** (owner: orchestratore)
  - Job `backend` (container di servizio Postgres, `go vet`/`gofmt -l`/`go test -race` con `-count=1` contro Postgres reale — stesso principio di `docs/SVILUPPO_LOCALE.md`, i bug critici D22/D24/D25 erano invisibili ai soli fake —, `govulncheck`), `frontend` (`npm ci`/`check`/`test`/`build`/`audit --audit-level=high` non bloccante sulle dipendenze transitive di dev, Playwright headless via `npx playwright install --with-deps chromium`), `docker` (build locale via buildx, nessun push, scansione `aquasecurity/trivy-action` su HIGH/CRITICAL con `exit-code: "1"`).
  - Validato il parsing YAML (`python3 -c "import yaml; yaml.safe_load(...)"`), non eseguito realmente su GitHub in questa sessione (nessun push/PR reale creato).

- [x] **F — `.github/workflows/release.yml`** (owner: orchestratore)
  - Trigger solo su tag `v*` (mai un push normale — pubblicare e tanto più rilasciare un'immagine è un'azione deliberata). Job `build-and-push`: buildx multi-arch (`linux/amd64`,`linux/arm64`) verso `ghcr.io/gabriele-annese/vaulty`, poi firma keyless cosign (OIDC del workflow stesso, nessuna chiave privata da gestire, registrata sul log pubblico Rekor) del DIGEST risolto dal push (non del tag, che può essere riassegnato), poi SBOM SPDX allegato.
  - Job `deploy`: gated da un GitHub Environment `production` (approvazione manuale richiesta, da configurare una tantum nelle impostazioni del repository — non bypassabile dal workflow stesso), SSH verso l'host di destinazione (secrets `DEPLOY_HOST`/`DEPLOY_USER`/`DEPLOY_SSH_KEY`/`DEPLOY_PATH`, non popolati con valori reali in questa sessione) che invoca `deploy/deploy.sh` già verificato nel task D.
  - Validato il parsing YAML, non eseguito realmente (nessun secret reale configurato, nessun tag pubblicato).

# Task — Fase 5 (documentazione)

Stato: `[ ]` da fare, `[~]` in corso, `[x]` fatto.

- [x] **A — `docs/API.md`** (owner: orchestratore)
  - Riferimento umano di ogni rotta HTTP (link temporanei, BFF/Keycloak, identità, vault personale/aziendale, rotazione), derivato da `internal/vault/routes.go`/`internal/auth/server.go`/`internal/api/secrets.go` e da `.plan/CONTRACTS.md` (non duplicando le firme Go, solo il comportamento osservabile da un client HTTP). Tabella dei codici di stato comuni con il significato specifico di questa API (es. 404 sempre indistinguibile tra "non esiste" e "non è tuo", 409 quasi sempre idempotenza non un errore fatale).

- [x] **B — `docs/ARCHITETTURA.md`** (owner: orchestratore)
  - Vista d'insieme con diagramma ASCII (processo unico, reti edge/backend), spiegazione strutturale (non solo dichiarativa) del principio zero-knowledge, tabella di responsabilità dei 4 package applicativi, riassunto dei confini di fiducia (dettaglio completo resta in `THREAT_MODEL.md`), nota sul perché dell'ordine delle fasi.

- [x] **C — `docs/DEPLOY.md`** (owner: orchestratore)
  - Procedura end-to-end: prerequisiti host, `deploy/.env`, primo avvio, creazione del client Keycloak di produzione (non incluso pronto, a differenza di `compose.dev.yml` — spiegato il perché), aggiornamenti successivi via `deploy/deploy.sh` (mai `up -d` nudo), deploy automatico via `release.yml` con verifica della firma cosign, rollback manuale, nota sulle migrazioni non reversibili.

- [x] **D — `docs/AMMINISTRAZIONE.md`** (owner: orchestratore)
  - Gestione utenti/gruppi (tutta in Keycloak, non in Vaulty), quando e come ruotare la chiave aziendale (e cosa NON protegge), consultazione dell'audit log, sezione esplicita "passphrase persa" (cosa è recuperabile e cosa non lo è, per il vault personale vs aziendale), backup/restore (cosa salvare, perché un dump del database applicativo non espone contenuto in chiaro ma resta comunque un dato da proteggere per i metadati).

- [x] **E — `docs/DEBUG.md`** (owner: orchestratore)
  - Non un elenco generico, ma i problemi REALMENTE incontrati in questo progetto (uno per ciascuno dei bug critici D20-D22/D24/D25/D28/D29/D31), con sintomo osservato per primo e riferimento alla decisione corrispondente — pensato per essere riconosciuto la prossima volta che lo stesso sintomo ricompare, non per essere letto una volta e basta.

- [x] **F — Aggiornamento `docs/SVILUPPO_LOCALE.md`** (owner: orchestratore)
  - Sostituiti i comandi `docker run` manuali per Postgres/Redis/Keycloak con `docker compose -f deploy/compose.dev.yml up -d` (Fase 4); documentato il realm di prova pre-importato (utenti alice/bob); aggiunta la sezione "Testare il login vero (milestone raggiunta in Fase 4)" che sostituisce la precedente nota "non ancora testabile senza Keycloak".

- [x] **G — `README.md`** (owner: orchestratore, nuovo file, non esisteva prima)
  - Punto d'ingresso: cosa fa Vaulty, stack, avvio rapido, tabella di navigazione verso tutta la documentazione sopra.

- [x] **H — Verifica finale di fase** (owner: orchestratore)
  - `go build ./... && go vet ./... && gofmt -l . && go test -race -count=1 ./...` (con `VAULTY_TEST_POSTGRES_DSN` contro Postgres reale) e `cd web && npm test && npm run check && npm run e2e` rieseguiti per confermare che nessuna modifica di Fase 4/5 (nessuna tocca codice Go/TS, solo file Docker/CI/documentazione) abbia causato regressioni.

## 2026-12-29 — Scroll orizzontale, CSV, condivisione dal vault (D39, D40, D41)

- [x] **Scroll orizzontale nel dettaglio** — `grid-cols-[minmax(0,1fr)]` su `Dialog.Content`
  (risolve ogni dialogo), `wrap-anywhere` sui valori del dettaglio, maschera password a
  lunghezza fissa, dettaglio più largo su desktop. Regressione: `e2e/vault-dettaglio-overflow.spec.ts`,
  verificata fallire sul codice pre-fix.
- [x] **Fondamenta CSV** — `lib/csv/csv.ts` (RFC 4180, nessuna dipendenza) e
  `lib/csv/credentials.ts` (rilevamento formati, mappatura colonne, traduzione da/verso
  `VaultItemContent`). `note?` opzionale sulla variante credenziale.
- [x] **Export CSV** — `csv-export-dialog.svelte` con riverifica reale della passphrase;
  orchestrazione condivisa in `lib/vault/csv-flow.ts`.
- [x] **Import CSV** — `csv-import-dialog.svelte` in tre passi; ciclo sequenziale con
  avanzamento, duplicati, cartelle, interruzione pulita al blocco del vault.
- [x] **Condivisione dal vault** — `{t:'credential'}` e `{t:'bundle'}` in `Plain`,
  `share-dialog.svelte`, pulsante nel dettaglio e nella riga, selezione multipla con
  `selection-bar.svelte`.
- [x] **Lato destinatario** — `/s/[id]` rende credenziali e raccolte, scarica il CSV, e salva
  nel vault (solo con sessione) riusando `lib/vault/unlock.ts`, estratto dal gate.
- [x] **Documentazione** — `FORMAT.md` (due varianti + due test vector + casi negativi),
  `VAULT_FORMAT.md` (`note?`), `DESIGN.md` (misure dei modali e la regola sulla traccia grid),
  `DEBUG.md` (il bug dell'overflow), `API.md` (nessun endpoint nuovo), `DECISIONS.md` D39-D41,
  `PROGRESS.md`.
- [x] **Verifica finale** — `svelte-check` 0 errori, 242 test unitari, Playwright 30/30,
  `go vet` + suite Go verdi, `make build`, e un giro completo in un browser reale contro la CSP
  di produzione con lo stack Docker vero.

## 2026-12-29 (seguito) — Conteggio cartelle e creazione del vault da un link (D42, D43)

- [x] **Conteggio ricorsivo** — `countsByFolder` in `browse.ts`, usato da entrambe le modalità;
  test riscritto + quattro casi nuovi (verificati fallire sul codice precedente); singolare
  corretto nella vista a griglia.
- [x] **Conteggi del dialogo di eliminazione lasciati diretti** — verificato che
  `deleteFolderFlattenUp` sposta solo i figli di un livello.
- [x] **`createIdentityAndUnlock` + `MIN_PASSPHRASE_LENGTH`** estratti in `lib/vault/unlock.ts`;
  il gate di `/vault` delega.
- [x] **Pannello "Non hai ancora un vault"** su `/s/[id]`, con controllo dell'identità prima del
  modulo e creazione in un'azione sola.
- [x] **E2E** — `mockUtenteSenzaVault` in `mocks.ts` e tre scenari nuovi in
  `vault-condivisione.spec.ts`.
- [x] **Documentazione** — D42, D43, `PROGRESS.md`, `TASKS.md`.
- [x] **Verifica manuale nel browser** — eseguita contro la CSP di produzione dopo aver azzerato
  i dati di sviluppo (autorizzato dall'utente): conteggio ricorsivo in lista e griglia, dialogo
  di eliminazione rimasto diretto, e creazione del vault da `/s/[id]` con `bob`.
