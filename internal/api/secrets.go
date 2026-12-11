package api

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/gabriele-annese/vaulty/internal/auth"
	"github.com/gabriele-annese/vaulty/internal/store"
)

type Config struct {
	MaxPayloadBytes int
	DefaultTTL      time.Duration
	MinTTL, MaxTTL  time.Duration
}

func DefaultConfig() Config {
	return Config{
		MaxPayloadBytes: 20 << 20, // 20 MiB
		DefaultTTL:      24 * time.Hour,
		MinTTL:          time.Minute,
		MaxTTL:          7 * 24 * time.Hour,
	}
}

// Options raccoglie la configurazione trasversale del server (logging,
// header di sicurezza, rate limiting): la tengo separata da Config perché
// Config descrive "cosa salviamo" (TTL, dimensioni) mentre Options descrive
// "come ci proteggiamo" — mescolarle renderebbe più facile dimenticare un
// pezzo quando si aggiunge una nuova protezione.
//
// Middleware e Chain (il meccanismo di composizione) sono definiti in
// middleware.go; SecurityHeadersConfig in middleware.go e
// RateLimitConfig/RateLimiterConfig in ratelimit.go — qui ci limitiamo a
// usarli, per non sparpagliare la definizione dei tipi condivisi.
type Options struct {
	Logger          *slog.Logger // se nil, Server usa slog.Default()
	SecurityHeaders SecurityHeadersConfig
	RateLimit       RateLimitConfig

	// Sessions è il SessionStore (Task A, internal/auth) usato da
	// auth.RequireSession per proteggere POST /api/secrets (D10,
	// .plan/DECISIONS.md): "chiunque sia autenticato condivide un segreto"
	// è un requisito esplicito del brief, non un'opzione a scelta
	// dell'integratore.
	//
	// .plan/CONTRACTS.md descrive questo campo come "se non nil, create
	// viene avvolta con RequireSession+RequireCSRF" — cioè nil → create
	// resta aperta come in Fase 1. Scelta deliberatamente DIVERSA qui:
	// reso OBBLIGATORIO (New va in panic se è nil, vedi sotto). Un default
	// permissivo "se non configurato, resta aperta" è esattamente il tipo
	// di buco che si crea per dimenticanza in un main.go scritto di fretta
	// — e qui la Fase 2 è completa, quindi non c'è più nessuna ragione
	// transitoria per cui un chiamante debba poter costruire un Server
	// senza SessionStore. "Il server non parte" è un fallimento rumoroso e
	// immediato in sviluppo/CI; "create è silenziosamente senza auth" è un
	// fallimento silenzioso che si scopre solo in produzione, o peggio da
	// un attaccante. Vedi anche PublicBaseURL sotto.
	Sessions auth.SessionStore

	// PublicBaseURL è l'origine pubblica passata ad auth.RequireCSRF per il
	// controllo Origin (secondo strato di difesa CSRF, indipendente da
	// SameSite=Lax — vedi il commento su RequireCSRF in
	// internal/auth/middleware.go). Stesso principio di Sessions: reso
	// obbligatorio (non vuoto) perché un valore vuoto non è "nessun
	// controllo", è un controllo che fallisce sempre in modo confuso (ogni
	// richiesta con Origin impostato verrebbe rifiutata confrontandola con
	// una stringa vuota) — un comportamento rotto in modo silenzioso,
	// esattamente quello che vogliamo prevenire fallendo rumorosamente
	// all'avvio invece.
	PublicBaseURL string
}

// DefaultOptions fissa i valori proposti in CONTRACTS.md: HSTS disattivato
// (va acceso solo dietro TLS reale, vedi SecurityHeadersConfig), e due
// limiti separati per create/reveal perché le due operazioni hanno un
// profilo di abuso diverso (T9: create è costosa per lo storage, reveal è
// il bersaglio di chi tenta di indovinare id a forza bruta, T4).
//
// A differenza della Fase 1, questa funzione richiede ORA sessions e
// publicBaseURL come parametri (non più Options{} "vuote" compilabili senza
// pensarci): è la stessa scelta "fail loud" documentata sul campo Sessions
// sopra, applicata anche qui — così nessun chiamante, nemmeno nei test, può
// ottenere delle Options valide senza fornire esplicitamente un
// SessionStore. Chi vuole davvero il comportamento "create senza auth" (non
// dovrebbe più esistere un caso legittimo in produzione dopo D10) deve
// costruire Options{} a mano e lo vedrà fallire in New(), non qui.
func DefaultOptions(sessions auth.SessionStore, publicBaseURL string) Options {
	return Options{
		Logger:          slog.Default(),
		SecurityHeaders: SecurityHeadersConfig{HSTS: false},
		RateLimit: RateLimitConfig{
			Create: RateLimiterConfig{RequestsPerMinute: 5, Burst: 3},
			Reveal: RateLimiterConfig{RequestsPerMinute: 20, Burst: 10},
		},
		Sessions:      sessions,
		PublicBaseURL: publicBaseURL,
	}
}

