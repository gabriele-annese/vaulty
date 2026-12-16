# Threat model — Vaulty

Versione: 0.4 · Ambito: condivisione di segreti e file tramite link temporanei (fase 1),
autenticazione BFF/Keycloak + vault personale/aziendale cifrato lato client (fase 2),
**e frontend SvelteKit servito dallo stesso processo Go** (fase 3). Le sezioni 1-6
(T1-T13) descrivono la fase 1 e non sono state modificate nel merito dalla fase 2; le
minacce T14-T19 e gli aggiornamenti marcati "(fase 2)" sono stati aggiunti quando
l'autenticazione e il vault sono stati progettati e implementati; T20 e gli
aggiornamenti marcati "(fase 3)" riguardano il frontend e sono stati aggiunti a lavoro
concluso, dopo aver verificato il comportamento reale in un browser (non solo i test
automatici — vedi il perché sotto T6/T20). **v0.4** aggiunge `burn_after_read`
(opzionale, default `true`): la garanzia 2 e T2/T10 sono ora condizionali a questa
scelta, mai al suo default implicito — vedi la sezione 5 (Non-garanzie) per il rischio
accettato quando è disattivato. Il formato crittografico del vault è documentato
separatamente in `VAULT_FORMAT.md`.

## 1. Cosa proteggiamo

| Bene | Perché conta |
|---|---|
| Contenuto dei segreti (testo e file) | È il motivo per cui il sistema esiste |
| Chiavi di cifratura nei link | Chi le ha legge il segreto |
| Metadati (chi condivide cosa, quando) | Rivelano informazioni anche senza il contenuto |
| Disponibilità del servizio | Se è giù, la gente torna a incollare password in chat |
| Integrità del codice servito al browser | Il JavaScript è ciò che cifra: se è manomesso, tutto il resto cade |

## 2. Attori

- **Utente che condivide**: dalla fase 2, SEMPRE autenticato via Keycloak (D10, `.plan/DECISIONS.md`) — non esiste più un percorso di creazione anonima.
- **Destinatario di un link temporaneo**: chiunque abbia il link completo, **non necessariamente un utente Vaulty** — `reveal` resta intenzionalmente senza autenticazione (D10).
- **Utente del vault**: un utente Vaulty che ha completato l'onboarding crittografico (coppia di chiavi X25519, vedi `VAULT_FORMAT.md`). (fase 2)
- **Membro del vault aziendale**: un utente del vault la cui appartenenza al gruppo Keycloak `/azienda` è riletta a ogni login. (fase 2) **(fase 3)** Ha inoltre uno fra tre ruoli server-side, persistito su `vault_members.role` (D38 in `.plan/DECISIONS.md`): **Lettore** (vede/decifra elementi, non scrive); **Collaboratore** (scrive/modifica/elimina elementi, oltre a tutto ciò che può un Lettore); **Amministratore** (oltre a tutto ciò che può un Collaboratore, abilita crittograficamente un altro membro, avvia una nuova rotazione della chiave, cambia il ruolo di un altro membro). Il primo bootstrapper del vault diventa Amministratore automaticamente; continuare una rotazione già in corso e migrare elementi restano aperti a tutti i ruoli (backstop di resilienza, vedi `VAULT_FORMAT.md`).
- **Amministratore Keycloak**: gestisce identità, gruppi e MFA degli utenti — fidato per l'identità e la disponibilità del servizio, **non fidato per la riservatezza** del vault (non ha alcuna chiave, vedi T17). (fase 2)
- **Attaccanti**:
  - esterno su internet (scansione, brute force, abuso del servizio);
  - chi intercetta o trova un link (chat, email, log, cronologia del browser);
  - bot di anteprima (Slack, Teams, client email) che aprono i link automaticamente;
  - chi ottiene il database o un backup;
  - chi compromette il server o la pipeline CI/CD;
  - amministratore curioso (incluso io);
  - **(fase 2)** chi ruba o fissa una sessione BFF (T14); un membro rimosso dal vault aziendale che ha già visto la vecchia chiave simmetrica (T16); un amministratore Keycloak malevolo o il cui account è compromesso (T17).

## 3. Confini di fiducia

```
[Browser] ──HTTPS──> [Caddy] ──rete interna──> [Vault API + frontend statico] ──> [Redis / Postgres / MinIO]
                                                      │
                                                      └──> [Keycloak OIDC]
```

