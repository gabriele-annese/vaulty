// Package auth implementa il BFF (Backend-For-Frontend) di autenticazione di
// Vaulty: il flusso OIDC/Authorization-Code+PKCE verso Keycloak, le sessioni
// server-side (Redis), il provisioning degli utenti al primo login e i
// middleware che proteggono le rotte applicative (sessione, CSRF, membership
// aziendale).
//
// Il server non delega MAI al browser la gestione di un access/refresh token:
// il frontend riceve solo un cookie di sessione opaco (HttpOnly), così un
// eventuale XSS non ha nulla da rubare che gli dia direttamente accesso a
// Keycloak o ai token OIDC (vedi docs/THREAT_MODEL.md, sezione Fase 2).
package auth

import (
	"context"
	"log/slog"
	"time"
)

// Config raccoglie tutto ciò che serve per parlare con l'Identity Provider
// (Keycloak) e per i limiti di provisioning. Esattamente come in
// internal/api, la tengo separata da Options: Config descrive "con chi
// parliamo e quali sono i vincoli di business" (issuer, client, MaxUsers),
// Options descrive "come ci comportiamo trasversalmente" (logging).
type Config struct {
	IssuerURL, ClientID, ClientSecret, RedirectURL string

	// PublicBaseURL è l'origine pubblica del frontend/BFF (es.
	// "https://vaulty.example"): serve sia per costruire redirect_uri e
	// post_logout_redirect_uri assoluti verso Keycloak, sia come valore di
	// confronto per il controllo Origin in RequireCSRF — un secondo strato
	// di difesa CSRF indipendente dal cookie SameSite=Lax (vedi
	// middleware.go).
	PublicBaseURL string

	// MaxUsers limita quanti utenti NUOVI possono essere provisionati in
	// automatico al primo login. Vaulty è un vault self-hosted pensato per
	// un gruppo piccolo e conosciuto (famiglia/team): un IdP mal configurato
	// o un bug nel controllo dei gruppi Keycloak non deve poter trasformare
	// il servizio in un sistema che chiunque passi l'SSO aziendale può
	// "auto-iscriversi" senza limiti.
	MaxUsers int

	// SessionTTL è la durata assoluta di una sessione server-side, passata a
	// SessionStore.Create. È un limite di durata, non solo di inattività:
	// vedi il commento su Update in session_store.go per il motivo.
	SessionTTL time.Duration
}

// Options raccoglie la configurazione trasversale (logger, hook verso altri
// package). Stesso pattern di internal/api.Options: se Logger è nil, New
// risolve a slog.Default() una volta, così nessun handler deve mai
// controllare "è nil?" prima di loggare.
type Options struct {
	Logger *slog.Logger

	// OnCompanyMembershipChange, se non nil, viene invocato da handleCallback
	// dopo ogni login riuscito, con lo stato AGGIORNATO di IsCompanyMember
	// appena risolto da provisionUser (vedi il commento lì: il gruppo
	// Keycloak /azienda può cambiare tra un login e l'altro, e questa è
	// l'unica occasione in cui questo package lo viene a sapere).
	//
	// Questo package non può dipendere da internal/vault (è vero il
	// contrario: vault importa auth.Session) — quindi non può chiamare
	// direttamente MembershipRepo.AddLogicalMember/RemoveLogicalMember per
	// sincronizzare la membership LOGICA del vault aziendale (vault_members)
	// con quella Keycloak. L'hook è il punto d'iniezione che chi assembla il
	// server finale (cmd/server/main.go) usa per colmare quel confine senza
	// creare un ciclo di importazione.
	//
	// Bug reale che questo hook risolve: senza di esso, NESSUN codice di
	// produzione chiamava mai AddLogicalMember — un utente nuovo nel gruppo
	// /azienda su Keycloak risultava "membro aziendale" per la sessione
	// (Session.IsCompanyMember, superava quindi RequireCompanyMember e vedeva
	// il pulsante "Attiva il vault aziendale"), ma falliva poi
	// nell'attivazione vera e propria: internal/vault/company.go::putMemberKey
	// controlla ANCHE MembershipRepo.IsLogicalMember (membro di
	// vault_members), che restava sempre vuoto. I soli chiamanti esistenti di
	// AddLogicalMember prima di questo fix erano test che lo simulavano
	// direttamente sul fake, mascherando la lacuna (vedi il commento su
	// addCompanyMember in internal/vault/vault_test.go).
	//
	// Un errore ritornato da questo hook viene solo loggato: la sincronizzazione
	// della membership del vault aziendale è un effetto collaterale del
	// login, non una precondizione per autenticarsi — un Postgres instabile
	// non deve impedire a NESSUN utente di accedere solo perché questo passo
	// secondario è fallito per uno in particolare.
	OnCompanyMembershipChange func(ctx context.Context, userID string, isCompanyMember bool) error
}

