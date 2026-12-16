# Contratti condivisi — Fase 1

Questi contratti sono fissati **prima** dell'implementazione per permettere ai task paralleli di procedere senza coordinarsi sul codice reciproco. Si cambiano solo passando dall'orchestratore.

## `internal/api`

```go
// Config esiste già (DefaultTTL, MinTTL, MaxTTL, MaxPayloadBytes) — non cambia.

type Options struct {
    Logger          *slog.Logger          // se nil, Server usa slog.Default()
    SecurityHeaders SecurityHeadersConfig // definito in middleware.go (task 2)
    RateLimit       RateLimitConfig       // definito in ratelimit.go (task 3)
}

func DefaultOptions() Options

// New guadagna un terzo parametro rispetto alla firma attuale.
func New(s store.Store, cfg Config, opts Options) *Server

type Middleware func(http.Handler) http.Handler

func Chain(h http.Handler, mw ...Middleware) http.Handler
```

`Routes()` compone, dall'esterno all'interno: `Recover` → `RequestLogger` → `SecurityHeaders` → mux. Il mux registra `POST /api/secrets`, `POST /api/secrets/{id}/reveal`, `GET /healthz` (quest'ultimo fuori dal rate limiter).

## `internal/api/middleware.go` (task 2)

```go
type SecurityHeadersConfig struct {
    HSTS bool // true solo dietro TLS reale (Fase 4); default false in Fase 1
}

func SecurityHeaders(cfg SecurityHeadersConfig) Middleware
func RequestLogger(logger *slog.Logger) Middleware // usa r.Pattern, MAI r.URL.Path con id reale
func Recover(logger *slog.Logger) Middleware
```

## `internal/api/ratelimit.go` (task 3)

```go
type RateLimiterConfig struct {
    RequestsPerMinute float64
    Burst             int
}

type RateLimitConfig struct {
    Create RateLimiterConfig
    Reveal RateLimiterConfig
}

// Ritorna un tipo funzione anonimo compatibile con Middleware (stesso underlying type).
func NewIPRateLimiter(cfg RateLimiterConfig) func(http.Handler) http.Handler
```

Default proposti (tunabili via env in task 5): create 5 req/min burst 3; reveal 20 req/min burst 10.

## `internal/store/redisstore` (task 4)

```go
package redisstore

func New(client *redis.Client) *Store

func (s *Store) Put(ctx context.Context, id, payload string, ttl time.Duration, burnAfterRead bool) error
func (s *Store) Take(ctx context.Context, id string) (string, error)
```

`burnAfterRead` aggiunto in D32 (`.plan/DECISIONS.md`, oltre il perimetro originale di Fase 1): `true` cancella alla prima `Take` riuscita (comportamento di sempre), `false` lascia il segreto leggibile più volte fino al proprio `ttl`. Stesso parametro su `store.Memory.Put` e su `store.Store` (l'interfaccia).

Implementa `store.Store`; stessa semantica di `Memory` (`store.ErrExists`, `store.ErrNotFound`).

## Variabili d'ambiente (task 5, `cmd/server/config.go`)

| Var | Default |
|---|---|
| `VAULTY_ADDR` | `:8080` |
| `VAULTY_STORE` | `memory` (`memory`\|`redis`) |
| `VAULTY_REDIS_URL` | — (richiesta se `VAULTY_STORE=redis`) |
| `VAULTY_LOG_LEVEL` | `info` |
| `VAULTY_HSTS` | `false` |
| `VAULTY_DEFAULT_TTL` / `VAULTY_MIN_TTL` / `VAULTY_MAX_TTL` | valori di `api.DefaultConfig()` |
| `VAULTY_RL_CREATE_RPM` / `VAULTY_RL_CREATE_BURST` | `5` / `3` |
| `VAULTY_RL_REVEAL_RPM` / `VAULTY_RL_REVEAL_BURST` | `20` / `10` |

## Dipendenze pinnate (task 0, orchestratore, Fase 1)

- `github.com/redis/go-redis/v9` → `v9.24.1`
- `golang.org/x/time` → `v0.16.0`
- `github.com/alicebob/miniredis/v2` → `v2.41.0`

Nessun task tocca `go.mod`/`go.sum` dopo il pin iniziale.

---

# Contratti condivisi — Fase 2 (auth BFF + vault)

Stesso principio della Fase 1: firme fissate PRIMA del codice. Si cambiano solo passando dall'orchestratore. Formato dei blob crittografici → `docs/VAULT_FORMAT.md` (non ripetuto qui).

## Dipendenze pinnate (task 0, orchestratore, Fase 2)

- `github.com/coreos/go-oidc/v3` → `v3.21.0`
- `golang.org/x/oauth2` → `v0.38.0`
- `github.com/jackc/pgx/v5` → `v5.13.0`
- `github.com/pressly/goose/v3` → `v3.30.2`
- npm (`web/`): `hash-wasm` → `4.13.0`

## `internal/auth` (task A)

```go
package auth

type Config struct {
    IssuerURL, ClientID, ClientSecret, RedirectURL string
    PublicBaseURL string // per costruire redirect_uri assoluti e validare Origin (CSRF)
    MaxUsers      int
    SessionTTL    time.Duration
}

type Options struct {
    Logger *slog.Logger // se nil, Server usa slog.Default() — stesso pattern di internal/api
}

func DefaultOptions() Options

// Session è ciò che vive in Redis per ogni sessione attiva. CSRFToken generato una sola
// volta alla creazione della sessione (vedi sezione CSRF sotto).
type Session struct {
    UserID, Issuer, Subject  string
    IsCompanyMember          bool
    CSRFToken                string
    AccessToken, RefreshToken string
    AccessExpiresAt          time.Time
}

const SessionCookieName = "vaulty_session" // HttpOnly; Secure; SameSite=Lax

type SessionStore interface { // implementato da Task A stesso, backend Redis
    Create(ctx context.Context, s Session, ttl time.Duration) (sid string, err error)
    Get(ctx context.Context, sid string) (Session, error) // store.ErrNotFound se assente/scaduta
    Update(ctx context.Context, sid string, s Session) error
    Delete(ctx context.Context, sid string) error
}

// UserRepo è definito qui (consumer-side, idiomatico Go) ma IMPLEMENTATO da Task B in
// internal/store/pg. Task A programma solo contro questa interfaccia.
type UserRepo interface {
    FindByIdentity(ctx context.Context, issuer, subject string) (User, error) // store.ErrNotFound
    Create(ctx context.Context, u NewUser) (User, error)                      // store.ErrExists se (issuer,subject) già presente
    UpdateLoginState(ctx context.Context, id string, isCompanyMember bool, lastLoginAt time.Time) error
    Count(ctx context.Context) (int, error)
}

type User struct {
    ID, Issuer, Subject             string
    Email, DisplayName              string
    IsCompanyMember                  bool
    CreatedAt, LastLoginAt           time.Time
}

type NewUser struct {
    Issuer, Subject, Email, DisplayName string
    IsCompanyMember                     bool
}

func New(sessions SessionStore, users UserRepo, cfg Config, opts Options) *Server
func (s *Server) Routes() http.Handler
// GET  /auth/login     → redirect Keycloak, Authorization Code + PKCE (S256), state+nonce in Redis
// GET  /auth/callback  → valida state/nonce/PKCE/iss/aud/firma (go-oidc), provisiona (MaxUsers),
//                        rilegge `groups`→IsCompanyMember, ruota il sid (anti-fixation), crea sessione
// POST /auth/logout    → CSRF-protetta; distrugge la sessione locale; risponde con l'url di
//                        end_session di Keycloak (RP-Initiated Logout, id_token_hint)
// GET  /api/me         → {user_id, email, is_company_member, csrf_token, has_vault_identity}

// Middleware: tutte ritornano func(http.Handler) http.Handler (tipo anonimo, compatibile per
// underlying type con api.Middleware — stesso trucco già usato in ratelimit.go in Fase 1).
// RequireCompanyMember e RequireCSRF vanno sempre DOPO RequireSession nella Chain (leggono la
// sessione dal context).
func RequireSession(sessions SessionStore, logger *slog.Logger) func(http.Handler) http.Handler
func RequireCompanyMember() func(http.Handler) http.Handler
func RequireCSRF(allowedOrigin string) func(http.Handler) http.Handler // header X-Vaulty-CSRF == Session.CSRFToken, + controllo Origin

// SessionFromContext legge la sessione già validata da RequireSession (chiave di context
// privata del package). Usata da /api/me, da internal/vault e dal task E su internal/api.
func SessionFromContext(ctx context.Context) (Session, bool)
```

## `internal/store/pg` (task B) — migrazioni + repository, NESSUNA route HTTP

```go
package pg

//go:embed migrations/*.sql
var migrationsFS embed.FS

func Migrate(ctx context.Context, dsn string) error // goose, usa pgx/v5/stdlib.OpenDB solo per la durata della migrazione
func NewPool(ctx context.Context, dsn string) (*pgxpool.Pool, error)

// Tipi concreti che IMPLEMENTANO le interfacce definite da auth e vault (vedi sopra/sotto).
// Nomi esatti a discrezione di Task B, purché soddisfino le interfacce — qui un esempio:
func NewUsers(pool *pgxpool.Pool) auth.UserRepo
func NewVaults(pool *pgxpool.Pool) vault.VaultRepo
func NewMembers(pool *pgxpool.Pool) vault.MembershipRepo
func NewKeys(pool *pgxpool.Pool) vault.KeyRepo
func NewItems(pool *pgxpool.Pool) vault.ItemRepo
func NewUserKeys(pool *pgxpool.Pool) vault.UserKeyRepo
func NewAudit(pool *pgxpool.Pool) vault.AuditRepo
```

Schema SQL (tabelle `users`, `vaults`, `vault_members`, `vault_key_versions`, `vault_member_keys`, `vault_items`, `audit_log`) come descritto nel design approvato — Task B scrive la migrazione `0001_initial.sql` con queste tabelle; i nomi di colonna sopra (es. `users.public_key`, `users.encrypted_private_key`, `users.is_company_member`) sono parte del contratto, non vanno rinominati senza passare dall'orchestratore.

## `internal/vault` (task C) — route HTTP, usa le interfacce di cui sopra

```go
package vault

type Vault struct{ ID, Kind string } // Kind: "personal" | "company"

type VaultRepo interface {
    GetPersonal(ctx context.Context, ownerUserID string) (Vault, error) // store.ErrNotFound
    CreatePersonal(ctx context.Context, ownerUserID string) (Vault, error)
    GetCompany(ctx context.Context) (Vault, error)
    EnsureCompany(ctx context.Context) (Vault, error)
}

type UserKeyRepo interface {
    SetIdentity(ctx context.Context, userID, publicKey, encryptedPrivateKey string) error // store.ErrExists se già presente
    GetIdentity(ctx context.Context, userID string) (publicKey, encryptedPrivateKey string, err error) // store.ErrNotFound
    GetPublicKey(ctx context.Context, userID string) (string, error)
}

type MembershipRepo interface {
    ListLogicalMembers(ctx context.Context, vaultID string) ([]string, error)
    AddLogicalMember(ctx context.Context, vaultID, userID, addedByUserID string) error
    RemoveLogicalMember(ctx context.Context, vaultID, userID string) error
    IsLogicalMember(ctx context.Context, vaultID, userID string) (bool, error)
}

type KeyRepo interface {
    CurrentVersion(ctx context.Context, vaultID string) (int, error) // 0 = non ancora inizializzato
    RotatingVersion(ctx context.Context, vaultID string) (int, error) // 0 = nessuna rotazione in corso (D22, Fase 3)
    StartRotation(ctx context.Context, vaultID, createdBy string) (newVersion int, err error)
    PutMemberKey(ctx context.Context, vaultID string, version int, userID, wrappedKey, createdBy string) error
    GetMemberKey(ctx context.Context, vaultID string, version int, userID string) (string, error) // store.ErrNotFound
    ListMembersMissingKey(ctx context.Context, vaultID string, version int) ([]string, error)
    CompleteRotation(ctx context.Context, vaultID string, version int) error
}

type Item struct {
    ID, VaultID          string
    KeyVersion           int
    Ciphertext           string
    CreatedBy            string
    CreatedAt, UpdatedAt time.Time
}

type ItemRepo interface {
    List(ctx context.Context, vaultID string) ([]Item, error)
    Get(ctx context.Context, vaultID, itemID string) (Item, error) // store.ErrNotFound
    Create(ctx context.Context, vaultID string, keyVersion int, ciphertext, createdBy string) (Item, error)
    Update(ctx context.Context, vaultID, itemID string, keyVersion int, ciphertext string) error
    Delete(ctx context.Context, vaultID, itemID string) error
    ListByKeyVersion(ctx context.Context, vaultID string, version int) ([]Item, error) // per riprendere una rotazione
}

type AuditEvent struct {
    ActorUserID, Action           string
    VaultID, ItemID, TargetUserID *string
    Metadata                      map[string]any // MAI ciphertext/chiavi
}
type AuditRepo interface { Record(ctx context.Context, e AuditEvent) error }

type Options struct { Logger *slog.Logger }

func New(vaults VaultRepo, userKeys UserKeyRepo, members MembershipRepo, keys KeyRepo, items ItemRepo, audit AuditRepo, opts Options) *Server
func (s *Server) Routes() http.Handler
// Tutte le rotte sotto richiedono auth.RequireSession (composto da chi assembla il server finale, non da Routes() stesso — vedi nota di integrazione sotto); quelle "company" richiedono anche auth.RequireCompanyMember.
//
// PUT    /api/me/identity                       — onboarding chiave utente (idempotente una sola volta)
// GET    /api/me/identity                       — {public_key, encrypted_private_key} o 404 se non ancora fatto
// GET    /api/vault/personal                    — stato (esiste?, key_version)
// GET    /api/vault/personal/items              — elenco (solo ciphertext, il client decifra)
// POST   /api/vault/personal/items               — crea
// GET    /api/vault/personal/items/{id}          — singolo
// PATCH  /api/vault/personal/items/{id}          — aggiorna ciphertext
// DELETE /api/vault/personal/items/{id}          — elimina
// GET    /api/vault/company                      — stato
// GET    /api/vault/company/members              — membri logici + chi ha/non ha chiave alla versione corrente + ruolo (D38: admin/collaborator/reader)
// POST   /api/vault/company/members/{userID}/key — carica wrapped_key per un membro in attesa (richiede che il chiamante sia già abilitato alla versione corrente; verso un ALTRO membro, admin-only, D38)
// PUT    /api/vault/company/members/{userID}/role — cambia il ruolo di un membro (admin-only, D38; 409 se rimuoverebbe l'ultimo admin)
// GET/POST/PATCH/DELETE /api/vault/company/items[/...] — stesse semantiche di personal
// POST   /api/vault/company/rotate               — avvia/continua una rotazione (idempotente)
// GET    /api/vault/company/rotate/pending-items — elenco item ancora alla vecchia versione
// PATCH  /api/vault/company/rotate/items/{id}    — carica il nuovo ciphertext per un item durante la rotazione
```

Nota di integrazione (orchestratore, fine onda): `cmd/server/main.go` compone `auth.RequireSession`/`RequireCompanyMember`/`RequireCSRF` intorno a `vault.Routes()` esattamente come `internal/api` compone i propri middleware — Task C scrive gli handler assumendo che `auth.SessionFromContext` funzioni, ma la composizione effettiva della catena di middleware è cablata da chi assembla il server finale (Task C può comunque scrivere e testare i propri handler con `httptest` iniettando una sessione finta nel context, senza aspettare l'integrazione reale).

## Impatto su `internal/api` (task E, dopo A)

```go
// Options (già esistente) guadagna un campo:
type Options struct {
    Logger          *slog.Logger
    SecurityHeaders SecurityHeadersConfig
    RateLimit       RateLimitConfig
    Sessions        auth.SessionStore // nuovo; se non nil, create viene avvolta con RequireSession+RequireCSRF
}
```

`Routes()`: `POST /api/secrets` avvolta con `auth.RequireCSRF(publicBaseURL)` + `auth.RequireSession(s.opts.Sessions, s.logger)`. `POST /api/secrets/{id}/reveal` **non cambia**, resta senza autenticazione (D10).

## Variabili d'ambiente (task 5-equivalente di Fase 2, owner: orchestratore in `cmd/server/config.go`)

| Var | Default | Note |
|---|---|---|
| `VAULTY_MAX_USERS` | `20` | vedi D11: nome diverso da `SIGILLO_MAX_USERS` del brief, per coerenza col resto |
| `VAULTY_POSTGRES_DSN` | — (obbligatoria) | formato `postgres://...`, passata a `pgx` |
| `VAULTY_KEYCLOAK_ISSUER_URL` | — (obbligatoria) | es. `https://keycloak.example/realms/vaulty` |
| `VAULTY_KEYCLOAK_CLIENT_ID` | — (obbligatoria) | client *confidential* |
| `VAULTY_KEYCLOAK_CLIENT_SECRET` | — (obbligatoria) | mai loggata |
| `VAULTY_PUBLIC_BASE_URL` | — (obbligatoria) | es. `https://vaulty.example` — usata per `redirect_uri` e per il controllo `Origin` del CSRF |
| `VAULTY_SESSION_TTL` | `24h` | `time.ParseDuration` |

Stesso principio di `cmd/server/config.go` esistente: assente→default se ne ha uno, altrimenti errore esplicito all'avvio; presente-ma-malformato→errore sempre, mai un default silenzioso.

---

# Contratti condivisi — Fase 3 (frontend)

## Correzioni al backend di Fase 2 (fatte, Task 0 — lacune nel contratto scoperte progettando il frontend)

```
GET /api/vault/personal/key              → 200 {"wrapped_key","key_version"} | 404
GET /api/vault/company/key[?version=N]   → 200 {"wrapped_key","key_version"} | 404 | 400 (version malformato)
GET /api/vault/company/members/{userID}/public-key → 200 {"public_key"} | 404
PUT /api/me/identity/passphrase          → body {"encrypted_private_key"}, 200 {"status":"ok"} | 404 (nessuna identità)
```
Tutte dietro le stesse guardie delle rotte esistenti (`RequireSession`, le `company/*` anche `RequireCompanyMember`). Implementate in `internal/vault/{personal,company,identity}.go`, testate con fake (`vault_test.go`) e contro Postgres reale (`internal/store/pg/vault_http_integration_test.go`).

## Schema del contenuto di un elemento del vault (plaintext prima di `vi1.…`, D17)

```ts
type VaultItemContent =
  | { t: 'text'; title: string; d: string }
  | { t: 'file'; title: string; n: string; m: string; d: string } // d = base64url del file
```

## `internal/webui` (Task 0)

```go
package webui

//go:embed dist
var distFS embed.FS

func FS() fs.FS             // fs.Sub(distFS, "dist")
func Handler() http.Handler // asset con hash → cache lunga; tutto il resto → dist/200.html
```
Nessuna conoscenza di CSP/policy di sicurezza (D16) — puro file serving. `internal/webui/dist/200.html` è un placeholder COMMITTATO (con `.gitignore` locale che esclude tutto il resto), così `go build ./...` compila sempre anche senza build frontend mai eseguita.

## `internal/api` — CSP parametrizzabile (Task 0)

```go
type SecurityHeadersConfig struct {
    HSTS bool
    CSP  string // vuoto → comportamento attuale invariato ("default-src 'none'; frame-ancestors 'none'")
}

const DefaultUICSP = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self'; " +
    "font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; " +
    "form-action 'self'; frame-ancestors 'none'"
```

## `cmd/server/main.go` — wiring (Task 0)

`root.Handle("/", api.Chain(webui.Handler(), api.Recover(logger), api.RequestLogger(logger), api.SecurityHeaders(api.SecurityHeadersConfig{HSTS: cfg.HSTS, CSP: api.DefaultUICSP})))` — nessuna altra riga del mux esistente cambia (pattern meno specifico, `ServeMux` fa già vincere `/api/`, `/auth/`, `/healthz`).

## Frontend — stato client-side (Task B/C, firme fissate per sbloccare Task A/D in parallelo)

```ts
// web/src/lib/state/session.svelte.ts (Task B)
export interface SessionUser { user_id: string; email: string; is_company_member: boolean; csrf_token: string }
export class SessionState {
  user: SessionUser | null;       // $state
  status: 'unknown' | 'authenticated' | 'anonymous'; // $state
  ensureLoaded(): Promise<void>;
  refresh(): Promise<void>;
}
export const session: SessionState;

// web/src/lib/state/vault-keys.svelte.ts (Task C) — SOLO in memoria, mai persistito
export class VaultKeysState {
  identityPrivateKey: Uint8Array | null; // $state
  identityPublicKey: Uint8Array | null;  // $state
  personalVaultKey: Uint8Array | null;   // $state
  companyVaultKey: Uint8Array | null;    // $state
  get isUnlocked(): boolean;
  lock(): void; // azzera i buffer e le chiavi, va chiamato al logout
}
export const vaultKeys: VaultKeysState;

// web/src/lib/api/vault-shared.ts (Task C) — CRUD elementi comune personale/aziendale
export interface VaultItem { id: string; vaultId: string; keyVersion: number; ciphertext: string; createdBy: string; createdAt: string; updatedAt: string }
export async function listItems(base: '/api/vault/personal' | '/api/vault/company'): Promise<VaultItem[]>
export async function createItem(base: string, keyVersion: number, ciphertext: string): Promise<VaultItem>
export async function updateItem(base: string, id: string, keyVersion: number, ciphertext: string): Promise<void>
export async function deleteItem(base: string, id: string): Promise<void>
```

## Rotte SvelteKit (D14, nomi in italiano)

`/`, `/login`, `/condividi`, `/s/[id]`, `/vault` (+layout gate), `/vault/personale`, `/vault/aziendale`, `/impostazioni`.

## Decomposizione task (dopo Task 0)

Task A (condividi/link-pronto/apri-segreto) — Task B (login/layout/tema/impostazioni+cambio passphrase) — Task C (vault personale + stato) — Task D (vault aziendale, dipende dalle firme sopra) — Task E (Playwright, dopo A-D, D15: route mocking).