- Il **browser** è l'unico posto dove esiste il contenuto in chiaro (segreti dei link E contenuto del vault, incluse le chiavi private cifrate che vengono decifrate solo lì).
- Tutto da Caddy in giù è considerato **non fidato per la riservatezza**: vede solo dati cifrati (segreti, elementi del vault, chiavi private/di vault wrappate).
- **(fase 3)** Lo stesso binario Go che espone l'API ora serve anche lo shell statico della SPA (`internal/webui`, build SvelteKit con `//go:embed`): non è un nuovo confine di fiducia (il browser doveva comunque fidarsi del codice JS servito, vedi T7), ma significa che un compromesso del processo Go permette ANCHE di sostituire il frontend servito, non solo di rispondere male alle chiamate API — stesso principio di T7, applicato a una superficie più ampia (prima il frontend sarebbe stato un servizio statico separato).
- **(fase 2)** Redis ora contiene anche le sessioni BFF (token OIDC per conto dell'utente, token CSRF), non solo payload di link già cifrati: chi ha accesso a Redis può impersonare sessioni attive fino alla loro scadenza naturale — va trattato come risorsa interna protetta (isolamento di rete, fase 4), vedi T19.
- **(fase 2)** Keycloak è fidato per l'identità (chi è l'utente, a quali gruppi appartiene, MFA) e per la disponibilità del login, ma **non per la riservatezza** del vault: non possiede e non può generare alcuna chiave del vault (vedi T17).
- La **pipeline CI/CD** e il **registry delle immagini** sono fidati per l'integrità: se compromessi, possono distribuire codice malevolo.

## 4. Garanzie

1. Il server non vede mai il contenuto in chiaro né la chiave.
2. Un segreto si legge **una sola volta**, poi viene cancellato — **a meno che chi lo
   condivide non scelga esplicitamente il contrario** (`burn_after_read:false`, vedi
   `docs/FORMAT.md`): in quel caso resta leggibile più volte, ma non più a lungo della
   garanzia 3 sotto, che non cambia mai. Il default, quando non si scegli nulla, resta
   la lettura singola.
3. Ogni segreto **scade** comunque (massimo 7 giorni), anche se nessuno lo legge, **e
   anche con `burn_after_read:false`**: quella scelta rilassa solo la garanzia 2, non
   questa.
4. Un dato cifrato manomesso viene **rifiutato** in decifratura (AES-GCM autenticato).
5. Il server non rivela se un link è scaduto, già letto o mai esistito.

## 5. Non-garanzie (rischi accettati)

- **Chi ha il link completo legge il segreto.** Il link va trattato come il segreto stesso.
- **Server compromesso = JavaScript compromesso.** Chi controlla il server può servire codice che esfiltra le chiavi. Mitigato, non eliminato (vedi T7).
- **Endpoint compromessi**: malware sul PC di mittente o destinatario è fuori dal nostro controllo.
- **Dopo la lettura** il destinatario può copiare il segreto ovunque.
- **Un link creato con `burn_after_read:false` resta leggibile da chiunque lo intercetti, più volte, fino alla scadenza.** È una scelta esplicita di chi condivide (mai il default), pensata per link destinati a più persone o riletti dallo stesso destinatario — ma rinuncia deliberatamente alla mitigazione di T2/T3 per quel singolo link: chi lo intercetta (chat, log di un proxy intermedio, cronologia del browser) ha la stessa finestra di tempo del mittente per leggerlo, non solo un singolo tentativo.
- **(fase 2) La perdita della passphrase di sblocco del vault è irrecuperabile per design.** Nessun recovery lato server: romperebbe la garanzia zero-knowledge (il server dovrebbe poter in qualche modo decifrare o re-derivare la chiave privata senza conoscere la passphrase, il che è impossibile se la garanzia è reale). Per il vault **personale**, il contenuto è perso per sempre. Per il vault **aziendale**, il contenuto resta accessibile agli altri membri (ogni membro ha un wrap indipendente della stessa chiave di vault); l'utente che ha perso la passphrase va semplicemente ri-aggiunto come un nuovo membro (nuovo onboarding, nuovo wrap) — vedi `VAULT_FORMAT.md`.
- **(fase 3) Il ruolo (Lettore/Collaboratore/Amministratore) è un gate server-side AGGIUNTIVO, mai un sostituto della precondizione crittografica.** Un Amministratore non può concedere l'accesso a un membro saltando la crittografia: deve comunque già possedere lui stesso la chiave di vault alla versione corrente per poterla wrappare per qualcun altro (vero già prima dei ruoli, vedi `putMemberKey` in `internal/vault/company.go`) — il ruolo decide SOLO "chi è autorizzato a provarci", non "come funziona il wrap".

## 6. Minacce e contromisure