// DefaultOptions ritorna le Options di default (logger di default del
// processo). Non abbiamo altri campi trasversali in questo package, a
// differenza di internal/api che ha anche SecurityHeaders/RateLimit.
func DefaultOptions() Options {
	return Options{Logger: slog.Default()}
}

// Session è ciò che vive in Redis per ogni sessione attiva, dietro al sid
// opaco nel cookie SessionCookieName. Contiene anche AccessToken/RefreshToken
// perché il frontend non deve MAI vederli (vedi il commento di package): è
// il server, non il browser, che li usa per conto dell'utente quando serve
// (es. verso Keycloak per il logout RP-Initiated).
//
// I tag json servono solo per la (de)serializzazione interna in Redis — la
// struct non viene MAI incoraggiata a passare per http senza selezione
// esplicita dei campi (vedi handleMe in server.go, che costruisce una
// risposta a parte e non fa json.Marshal(session) direttamente, altrimenti
// AccessToken/RefreshToken/CSRFToken finirebbero in risposte dove non
// servono).
type Session struct {
	UserID  string `json:"user_id"`
	Issuer  string `json:"issuer"`
	Subject string `json:"subject"`

	IsCompanyMember bool `json:"is_company_member"`

	// CSRFToken generato una sola volta alla creazione della sessione
	// (SessionStore.Create) e mai più rigenerato per la vita della sessione:
	// se cambiasse ad ogni richiesta il frontend non avrebbe modo stabile di
	// conoscerlo (lo riceve una sola volta da /api/me, vedi server.go).
	CSRFToken string `json:"csrf_token"`

	AccessToken     string    `json:"access_token,omitempty"`
	RefreshToken    string    `json:"refresh_token,omitempty"`
	AccessExpiresAt time.Time `json:"access_expires_at,omitempty"`
}

// SessionCookieName è il nome del cookie di sessione del BFF.
// HttpOnly (il JS del frontend non deve poterlo leggere: non gli serve, è
// solo un riferimento opaco lato server) + Secure (mai su HTTP in chiaro) +
// SameSite=Lax (difesa CSRF di base: niente invio su richieste cross-site
// non "safe", es. un <form> POST piazzato su un altro sito — RequireCSRF è
// il secondo strato indipendente per i casi che SameSite=Lax non copre, es.
// subdomain-takeover o browser legacy).
const SessionCookieName = "vaulty_session"

// SessionStore è il contratto per la persistenza delle sessioni (backend
// Redis, implementato in session_store.go). Tenerlo come interfaccia,
// invece di legare Server direttamente a *redis.Client, permette ai test di
// usare un fake in-memory senza Redis (vedi middleware_test.go) e permette a
// internal/api (Task E) di avvolgere /api/secrets con RequireSession senza
// dipendere dal backend concreto.
type SessionStore interface {
	// Create genera un sid imprevedibile (CSPRNG), lo associa a s e lo
	// salva con scadenza ttl. Ritorna il sid da mettere nel cookie.
	Create(ctx context.Context, s Session, ttl time.Duration) (sid string, err error)

	// Get ritorna la sessione associata a sid. store.ErrNotFound se il sid
	// non esiste, è scaduto, oppure è stato cancellato (logout).
	Get(ctx context.Context, sid string) (Session, error)

	// Update sovrascrive i campi della sessione esistente, preservando il
	// TTL residuo (non lo "ricarica" a SessionTTL). store.ErrNotFound se il
	// sid non esiste più (es. sessione scaduta nel frattempo).
	Update(ctx context.Context, sid string, s Session) error

	// Delete rimuove la sessione (logout). Non è un errore cancellare un
	// sid già assente: il risultato finale ("non più presente") è lo stesso.
	Delete(ctx context.Context, sid string) error
}

