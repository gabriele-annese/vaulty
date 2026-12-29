# Diario di avanzamento

## 2026-12-08

- Esplorato lo stato esistente del repo: creazione segreti già implementata e testata (store in-memory), ma mancano lettura (`reveal`), middleware, rate limiting, Redis, hardening di `main.go`, test HTTP.
- Creato `.plan/` (questo file, `PLAN.md`, `TASKS.md`, `DECISIONS.md`, `CONTRACTS.md`).
- Pin dipendenze (task 0): `github.com/redis/go-redis/v9@v9.24.1`, `golang.org/x/time@v0.16.0`, `github.com/alicebob/miniredis/v2@v2.41.0`.
- Lanciati 6 sotto-agenti in parallelo su file esclusivi (task 1-6): endpoint `reveal`+`/healthz`, middleware (security headers/logging/recovery), rate limiting per IP, `internal/store/redisstore`, hardening di `cmd/server`, test vector di `FORMAT.md` in Go. Un solo conflitto temporaneo (`Middleware`/`Chain` dichiarati sia da task 1 che da task 2) risolto autonomamente dal task 1 durante la propria esecuzione.
- Integrazione (task 7): `go build ./...`, `go vet ./...`, `go test -race -count=1 ./...` tutti verdi. `go mod tidy` eseguito dopo che il codice usa davvero le dipendenze (prima erano rimosse perché inutilizzate — nota per il futuro: pinnare le dipendenze con `go get` senza `tidy` fino a quando il codice le importa davvero).
- Aggiornato `docs/THREAT_MODEL.md` (task 8): T4/T9 con i parametri reali di rate limiting (create 5 req/min burst 3, reveal 20 req/min burst 10), T11 con riferimento a `r.Pattern`, chiusa la decisione aperta sul TTL default (24h, vedi `DECISIONS.md` D1).
- Revisione di sicurezza indipendente (task 9) completata: 1 HIGH, 1 MEDIUM, 3 LOW, 1 nota. Tutti i findings risolti (task 9a): `crypto/rand.Read` ora controllato in `newID()`; `store.Memory` ora pulisce attivamente le entry scadute; `reveal` valida la lunghezza esatta dell'id e limita il body con `MaxBytesReader`; il log di errori anomali dallo store non passa più il messaggio grezzo. Dopo i fix: build/vet/test di nuovo tutti verdi.
- **Fase 1 completata.** Criteri di completamento del piano tutti soddisfatti: build/test verdi con `-race`, `create`+`reveal` conformi a FORMAT.md/THREAT_MODEL.md, store intercambiabile Memory↔Redis, test vector riprodotto in Go, revisione di sicurezza senza punti critici/alti aperti (il HIGH trovato è stato risolto).

### Limiti noti / problemi aperti (Fase 1)
- T12 (file sempre come allegato, mai inline): la garanzia dipende interamente dal frontend, non ancora scritto (Fase 3) — il backend non ha e non può avere una difesa propria su questo punto in questa fase, dato che non vede mai nome/tipo file (sono dentro il payload cifrato). Promemoria per quando si scriverà la UI di apertura del segreto.
- `store.Memory` resta un placeholder locale a un solo processo (non condivisibile tra istanze) — già noto, per questo esiste `redisstore` per la produzione multi-istanza.

## 2026-12-09 — Fase 2: autenticazione BFF/Keycloak + vault personale/aziendale