| # | Minaccia | Contromisura |
|---|---|---|
| T1 | Furto del database o dei backup | Solo dati cifrati sul server; le chiavi non vengono mai salvate; i dati scadono da soli |
| T2 | Link letto da terzi (chat, log, cronologia) | Lettura singola **di default** (disattivabile esplicitamente da chi condivide, vedi Non-garanzie — mai il comportamento implicito); scadenza breve di default; chiave nel fragment `#`, che non finisce nei log del server; `Referrer-Policy: no-referrer` |
| T3 | Bot di anteprima che "bruciano" il link | La pagina non legge il segreto al caricamento: serve un click su "Mostra" |
| T4 | Indovinare gli ID dei segreti | 128 bit casuali da CSPRNG; rate limiting per IP (token bucket: 20 richieste/min, burst 10, su `reveal` — vedi `internal/api/ratelimit.go`); stessa risposta 404 per ogni caso |
| T5 | Intercettazione in rete | Solo HTTPS (TLS automatico con Caddy); HSTS |
| T6 | XSS che ruba le chiavi | CSP rigida enforcement **reale e verificato** (fase 3): `script-src 'self'` più SOLO due eccezioni deliberate e strette — l'hash SHA-256 (calcolato a runtime, non una costante) dello script di bootstrap inline che SvelteKit stesso genera, e `'wasm-unsafe-eval'` (richiesto da `hash-wasm`/Argon2id, permette solo la compilazione WebAssembly, non `eval`/`Function` su JS arbitrario) — vedi D21 in `.plan/DECISIONS.md`. Nessun `{@html}` sul contenuto decifrato in nessuna schermata (segreti, elementi del vault); dipendenze frontend minime. **Nota importante**: entrambe le eccezioni sono state scoperte necessarie SOLO testando l'app in un browser vero — bloccavano l'intero bootstrap dell'app, ma nessun errore era visibile da `go build`/`go vet`/`npm run check`/`npm run build`/`vitest`, che non esercitano mai l'enforcement reale della CSP |
| T7 | Server compromesso che serve JS malevolo | Container non-root, read-only, senza capability; immagini firmate (cosign) e scansionate (Trivy); accesso SSH solo con chiave; CLI come alternativa che non scarica codice dal server |
| T8 | Supply chain (dipendenze Go/npm, immagini base) | Versioni bloccate (`go.sum`, `package-lock.json`); `govulncheck`, `npm audit`, Dependabot; immagini base distroless con digest fissato |
| T9 | Abuso del servizio (spam, hosting di malware, DoS) | Limiti di dimensione; rate limiting per IP (token bucket: 5 richieste/min, burst 3, su `create` — vedi `internal/api/ratelimit.go`); in fase 2 creazione solo per utenti autenticati |
| T10 | Race condition sulla lettura singola (due letture simultanee) | Per i segreti `burn_after_read:true` (il default): lettura e cancellazione in un'unica operazione atomica lato server (uno script Lua `GET`+`DEL` condizionale su Redis, un mutex+map in memoria — vedi `internal/store/redisstore`/`internal/store`). Per `burn_after_read:false` questa minaccia non si applica: più letture sono ammesse per scelta esplicita, non c'è una "singola lettura" da proteggere da una corsa |
| T11 | Fuga di dati nei log | Nessun log di body, query string o header `Authorization`; il middleware di logging registra solo il pattern della rotta (es. `POST /api/secrets/{id}/reveal`), mai l'URL con l'id reale, più codice di stato e tempi — vedi `internal/api/middleware.go` |
| T12 | File malevoli condivisi | Il file viene sempre scaricato come allegato, mai mostrato inline; `X-Content-Type-Options: nosniff`; il MIME dichiarato non è fidato. **(fase 3)** Responsabilità confermata essere interamente del frontend: sia `/s/[id]` (link temporanei) sia gli elementi-file del vault personale/aziendale costruiscono sempre un `Blob` locale e un `<a download>`, MAI un render inline (`<img>`, `<iframe>`, navigazione diretta all'URL del blob) — verificato leggendo `web/src/routes/s/[id]/+page.svelte` e i componenti del vault che mostrano un elemento di tipo file |
| T13 | Errori crittografici (nonce riusato, chiave debole) | Solo primitive standard (Web Crypto, `crypto/cipher`); chiave e nonce sempre da CSPRNG; test vector condivisi tra TS e Go (vedi `FORMAT.md`) |
| T14 | Sessione BFF rubata o fissata (session fixation) | Cookie `HttpOnly; Secure; SameSite=Lax`; sid a 256 bit generato SOLO dopo un login riuscito (mai riusato un sid pre-esistente); rotazione del sid ad ogni login; TTL assoluto (`VAULTY_SESSION_TTL`) con invalidazione server-side su logout — vedi `internal/auth/server.go`/`session_store.go` |
| T15 | CSRF sulle richieste che modificano stato con sessione cookie | `SameSite=Lax` come prima barriera; token sincronizzatore per sessione (vive nel record Redis, non in un secondo cookie), confrontato a tempo costante, verificato su `create`, `logout` e su tutte le rotte mutanti del vault; controllo indipendente dell'header `Origin` — vedi `internal/auth/middleware.go` |
| T16 | Membro rimosso dal vault aziendale che ha già visto la vecchia chiave simmetrica | Non eliminabile retroattivamente (può aver già copiato ciò che era visibile); rotazione obbligatoria della chiave di vault con re-cifratura di tutti gli elementi esistenti garantisce che i contenuti **futuri** non siano leggibili con la vecchia chiave — vedi "Rotazione della chiave di vault" in `VAULT_FORMAT.md`. **(fase 3) Verificato con una correzione**: l'implementazione del backend confondeva la versione "attiva" con quella "in rinnovo", rendendo la rotazione completamente inutilizzabile (nessuna nuova versione veniva mai distribuita né completata) — trovato testando il flusso reale in un browser contro Postgres vero, invisibile ai test unitari esistenti (il fake in memoria non modellava la distinzione di stato che nascondeva il bug). Corretto, con test di regressione sia unitari sia contro Postgres reale — vedi D22 in `.plan/DECISIONS.md` |
| T17 | Amministratore Keycloak malevolo o account admin compromesso | Può gestire identità/gruppi/MFA e negare il servizio, ma non può leggere i contenuti del vault (zero-knowledge, nessuna chiave posseduta da Keycloak) né forzare l'aggiunta crittografica di un nuovo membro (richiede sempre un client già abilitato che esegua il wrap, vedi `VAULT_FORMAT.md`) |
| T18 | Perdita della passphrase di sblocco del vault | Irrecuperabile per design, nessun recovery server-side (vedi sezione 5, Non-garanzie) |
| T19 | Redis ora contiene anche materiale di sessione (non solo payload di link già cifrati) | Un attaccante con accesso a Redis può impersonare sessioni attive fino alla scadenza naturale, non solo leggere segreti cifrati: Redis va trattato come risorsa interna protetta (isolamento di rete, fase 4) |
| T20 | **(fase 3)** Una rotta API registrata senza il pattern-prefisso gemello (`/percorso/` oltre a `/percorso`) cade silenziosamente sul fallback SPA, che risponde SEMPRE 200 con lo shell HTML — un client che controlla solo `res.ok` (non il content-type/corpo) interpreta quel 200 come successo anche se la richiesta non ha mai raggiunto il backend applicativo | Trovato con il cambio passphrase (`PUT /api/me/identity/passphrase`, D24): sembrava riuscire sempre, non cambiava mai nulla. Non è una minaccia da attaccante esterno, ma un rischio di correttezza con conseguenze di sicurezza reali (un utente convinto di aver cambiato la passphrase dopo un sospetto di compromissione resterebbe comunque esposto con la vecchia). Mitigato: `cmd/server/main.go` ora ha un test di regressione (`routes_test.go`) che verifica ESPLICITAMENTE ogni rotta chiamata dal frontend contro il mux esterno reale (non solo contro il router isolato di `internal/vault`, dove questo bug non sarebbe mai stato visibile); `changePassphrase` lato client ora verifica anche il corpo della risposta, non solo lo status HTTP |

## 7. Decisioni aperte

- [x] In fase 1 la creazione dei link è aperta o richiede login? → **Deciso in fase 2: richiede sempre login** (requisito 1 del brief, D10 in `.plan/DECISIONS.md`). `reveal` resta intenzionalmente senza autenticazione.
- [x] Scadenza di default: **24 ore** (min 1 minuto, max 7 giorni, configurabile per singola richiesta entro questi limiti) — vedi `.plan/DECISIONS.md` D1.
- [ ] Dove gira in produzione (VPS, provider, regione UE per il GDPR)?
- [ ] Serve una passphrase opzionale per i **singoli link** condivisi (v2 del formato)? — **Distinta** dalla passphrase di sblocco del vault (fase 2, obbligatoria, vedi `VAULT_FORMAT.md`): quella sblocca la propria chiave privata permanente, questa eventuale sarebbe un livello di protezione aggiuntivo per un singolo link temporaneo. Restano due questioni separate, non risolte da questa fase.

## 8. Revisione

Aggiornare questo documento a ogni cambiamento di architettura, formato o hosting,
e comunque prima di aprire il servizio a nuovi utenti.