// UserRepo è definito qui (consumer-side: auth decide di quali operazioni ha
// bisogno) ma IMPLEMENTATO da internal/store/pg in un altro task.
// auth.Server programma solo contro questa interfaccia.
type UserRepo interface {
	// FindByIdentity cerca l'utente per (issuer, subject) — la coppia che
	// identifica univocamente un'identità OIDC, MAI solo l'email (due IdP
	// diversi, o un IdP mal configurato, potrebbero riusare la stessa
	// email per soggetti diversi). store.ErrNotFound se non esiste.
	FindByIdentity(ctx context.Context, issuer, subject string) (User, error)

	// Create crea un nuovo utente. store.ErrExists se (issuer, subject) è
	// già presente (race tra due callback concorrenti per lo stesso utente,
	// es. due tab aperte contemporaneamente sul login).
	Create(ctx context.Context, u NewUser) (User, error)

	// UpdateLoginState aggiorna lo stato "dinamico" dell'utente ad ogni
	// login (il gruppo aziendale può cambiare tra un login e l'altro, es. un
	// amministratore rimuove l'utente dal gruppo Keycloak /azienda) e la data
	// dell'ultimo accesso.
	UpdateLoginState(ctx context.Context, id string, isCompanyMember bool, lastLoginAt time.Time) error

	// Count ritorna il numero totale di utenti provisionati, usato per
	// applicare Config.MaxUsers prima di crearne uno nuovo.
	Count(ctx context.Context) (int, error)
}

// User è la rappresentazione persistita di un utente provisionato.
type User struct {
	ID, Issuer, Subject    string
	Email, DisplayName     string
	IsCompanyMember        bool
	CreatedAt, LastLoginAt time.Time
}

// NewUser è l'input per UserRepo.Create: niente ID/CreatedAt, li assegna il
// repository (è lui che conosce lo schema/le colonne di default).
type NewUser struct {
	Issuer, Subject, Email, DisplayName string
	IsCompanyMember                     bool
}

// contextKey è un tipo privato dedicato alle chiavi di context di questo
// package. Usare un tipo nominato non esportato (invece di una stringa
// grezza, o peggio di una costante string esportata) è l'unico modo per
// garantire che NESSUN altro package — nemmeno scrivendo per errore lo
// stesso valore letterale — possa produrre una context key indistinguibile
// dalla nostra: context.WithValue confronta le chiavi con ==, che per i tipi
// con underlying diverso non potrà mai dare un falso positivo tra package
// differenti.
type contextKey int

const sessionContextKey contextKey = iota

// SessionFromContext legge la Session già validata e inserita nel context da
// RequireSession. Esportata perché viene usata anche fuori da questo
// package: dagli handler di internal/api protetti da RequireSession (Task
// E) e dagli handler di internal/vault (Task C), che altrimenti non avrebbero
// modo di sapere "chi" ha fatto la richiesta senza re-implementare la stessa
// logica di lettura del cookie/sessione.
//
// Ritorna ok=false se la sessione non è mai stata inserita nel context (es.
// un handler richiamato direttamente nei test senza passare da
// RequireSession, o un bug di composizione della catena di middleware): il
// chiamante deve trattarlo come "non autenticato", non andare in panic su
// una Session zero-value.
func SessionFromContext(ctx context.Context) (Session, bool) {
	s, ok := ctx.Value(sessionContextKey).(Session)
	return s, ok
}

// withSession inserisce s nel context con la chiave privata del package.
// Non esportata: l'unico punto che deve poter "scrivere" la sessione nel
// context è RequireSession stesso (dopo averla validata), mai codice
// esterno che potrebbe iniettare una sessione non verificata.
func withSession(ctx context.Context, s Session) context.Context {
	return context.WithValue(ctx, sessionContextKey, s)
}
