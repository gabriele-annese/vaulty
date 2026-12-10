# Log delle decisioni (ADR brevi)

## D1 — TTL di default confermato a 24h

**Contesto:** `THREAT_MODEL.md` elencava "TTL default 1h o 24h" come decisione aperta. Il codice esistente in `internal/api/secrets.go` implementa già `DefaultTTL = 24h`, `MinTTL = 1min`, `MaxTTL = 7 giorni`.
**Decisione:** manteniamo `DefaultTTL = 24h`. Un TTL di 1h sarebbe più sicuro ma meno pratico per condivisioni asincrone (es. destinatario che controlla la mail il giorno dopo); il rischio residuo è mitigato da lettura singola + 404 uniforme.
**Alternative:** 1h (scartata: troppo aggressiva per un vault di team), TTL configurabile per singola richiesta entro i limiti min/max (già supportato).
**Conseguenze:** chiudiamo questo punto in `THREAT_MODEL.md` come deciso, non più aperto.

## D2 — Librerie Fase 1

**Contesto:** servono client Redis, rate limiting, mock Redis per i test. Verificate contro il proxy dei moduli Go (non solo da conoscenza pregressa) l'8/12/2026.
**Decisione:**
- `github.com/redis/go-redis/v9@v9.24.1` — client ufficiale, mantenuto, API `SetNX`/`GetDel` coprono esattamente `SET NX EX` e `GETDEL` richiesti.
- `golang.org/x/time@v0.16.0` (`x/time/rate`) — sottorepo del team Go, token bucket stabile, evita di scrivere rate limiting "fatto in casa".
- `github.com/alicebob/miniredis/v2@v2.41.0` — mock Redis in-process per i test, mantenuto.
**Alternative:** implementazione manuale del token bucket (scartata: `x/time/rate` è standard e testato); altri client Redis (scartati: `go-redis` è lo standard de facto, già nominato nel brief).
**Conseguenze:** pin fatto una sola volta dall'orchestratore (task 0) per evitare conflitti su `go.mod`/`go.sum` tra task paralleli.

## D3 — CSP per l'API (Fase 1)

**Contesto:** il backend in questa fase serve solo JSON, nessun HTML/JS.
**Decisione:** `Content-Security-Policy: default-src 'none'; frame-ancestors 'none'` su tutte le risposte API — massimamente restrittiva perché non c'è nulla da eseguire o renderizzare. La CSP per il frontend (Fase 3) sarà diversa e più permissiva quanto basta (`script-src 'self'`, no inline/eval/CDN), definita a parte.
**Conseguenze:** nessuna, è un header aggiuntivo non distruttivo.

## D4 — Nessun `X-Forwarded-For` in Fase 1

**Contesto:** il rate limiting per IP legge `r.RemoteAddr`. In Fase 1 non c'è ancora un reverse proxy davanti al server Go.
**Decisione:** non leggere `X-Forwarded-For`/`X-Real-IP` ora (sarebbe spoofabile da chiunque senza un proxy fidato davanti che lo imposti/sanitizzi). Quando Caddy entrerà in gioco (Fase 4), andrà rivisto per leggere l'IP reale del client passato dal proxy.
**Conseguenze:** nota esplicita lasciata nel codice (`ratelimit.go`) e da riprendere in Fase 4.

## D5 — X25519 per il vault, senza fallback per browser datati

