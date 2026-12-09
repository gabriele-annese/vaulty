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
