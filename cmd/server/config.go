package main

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gabriele-annese/vaulty/internal/api"
	"github.com/redis/go-redis/v9"
)

// Config raccoglie tutta la configurazione di avvio del processo, letta da
// variabili d'ambiente (mai da flag o da file). Questa è la scelta standard
// per servizi pensati per girare in container ("dodici fattori"): è
// l'ambiente di esecuzione (docker-compose, k8s, systemd...) a iniettare la
// configurazione, senza dover montare file aggiuntivi o costruire una riga
// di comando dinamica nell'entrypoint — la stessa immagine si comporta
// diversamente in dev/staging/prod senza essere ricompilata né modificata.
//
// Da non confondere con api.Config (descrive "cosa salviamo": TTL,
// dimensioni) o con api.Options (descrive "come ci proteggiamo": logging,
// header, rate limit): questo tipo è locale a main e raccoglie tutto ciò che
// main() deve decidere all'avvio, incluse le scelte che main() poi smonterà
// nei vari pezzi (quale Store costruire, come popolare api.Config/Options).
type Config struct {
	Addr string

	// StoreKind vale "memory" oppure "redis". Lo teniamo come stringa (e non
	// come, es., un enum con metodo String) perché l'unico consumatore è lo
	// switch in main() che decide quale store.Store costruire: non serve
	// altro comportamento attaccato a questo valore.
	StoreKind string

	// RedisOptions è popolato solo se StoreKind == "redis" (nil altrimenti).
	// Parsiamo l'URL qui, al momento del caricamento della config, invece
	// che rimandarlo a main(): così un VAULTY_REDIS_URL malformato fa
	// fallire loadConfig() con un errore esplicito, nello stesso posto e
	// nello stesso modo di ogni altro errore di configurazione.
	RedisOptions *redis.Options

	LogLevel slog.Level

	// HSTS abilita o no l'header Strict-Transport-Security (vedi
	// SecurityHeadersConfig in internal/api/middleware.go per il perché del
	// default false: va acceso solo dietro TLS reale).
	HSTS bool

	DefaultTTL, MinTTL, MaxTTL time.Duration

	// RateLimit riusa direttamente il tipo esposto da internal/api invece di
	// duplicarne i campi qui: è lo stesso tipo che passeremo dentro
	// api.Options, quindi non avrebbe senso un tipo intermedio che main
	// dovrebbe poi tradurre uno a uno.
	RateLimit api.RateLimitConfig

	// --- Fase 2: auth BFF + vault ---

	// PostgresDSN, a differenza di RedisOptions, non è condizionale a nulla:
	// dalla Fase 2 il server ha SEMPRE bisogno di Postgres (utenti, vault),
	// quindi è obbligatoria e basta — non esiste più un "modo semplice senza
	// Postgres" come c'era in Fase 1 per Redis (VAULTY_STORE=memory).
	PostgresDSN string

	// KeycloakIssuerURL/ClientID/ClientSecret sono i parametri del client
	// OIDC *confidential* verso Keycloak (sezione 3 del brief). RedirectURL
	// non ha una propria variabile d'ambiente: si deriva da PublicBaseURL
	// (PublicBaseURL + "/auth/callback") invece di rischiare che le due
	// configurazioni finiscano disallineate per un typo in due env var che
	// devono sempre coincidere nella parte host.
	KeycloakIssuerURL, KeycloakClientID, KeycloakClientSecret string

	// PublicBaseURL è l'origine pubblica del servizio (es.
	// "https://sigillo.example", SENZA slash finale): serve sia a
	// internal/auth (redirect_uri, post_logout_redirect_uri, controllo
	// Origin del CSRF) sia a internal/api (stesso controllo Origin per
	// POST /api/secrets, D10).
	PublicBaseURL string

	// MaxUsers è il limite di provisioning automatico al primo login
	// (brief: SIGILLO_MAX_USERS, qui VAULTY_MAX_USERS — vedi .plan/DECISIONS.md D11
	// sul perché del prefisso diverso dal testo letterale del brief).
	MaxUsers int

	SessionTTL time.Duration
}

