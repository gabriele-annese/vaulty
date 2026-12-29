# Debug e troubleshooting

Problemi reali incontrati durante lo sviluppo di Vaulty, come sono stati
diagnosticati e come riconoscerli di nuovo. Non è un elenco esaustivo di
tutto ciò che può andare storto — è la lista di ciò che **è già andato
storto almeno una volta in questo progetto**, con il sintomo osservato per
primo. Per i dettagli tecnici completi di ciascuno vedi il riferimento a
`.plan/DECISIONS.md`.

## "Ho cambiato una rotta/CSP/comportamento del frontend e i test sono tutti verdi, ma non funziona in un browser vero"

**Questa è la classe di bug più pericolosa di questo progetto.** Tre volte
distinte (D21, D24, T20 in `.plan/DECISIONS.md`/`THREAT_MODEL.md`) un bug
critico era invisibile a `go build`/`go vet`/`npm run check`/`vitest`/
Playwright-con-rete-mockata, ed è stato scoperto solo aprendo l'app in un
browser reale contro un server reale:

- Una CSP troppo rigida che blocca il bootstrap stesso dell'app (nessun
  errore di build: il JavaScript è semplicemente bloccato a runtime dal
  browser, con solo una riga nella console).
- `hash-wasm`/Argon2id che richiede `'wasm-unsafe-eval'`, assente dalla CSP
  iniziale — stesso sintomo, visibile solo quando si sblocca davvero un
  vault.
- Una rotta `PUT /api/me/identity/passphrase` che cadeva silenziosamente
  sul fallback SPA (`200.html`, sempre `200 OK`) perché mancava il pattern
  prefisso gemello nel mux — il client, controllando solo `res.ok`,
  mostrava "fatto" senza che la richiesta avesse mai raggiunto
  `internal/vault`.