**Contesto:** il brief chiedeva di verificare il supporto reale della Web Crypto API per l'algoritmo asimmetrico del vault (X25519 o ECDH P-256) e registrare la scelta. Verificato (dicembre 2026): X25519 nativo in `crypto.subtle` (`generateKey`/`deriveBits`) su Chrome 133+, Firefox 130+, Safari 17.0+ — circa 91% di copertura globale secondo caniuse, ma Vaulty è uno strumento interno per un team ≤20 persone invitato dall'admin, non un prodotto pubblico.
**Decisione (confermata con l'utente):** X25519 nativo via Web Crypto, **nessun fallback** a P-256 o a una libreria WASM per browser più vecchi. Un solo percorso crittografico da scrivere, testare e mantenere.
**Alternative:** P-256 universale (~99% di copertura) scartata perché più complessa da usare correttamente (validazione dei punti sulla curva, storicamente più footgun) e non è lo standard moderno de facto (age, Signal, WireGuard usano Curve25519); X25519 con fallback via `@noble/curves` scartata perché raddoppia il codice crittografico da mantenere per un beneficio marginale su un team interno.
**Conseguenze:** se in futuro emergesse un bisogno reale di supportare browser non aggiornabili, va rivalutato esplicitamente (non è una scelta impossibile da cambiare, ma non la progettiamo preventivamente ora).

## D6 — Migrazioni Postgres con `pressly/goose/v3`

**Contesto:** il brief richiede migrazioni SQL versionate incluse nel binario (`go:embed`). Verificate (dicembre 2026) sia `golang-migrate/migrate` (v4.20.1) sia `pressly/goose/v3` (v3.30.2): entrambe mantenute attivamente e compatibili con `go:embed`.
**Decisione:** `pressly/goose/v3@v3.30.2`. API pensata per l'uso come libreria con `go:embed` come caso d'uso primario (`goose.SetBaseFS`), meno sottopacchetti da importare rispetto a `golang-migrate` (che separa driver/source in moduli distinti), file SQL con direttive `-- +goose Up`/`-- +goose Down` leggibili in review.
**Alternative:** `golang-migrate` — scartata non per demerito (è altrettanto valida) ma per un footprint di dipendenze maggiore, meno coerente con lo stile minimalista del progetto (solo `net/http`, `log/slog`).
**Conseguenze:** `goose` richiede un `*sql.DB` per le migrazioni (via `pgx/v5/stdlib.OpenDB`), mentre il resto dell'app userà `pgxpool.Pool` nativo per le query a runtime — i due convivono, l'`*sql.DB` delle migrazioni si chiude subito dopo l'uso all'avvio.

## D7 — `hash-wasm` per Argon2id nel browser

**Contesto:** Web Crypto API nativa offre solo PBKDF2 come KDF da password, non Argon2id (richiesto dal brief per cifrare la chiave privata dell'utente con la passphrase di sblocco). Verificate (dicembre 2026) `argon2-browser` (ultima release 1.18.0, 2022, repository abbandonato) e `hash-wasm` (repository attivo, release recenti, nessuna vulnerabilità nota).
**Decisione:** `hash-wasm@4.13.0`, eseguita in un Web Worker per non bloccare il thread UI durante il KDF (operazione volutamente lenta).
**Alternative:** `argon2-browser` — scartata, abbandonata dal 2022.
**Conseguenze:** prima dipendenza npm del frontend oltre a SvelteKit/Vite/TypeScript/Vitest — va mantenuta aggiornata come qualunque altra dipendenza di sicurezza (Dependabot, Fase 4).

## D8 — Formato del vault in un documento separato (`docs/VAULT_FORMAT.md`)

**Contesto:** `docs/FORMAT.md` è scritto e testato specificamente per il formato dei link temporanei (`v1.`/futuro `v2.`), con la promessa "se un'implementazione non supera i test vector in fondo, è sbagliata" legata a quel solo ambito.
**Decisione:** il formato del vault (identità utente, chiavi di vault, rotazione — prefissi `pk1.`/`vk1.`/`vi1.`) va in un nuovo documento `docs/VAULT_FORMAT.md`, con una sola riga di rimando aggiunta in fondo a `FORMAT.md`.
**Alternative:** una sezione "Vault v1" dentro `FORMAT.md` — scartata, mescolerebbe due formati con primitive e versionamento indipendenti dentro lo stesso documento/promessa di conformità.
**Conseguenze:** nessuna, sono documenti indipendenti che si possono evolvere separatamente.

## D9 — Test vector del vault solo in TypeScript

**Contesto:** il criterio di completamento del progetto cita test vector di `FORMAT.md` verificati sia in TypeScript sia in Go — ma quel criterio riguarda il formato v1 dei link (dove il brief prevede esplicitamente un CLI Go come client alternativo, T7 del threat model). Per il vault non esiste nel brief alcun CLI Go equivalente.
**Decisione:** i test vector di `docs/VAULT_FORMAT.md` sono scritti e verificati solo in TypeScript (`web/src/lib/crypto/vault.test.ts`), nello stesso stile di `crypto.test.ts`. Il server Go non implementa il formato del vault: deve restare crypto-blind per design (zero-knowledge).
**Alternative:** scrivere comunque un'implementazione Go del formato vault solo per i test — scartata, sarebbe codice speculativo senza alcun consumatore reale.
**Conseguenze:** se in futuro nascerà un CLI Go per il vault, si scriveranno allora anche i vettori Go, riusando questa stessa documentazione.

## D10 — `create` (link temporanei) richiede sessione autenticata dalla Fase 2

**Contesto:** il requisito 1 del brief dice "chiunque sia autenticato condivide un segreto" — non ancora applicato in Fase 1, dove `create` era aperta a chiunque.
**Decisione:** `POST /api/secrets` viene avvolta con `auth.RequireSession`+`auth.RequireCSRF` in questo stesso giro (Fase 2), non rinviata a un task separato. `POST /api/secrets/{id}/reveal` resta **senza** autenticazione: il destinatario del link non è necessariamente un utente Vaulty (coerente col modello degli attori di `THREAT_MODEL.md`, che parla di "chiunque abbia il link completo").
**Alternative:** rinviare la protezione di `create` a un task a parte — scartata, lascerebbe il prodotto con un requisito esplicito del brief non implementato più del necessario.
**Conseguenze:** `internal/api/secrets_test.go` va aggiornato per iniettare una sessione di test nei casi che riguardano `create`.

## D11 — Prefisso env `VAULTY_*` anche per le variabili nominate `SIGILLO_*` nel brief

**Contesto:** il brief nomina esplicitamente `SIGILLO_MAX_USERS`, ma tutto il codice Go esistente (Fase 1) usa il prefisso `VAULTY_` (`VAULTY_ADDR`, `VAULTY_STORE`, ecc.), coerente col nome del modulo Go (`vaulty`).
**Decisione (confermata con l'utente):** si resta su `VAULTY_*` per tutte le variabili, incluso `VAULTY_MAX_USERS` al posto del nome letterale del brief.
**Alternative:** `SIGILLO_*` solo per le nuove variabili — scartata, avrebbe creato un'incoerenza tra variabili vecchie e nuove senza un reale beneficio.
**Conseguenze:** documentare questa mappatura in `docs/AMMINISTRAZIONE.md` quando verrà scritto (Fase 5), così chi segue il brief alla lettera non si confonde cercando `SIGILLO_MAX_USERS`.

## D12 — Solo stack di font di sistema per il frontend

**Contesto:** il brief richiede tipografia curata ma CSP rigida senza CDN/font Google; la ricerca (dicembre 2026) confermava Fontsource come opzione valida per un font self-hosted senza CDN.
**Decisione:** nessun font aggiuntivo, solo `system-ui, -apple-system, "Segoe UI Variable", "Segoe UI", Roboto, Helvetica, Arial, sans-serif`. Zero byte scaricati, zero rischio CSP, nessun FOUT/FOIT.
**Alternative:** un font variabile self-hosted via Fontsource per i titoli — scartato: costa budget JS/peso senza necessità reale, l'eleganza richiesta si ottiene con spaziatura/contrasto/colore.
**Conseguenze:** nessuna, resta rivedibile se in futuro si vuole un carattere di brand più marcato.

## D13 — Niente componente `Form` di shadcn-svelte

**Contesto:** shadcn-svelte offre un wrapper `Form` basato su `sveltekit-superforms`+`zod`.
**Decisione:** i pochi form di Vaulty (passphrase, elemento del vault, TTL del link) si gestiscono nativamente con `$state` Svelte 5 + validazione manuale.
**Alternative:** `Form`+superforms+zod — scartato: dipendenze aggiuntive non necessarie per form semplici, pesano sul budget JS senza beneficio proporzionale.
**Conseguenze:** nessuna, è un dettaglio implementativo isolato ai singoli componenti form.

## D14 — Nomi delle rotte frontend in italiano

**Contesto:** il brief richiede testi in italiano senza gergo tecnico; Vaulty è un'app interna, non indicizzata.
**Decisione:** `/condividi`, `/vault/personale`, `/vault/aziendale`, `/impostazioni` (italiano) invece di `/share`, `/vault/personal`, ecc.
**Alternative:** nomi inglesi convenzionali — scartati, nessun vantaggio (non c'è SEO da considerare per un'app interna dietro login).
**Conseguenze:** nessuna, puramente estetico.

## D15 — Playwright con rete intercettata, non contro lo stack reale

**Contesto:** gli scenari E2E richiesti dal brief (crea→leggi, login→vault, non-aziendale-non-vede-aziendale) passano tutti per un login reale via Keycloak, non ancora disponibile in CI/locale senza un realm configurato (arriva in Fase 4 con `deploy/compose.dev.yml`).
**Decisione:** Task E (Playwright) usa il route mocking nativo di Playwright per questa fase, non uno stack Postgres+Redis+Keycloak reale.
**Alternative:** E2E reale con una sessione seminata direttamente in Redis (bypassando Keycloak) — valida, ma richiede infrastruttura che arriverà comunque in Fase 4; rimandata a quel momento per evitare di costruirla due volte.
**Conseguenze:** i test Playwright di questa fase verificano UI/routing/crittografia client-side, non l'integrazione end-to-end con Keycloak — da rifare/estendere in Fase 4.

## D16 — Costante CSP del frontend dentro `internal/api`, non in `internal/webui`

**Contesto:** serve una CSP diversa per servire HTML/JS/CSS rispetto a quella dell'API JSON (`default-src 'none'`).
**Decisione:** `internal/webui` resta puro "file serving" (nessuna conoscenza di policy di sicurezza); la costante `api.DefaultUICSP` e il campo `SecurityHeadersConfig.CSP` vivono in `internal/api`, dove vive già il resto della policy di sicurezza.
**Alternative:** CSP definita dentro `internal/webui` — scartata, avrebbe sparpagliato la policy di sicurezza su due package invece di uno.
**Conseguenze:** nessuna, `cmd/server/main.go` passa semplicemente `api.DefaultUICSP` quando costruisce gli header per `webui.Handler()`.

## D17 — Contenuto degli elementi del vault: testo o file, stesso schema di FORMAT.md

**Contesto:** `VAULT_FORMAT.md` lascia esplicitamente lo schema applicativo del contenuto alla Fase 3.
**Decisione (confermata con l'utente):** `{t:'text', title, d}` o `{t:'file', title, n, m, d}` — stesso schema di `FORMAT.md` v1 (testo o file, non credenziali strutturate con campi utente/password dedicati), con l'aggiunta di `title` per identificare l'elemento in una lista.
**Alternative:** tipo "credenziale" strutturato (titolo, utente, password, url, note) — scartato dall'utente: serve anche salvare file (es. un kubeconfig), un testo libero/file coprono quel caso meglio di campi fissi.
**Conseguenze:** stessi limiti di dimensione di `FORMAT.md` (64 KiB testo, 10 MiB file), già fissati in `VAULT_FORMAT.md`.

## D18 — Cambio passphrase di sblocco: nuovo endpoint dedicato

**Contesto:** `UserKeyRepo.SetIdentity`/`putIdentity` sono deliberatamente idempotenti una sola volta (409 alla seconda `PUT`), per impedire che un client compromesso sostituisca silenziosamente l'identità di un utente — ma questo impedisce anche un cambio di passphrase legittimo.
**Decisione (confermata con l'utente):** nuovo `PUT /api/me/identity/passphrase`, body SOLO `{"encrypted_private_key"}` (mai `public_key`, che deve restare fissa: tutti i `vk1.…` già wrappati per questo utente sono legati a quella chiave pubblica). Nuovo metodo `UserKeyRepo.UpdatePrivateKey` (sostituzione, non creazione — non soggetto al vincolo 409).
**Alternative:** nessun cambio passphrase in questa fase — scartata dall'utente, che ha chiesto di aggiungerlo subito.
**Conseguenze:** un client compromesso potrebbe corrompere il proprio blob (danno limitato a se stesso: la chiave pubblica resta valida, gli altri membri non sono impattati).

## D19 — `mode-watcher` per il tema, invece di uno store fatto in casa

**Contesto:** il piano originale prevedeva un `theme.svelte.ts` scritto da zero; l'init di shadcn-svelte ha installato `mode-watcher` (libreria di huntabyte, stesso autore di bits-ui/shadcn-svelte, già usata internamente dal componente `sonner` installato) come dipendenza transitiva.
**Decisione:** usarla al posto di un homebrew, con `disableHeadScriptInjection={true}`. Senza quel flag, `mode-watcher` inietta uno `<script>` inline in `<svelte:head>` per evitare il flash del tema al caricamento — bloccato dalla CSP `script-src 'self'` senza nonce, e un nonce per-richiesta non è possibile con una SPA statica servita da un singolo file `200.html` imbeddato (nessun templating per-richiesta). Con il flag disattivato, il tema si applica in `onMount` (via JS esterno, CSP-compatibile): resta un frame di flash al caricamento se il tema di sistema differisce da quello di default, accettato (vedi anche la nota su `prefers-reduced-motion` in `app.css`).
**Alternative:** store fatto in casa — scartato, `mode-watcher` è già una dipendenza (zero costo aggiuntivo), mantenuta, e gestisce persistenza/tracking di `prefers-color-scheme` meglio di un primo tentativo scritto da zero.
**Conseguenze:** nessuna, è un dettaglio implementativo; il task che costruisce il layout globale deve solo ricordarsi di passare `disableHeadScriptInjection`.

## D20 — `//go:embed all:dist`, non `//go:embed dist`

**Contesto:** bug reale trovato implementando `internal/webui`: `//go:embed dist` esclude silenziosamente ogni file/cartella il cui nome inizia per `_` o `.`; SvelteKit mette tutti gli asset compilati sotto `_app/`, quindi l'intera build veniva imbeddata vuota (solo `200.html`/`robots.txt`) senza alcun errore di compilazione — scoperto solo testando la risposta HTTP reale di un asset.
**Decisione:** usare il prefisso `all:` (`//go:embed all:dist`), che include anche quei file/cartelle.
**Conseguenze:** aggiunto un test di regressione (`internal/webui/webui_test.go::TestHandler_RealAssetGetsLongCache`) verificato fallire realmente (non solo skippare) se il bug viene reintrodotto — non bastava un test che skippasse in assenza di `_app/`, perché quello non avrebbe distinto "nessuna build eseguita" da "build eseguita ma imbeddata a vuoto per il bug".

## D21 — CSP reale: hash dello script inline di bootstrap + `'wasm-unsafe-eval'`

**Contesto:** due bug CRITICI trovati SOLO testando l'app in un browser vero (mai da `go build`/`go vet`/`npm run check`/`npm run build`/`vitest`, nessuno dei quali esercita l'enforcement reale della CSP): (1) `script-src 'self'` blocca lo script inline di bootstrap che SvelteKit genera sempre in `app.html` (pagina interamente bianca, nessun errore di console riportato dagli strumenti automatici); (2) senza `'wasm-unsafe-eval'`, `hash-wasm` (Argon2id, usato da `vault.ts` per derivare la chiave di sblocco) non riesce a compilare il proprio modulo WebAssembly.
**Decisione:** `internal/webui.ShellScriptHashes()` calcola a runtime l'hash SHA-256 esatto dello script inline effettivamente imbeddato in `200.html` e lo inietta in `script-src`; `api.UICSP(scriptHashes)` sostituisce la vecchia costante `api.DefaultUICSP` e aggiunge sempre `'wasm-unsafe-eval'` (CSP Level 3, più stretto di `'unsafe-eval'`: permette solo la compilazione WASM, non `eval`/`Function` su JS arbitrario).
**Alternative:** CSP nonce per-richiesta — scartata, non applicabile a una SPA statica servita da un unico `200.html` imbeddato (nessun templating per-richiesta); `'unsafe-inline'`/`'unsafe-eval'` generici — scartati, indebolirebbero la CSP ben oltre il necessario.
**Conseguenze:** `cmd/server/main.go` calcola `scriptHashes` una volta all'avvio (fail-loud se la lettura di `200.html` fallisce) prima di costruire `SecurityHeaders`. Test: `internal/webui/hash_test.go`, `internal/api/middleware_test.go::TestUICSP_*`.

## D22 — Rotazione della chiave di vault aziendale: `RotatingVersion` come fonte di verità separata da `CurrentVersion`

**Contesto:** bug CRITICO trovato testando il rinnovo della chiave in un browser vero contro Postgres reale (invisibile ai test unitari esistenti, che giravano contro un fake in memoria — `internal/vault/fakes_test.go::memStore` — che non riproduceva affatto la distinzione di stato `active`/`rotating` di `vault_key_versions.status`, e quindi non poteva rivelare un bug che dipendeva esattamente da quella distinzione). `CurrentVersion` resta intenzionalmente sulla versione ATTIVA (vecchia) per tutta la durata di un rinnovo (i nuovi elementi continuano a usarla finché la migrazione non è completa — comportamento corretto e già documentato). Il codice di `startOrContinueRotation`, `pendingRotationItems`, `migrateRotationItem` e `putMemberKey` (fase "ridistribuzione") usava però `CurrentVersion` anche per decidere "qual è la versione verso cui si sta migrando": risultato, (a) `POST /rotate` ripetuto durante un rinnovo in corso non lo rilevava mai come già in corso e creava all'infinito nuove versioni orfane senza mai alcun membro abilitato; (b) ogni tentativo reale di migrazione di un elemento falliva con 409 (confrontava la nuova versione dichiarata dal client con quella ATTIVA, non con quella rotating); (c) `putMemberKey` in fase di ridistribuzione scriveva sempre alla versione ATTIVA (già completamente abilitata), rendendo impossibile distribuire la chiave DAVVERO nuova a chiunque.
**Decisione:** nuovo metodo `KeyRepo.RotatingVersion(vaultID) (int, error)` (0 = nessun rinnovo in corso), sorgente di verità unica per "è in corso un rinnovo, verso quale versione" — letto direttamente dallo stesso campo `status='rotating'` che lo schema già teneva per questo scopo. I tre handler di `rotation.go` e `putMemberKey` ora derivano la versione target da `RotatingVersion` (se >0) altrimenti da `CurrentVersion`, mai il contrario. `putMemberKey` aggiunge anche un caso di autorizzazione nuovo ("autoabilitazione alla versione in rinnovo", analogo al bootstrap esistente ma per una rotazione già esistente invece che per la primissima versione del vault): permesso SOLO per se stessi, solo se si aveva già accesso alla versione precedente, e solo se nessun altro membro ha ancora stabilito la chiave a quella versione (altrimenti 409 — evita che due membri generino indipendentemente due chiavi diverse per la stessa versione).
**Rischio residuo, poi riclassificato da "accettato" a "bug corretto":** questa stessa voce descriveva in origine una finestra di corsa TOCTOU come "rischio accettato" (due membri già abilitati che cliccano "rinnova" nello stesso istante). Una revisione di sicurezza indipendente E un test di concorrenza scritto per verificare quella stessa affermazione hanno dimostrato che il rischio reale era PIÙ GRAVE di quanto descritto qui — vedi D25 per la correzione effettiva (indice unico parziale a livello di database): non era accettabile lasciarlo com'era, perché produceva un orfano PERMANENTE che blocca ogni rinnovo futuro del vault aziendale, non solo un disallineamento temporaneo tra due client.
**Frontend:** nessuna modifica necessaria a `web/src/lib/api/vault-company.ts` (trasporto puro, già corretto) — ma `web/src/routes/vault/aziendale/+page.svelte` aveva un bug SEPARATO con la stessa radice concettuale: confrontava `keyVersion` (la versione posseduta dall'utente) con `membriKeyVersion` (da `GET /members`, che riflette sempre la versione ATTIVA) per decidere se mostrare il banner "in attesa di accesso" — quel confronto non può mai risultare vero durante un rinnovo, anche subito dopo l'autoabilitazione. Corretto usando `elementiPendentiVersioneNuova` (da `GET pending-items`, ora corretto per riflettere la versione rotating) ovunque, caricato insieme ai membri (non solo al primo avvio del tab "Rinnovo della chiave").
**Conseguenze:** nuovi test: `internal/vault/vault_test.go::TestCompanyRotation_MultiMemberFlow` (fake), `internal/store/pg/vault_http_integration_test.go::TestVaultHTTP_CompanyBootstrapThenSecondMemberAndRotation` esteso con un rinnovo vero (Postgres reale), `internal/store/pg/pg_test.go` esteso con asserzioni su `RotatingVersion`. Il fake `memStore` è stato riscritto per modellare correttamente `active`/`rotating` come stati separati (prima erano un unico contatore), altrimenti continuerebbe a nascondere questa classe di bug.

## D23 — Rebranding completo: "Sigillo" → "Vaulty" ovunque

**Contesto:** il brief originale nominava il prodotto "Sigillo" (da cui D11 derivava già una scelta di coerenza solo per i prefissi env, lasciando tutto il resto — testi UI, cookie, header, chiavi Redis, costanti di dominio crittografico nelle AAD, documentazione — ancora sul nome del brief). L'utente ha chiesto esplicitamente di uniformare tutto al nome reale del progetto, **Vaulty** (già il nome del repository e del modulo Go).
**Decisione:** sostituito "Sigillo"/"sigillo" con "Vaulty"/"vaulty" in modo sistematico in tutto il codice, i test, i commenti e la documentazione, incluso:
- Testi UI (header di navigazione, pagina di login, Impostazioni).
- `auth.SessionCookieName` (`sigillo_session` → `vaulty_session`), `loginCookieName` (`sigillo_login` → `vaulty_login`), header CSRF (`X-Sigillo-CSRF` → `X-Vaulty-CSRF`, sia lato server `internal/auth/middleware.go` sia in OGNI modulo frontend che lo invia/testa).
- Prefissi delle chiavi Redis (`sigillo:` → `vaulty:`, sia per le sessioni BFF sia per lo store dei segreti temporanei).
- **Le stringhe di domain-separation nei formati crittografici** (`web/src/lib/crypto/crypto.ts`: AAD `sigillo/v1` → `vaulty/v1`; `web/src/lib/crypto/vault.ts`: `PK1_AAD`/`VK1_AAD`/`VK1_HKDF_INFO`/`VI1_AAD_PREFIX` con lo stesso schema `sigillo/vault/…` → `vaulty/vault/…`). Questo È un cambiamento di formato, non solo estetico: cambia il tag di autenticazione GCM per `pk1.`/`vi1.` e l'intera chiave derivata (quindi l'intero ciphertext) per `vk1.`, dato che lì la stringa è anche l'`info` dell'HKDF, non solo l'AAD. **Conseguenza pratica accettata**: qualunque blob già cifrato con le vecchie stringhe (identità, chiavi di vault wrappate, elementi) non è più decifrabile — non c'è ancora alcun utente reale in produzione, quindi questo è un costo accettabile pagato una tantum, non una rottura silenziosa di dati esistenti.
- I test vector congelati di `docs/FORMAT.md`/`crypto.test.ts`/`internal/cryptofmt/formatvector_test.go` (stesso vettore, stesso output, condiviso TS↔Go) e di `docs/VAULT_FORMAT.md`/`vault.test.ts` sono stati **rigenerati eseguendo davvero l'implementazione aggiornata** con gli stessi input fissi già documentati (stessa procedura con cui erano stati congelati la prima volta — mai calcolati a mano), e la prosa dei due documenti di formato aggiornata in parallelo per restare byte-identica al test.
**Eccezione deliberata (NON rinominata):** i riferimenti storici a `SIGILLO_MAX_USERS`/`SIGILLO_*` in `.plan/DECISIONS.md` (D11), `.plan/CONTRACTS.md`, `.plan/PROGRESS.md` e `docs/SVILUPPO_LOCALE.md` restano intatti: sono citazioni letterali di come il brief originale nominava quella variabile, non il nome attuale del prodotto — cambiarli falsificherebbe la cronologia della decisione D11 stessa.
**Conseguenze:** `go build`/`go vet`/`gofmt -l`/`go test -race -count=1` (con e senza Postgres reale) e `npm test`/`svelte-check` tutti verdi dopo il rename. Verificato manualmente in browser contro Postgres+Redis reali: intestazione "Vaulty" su login/layout globale, onboarding identità + attivazione vault aziendale + creazione/decifratura di un elemento, tutti funzionanti end-to-end col formato rinominato (richiesto un reset dei dati di test esistenti, cifrati con le vecchie stringhe AAD — coerente con la conseguenza accettata sopra).

## D24 — `buildRootMux` estratto da `cmd/server/main.go`, con test di regressione per il routing esterno

**Contesto:** bug CRITICO trovato testando il cambio passphrase (Impostazioni) in un browser vero: `PUT /api/me/identity/passphrase` tornava sempre 200 ma non cambiava mai nulla sul serio. Causa: `root.Handle("/api/me/identity", personalVaultProtected)` in `cmd/server/main.go` non aveva la riga gemella `root.Handle("/api/me/identity/", personalVaultProtected)` che invece `/api/vault/personal`/`/api/vault/company` hanno sempre avuto — `net/http.ServeMux` (Go 1.22+) non tratta un pattern senza `/` finale come prefisso di nulla, quindi `PUT /api/me/identity/passphrase` non trovava mai corrispondenza su quel mux e cadeva silenziosamente sul fallback SPA (`root.Handle("/", uiHandler)`, che risponde SEMPRE 200 con lo shell HTML). Il client (`identity.ts::changePassphrase`) controllava solo `res.ok`, mai il contenuto della risposta, quindi mostrava "Passphrase cambiata" con successo mentre la richiesta non aveva mai raggiunto `internal/vault`. Invisibile a OGNI test esistente: sia i test di `internal/vault` (fake in memoria) sia quelli di `internal/store/pg` (Postgres reale) costruiscono il loro `http.Handler` chiamando `vaultSrv.Routes()` DIRETTAMENTE, mai passando per il mux esterno di `cmd/server/main.go` dove il bug viveva — `cmd/server` non aveva alcun file di test prima di questa correzione.
**Decisione:** estratto il cablaggio puro path→handler (zero I/O, zero dipendenza da config/Postgres/Redis) in una funzione `buildRootMux(rootHandlers) *http.ServeMux`, chiamata da `main()` ma anche testabile da sola con handler-marcatori finti. Aggiunto `cmd/server/routes_test.go` che verifica OGNI path che il frontend reale chiama (non solo quello del bug), inclusi i fallback — verificato che il test fallisce davvero (non solo logicamente) rimuovendo di nuovo la riga corretta.
**Conseguenza lato client (difesa in profondità):** `changePassphrase` ora verifica che il corpo della risposta sia `{"status":"ok"}`, non solo che lo status HTTP sia 200 — un 200 proveniente dal fallback SPA (HTML, non JSON) viene ora rilevato e trattato come errore invece che come successo silenzioso. Non estesa sistematicamente a tutti gli altri moduli `#lib/api/*.ts` in questo giro (scope del fix limitato al punto rotto trovato davvero): un controllo più ampio è materia della revisione di sicurezza di fine fase.
**Conseguenze:** `go build`/`vet`/`gofmt`/`go test -race -count=1` (con e senza Postgres reale) verdi. Verificato end-to-end in browser: cambio passphrase reale, nuovo sblocco con la passphrase nuova, contenuto del vault personale decifrato correttamente con la chiave recuperata dopo il cambio.

## D25 — Indice unico parziale `vault_key_versions_one_rotating_per_vault`: al più una rotazione in corso per vault, imposto dal database

**Contesto:** riesaminando il "rischio residuo accettato" di D22 con un test di concorrenza reale (sia una simulazione deterministica — interleaving forzato di `RotatingVersion()`/`StartRotation()` senza affidarsi ai tempi dello scheduler — sia, indipendentemente, una revisione di sicurezza che ha raggiunto la stessa conclusione), il rischio si è rivelato REALE e più grave del previsto: `startOrContinueRotation` controlla `RotatingVersion()==0` e SOLO DOPO chiama `StartRotation`, ma nulla rende queste due operazioni atomiche. Due richieste concorrenti che osservano entrambe "nessun rinnovo in corso" possono entrambe chiamare `StartRotation` con successo — `StartRotation` da sola serializza solo "quale numero di versione" (via la chiave primaria `(vault_id, version)`), non "ne esiste già una in corso", quindi le due richieste ottengono VERSIONI DIVERSE, entrambe `status='rotating'`, per lo stesso vault. La versione "perdente" (quella a cui nessun membro verrà mai abilitato, perché il client che l'ha generata non è quello che "vince" la UI) resta `rotating` per sempre: `RotatingVersion()` non ha un criterio di disambiguazione (nessun `ORDER BY`/tie-break), quindi da quel momento **ogni futuro `POST /rotate` per quel vault resta bloccato indefinitamente**, richiedendo un intervento manuale sul database. Un doppio click, o due colleghi che cliccano "Rinnova" quasi insieme, bastano — non serve alcun attaccante.
**Decisione:** aggiunto un indice unico PARZIALE, `CREATE UNIQUE INDEX vault_key_versions_one_rotating_per_vault ON vault_key_versions (vault_id) WHERE status = 'rotating'` (migrazione `0001_initial.sql`, pre-rilascio: nessun dato reale da migrare). Chi perde la corsa a livello di database riceve una violazione 23505 su QUESTO indice (distinta, per nome di vincolo, da quella sulla chiave primaria usata per il caso "stesso numero di versione" già gestito — vedi il commento esteso su `StartRotation` in `internal/store/pg/keys.go`): tradotta in `store.ErrExists`, **mai un retry silenzioso** (un retry qui produrrebbe solo un'altra versione destinata a violare lo stesso vincolo). `internal/vault/rotation.go::startOrContinueRotation` intercetta `store.ErrExists` e rilegge `RotatingVersion()` per rispondere con l'esito idempotente corretto (`status:"rotating"` sulla versione del vincitore) invece di un 500. `internal/vault/company.go::putMemberKey` (ramo bootstrap) intercetta lo stesso errore e chiede al client di ricaricare e riprovare (caso estremamente raro — il primissimo bootstrap in assoluto di un vault — scelto deliberatamente più semplice di un "aggancio" alla versione dell'altra richiesta).
**Alternative:** un lock applicativo (mutex in-process, advisory lock Postgres) — scartate, un vincolo del database è più semplice, sopravvive a più istanze del processo Go (già un requisito per il deploy di Fase 4), e riusa esattamente lo stesso pattern già presente per l'altro vincolo (retry-su-23505).
**Conseguenze:** il fake in memoria (`internal/vault/fakes_test.go::memStore.StartRotation`) replica la stessa invariante, altrimenti i test unitari tornerebbero a non poterla verificare (la stessa ragione per cui D22 era passato inosservato la prima volta). Nuovo test deterministico `internal/vault/vault_test.go::TestCompanyRotation_ConcurrentStartIsIdempotent` (decoratore `racingKeys` che inietta l'esecuzione reale di un "concorrente" dentro la prima `RotatingVersion()`, niente goroutine, niente dipendenza dai tempi dello scheduler) e nuova asserzione in `internal/store/pg/pg_test.go` (`TestIntegration`) contro Postgres reale. Un test pre-esistente (`StartRotation sotto concorrenza reale` nello stesso file) verificava la garanzia SBAGLIATA (che N chiamate concorrenti dovessero ottenere tutte N versioni diverse, invece che una sola vincere e le altre ricevere `store.ErrExists`) — aggiornato per riflettere l'invariante corretta. Entrambi i nuovi test verificati fallire realmente rimuovendo di nuovo la correzione (non solo logicamente).

## D26 — Altri 3 finding della revisione di sicurezza indipendente di Fase 3, tutti corretti

**Contesto:** oltre a confermare indipendentemente il bug di D25, la revisione di sicurezza (agente che non ha scritto il codice) ha trovato altri 3 problemi reali.
**1. Le chiavi del vault non venivano azzerate al logout (MEDIO/ALTO)**: `SessionState.logout()` (`web/src/lib/state/session.svelte.ts`) azzerava lo stato di sessione ma non chiamava mai `vaultKeys.lock()` — gli unici due punti che lo facevano erano i rami di errore dello sblocco in `routes/vault/+layout.svelte`, mai il logout. In uno scenario multi-scheda (vault sbloccato nella scheda A, logout avviato dalla scheda B), la chiave privata e le chiavi di vault decifrate restavano residenti in memoria nella scheda A indefinitamente, nonostante la sessione lato server fosse già terminata. **Corretto**: `logout()` chiama ora `vaultKeys.lock()` prima di azzerare lo stato di sessione e navigare; test aggiunti in `session.svelte.test.ts` che verificano `vaultKeys.isUnlocked === false` dopo il logout, sia nel percorso di successo sia in quello di errore di rete.
**2. Duplicazione MAI convergente di `getIdentity`/`putIdentity` (BASSO)**: `web/src/lib/api/vault-personal.ts` conteneva una propria copia di queste due funzioni, col proprio commento che diceva esplicitamente "duplicazione VOLUTAMENTE temporanea... l'orchestratore dovrà far convergere" — mai successo: `routes/vault/+layout.svelte` importava ancora dalla copia duplicata invece che da `#lib/api/identity.ts` (la versione canonica usata da Impostazioni). Le due implementazioni non erano ancora divergenti, ma una futura correzione a una delle due (come il controllo difensivo aggiunto in D24 a `changePassphrase`) non si sarebbe propagata automaticamente all'altra — esattamente la classe di rischio che ha causato il bug di D24. **Corretto**: rimossa la copia duplicata da `vault-personal.ts`, `+layout.svelte` ora importa `getIdentity`/`putIdentity` da `#lib/api/identity.ts` (stessa forma esatta, nessun'altra modifica necessaria).
**3. `npm test` falliva per un motivo spurio (BASSO)**: senza un'esclusione esplicita, Vitest raccoglieva anche i file `e2e/*.spec.ts` (Playwright, Task E) col suo pattern di default per "*.spec.ts", fallendo tutti con "Playwright Test did not expect test() to be called here" — gli 89 test reali passavano comunque, ma `npm test` tornava comunque un codice di uscita diverso da zero. **Corretto**: `web/vite.config.ts` ora dichiara `test.exclude` (richiede `/// <reference types="vitest/config" />` in cima al file perché `defineConfig` di `vite` da solo non conosce la chiave `test` — è l'augmentation di tipo standard di Vitest per un file di config condiviso).
**Conseguenze:** `go test -race -count=1 ./...` (con Postgres reale), `npm test`, `npm run check` e `npm run e2e` (Playwright, Task E — 7 scenari, tutti verdi) tutti verificati verdi dopo queste correzioni.

## D27 — Immagine runtime: distroless nonroot, non Alpine

**Contesto:** il binario Go compilato è statico (`CGO_ENABLED=0`), quindi non ha bisogno di una libc o di una shell per funzionare — l'unico motivo per cui un'immagine Alpine "comoda" sarebbe stata preferibile è la disponibilità di `curl`/`sh` per l'healthcheck Docker.
**Decisione:** `gcr.io/distroless/static-debian12:nonroot` come stage finale del `Dockerfile` multi-stage (frontend Node → build Go → runtime distroless). Nessuna shell, nessun gestore di pacchetti, nessuna utility — superficie di attacco minima, utente non-root per costruzione dell'immagine stessa (non serve un `USER` esplicito). L'healthcheck Docker (che normalmente userebbe `curl`/`wget`, entrambi assenti) è risolto con un piccolo sottocomando nel binario stesso: `cmd/server/healthcheck.go`, intercettato all'inizio di `main()` con `--healthcheck` PRIMA di `loadConfig()` (non deve fallire per env mancanti che servono solo al server vero), fa una GET a `http://127.0.0.1$VAULTY_ADDR/healthz` con timeout 3s ed esce 0/1.
**Alternative:** Alpine — scartata, avrebbe riportato dentro una shell e un gestore di pacchetti (superficie di attacco e di scansione Trivy maggiore) solo per guadagnare `curl`, quando il binario può fare l'healthcheck da solo. Un healthcheck esterno a livello di orchestratore (fuori da Docker Compose, es. nel load balancer) — scartato per questa scala (team ≤20 persone, Compose su un singolo host, non Kubernetes).
**Conseguenze:** immagine finale 29,2 MB, verificata servire il frontend reale e avviarsi contro Postgres/Redis reali. `deploy/compose.prod.yml` usa `["CMD", "/vaulty", "--healthcheck"]` (array form, non shell form — altro motivo per cui serve il sottocomando: non c'è una shell per interpretare `&&`/`||` in un `CMD-SHELL`).

## D28 — Keycloak: `clientScopes` del realm scritti a mano, non lasciati all'auto-provisioning

**Contesto:** un'importazione di realm JSON scritta a mano (non un export completo di un realm Keycloak esistente) non ottiene gratis gli scope-client "built-in" che Keycloak crea di norma per un nuovo realm (`profile`, `email`, `roles`, `web-origins`, `acr`) — verificato interrogando direttamente le API Admin REST di un Keycloak avviato con l'import: SOLO "groups" (definito a mano) e "offline_access" esistevano, il login falliva con "Invalid scopes: openid profile email groups".
**Decisione:** definire esplicitamente in `deploy/keycloak/vaulty-realm.json` gli scope-client necessari (`profile` con mapper username+nome completo, `email` con mapper email, `groups` con `oidc-group-membership-mapper` e `full.path: true`) e assegnarli via `defaultClientScopes`/`optionalClientScopes` sul client `vaulty-bff`.
**Alternative:** rimuovere "profile email" dalla richiesta di scope OIDC lato `internal/auth` — scartata, quegli scope sono la fonte di claim già usati (email, nome) e cambiare il codice applicativo per compensare una lacuna di un file di configurazione sarebbe stato risolvere il sintomo nel posto sbagliato.
**Conseguenze:** verificato con un login reale end-to-end in browser (alice senza gruppo, bob in `/azienda`) contro Keycloak 26 avviato da `deploy/compose.dev.yml` — primo login OIDC riuscito dell'intera storia del progetto, claim `email`/`is_company_member` corretti su `/api/me`.

## D29 — Nome di progetto Compose esplicito (`name:`) in entrambi i file di stack

**Contesto:** senza un campo `name:` esplicito, Docker Compose deriva il nome di progetto dal nome della cartella contenente il file (`deploy`), identico per `compose.dev.yml` e `compose.prod.yml` — scoperto durante un test manuale: avviare l'uno dopo l'altro dalla stessa cartella faceva condividere/ricreare silenziosamente container e volumi con lo stesso nome di servizio (`postgres`/`redis`/`keycloak`) tra i due stack, nonostante fossero pensati come ambienti completamente separati (dev con dati effimeri, prod con dati persistenti).
**Decisione:** `name: vaulty-dev` / `name: vaulty-prod` come primo campo di ciascun file.
**Alternative:** `-p <nome>` passato ogni volta a mano sulla riga di comando — scartata, un default sbagliato che richiede di ricordarsi un flag ogni volta è esattamente la classe di errore che ha causato il problema la prima volta.
**Conseguenze:** nessuna, puramente preventivo — nessun dato reale era ancora stato perso quando scoperto (ambiente di test). Verificato pulendo manualmente i residui della precedente esecuzione senza il campo (container/reti/volumi con prefisso `deploy_*`) prima di adottare il fix.

## D30 — Keycloak servito sotto `/idp/`, non `/auth/`

**Contesto:** il piano iniziale di `deploy/Caddyfile` instradava Keycloak su `https://dominio/auth/` (percorso convenzionale per un IdP) — ma le rotte BFF dell'app stessa (`internal/auth.Routes()`) usano GIÀ `/auth/login`, `/auth/callback`, `/auth/logout`: una collisione diretta di routing, non ipotetica, scoperta rileggendo `Caddyfile` insieme a `internal/auth` prima ancora di un test live.
**Decisione:** Keycloak su `/idp/` (`KC_HOSTNAME: https://${VAULTY_DOMAIN}/idp/` in `compose.prod.yml` + `handle_path /idp/* { reverse_proxy keycloak:8080 }` in `Caddyfile`) — i due punti devono restare sincronizzati, commentati a vicenda in entrambi i file.
**Alternative:** rinominare le rotte BFF dell'app — scartata, sarebbe un cambiamento dell'API pubblica dell'app per accomodare una scelta di deploy arbitraria; il path dell'IdP è molto più a buon mercato da cambiare.
**Conseguenze:** nessuna regressione, scoperto e corretto prima di qualunque deploy reale (nessun utente ha mai visto il path sbagliato).

## D31 — `deploy/deploy.sh`: `|| true` su `up -d`, non rimozione di `set -e`

**Contesto:** `caddy` dipende da `app` con `condition: service_healthy` in `compose.prod.yml` (scelta deliberata: non servire traffico verso un backend non sano) — ma questo significa che `docker compose up -d` può fallire SINCRONAMENTE (uscita diversa da zero) quando il container `app` appena distribuito non diventa mai "healthy", perché Compose stesso rifiuta di considerare l'avvio completato. Con `set -euo pipefail` attivo (voluto, per ogni altro comando dello script), quel fallimento sincrono terminava lo script PRIMA che la logica di attesa/rollback sotto avesse la possibilità di eseguire — scoperto solo con un test dal vivo (immagine `:test-bad` che non diventa mai sana): il log si fermava subito dopo `up -d`, mai arrivando a stampare "Attesa che il nuovo container risulti 'healthy'…". Il bug avrebbe vanificato l'intero scopo dello script in un deploy reale fallito: nessun rollback automatico, nonostante fosse l'unica ragione d'esistere dello script.
**Decisione:** `"${COMPOSE[@]}" up -d || true` (sia per il deploy in avanti sia per il rollback), con un commento esteso che spiega perché proprio qui e non altrove: il segnale che conta davvero è lo stato di salute riportato da `docker compose ps` (controllato esplicitamente da `wait_healthy`), non il codice di uscita di `up -d`.
**Alternative:** rimuovere `set -e` dallo script — scartata, categoricamente peggiore: avrebbe silenziato anche errori reali e imprevisti in QUALUNQUE altro comando dello script, non solo in questo caso specifico e già gestito esplicitamente dalla riga successiva.
**Conseguenze:** verificato dal vivo un ciclo completo: deploy di un'immagine sana (successo diretto), poi deploy di un'immagine che non diventa mai sana (rilevato dopo 60s, rollback automatico alla versione precedente, verificata di nuovo sana, uscita 1 per segnalare comunque il fallimento del deploy richiesto). Corretto in parallelo un bug cosmetico collegato: il messaggio finale di rollback riuscito usava `$VAULTY_IMAGE_TAG` già riassegnato al tag precedente — introdotta `failed_tag` catturata prima della riassegnazione.