// loadConfig legge la configurazione dall'ambiente, applicando i default
// documentati in .plan/CONTRACTS.md quando una variabile è assente.
//
// Principio che vale per OGNI variabile qui sotto: "assente" e "presente ma
// malformata" sono due casi diversi e vanno trattati diversamente. Assente
// → default sensato (è la situazione normale per chi non vuole personalizzare
// quel parametro). Presente ma malformata → errore esplicito che blocca
// l'avvio, MAI un default silenzioso. Il motivo è di sicurezza, non solo di
// igiene: se VAULTY_HSTS=forse venisse interpretato silenziosamente come
// "false", un typo nell'ambiente di deploy disabiliterebbe un header di
// sicurezza senza che nessuno se ne accorga — un abbassamento del livello di
// protezione invisibile è molto peggio di un server che non parte e lo grida
// nei log.
func loadConfig() (Config, error) {
	var cfg Config
	var err error

	cfg.Addr = getEnv("VAULTY_ADDR", ":8080")

	// --- Redis: dalla Fase 2 è SEMPRE obbligatorio, indipendentemente da
	// VAULTY_STORE, perché le sessioni BFF (internal/auth) vivono sempre in
	// Redis per decisione di architettura (sezione 3 del brief) — non è una
	// scelta "se comodo", quindi non ha senso renderlo condizionale come in
	// Fase 1. Lo stesso *redis.Client costruito da questa URL verrà usato
	// sia per le sessioni sia, se VAULTY_STORE=redis, per lo store dei
	// segreti: un solo Redis, non due configurazioni separate da tenere
	// sincronizzate. ---
	redisURL, present := os.LookupEnv("VAULTY_REDIS_URL")
	if !present || strings.TrimSpace(redisURL) == "" {
		return Config{}, fmt.Errorf("VAULTY_REDIS_URL: obbligatoria (serve sempre per le sessioni BFF, non solo per lo store dei segreti)")
	}
	opt, parseErr := redis.ParseURL(redisURL)
	if parseErr != nil {
		return Config{}, fmt.Errorf("VAULTY_REDIS_URL: url non valido: %w", parseErr)
	}
	cfg.RedisOptions = opt

	// --- selezione dello store dei SEGRETI (indipendente da Redis per le
	// sessioni, vedi sopra) ---
	cfg.StoreKind = strings.ToLower(strings.TrimSpace(getEnv("VAULTY_STORE", "memory")))
	switch cfg.StoreKind {
	case "memory", "redis":
		// nessun'altra configurazione da leggere: entrambi i casi usano
		// quanto già risolto sopra (nessuna per "memory", cfg.RedisOptions
		// per "redis").
	default:
		// Qui "altro valore" è esattamente il caso che la tabella dei
		// requisiti chiede di NON degradare a default: se qualcuno scrive
		// VAULTY_STORE=redsi per errore, vogliamo un avvio fallito e non un
		// silenzioso fallback a memory (che su un riavvio del processo
		// perderebbe tutti i segreti, con conseguenze molto diverse da
		// quelle attese da chi ha scritto quella variabile).
		return Config{}, fmt.Errorf("VAULTY_STORE: valore %q non valido (ammessi: memory, redis)", cfg.StoreKind)
	}

	// --- Fase 2: Postgres, Keycloak, limiti/scadenze del BFF. Tutte e
	// quattro le stringhe sotto sono obbligatorie: un server senza Postgres
	// non ha dove salvare gli utenti/il vault, e senza un client Keycloak
	// completo non può autenticare nessuno — non esiste un "modo degradato"
	// sensato per nessuna delle due, quindi falliscono sempre se assenti,
	// non solo se malformate. ---
	cfg.PostgresDSN, err = mustGetEnv("VAULTY_POSTGRES_DSN")
	if err != nil {
		return Config{}, err
	}
	cfg.KeycloakIssuerURL, err = mustGetEnv("VAULTY_KEYCLOAK_ISSUER_URL")
	if err != nil {
		return Config{}, err
	}
	cfg.KeycloakClientID, err = mustGetEnv("VAULTY_KEYCLOAK_CLIENT_ID")
	if err != nil {
		return Config{}, err
	}
	cfg.KeycloakClientSecret, err = mustGetEnv("VAULTY_KEYCLOAK_CLIENT_SECRET")
	if err != nil {
		return Config{}, err
	}
	cfg.PublicBaseURL, err = mustGetEnv("VAULTY_PUBLIC_BASE_URL")
	if err != nil {
		return Config{}, err
	}
	// Niente slash finale: sia qui sia in internal/auth/internal/api lo si
	// concatena sempre con un path che inizia per "/" (es. "/auth/callback"),
	// uno slash finale duplicherebbe quello, producendo un redirect_uri con
	// "//auth/callback" che Keycloak rifiuterebbe come non corrispondente a
	// quello registrato — un typo facile da fare e difficile da notare
	// finché non si prova davvero il login, quindi lo blocchiamo qui.
	cfg.PublicBaseURL = strings.TrimSuffix(cfg.PublicBaseURL, "/")

	cfg.MaxUsers, err = parseIntEnv("VAULTY_MAX_USERS", 20)
	if err != nil {
		return Config{}, err
	}
	cfg.SessionTTL, err = parseDurationEnv("VAULTY_SESSION_TTL", 24*time.Hour)
	if err != nil {
		return Config{}, err
	}

	// --- livello di log ---
	cfg.LogLevel, err = parseLogLevel(getEnv("VAULTY_LOG_LEVEL", "info"))
	if err != nil {
		return Config{}, err
	}

	// --- HSTS ---
	// strconv.ParseBool su stringa vuota ritorna errore: lo intercettiamo
	// noi stessi per mappare "variabile assente/vuota" sul default false,
	// mantenendo invece l'errore per qualunque altra stringa non valida.
	hstsRaw := os.Getenv("VAULTY_HSTS")
	if hstsRaw == "" {
		cfg.HSTS = false
	} else {
		v, parseErr := strconv.ParseBool(hstsRaw)
		if parseErr != nil {
			return Config{}, fmt.Errorf("VAULTY_HSTS: valore %q non è un booleano valido (usa true/false): %w", hstsRaw, parseErr)
		}
		cfg.HSTS = v
	}

	// --- TTL: i default vengono da api.DefaultConfig(), non da una costante
	// duplicata qui, così le due configurazioni non possono disallinearsi
	// silenziosamente se in futuro api.DefaultConfig() cambia. ---
	apiDefaults := api.DefaultConfig()

	cfg.DefaultTTL, err = parseDurationEnv("VAULTY_DEFAULT_TTL", apiDefaults.DefaultTTL)
	if err != nil {
		return Config{}, err
	}
	cfg.MinTTL, err = parseDurationEnv("VAULTY_MIN_TTL", apiDefaults.MinTTL)
	if err != nil {
		return Config{}, err
	}
	cfg.MaxTTL, err = parseDurationEnv("VAULTY_MAX_TTL", apiDefaults.MaxTTL)
	if err != nil {
		return Config{}, err
	}

	// --- rate limit: due soglie indipendenti, create più restrittiva di
	// reveal per le stesse ragioni spiegate in internal/api/ratelimit.go. ---
	cfg.RateLimit.Create.RequestsPerMinute, err = parseFloatEnv("VAULTY_RL_CREATE_RPM", 5)
	if err != nil {
		return Config{}, err
	}
	cfg.RateLimit.Create.Burst, err = parseIntEnv("VAULTY_RL_CREATE_BURST", 3)
	if err != nil {
		return Config{}, err
	}
	cfg.RateLimit.Reveal.RequestsPerMinute, err = parseFloatEnv("VAULTY_RL_REVEAL_RPM", 20)
	if err != nil {
		return Config{}, err
	}
	cfg.RateLimit.Reveal.Burst, err = parseIntEnv("VAULTY_RL_REVEAL_BURST", 10)
	if err != nil {
		return Config{}, err
	}

	return cfg, nil
}