**Come riconoscerlo**: tutto verde nei comandi automatici, ma qualcosa non
funziona "a schermo". **Diagnosi**: apri gli strumenti di sviluppo del
browser (Console + Network) contro un server reale (`make run`, non `vite
dev` — quest'ultimo non applica la CSP reale), guarda se una richiesta
risponde con lo status giusto e con il `Content-Type` giusto (un 200 con
`text/html` dove ti aspettavi JSON è il segnale del fallback SPA). Vedi
anche `docs/SVILUPPO_LOCALE.md`, sezione "Build e avvio insieme al
backend".

## `go build ./...` fallisce su un checkout pulito dopo aver clonato il repo

**Causa più probabile**: non dovrebbe succedere — `internal/webui/dist/200.html`
è committato apposta come placeholder perché `//go:embed` richiede che la
cartella esista con ≥1 file a compile-time. Se succede comunque, verifica
che quel file non sia stato rimosso per errore (`.gitignore` locale in
`internal/webui/dist/` esclude tutto il resto, ma non quel file).

## Un'immagine/build Docker embedda un frontend vuoto (solo `200.html`, nessun asset)

**Causa storica** (D20 in `.plan/DECISIONS.md`): `//go:embed dist` (senza il
prefisso `all:`) esclude silenziosamente ogni file/cartella il cui nome
inizia per `_` o `.` — SvelteKit mette tutti gli asset compilati sotto
`_app/`, quindi l'intera build spariva senza alcun errore di compilazione.
**Verifica**: `internal/webui/webui.go` deve usare `//go:embed all:dist`,
non `//go:embed dist`. Il test di regressione `internal/webui/webui_test.go`
cattura questa classe di bug — se fallisce, è probabilmente questo.

## La rotazione della chiave aziendale si blocca, o un membro resta "in attesa" per sempre dopo essersi autoabilitato

**Causa storica** (D22 in `.plan/DECISIONS.md`): confusione tra
`CurrentVersion` (la versione *attiva*, che resta quella vecchia per tutta
la durata di una rotazione — comportamento corretto) e la versione verso
cui si sta migrando. **Verifica**: il codice che gestisce la rotazione deve
sempre derivare la versione target da `KeyRepo.RotatingVersion` quando
>0, mai da `CurrentVersion`. Se stai aggiungendo nuovo codice che tocca la
rotazione, leggi prima il commento esteso su `RotatingVersion` in
`internal/vault/vault.go` — è lì apposta perché questo errore è facile da
rifare.

## Due richieste concorrenti su un bootstrap/una rotazione producono un 500 invece di un esito idempotente

**Causa storica** (D25 in `.plan/DECISIONS.md`): una corsa reale (due
richieste HTTP quasi simultanee) che un singolo processo di test non vede
quasi mai, perché il fake in-memoria dei test unitari non replicava il
vincolo del database. **Verifica**: `StartRotation` (e ogni altra
operazione "crea la prima volta, altrimenti va bene già così") deve
intercettare esplicitamente `store.ErrExists` e rispondere con l'esito
idempotente di chi ha vinto la corsa, non lasciare propagare l'errore grezzo
come 500. Il test deterministico `TestCompanyRotation_ConcurrentStartIsIdempotent`
(`internal/vault/vault_test.go`, decoratore `racingKeys`) riproduce questa
classe di bug senza bisogno di goroutine reali — utile come modello se devi
scrivere un test simile per un'altra operazione idempotente.

## Subito dopo aver creato la passphrase del vault, creare un elemento/una cartella fallisce — ma dopo un refresh funziona

**Causa storica** (D36 in `.plan/DECISIONS.md`): una corsa tra
`routes/vault/+layout.svelte` (il gate di sblocco) e la pagina del vault
personale appena montata. Il gate impostava
`vaultKeys.identityPrivateKey`/`identityPublicKey` (che fa scattare
`vaultKeys.isUnlocked`, quindi il montaggio della pagina) **prima** di
attendere il completamento di `ensurePersonalVaultKey` — la funzione che fa
anche la `PUT /api/vault/personal/key` di bootstrap. La pagina appena
montata faceva la propria `GET /api/vault/personal` in parallelo a quella
`PUT`: se vinceva la corsa, metteva in cache `key_version = 0` per sempre
(letto una sola volta in `onMount`), e ogni creazione falliva in silenzio
da quel momento, in quella sessione del browser. Un refresh funzionava
sempre perché il bootstrap era già completato lato server a quel punto.
**Verifica**: in `+layout.svelte`, l'assegnazione a
`vaultKeys.identityPrivateKey`/`identityPublicKey` deve avvenire SEMPRE
dopo `await ensurePersonalVaultKey(...)`, mai prima, in entrambi
`submitCreate` e `submitUnlock` — mai lasciare che `isUnlocked` diventi
vero prima che la chiave del vault personale sia garantita pronta lato
server. Bug di sincronizzazione tra due componenti Svelte attraverso
richieste di rete reali: non riproducibile da un test Vitest isolato,
serve un browser vero (stessa classe di problema della prima voce di
questo documento).

## Un deploy fallito non torna mai indietro (il rollback automatico non scatta)

**Causa storica** (D31 in `.plan/DECISIONS.md`): `docker compose up -d` può
fallire **sincronamente** (uscita diversa da zero) quando una dipendenza
con `condition: service_healthy` (qui, `caddy` verso `app`) non è mai
soddisfatta — con `set -euo pipefail` attivo nello script, questo salta
interamente la logica di attesa/rollback sottostante. **Sintomo**: il log
di `deploy.sh` si ferma subito dopo il comando di deploy, senza mai
stampare "Attesa che il nuovo container risulti 'healthy'…". **Verifica**:
`deploy/deploy.sh` deve avere `|| true` su entrambe le invocazioni di
`up -d` (deploy in avanti e rollback) — se qualcuno lo rimuove pensando di
"semplificare", questo bug torna.

## Keycloak: login fallisce con "Invalid scopes: openid profile email groups"

**Causa storica** (D28 in `.plan/DECISIONS.md`): un realm importato da un
JSON scritto a mano (non un export completo di un realm esistente) non
crea automaticamente gli scope-client built-in (`profile`/`email`/`roles`/
...). **Verifica**: interroga le API Admin REST di Keycloak
(`GET /admin/realms/vaulty/client-scopes`) e controlla che `profile`/
`email`/`groups` esistano e siano assegnati al client come
default/optional scope — vedi `deploy/keycloak/vaulty-realm.json` per la
forma corretta.

## Keycloak: l'healthcheck del container non diventa mai `healthy`

**Causa storica**: Keycloak (dalla v26) espone gli endpoint di health
**solo sull'interfaccia di management, porta 9000** — mai sulla 8080
principale. **Verifica**: il log di avvio del container Keycloak riporta
esplicitamente "Management interface listening on http://0.0.0.0:9000" —
se l'healthcheck in `compose.dev.yml`/`compose.prod.yml` punta alla 8080,
va corretto a 9000.

## Keycloak: cliccando "Esci" compare la pagina di Keycloak "We are sorry... Invalid redirect uri"

**Causa storica** (D33 in `.plan/DECISIONS.md`): il logout usa RP-Initiated Logout
(`internal/auth/server.go::buildLogoutURL`), che manda a Keycloak `client_id` +
`post_logout_redirect_uri=<VAULTY_PUBLIC_BASE_URL>` — Keycloak valida questo
parametro contro un attributo del client **separato** da `redirectUris`
(`post.logout.redirect.uris`), che un realm importato da un JSON scritto a mano
non ha per niente, a differenza di un client creato dalla console admin (che lo
precompila con `+`, "stesso elenco di redirectUris"). **Verifica**: il client
`vaulty-bff` in `deploy/keycloak/vaulty-realm.json` deve avere
`"attributes": {"post.logout.redirect.uris": "http://localhost:8080"}` — un
valore indipendente da `redirectUris`, non riusabile per analogia nemmeno con
`+` (il valore che il backend manda, `http://localhost:8080`, non coincide con
`.../auth/callback`, l'unica voce di `redirectUris`). **Se il sintomo persiste
dopo aver corretto il file**: `--import-realm` importa un realm solo al
primissimo avvio di un volume dati vuoto, non lo re-importa su un realm già
esistente — ricrea il volume (`docker compose -f deploy/compose.dev.yml down -v
&& up -d`) o aggiorna lo stesso campo a mano dalla console admin (client
`vaulty-bff` → impostazioni di Logout → "Valid post logout redirect URIs").

## Container/reti/volumi Docker "fantasma" dopo aver lanciato `compose.dev.yml` e `compose.prod.yml` dalla stessa cartella

**Causa storica** (D29 in `.plan/DECISIONS.md`): senza un campo `name:`
esplicito, Compose deriva il nome di progetto dal nome della cartella
(`deploy` per entrambi i file) — container/volumi con lo stesso nome di
servizio (`postgres`, `redis`, `keycloak`) tra i due stack finiscono
condivisi/ricreati silenziosamente. **Verifica**: `docker compose ls` non
deve mai mostrare un progetto chiamato semplicemente `deploy` — deve
sempre essere `vaulty-dev` o `vaulty-prod` (i `name:` espliciti nei due
file). Se trovi residui con prefisso `deploy_*`/`deploy-*`, sono
probabilmente un'esecuzione fatta prima di questo fix.

## Un modale scorre in orizzontale, ma la pagina no — e `truncate` è già lì

**Sintomo** (segnalato dall'utente): aprendo una credenziale con un URL lungo compare una barra
di scorrimento orizzontale **dentro il dialogo**, su desktop come su telefono, anche se tutti i
campi hanno già `truncate`.

**Causa** (misurata, non dedotta: `clientWidth` 448px contro `scrollWidth` 1071px).
`ui/dialog/dialog-content.svelte` dichiarava `grid` senza `grid-template-columns`, quindi la
colonna implicita è `auto`, e la base size di una traccia `auto` è la *min-content contribution*
del suo item. Un testo con `white-space: nowrap` ha come min-content la larghezza **intera**
della stringa — e `white-space: nowrap` è esattamente ciò che `truncate` imposta.

Il tranello è lì: **`truncate` sembra proteggere e non protegge.** Azzera il minimo automatico
di shrink di un item **flex** (perché imposta `overflow: hidden`), ma non ha alcun effetto sulla
min-content contribution di una traccia **grid**. Un campo "troncato" dentro una griglia allarga
la griglia.

Il secondo pezzo: sullo stesso elemento c'era `overflow-y-auto`. Con `overflow-y: auto` e
`overflow-x: visible`, il CSS risolve `overflow-x` in `auto` — da qui una barra di scorrimento
vera invece di un semplice taglio.

**Correzione**: `grid-cols-[minmax(0,1fr)]` su `Dialog.Content` (risolve tutti i dialoghi alla
radice). `overflow-x: hidden` è stato provato e **non** funziona: taglia il contenuto, la barra
resta.

**Perché nessuno strumento l'aveva visto**: `web/shot.mjs` controlla
`documentElement.scrollWidth > innerWidth`, ma la **pagina** non scorreva — `base.css` ha
`overflow-x: clip` su `html, body`. La barra era dentro il modale. La regressione ora è coperta
da `web/e2e/vault-dettaglio-overflow.spec.ts`, che misura `scrollWidth`/`clientWidth` di
`[data-slot="dialog-content"]` a 1280px e a 360px — l'unico modo di vedere questo difetto è
misurare il layout in un browser vero.

**Come riconoscerlo di nuovo**: se un contenuto largo "sfonda" un contenitore che sembra avere
tutte le protezioni giuste, controlla se c'è una griglia nella catena e se qualche traccia è
`auto`. Vale anche fuori dai dialoghi.

## Dove guardare per sintomi non in questa lista

1. `docker compose -f deploy/compose.<dev|prod>.yml logs -f app` — log
   strutturati JSON (`slog`), un campo `err` quando qualcosa fallisce.
2. `GET /healthz` — se non risponde `200`, il processo Go non è il
   problema del momento a monte (rete/container), non ha nemmeno iniziato
   a servire richieste applicative.
3. `docker compose ... ps` — stato di ciascun healthcheck: se `app` non
   diventa mai `healthy` ma il processo sembra in esecuzione nei log, il
   problema è quasi sempre la connessione a Postgres/Redis/Keycloak
   all'avvio (il server fallisce l'avvio esplicitamente se Postgres/Redis
   non sono raggiungibili — vedi `cmd/server/main.go` — ma Keycloak è
   "lazy": un Keycloak irraggiungibile non impedisce l'avvio, fa solo
   fallire `/auth/login` con 500 alla prima richiesta reale).
4. `.plan/DECISIONS.md` — se il sintomo ricorda qualcosa già visto, la
   causa e la correzione esatta sono quasi certamente già documentate lì
   con tanto di test di regressione da cui ripartire.