type Server struct {
	store  store.Store // l'interfaccia, non Memory!
	cfg    Config
	opts   Options
	logger *slog.Logger
}

func New(s store.Store, cfg Config, opts Options) *Server {
	// Un logger nil non deve mai arrivare agli handler: preferisco risolverlo
	// una volta qui invece di controllare "è nil?" ad ogni log sparso nel codice.
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	// Fail loud, non fail open (D10, .plan/DECISIONS.md): un Options.Sessions
	// nil non deve MAI tradursi in "create resta senza autenticazione per
	// dimenticanza" — l'unico modo per garantirlo è che il processo non parta
	// affatto, qui, nel costruttore, invece di lasciare a Routes() il compito
	// di decidere silenziosamente se avvolgere o no la rotta. Un panic in un
	// costruttore per un errore di programmazione (non di input utente) è lo
	// stesso idioma di regexp.MustCompile: chi chiama New() con una
	// configurazione incompleta ha un bug da correggere in main.go/nei test,
	// non un caso a runtime da gestire con un errore.
	if opts.Sessions == nil {
		panic("api.New: Options.Sessions è obbligatorio (D10: POST /api/secrets richiede sempre una sessione autenticata — vedi il commento su Options.Sessions in secrets.go)")
	}
	if opts.PublicBaseURL == "" {
		panic("api.New: Options.PublicBaseURL è obbligatorio (serve ad auth.RequireCSRF per validare l'header Origin — vedi il commento su Options.PublicBaseURL in secrets.go)")
	}

	return &Server{store: s, cfg: cfg, opts: opts, logger: logger}
}

// router
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	// Il rate limiter va applicato per singola route, non globalmente: create
	// e reveal hanno soglie diverse (vedi DefaultOptions) perché rappresentano
	// rischi diversi (T9 abuso vs T4 bruteforce degli id). Avvolgo quindi ogni
	// handler con il proprio limiter PRIMA di registrarlo sul mux, invece di
	// applicarne uno solo su tutto /api/secrets*.
	createLimiter := NewIPRateLimiter(s.opts.RateLimit.Create)
	revealLimiter := NewIPRateLimiter(s.opts.RateLimit.Reveal)

	// D10 (.plan/DECISIONS.md): POST /api/secrets richiede ora una sessione
	// autenticata + CSRF. VINCOLO D'ORDINE (documentato su RequireCSRF in
	// internal/auth/middleware.go): RequireCSRF legge auth.SessionFromContext,
	// quindi deve girare DOPO che RequireSession ha scritto la sessione nel
	// context — "dopo" nel senso dell'ESECUZIONE a runtime, non dell'ordine
	// testuale in cui scriviamo i nomi. Con Chain, il primo argomento passato
	// è il più ESTERNO (eseguito per primo): per avere RequireSession
	// eseguito PRIMA di RequireCSRF lo passiamo quindi per primo a Chain.
	// Invertire i due argomenti qui sotto farebbe eseguire RequireCSRF prima
	// che la sessione esista nel context: SessionFromContext tornerebbe
	// ok=false e RequireCSRF risponderebbe 401 invece di 403 anche con un
	// token CSRF corretto — un bug di composizione subdolo perché "sembra"
	// funzionare nel caso in cui manca sia il cookie sia l'header (entrambi
	// gli ordini danno comunque un errore, solo lo status cambia). Verificato
	// con un test dedicato in secrets_test.go
	// (TestCreateMiddlewareOrderSessionBeforeCSRF) che non si fida solo della
	// lettura del codice.
	createHandler := Chain(http.HandlerFunc(s.create),
		auth.RequireSession(s.opts.Sessions, s.logger),
		auth.RequireCSRF(s.opts.PublicBaseURL),
	)
	mux.Handle("POST /api/secrets", createLimiter(createHandler))

	// POST /api/secrets/{id}/reveal NON cambia (D10): il destinatario del
	// link non è necessariamente un utente Vaulty autenticato, quindi resta
	// accessibile senza sessione — nessuna modifica rispetto alla Fase 1.
	mux.Handle("POST /api/secrets/{id}/reveal", revealLimiter(http.HandlerFunc(s.reveal)))

	// /healthz è un liveness check puro: niente store, niente autenticazione,
	// e soprattutto niente rate limiter — lo registro senza avvolgerlo, perché
	// deve continuare a rispondere anche sotto un picco di probe (un
	// orchestratore/load balancer che lo scambia per "servizio giù" durante
	// un rallentamento innesca restart a cascata inutili).
	mux.HandleFunc("GET /healthz", healthz)

	// Chain avvolge l'intero mux dall'esterno: Recover deve essere il più
	// esterno di tutti (se non recupera lui un panic, nessun altro strato
	// sotto ha una seconda possibilità), poi RequestLogger (vuole vedere
	// anche gli status generati da SecurityHeaders/rate limit), poi
	// SecurityHeaders (gli header di difesa valgono per ogni risposta,
	// comprese quelle di errore e /healthz).
	return Chain(mux,
		Recover(s.logger),
		RequestLogger(s.logger),
		SecurityHeaders(s.opts.SecurityHeaders),
	)
}