// getEnv ritorna il valore della variabile se presente e non vuota,
// altrimenti def. Una variabile presente ma vuota è trattata come assente:
// per nessuno dei parametri di questo file una stringa vuota è un valore
// valido diverso dal default, quindi non c'è ambiguità nel farlo qui una
// volta per tutte invece che ripetere il controllo in ogni punto di
// chiamata.
func getEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// mustGetEnv legge key e fallisce esplicitamente se assente o vuota: usata
// per le variabili della Fase 2 che non hanno alcun default sensato
// (indirizzo di Postgres, credenziali Keycloak, origine pubblica) — qui
// "assente" non è un caso normale da degradare a un valore di comodo, è
// sempre un errore di configurazione da segnalare all'avvio.
func mustGetEnv(key string) (string, error) {
	v := os.Getenv(key)
	if v == "" {
		return "", fmt.Errorf("%s: obbligatoria", key)
	}
	return v, nil
}

// parseLogLevel mappa la stringa (case-insensitive) sul livello slog
// corrispondente. slog non fornisce di suo un parser testuale per i quattro
// livelli standard, quindi lo scriviamo noi: è volutamente una whitelist
// chiusa (niente numeri grezzi, niente livelli custom) per evitare che un
// typo produca un livello "a caso" invece di un errore.
func parseLogLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("VAULTY_LOG_LEVEL: valore %q non valido (ammessi: debug, info, warn, error)", raw)
	}
}

// parseDurationEnv legge key dall'ambiente e lo parsa con
// time.ParseDuration (formati come "24h", "90s", "15m"); se la variabile è
// assente ritorna def senza toccare time.ParseDuration.
func parseDurationEnv(key string, def time.Duration) (time.Duration, error) {
	raw, present := os.LookupEnv(key)
	if !present || raw == "" {
		return def, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%s: durata non valida %q: %w", key, raw, err)
	}
	return d, nil
}

// parseFloatEnv legge key come numero a virgola mobile (serve per le
// richieste-per-minuto, che non sono necessariamente intere: es. "0.5" per
// un limite di una richiesta ogni due minuti).
func parseFloatEnv(key string, def float64) (float64, error) {
	raw, present := os.LookupEnv(key)
	if !present || raw == "" {
		return def, nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, fmt.Errorf("%s: numero non valido %q: %w", key, raw, err)
	}
	return v, nil
}

// parseIntEnv legge key come intero (serve per i burst, che sono una
// capienza discreta di token).
func parseIntEnv(key string, def int) (int, error) {
	raw, present := os.LookupEnv(key)
	if !present || raw == "" {
		return def, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s: numero intero non valido %q: %w", key, raw, err)
	}
	return v, nil
}
