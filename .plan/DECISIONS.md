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

**Contesto:** il brief chiedeva di verificare il supporto reale della Web Crypto API per l'algoritmo asimmetrico del vault (X25519 o ECDH P-256) e registrare la scelta. Verificato (dicembre 2026): X25519 nativo in `crypto.subtle` (`generateKey`/`deriveBits`) su Chrome 133+, Firefox 130+, Safari 17.0+ — circa 91% di copertura globale secondo caniuse, ma Sigillo è uno strumento interno per un team ≤20 persone invitato dall'admin, non un prodotto pubblico.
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
**Decisione:** `POST /api/secrets` viene avvolta con `auth.RequireSession`+`auth.RequireCSRF` in questo stesso giro (Fase 2), non rinviata a un task separato. `POST /api/secrets/{id}/reveal` resta **senza** autenticazione: il destinatario del link non è necessariamente un utente Sigillo (coerente col modello degli attori di `THREAT_MODEL.md`, che parla di "chiunque abbia il link completo").
**Alternative:** rinviare la protezione di `create` a un task a parte — scartata, lascerebbe il prodotto con un requisito esplicito del brief non implementato più del necessario.
**Conseguenze:** `internal/api/secrets_test.go` va aggiornato per iniettare una sessione di test nei casi che riguardano `create`.

## D11 — Prefisso env `VAULTY_*` anche per le variabili nominate `SIGILLO_*` nel brief

**Contesto:** il brief nomina esplicitamente `SIGILLO_MAX_USERS`, ma tutto il codice Go esistente (Fase 1) usa il prefisso `VAULTY_` (`VAULTY_ADDR`, `VAULTY_STORE`, ecc.), coerente col nome del modulo Go (`vaulty`).
**Decisione (confermata con l'utente):** si resta su `VAULTY_*` per tutte le variabili, incluso `VAULTY_MAX_USERS` al posto del nome letterale del brief.
**Alternative:** `SIGILLO_*` solo per le nuove variabili — scartata, avrebbe creato un'incoerenza tra variabili vecchie e nuove senza un reale beneficio.
**Conseguenze:** documentare questa mappatura in `docs/AMMINISTRAZIONE.md` quando verrà scritto (Fase 5), così chi segue il brief alla lettera non si confonde cercando `SIGILLO_MAX_USERS`.