// =================== API METHODS ===================
type createReq struct {
	Payload    string `json:"payload"`
	TTLSeconds int    `json:"ttl_seconds"`

	// BurnAfterRead è un *bool, non un bool, per distinguere "campo assente"
	// da "esplicitamente false": il default deve restare true (distrugge il
	// segreto alla prima lettura) anche per un client più vecchio che non
	// manda ancora questo campo — con un bool nudo, l'assenza del campo
	// JSON si decodificherebbe come false (zero value), invertendo il
	// default senza che nessuno lo abbia chiesto. Letto in create() sotto.
	BurnAfterRead *bool `json:"burn_after_read"`
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		writeErr(w, http.StatusUnsupportedMediaType, "Content-Type deve essere application/json")
		return
	}

	// Limito la lettura del body a MaxPayloadBytes + 1024 byte, per evitare che un client malintenzionato mandi un body enorme e saturi la memoria del server. serve a far stare nel body anche il JSON intorno al payload.
	r.Body = http.MaxBytesReader(w, r.Body, int64(s.cfg.MaxPayloadBytes)+1024)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	// Decodifica il body JSON in una struct createReq. Se fallisce, rispondo 400 o 413 a seconda del tipo di errore.
	var req createReq
	if err := dec.Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeErr(w, http.StatusRequestEntityTooLarge, "Payload troppo grande") //413
			return
		}
		writeErr(w, http.StatusBadRequest, "JSON non valido") //400
		return
	}

	// 4. Valida il payload (inizia con "v1.", solo caratteri base64url), altrimenti 400
	if !validPayload(req.Payload) {
		writeErr(w, http.StatusBadRequest, "Payload non valido")
		return
	}

	// Cotnrollo che il TTL sia valido e che stia nel range
	ttl := time.Duration(req.TTLSeconds) * time.Second
	if ttl < s.cfg.MinTTL || ttl > s.cfg.MaxTTL {
		writeErr(w, http.StatusBadRequest, "TTL non valido")
		return
	}

	// Default true (distrutto alla prima lettura): vedi il commento su
	// createReq.BurnAfterRead sopra per il perché del puntatore.
	burnAfterRead := true
	if req.BurnAfterRead != nil {
		burnAfterRead = *req.BurnAfterRead
	}

	// 6. Genera un id casuale e salva con s.store.Put(r.Context(), ...)
	for range 3 {
		id, err := newID()
		if err != nil {
			// Se il CSPRNG di sistema fallisce non possiamo generare un id
			// imprevedibile: meglio un 500 esplicito che un id a bassa entropia
			// (T4 si basa sul fatto che l'id sia davvero casuale, non su un
			// best-effort silenzioso).
			s.logger.Error("create: generazione id fallita", "err", err)
			writeErr(w, http.StatusInternalServerError, "errore interno")
			return
		}
		err = s.store.Put(r.Context(), id, req.Payload, ttl, burnAfterRead)
		if errors.Is(err, store.ErrExists) {
			continue // id già esistente, riprovo
		}

		if err != nil {
			writeErr(w, http.StatusInternalServerError, "Errore interno") //500
			return
		}
		// Successo: rispondo 201 con {"id": ..., "expires_at": ...}
		writeJSON(w, http.StatusCreated, map[string]any{
			"id":         id,
			"expires_at": time.Now().Add(ttl).UTC().Format(time.RFC3339),
		})
		return
	}

	writeErr(w, http.StatusInternalServerError, "errore interno")
}