- Confermate con l'utente 2 decisioni ad alto impatto prima di procedere: prefisso env `VAULTY_*` ovunque (non `SIGILLO_*` del brief letterale) e X25519 nativo senza fallback per browser datati.
- Scritto `docs/VAULT_FORMAT.md` (nuovo documento, non una sezione di `FORMAT.md`) PRIMA del codice: formati `pk1.`/`vk1.`/`vi1.`, parametri Argon2id, procedura di rotazione, test vector (solo TypeScript — D9, nessun CLI Go per il vault previsto dal brief).
- Pin dipendenze (task 0): `coreos/go-oidc/v3@v3.21.0`, `golang.org/x/oauth2@v0.38.0`, `jackc/pgx/v5@v5.13.0`, `pressly/goose/v3@v3.30.2` (Go); `hash-wasm@4.13.0` (npm, prima dipendenza del frontend oltre a SvelteKit/Vite/TS).
- Lanciati 4 sotto-agenti in parallelo (task A-D): `internal/auth` (BFF OIDC/PKCE, sessioni Redis, CSRF, provisioning), `internal/store/pg` (migrazioni goose + repository Postgres — ha scoperto e corretto da solo un bug reale nella migrazione testandola contro un Postgres via Docker), `internal/vault` (route HTTP, autorizzazione cross-utente, rotazione), `web/src/lib/crypto/vault.ts` (crypto lato client, 42 test inclusi i vettori calcolati dall'implementazione reale). Poi task E (protezione di `create` con sessione+CSRF — `Options.Sessions`/`PublicBaseURL` resi obbligatori, fail-loud, scelta più severa del contratto originale).
- Integrazione (task G, orchestratore): cablaggio di `cmd/server/main.go` (Postgres+migrazioni, Redis condiviso, assemblaggio auth/vault/api). Trovato e corretto durante il wiring un gap (`/auth/login` senza header di sicurezza, perché `internal/auth.Routes()` non si auto-avvolge per contratto). Verificato manualmente con Postgres+Redis reali via Docker.
- Aggiornato `docs/THREAT_MODEL.md`: T14-T19, confini di fiducia (Keycloak), attori, non-garanzie (passphrase irrecuperabile per design), decisioni aperte chiuse/chiarite.
- **Revisione di sicurezza indipendente (task H)**: trovati 2 bug CRITICI — (1) il vault personale non aveva alcuna rotta di bootstrap della propria chiave, quindi `createItem` falliva sempre con 500 contro Postgres reale (violazione FK); (2) il bootstrap della chiave aziendale non completava mai la rotazione, bloccando per sempre l'aggiunta di un secondo membro — ed 1 scostamento moderato dal contratto (`RequireCompanyMember` non composto a livello di middleware in `main.go`, mitigato da un controllo equivalente dentro gli handler). **Causa comune dei due bug critici**: tutti i test esistenti del package `vault` usavano solo fake in-memoria che non riproducono i vincoli di Postgres (foreign key, stati `active`/`rotating`) — nessun test collegava gli handler HTTP reali ai repository Postgres reali.
- **Fix applicati e verificati**: aggiunta `PUT /api/vault/personal/key`; `putMemberKey` ora chiama `CompleteRotation` dopo il bootstrap; separate in `main.go` le catene di middleware personale/aziendale (solo la seconda compone `RequireCompanyMember`). Scritto un nuovo test di integrazione (`internal/store/pg/vault_http_integration_test.go`, gated da `VAULTY_TEST_POSTGRES_DSN`, con database Postgres dedicato per test per isolarlo dal singleton del vault aziendale) che esercita `vault.Server` reale sopra Postgres reale attraverso gli stessi percorsi HTTP di un client — eseguito più volte con successo contro un Postgres via Docker.
- **Fase 2 completata.** `go build`/`go vet`/`gofmt -l`/`go test -race -count=1` (anche `-count=2`) verdi su tutto il modulo, sia con Postgres reale disponibile sia senza (skip pulito); `npm test`+`tsc --noEmit` verdi sul frontend.

### Limiti noti / problemi aperti (Fase 2)
- Il flusso OIDC completo (`/auth/callback`: scambio del code, verifica firma JWKS reale) non è stato verificato end-to-end contro un Keycloak reale in questa sessione (richiede un realm Keycloak configurato, previsto nella Fase 4 con `docker compose`) — tutta la logica non di rete (PKCE, provisioning, parsing claim) è testata automaticamente; l'avvio del server con Keycloak irraggiungibile è stato verificato fallire in modo pulito (500, non un crash) grazie all'inizializzazione lazy del provider OIDC.
- Rischio accettato e documentato (`VAULT_FORMAT.md`): un membro aziendale abilitato può rifiutarsi o non riuscire a wrappare la chiave per un nuovo membro/durante una rotazione — mitigato dalla ripetibilità dell'operazione da parte di un membro qualsiasi, non eliminato.
- Fasi 3-5 (frontend, container/CI-CD, documentazione) non ancora pianificate in dettaglio — da riprendere con un nuovo ciclo di pianificazione, rispettando l'ordine "backend completo prima del frontend" ormai soddisfatto.

## 2026-12-09/10 — Fase 3: frontend (voce di diario retroattiva)

Questa voce non è stata scritta a suo tempo (lacuna del diario, non del lavoro svolto —
tutto il resto di `.plan/` per questa fase, in particolare `TASKS.md` sezione Fase 3 e
D12-D21/D23-D26 in `DECISIONS.md`, è completo e dettagliato). Riassunto per non
lasciare un buco nella cronologia:

- Rebranding "Sigillo" → "Vaulty" (D23), incluse le stringhe di domain-separation
  crittografiche (AAD/HKDF-info), con rigenerazione dei test vector congelati eseguendo
  davvero l'implementazione aggiornata, mai calcolati a mano.
- Toolchain frontend (Tailwind v4, shadcn-svelte, `adapter-static`, `internal/webui` con
  `//go:embed all:dist` — D20 per il bug del prefisso `all:` mancante), CSP parametrizzabile
  (D16, D21 per l'hash dello script di bootstrap e `'wasm-unsafe-eval'`).
  4 correzioni al contratto di Fase 2 scoperte progettando il frontend (lacune, non scelte
  di design): `GET /api/vault/personal/key`, `GET /api/vault/company/key`,
  `GET /api/vault/company/members/{userID}/public-key`, `PUT /api/me/identity/passphrase`.
- Le 8 schermate del brief, in task paralleli su file non sovrapposti (Condividi/Link
  pronto/Apri segreto, Login/layout/tema/Impostazioni, Vault personale+sblocco, Vault
  aziendale+membership+rotazione).
- **Bug critici trovati SOLO testando in un browser vero, invisibili a build/vet/test
  automatici**: routing (`PUT /api/me/identity/passphrase` cadeva sul fallback SPA, D24);
  rotazione della chiave aziendale (`CurrentVersion` confusa con la versione "in rinnovo",
  D22); race condition concorrente su un bootstrap/rotazione (D25, indice unico parziale a
  livello di database). Più 3 finding di una revisione di sicurezza indipendente, tutti
  corretti (D26: chiavi non azzerate al logout, duplicazione mai convergente di
  `getIdentity`/`putIdentity`, `npm test` che raccoglieva per sbaglio gli spec Playwright).
- Playwright (D15, route mocking): 7 scenari, tutti verdi. Budget JS verificato (~100-103 KB
  compressi al primo caricamento, in linea con il riferimento informale del piano).
- **Fase 3 completata.**

## 2026-12-10 — Fase 4: container, CI/CD, deploy

- Istruzione dell'utente: "prosegui con le fasi 4 e 5", in continuità con "continua, se hai dubbi prendi la soluzione migliore non chiedere a me" già confermato in Fase 3 — eseguita in autonomia, rispettando l'unico vincolo esplicito del piano (nessun server/dominio reale toccato).
- `Dockerfile` multi-stage (frontend Node → build Go → runtime `gcr.io/distroless/static-debian12:nonroot`, D27) con sottocomando `--healthcheck` nel binario stesso (niente shell/curl in un'immagine distroless). Build locale reale: 29,2 MB, verificata funzionante end-to-end.
- `deploy/compose.dev.yml`: Postgres+Redis+Keycloak (import di un realm scritto a mano). Due bug reali scoperti e corretti interrogando le API Admin REST e i log di avvio di un Keycloak vero: scope-client built-in mancanti (D28) e healthcheck puntato alla porta sbagliata (management è 9000, non 8080). **Milestone**: primo login OIDC reale di tutta la storia del progetto, verificato in browser (alice/bob, claim `email`/`is_company_member` corretti).
- `deploy/compose.prod.yml` + `Caddyfile` + `postgres-init/`: reti `edge`/`backend` (quest'ultima `internal: true`), `app` con `read_only`/`cap_drop: [ALL]`. Due bug di progettazione scoperti PRIMA di un test live, per rilettura incrociata dei file: collisione di path `/auth/` fra Keycloak e le rotte BFF dell'app (D30, risolto spostando Keycloak su `/idp/`) e collisione di nome di progetto Compose fra dev e prod (D29, risolto con `name:` esplicito).
- `deploy/deploy.sh` (rollback automatico su healthcheck): bug reale e significativo trovato SOLO con un test dal vivo (build di un'immagine `:test-bad` deliberatamente non sana) — `set -e` interagiva con un fallimento sincrono di `docker compose up -d` dovuto a una dipendenza `service_healthy` mai soddisfatta, saltando interamente la logica di rollback (D31). Corretto con un `|| true` mirato, non con la rimozione di `set -e`. Ciclo completo verificato dal vivo: successo diretto, poi fallimento rilevato dopo 60s con rollback automatico riuscito. Tutte le risorse Docker di test rimosse a fine verifica.
- `.github/workflows/ci.yml` (test backend con Postgres reale, test frontend+Playwright, build Docker locale + scansione Trivy) e `release.yml` (build multi-arch, firma cosign keyless su OIDC del workflow, SBOM, deploy SSH gated da un GitHub Environment con approvazione manuale). Validato solo il parsing YAML — nessuna esecuzione reale su GitHub, nessun secret reale configurato.
- **Fase 4 completata.** Criteri del piano soddisfatti: immagine funzionante, stack dev con login reale verificato, stack prod + deploy.sh verificati con un ciclo di rollback reale, workflow CI/CD validi.

### Limiti noti / problemi aperti (Fase 4)
- `ci.yml`/`release.yml` non sono mai stati eseguiti realmente su GitHub Actions (richiederebbe un push/tag reale e secret reali, fuori perimetro per questa sessione) — solo la sintassi YAML è stata validata localmente.
- Il GitHub Environment `production` con reviewer obbligatorio va creato una tantum nelle impostazioni del repository: non esiste codice che lo faccia da solo (per scelta — è esattamente il controllo che garantisce l'approvazione manuale).

## 2026-12-10 — Fase 5: documentazione

- `docs/API.md` (riferimento HTTP leggibile, derivato da `internal/vault/routes.go`/
  `internal/auth/server.go`/`internal/api/secrets.go` e `.plan/CONTRACTS.md`),
  `docs/ARCHITETTURA.md` (vista d'insieme, principio zero-knowledge, confini di fiducia),
  `docs/DEPLOY.md` (procedura end-to-end, incluso il motivo per cui il client Keycloak di
  produzione non è precostruito), `docs/AMMINISTRAZIONE.md` (gestione utenti/gruppi via
  Keycloak, rotazione della chiave aziendale, audit log, passphrase persa — cosa è
  recuperabile e cosa no —, backup/restore), `docs/DEBUG.md` (un'entry per ciascuno dei bug
  critici reali già incontrati in questo progetto, non un elenco generico). Aggiornato
  `docs/SVILUPPO_LOCALE.md` (riferimento a `deploy/compose.dev.yml`, milestone del login
  Keycloak reale). Scritto `README.md` (non esisteva prima).
- **Fase 5 completata.** Verifica finale rieseguita dopo Fase 4-5 (nessuna delle quali tocca
  codice Go/TS): `go build`/`go vet`/`gofmt -l`/`go test -race -count=1` (con Postgres
  reale) e `npm test`/`npm run check`/`npm run e2e` tutti verdi.

## 2026-12-10 — Opzione "distruggi dopo la prima lettura" + fix logout Keycloak locale

Due richieste dell'utente dopo il completamento delle 5 fasi: un'opzione per i link
condivisi e un bug di logout già riscontrato in locale.

- **`burn_after_read` opzionale su `POST /api/secrets`, default `true`** (D32,
  `.plan/DECISIONS.md`): chi condivide può ora scegliere, con uno switch in `/condividi`
  ("Distruggi dopo la prima lettura", attivo di default), se il link si autodistrugge alla
  prima lettura (comportamento di sempre) o resta leggibile più volte fino alla scadenza.
  Nessun cambiamento al formato crittografico del link (`FORMAT.md`): è una scelta su come
  il server tratta lo stesso blob opaco, non sul suo contenuto. Toccati: `store.Store`
  (interfaccia), `store.Memory`, `internal/store/redisstore` (che non poteva più usare
  `GETDEL` da solo — ora un envelope JSON `{payload,burn}` + uno script Lua atomico
  `GET`+`DEL` condizionale), `internal/api/secrets.go` (`createReq.BurnAfterRead *bool`, per
  distinguere "assente" da "esplicitamente false"), `web/src/lib/api/secrets.ts`,
  `web/src/routes/condividi/+page.svelte`. Nuovi test in tutti i livelli (store, API,
  Playwright) che verificano letture multiple quando l'opzione è disattivata, oltre ai
  test già esistenti che continuano a verificare il default. `docs/FORMAT.md`/`API.md`/
  `THREAT_MODEL.md` (v0.4: garanzia 2 e T2/T10 ora condizionali, nuova non-garanzia
  esplicita) aggiornati in conseguenza.
- **Logout Keycloak locale: "Invalid redirect uri"** (D33): la logica di
  `internal/auth/server.go::buildLogoutURL` era già corretta; il client `vaulty-bff` in
  `deploy/keycloak/vaulty-realm.json` non aveva l'attributo `post.logout.redirect.uris`
  (separato da `redirectUris`, che un realm importato da JSON scritto a mano non eredita
  automaticamente a differenza di un client creato dalla console admin). Corretto
  aggiungendo `"attributes": {"post.logout.redirect.uris": "http://localhost:8080"}` al
  client. `docs/DEBUG.md` aggiornato con una entry dedicata (`--import-realm` non re-importa
  su un volume dati già esistente: chi aveva già uno stack `vaulty-dev` avviato deve
  ricrearlo con `down -v` o correggere lo stesso campo a mano dalla console admin).
- Verifica rieseguita dopo entrambe le modifiche: `go build`/`go vet`/`gofmt -l`/
  `go test -race -count=1 ./...` (con Postgres reale) e `npm test`/`npm run check`/
  `npm run e2e` tutti verdi.

## 2026-12-11 — Restyling controlli + ricerca/cartelle/tag/vista nei vault (D34)

- Richiesta dell'utente: restyling del selettore Testo/File e dei pulsanti-scadenza/switch
  "distruggi dopo la prima lettura" in `/condividi` (segnalati esteticamente brutti),
  pulsante copia-negli-appunti mancante nella vista di un elemento decifrato, e quattro
  funzionalità nuove nei vault (personale e aziendale): ricerca, cartelle/sottocartelle,
  tag, vista lista/griglia "stile app da desktop". Pianificata con un ciclo
  esplorazione(2 agenti)→design(1 agente Plan)→revisione propria→piano scritto, poi
  implementata in autonomia per fasi (fondamenta condivise → tre tracce indipendenti:
  vault personale, vault aziendale, item-form+condividi).
- **Decisione architetturale centrale (D34)**: tutto client-side, zero cambi a
  backend/API/involucro crittografico — confermato che `vault_items` non ha alcuna colonna
  in chiaro e che `VAULT_FORMAT.md` delega già lo schema applicativo al frontend. Cartelle
  = un elemento "registro" nascosto per vault (mai un concetto lato server); tag = campo
  diretto sull'elemento; ricerca sempre globale (non limitata alla cartella corrente);
  eliminare una cartella non vuota la "appiattisce verso l'alto" (nessuna cancellazione a
  cascata, confermato con l'utente). Nessun nuovo componente shadcn-svelte con overlay
  posizionato (Popover/Select/DropdownMenu), per non introdurre la prima superficie CSP di
  quel tipo in questo progetto — usato invece un `SegmentedControl` generico, `<select>`
  nativo stilizzato, un input a chip per i tag.
- Nuovi file: `#lib/vault/folders.ts`/`browse.ts` (+test), `#lib/state/vault-view-prefs.svelte.ts`
  (+test), `#lib/components/segmented-control.svelte`, `#lib/components/vault/{item-view-dialog,
  vault-toolbar,folder-dialog,browse-entry}.svelte`. Estratto anche il dialogo di
  visualizzazione (duplicato byte-per-byte tra personale/aziendale), necessario comunque per
  non duplicare la nuova logica "copia". Modificati `vault-shared.ts` (nuovi tipi
  `FolderNode`/variante `folders`, `createItemWithRealId` generalizzato dalla danza
  placeholder-id esistente), `item-form.svelte`, `condividi/+page.svelte`,
  `vault/{personale,aziendale}/+page.svelte`.
- **Verifica manuale end-to-end in un browser reale** (per il principio già consolidato in
  questo progetto — `docs/DEBUG.md` — che CSP/routing vanno verificati contro un server
  vero, non solo `vite dev`): avviato `deploy/compose.dev.yml` da zero, `make frontend` +
  `make run`, login reale come bob su Keycloak. Confermato funzionante con cifratura reale:
  creazione/navigazione/rinomina/eliminazione-con-appiattimento di cartelle, tag, ricerca
  globale con percorso cartella nei risultati, vista lista/griglia con persistenza
  indipendente per vault, copia negli appunti con toast — sia nel vault personale sia (dopo
  aver scoperto e aggirato D35, solo per questa sessione di test, senza toccare codice) in
  quello aziendale.
- **Scoperto durante questa verifica, NON introdotto da questo lavoro, NON corretto qui
  (fuori perimetro, area security-sensitive)**: nessun percorso di codice applicativo
  chiama mai `AddLogicalMember` — il vault aziendale non è attivabile da nessun utente, nemmeno
  il primissimo, su un database davvero vuoto. Dettagli completi, impatto e opzioni di
  design in D35 (`.plan/DECISIONS.md`). Segnalato esplicitamente all'utente.
- `.plan/DECISIONS.md` D34 (la feature) e D35 (il finding), `docs/VAULT_FORMAT.md`
  aggiornato con una nota sulla crescita dello schema applicativo.
- Verifica finale: `go build`/`go vet`/`gofmt -l`/`go test -race -count=1 ./...` (Postgres
  reale) e `npm test`/`npm run check`/`npm run e2e` (8 scenari) tutti verdi.

## 2026-12-11 (seconda voce) — Bug riportato dall'utente: niente è creabile subito dopo la passphrase (D36)

- L'utente ha riportato, dopo aver provato il lavoro precedente: "appena creo la passphrase
  per accedere al vault non mi fa creare nulla né cartelle né secrets... se refresho la
  pagina e accedo con la passphrase nuovamente al vault funziona tutto perfettamente".
- Diagnosticato leggendo `routes/vault/+layout.svelte` (file non toccato dal lavoro
  precedente, D34): corsa tra il gate di sblocco e la pagina del vault personale appena
  montata — `vaultKeys.isUnlocked` diventava vero PRIMA che il bootstrap della chiave del
  vault personale (`ensurePersonalVaultKey`, con la sua `PUT /api/vault/personal/key`)
  fosse completato, permettendo alla `GET /api/vault/personal` della pagina di vincere la
  corsa e mettere in cache `key_version=0` per sempre. Dettaglio completo in D36
  (`.plan/DECISIONS.md`).
- **Corretto**: spostata l'assegnazione di `vaultKeys.identityPrivateKey`/`identityPublicKey`
  a DOPO `await ensurePersonalVaultKey(...)`, in `submitCreate` e `submitUnlock`.
  `ensurePersonalVaultKey` prende già le chiavi come parametri, quindi non dipendeva da
  quell'assegnazione precoce — nessun altro comportamento cambiato.
- **Verificato dal vivo riproducendo esattamente lo scenario riportato**: stack
  `deploy/compose.dev.yml` ricreato da zero, utente mai esistito prima (alice), creata la
  passphrase e, SENZA alcun refresh, creato con successo sia un elemento sia una cartella
  al primo tentativo.
- `.plan/DECISIONS.md` D36, `docs/DEBUG.md` (nuova voce per riconoscere il sintomo se
  ricompare). Verifica finale: `go build`/`go vet`/`gofmt -l` e `npm test`/`npm run check`/
  `npm run e2e` (8 scenari) tutti verdi.

## 2026-12-11 (terza voce) — Nuovo tipo di elemento "Credenziale" (D37)

- Richiesta dell'utente: una sezione opzionale per i segreti con nome utente/password/URL
  di un sito, "stile grafico di Xpasskey" (app non identificata con certezza — presa una
  direzione generica "da gestore di password" già diffusa nel settore, segnalato
  esplicitamente all'utente).
- Stesso modello architetturale di D34: nessuna feature a parte, una terza variante di
  `VaultItemContent` (`{t:'credential', title, username, password, url, folderId?, tags?}`)
  — stessa cifratura dell'intero vault, nessuna cifratura doppia sulla password, nessun
  cambio di backend/API/involucro crittografico (`vi1.` invariato). Solo il titolo è
  obbligatorio.
- Modificati: `vault-shared.ts` (+test di round-trip/retrocompatibilità), `item-form.svelte`
  (terza opzione nel `SegmentedControl`, campi nome utente/password-con-occhio/URL),
  `item-view-dialog.svelte` (righe copiabili singolarmente, password mascherata a lunghezza
  fissa finché non rivelata, URL come link esterno cliccabile), `browse-entry.svelte`
  (icona a chiave dedicata in lista e griglia), `#lib/vault/browse.ts` (`ListEntry.type`
  esteso).
- Verificato dal vivo in un browser reale (stack `deploy/compose.dev.yml` fresco): creata
  una credenziale reale (GitHub, nome utente+password+URL), verificata la decifratura in
  visualizzazione (rivelazione password, copia dei tre campi, link cliccabile), la
  precompilazione corretta in modifica, e l'icona dedicata sia in lista sia in griglia.
- `.plan/DECISIONS.md` D37, `docs/VAULT_FORMAT.md` aggiornato. Verifica finale: `go build`/
  `go vet`/`gofmt -l`/`go test -race -count=1 ./...` (Postgres reale) e `npm test`/
  `npm run check`/`npm run e2e` (8 scenari) tutti verdi.

## 2026-12-26 — Fase 6: redesign del frontend (Hallmark, tema Vantage) e bug del timeout di idle

Due lavori indipendenti, tenuti in due commit separati.

### Il bug del timeout di idle (prima di tutto, commit isolato)

Regressione di `89fc047`, non un problema di backend: la pagina Impostazioni fotografava
`vaultIdlePrefs.minutes` all'inizializzazione del componente, cioè prima che l'`$effect` del
layout radice avesse letto `localStorage`. Dopo un F5 il campo mostrava sempre 30, e un
salvataggio successivo riscriveva 30 sopra la scelta dell'utente. Dettaglio in D29.
Causa comune con `a176f39`: nessun test copriva quella pagina, quindi entrambi i commit
erano verdi. Ora ce ne sono tre, incluso il percorso esatto del bug segnalato.

### Il redesign

Invocato Hallmark come `redesign`, profondità **full**, tema **Vantage per richiesta
esplicita** (nessun sorteggio), dial `object/steel`. Decisioni in D27-D30, sistema bloccato
in `docs/DESIGN.md`. Astryx valutato e scartato con motivazione (D27); Hairline non
disponibile su questa macchina.

- **Token**: scaffold di Hallmark adattato invece che affiancato — le variabili shadcn
  esistenti puntano ai token di Vantage, così tutte e undici le primitive già installate si
  ritematizzano da un posto solo. Due rinomini obbligati (`--color-signal`, `--color-ink-3`)
  perché shadcn usa `accent` e `muted` con un significato diverso.
  **Trappola trovata e disinnescata**: lo scaffold scrive regole su `[data-slot]` per i
  segnaposto fotografici, e shadcn-svelte marca con `data-slot` *ogni* componente — avrebbero
  dipinto un gradiente e messo `overflow: hidden` su tutta l'interfaccia.
- **Tipografia**: Geologica self-hosted (D28, supera D12).
- **Firma**: la mascotte come oggetto scansionato (`vantage/point-cloud.svelte`). I suoi
  pixel arancioni sono quelli che la sweep marca in lime: è il ponte fra marchio e tema,
  e il motivo per cui l'arancione non compete col segnale.
- **Composizione**: contenitore unico (prima la larghezza saltava fra 512, 672 e 896 pixel
  fra una sezione e l'altra); la `Card` smette di essere l'unico contenitore, sostituita
  dalle cornici ad angoli; il registro degli elementi diventa la firma dello strumento, con
  la data di modifica — che l'API esponeva da sempre e che non era mai stata mostrata;
  stati vuoti/caricamento/errore estratti in un componente solo (erano copiati byte per byte
  in due pagine, più lo stesso spinner in altri cinque punti).
- **Testi**: la spiegazione della distruzione alla lettura compariva **quattro volte** nello
  stesso schermo di `/condividi`; ora sta una volta sola, accanto all'interruttore, cioè dove
  la decisione si prende. Passata Unslop sulle stringhe riscritte: gli scanner lessicali sono
  solo per l'inglese e declinano, l'unico flag strutturale (uniformità di lunghezza) non si
  applica a microcopy che l'utente non legge mai insieme.

### Verificato

- `svelte-check` 0 errori; `npm test` 159/159; `go build ./...`; `make build`.
- **Playwright 11/11.** Baseline misurata su `master` prima di cominciare: 10 passati, 1
  fallito — quel fallimento era preesistente e il redesign della pagina di errore lo chiude
  per davvero (D30). Durante il lavoro ne avevo rotti tre, con un secondo "Nuovo elemento"
  dentro lo stato vuoto a 60px da quello dell'intestazione: duplicazione reale, non solo
  localizzatore ambiguo, rimossa.
- **Hallmark**: Floor da 23 FAIL a **0**, link 7/7, handler 69/70 con l'unico rimosso
  (il selettore di tema) messo a verbale nello stamp. Registro del "prima" in `.hallmark/`.
- **CSP di produzione in un browser vero**: build servita con esattamente la stringa di
  `internal/api.UICSP`. Geologica carica da `'self'` su tutte e sei le rotte, zero
  violazioni nostre. Ne restava una, non nostra (`#svelte-announcer`), resa innocua.
- **360px**: nessuno scroll orizzontale su nessuna rotta; target di tocco tutti ≥44px tranne
  la traccia dell'interruttore (18px), che però estende la propria area di tocco e la cui
  etichetta è interamente cliccabile — comportamento preesistente e deliberato.
- **`prefers-reduced-motion`**: la nuvola disegna un fotogramma e si ferma, verificato
  byte-identico a 3 secondi di distanza.

### Limiti noti / problemi aperti

- Le schermate applicative stanno dietro Keycloak: il render automatico di `sloplint` copre
  `/login`, `/s/[id]` e la pagina di errore, le altre sono state verificate a mano in un
  browser con la sessione simulata.
- `vault/aziendale/+page.svelte` resta un monolite da ~1300 righe. Il redesign ne ha
  ricomposto solo il template, senza toccare lo script né i tre tab: separarlo è un lavoro
  a sé.
- Gli asset della mascotte pesano ~900KB di PNG, non ricompressi in questa passata.
- Restano a verbale come WARN di Hallmark le etichette cliccabili lunghe senza `nowrap`
  (troncate per scelta già prima) e le virgolette dritte nei testi italiani.

## 2026-12-26 — Aggiunte dopo il redesign: pagina `/informazioni` e porta blindata rilevata

Richiesta dell'utente a redesign concluso. Dettaglio e motivazioni in D31.

- `point-cloud.svelte` prende una prop `subject`: la mascotte campionata da PNG come prima,
  oppure una porta blindata **generata** (cerchi, raggi, bulloni, volantino). Rotazione,
  sweep, pausa fuori schermo e rispetto della CSP restano un'implementazione sola.
- Nuova rotta pubblica `/informazioni`: cosa fa Vaulty, perché esiste, come funziona.
  Nessun numero e nessuna citazione — tutto quello che afferma è una proprietà verificabile
  del codice. Raggiungibile dalla navigazione, dalla barra anonima, da `/login` e da
  `/s/[id]`.
- `/s/[id]` mostra ora la stessa mascotte rilevata di `/login` al posto del profilo di
  sezione: chi apre un link condiviso spesso non ha mai visto Vaulty.
- Il lime sulla porta è stato ristretto al solo mozzo del volantino: acceso tutto, misurava
  circa 1700 pixel, cioè un riempimento, e il tema ne ammette uno non più grande di una
  pillola.

Verificato: `svelte-check` 0 errori, 159 test unitari, Playwright 11/11, `go vet`,
`make build`, Floor di Hallmark ancora 0 FAIL. A 360px e 1280px nessuno scroll orizzontale
su entrambe le pagine nuove.

## 2026-12-29 — Scroll orizzontale corretto, import/export CSV, condivisione dal vault

Richiesta dell'utente: un bug (lo scroll orizzontale nel dettaglio di una credenziale con URL
lungo) più tre funzionalità. Motivazioni e alternative in D39, D40, D41.

### Il bug

- Causa **misurata**, non dedotta: `Dialog.Content` era un `grid` senza
  `grid-template-columns`, e la min-content contribution di un testo `white-space: nowrap`
  (cioè di qualunque campo con `truncate`) gonfiava la traccia `auto` fino alla larghezza
  intera dell'URL — 448px di contenitore contro 1071px di contenuto.
- Una riga risolve tutti i dialoghi: `grid-cols-[minmax(0,1fr)]`. Nel dettaglio, `wrap-anywhere`
  al posto di `truncate`, e la maschera della password non rivela più la propria lunghezza.
- Il dettaglio si allarga su desktop (`sm:max-w-lg lg:max-w-2xl`), che era la seconda metà
  della richiesta.

### Le tre funzionalità

- **Import CSV**: sette formati riconosciuti dall'intestazione (Chrome/Edge/Brave, Firefox,
  Bitwarden, LastPass, KeePass, 1Password, Vaulty) più mappatura manuale per qualunque altro
  file. Parser RFC 4180 scritto in casa, nessuna dipendenza dentro il perimetro zero-knowledge.
- **Export CSV**: formato Chrome più `folder,tags` in coda, quindi ri-importabile sia in un
  browser sia in Vaulty. Richiede di riscrivere la passphrase (verifica Argon2id vera).
- **Condivisione dal vault**: dal dettaglio, dalla riga, o su una selezione multipla. Chi
  riceve legge la credenziale strutturata, la scarica in CSV, e — se ha una sessione — la salva
  nel proprio vault.

### Verificato

- `svelte-check` 0 errori; 242 test unitari (erano 159); Playwright 30/30 (erano 11);
  `go vet` pulito, suite Go invariata e verde; `make build` completo.
- I due nuovi test vector di `FORMAT.md` sono riprodotti **byte per byte** dall'implementazione
  Go indipendente di `internal/cryptofmt`: è la prova che l'involucro `v1.` non è cambiato.
- Il test di regressione sull'overflow è stato verificato **fallire sul codice pre-fix**
  (scrollWidth 2444 contro clientWidth 672) e passare dopo, a 1280px e a 360px.
- **Giro completo in un browser reale**, contro `make build` servito con la CSP di produzione e
  lo stack `deploy/compose.dev.yml`: login Keycloak → import di un CSV di Chrome con URL lungo,
  virgole dentro le note e 3 righe → apertura del dettaglio (nessuna barra orizzontale, URL
  leggibile per intero) → condivisione → apertura del link → salvataggio nel vault di chi
  riceve → export CSV. Zero violazioni CSP (`securitypolicyviolation` in ascolto, elenco vuoto).
- Controllato su Postgres reale: `vault_items` contiene **solo** blob `vi1.…`, zero occorrenze
  di qualunque password, nome utente o titolo in chiaro.
- Seconda apertura dello stesso link: sempre "non più disponibile". La garanzia di lettura unica
  non è stata toccata.

### Limiti noti

- Il titolo di un elemento **testo** non sopravvive a una condivisione: `{t:'text'}` ha il solo
  campo `d` e aggiungergliene uno romperebbe i test vector già congelati. Chi lo salva nel
  proprio vault ne riceve uno ricavato dalla prima riga. Dichiarato in `docs/FORMAT.md`.
- I **codici TOTP** dei CSV di Bitwarden/LastPass non vengono importati (Vaulty non ha il 2FA):
  la colonna compare fra quelle dichiarate ignorate, mai scartata in silenzio.
- L'import ricostruisce le cartelle **piatte**: una colonna `folder` che non corrisponde a un
  percorso esistente diventa una cartella di primo livello, non una gerarchia indovinata.
- `vault/aziendale/+page.svelte` resta il monolite già a verbale: questo lavoro gli ha aggiunto
  il cablaggio di CSV e condivisione, senza separarlo.

## 2026-12-29 (seguito) — Conteggio ricorsivo delle cartelle, e il vault creabile da un link

Due difetti trovati dall'utente provando il lavoro precedente. Motivazioni in D42 e D43.

- **Conteggio delle cartelle ricorsivo.** Era limitato ai figli diretti, e una cartella che
  conteneva solo una sottocartella piena si dichiarava vuota. Calcolato ora in una passata sola
  per chiamata di `browse()`, risalendo la catena dei genitori di ogni elemento. Il
  comportamento precedente era codificato in un test con quel nome: riscritto, non aggirato.
  Restano deliberatamente diretti i conteggi del dialogo di eliminazione, perché l'appiattimento
  sposta solo i figli di un livello.
- **Creare il vault dalla pagina di un link.** Chi aveva un account ma nessun vault finiva in un
  vicolo cieco, dopo aver già consumato un link a lettura unica. Il controllo dell'identità si
  fa ora prima del modulo, e chi non ha un vault vede come crearlo — con le stesse garanzie del
  primo accesso (conferma della passphrase, soglia minima, avviso sull'irrecuperabilità).
  `createIdentityAndUnlock` estratta in `#lib/vault/unlock.ts` e condivisa con il gate.
- Correzione di passaggio: la vista a griglia scriveva "1 elementi".

### Verificato

- `svelte-check` 0 errori; 247 test unitari (erano 242); Playwright 33/33 (erano 30);
  `go vet` e suite Go invariate e verdi; `make build`.
- I quattro nuovi test sul conteggio sono stati verificati **fallire sul codice precedente**,
  incluso il caso esatto segnalato (cartella con solo una sottocartella piena: diceva 0).
- Il refactoring del gate è coperto dai quattro spec e2e che passano dal primo accesso con
  cifratura vera.

- **Giro completo in un browser reale**, contro il binario servito con la CSP di produzione e
  lo stack `deploy/compose.dev.yml`. I dati di sviluppo sono stati azzerati prima (identità,
  vault ed elementi — su richiesta esplicita dell'utente, che ha accettato la perdita dei
  propri vault di prova), perché servivano due utenti senza vault:
  - `Cartella1 > Cartella2 > credenziale`: Cartella1 dice ora **1** (prima **0**), sia come
    "Cartella1 (1) · 1 voce" in lista sia come "1 elemento" in griglia, singolare compreso.
  - Il dialogo di eliminazione su Cartella1 continua a dire **"0 elementi e 1 sottocartelle"**:
    il conteggio ricorsivo non lo ha contagiato, ed è il numero onesto di ciò che verrà spostato.
  - `alice` tornata al primo accesso ha esercitato dal vivo il `submitCreate` rifattorizzato.
  - `bob`, con account ma senza vault, ha aperto un link di `alice` e visto il pannello **"Non
    hai ancora un vault"** invece di un errore; passphrase troppo corta e passphrase non
    coincidenti rifiutate; creato il vault, la credenziale è comparsa davvero nel suo vault e si
    riapre con la passphrase appena scelta.
  - Zero violazioni CSP su tutti i percorsi nuovi (`securitypolicyviolation` in ascolto).
  - Postgres: 3 elementi, tutti `vi1.`, zero occorrenze di contenuto in chiaro.

- **Un test instabile trovato e corretto** mentre si verificava: *"creato il vault dal link, la
  credenziale finisce davvero dentro"* falliva circa 2 volte su 10. Non un difetto del prodotto
  ma del test, che apriva l'elemento e cercava subito il nome utente — mentre il dialogo stava
  ancora decifrando. Ora attende prima il dialogo, come fanno gli altri test del file. Verificato
  con 8 esecuzioni consecutive della suite intera: 33/33 ogni volta.

### Limiti noti

- Il dialogo di eliminazione cartella scrive **"1 sottocartelle"**: stesso difetto di singolare
  già corretto nella vista a griglia, ma in un punto non toccato da questo lavoro. Non corretto
  per non allargare l'ambito; vale un intervento a sé.