// reveal implementa la lettura singola del segreto (POST, non GET: una GET
// può essere ripetuta da proxy, prefetch del browser o bot di anteprima
// senza che l'utente se ne accorga, e qui ogni lettura è distruttiva — T3).
func (s *Server) reveal(w http.ResponseWriter, r *http.Request) {
	// reveal non ha bisogno di un body: limitarlo comunque a poche centinaia
	// di byte (come fa create con MaxPayloadBytes) evita che un client possa
	// mandare un body arbitrariamente grande su questa rotta solo perché
	// "non lo leggiamo mai" — difesa in profondità economica contro T9.
	r.Body = http.MaxBytesReader(w, r.Body, 1024)

	id := r.PathValue("id")

	// Scarto gli id sintatticamente impossibili senza nemmeno interrogare lo
	// store: è solo difesa in profondità economica (un controllo in più non
	// costa nulla), NON la garanzia di sicurezza — quella è nella risposta
	// uniforme sotto, che vale per qualunque motivo di fallimento. La
	// lunghezza esatta (non solo il charset) evita anche di passare allo
	// store chiavi comunque valide come base64url ma arbitrariamente lunghe.
	if len(id) != idLen || !isB64URL(id) {
		writeErr(w, http.StatusNotFound, "non trovato")
		return
	}

	payload, err := s.store.Take(r.Context(), id)
	if err != nil {
		// T2/T4: la risposta è SEMPRE 404 "non trovato", qualunque sia la causa
		// reale (id mai esistito, già letto da qualcun altro, scaduto, o un
		// errore di infrastruttura). Distinguere questi casi nella risposta
		// darebbe a un attaccante che indovina id a caso un oracolo per capire
		// se un id è mai esistito o quando scade: è una garanzia esplicita del
		// threat model, non un dettaglio implementativo da "migliorare" dopo.
		if !errors.Is(err, store.ErrNotFound) {
			// Logghiamo solo per diagnosi interna (mai nella risposta HTTP):
			// un errore diverso da "non trovato" è anomalo (es. store
			// irraggiungibile) e vale la pena saperlo lato server, anche se
			// il client vede comunque lo stesso 404 di sempre. Non passiamo
			// err.Error() al logger: è un messaggio generato da una
			// dipendenza esterna (il client Redis) su cui non abbiamo
			// controllo — non c'è garanzia che oggi o in una versione futura
			// non finisca per includere la chiave. error_type basta per la
			// diagnosi (es. distinguere un timeout da un errore di rete).
			s.logger.Warn("reveal: errore anomalo dallo store", "error_type", fmt.Sprintf("%T", err))
		}
		writeErr(w, http.StatusNotFound, "non trovato")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"payload": payload})
}

const idBytes = 16 // 128 bit

// idLen è la lunghezza esatta (in caratteri) di un id generato da newID:
// usata per rifiutare in reveal id sintatticamente validi come base64url ma
// di lunghezza diversa da quella che il server genera davvero.
var idLen = base64.RawURLEncoding.EncodedLen(idBytes)

func newID() (string, error) {
	b := make([]byte, idBytes)
	// crypto/rand.Read può fallire (entropia di sistema non disponibile): va
	// controllato come un io.ReadFull qualsiasi, altrimenti un fallimento
	// silenzioso lascerebbe b parzialmente a zero e produrrebbe un id a
	// bassa entropia senza che nessuno se ne accorga (rompe la garanzia T4).
	if n, err := rand.Read(b); err != nil || n != idBytes {
		if err == nil {
			err = errors.New("crypto/rand: byte insufficienti")
		}
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func isB64URL(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z':
		case c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9':
		case c == '-' || c == '_':
		default:
			return false
		}
	}
	return true
}

const minPayloadChars = 38 // 12 byte nonce + 16 byte tag = 28 byte → 38 caratteri

func validPayload(p string) bool {
	rest, ok := strings.CutPrefix(p, "v1.")
	return ok &&
		len(rest) >= minPayloadChars &&
		len(rest)%4 != 1 && // una lunghezza ≡ 1 (mod 4) non è mai base64 valido
		isB64URL(rest)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
