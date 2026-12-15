package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gabriele-annese/vaulty/internal/api"
	"github.com/gabriele-annese/vaulty/internal/auth"
	"github.com/gabriele-annese/vaulty/internal/store"
	"github.com/gabriele-annese/vaulty/internal/store/pg"
	"github.com/gabriele-annese/vaulty/internal/store/redisstore"
	"github.com/gabriele-annese/vaulty/internal/vault"
	"github.com/gabriele-annese/vaulty/internal/webui"
	"github.com/redis/go-redis/v9"
)

func main() {
	// `vaulty --healthcheck`: vedi il commento su runHealthcheckAndExit in
	// healthcheck.go. Intercettato qui, PRIMA di loadConfig(): una sonda di
	// salute non deve fallire solo perché manca una variabile d'ambiente
	// obbligatoria per il server vero (es. VAULTY_KEYCLOAK_CLIENT_SECRET).
	if len(os.Args) > 1 && os.Args[1] == "--healthcheck" {
		runHealthcheckAndExit()
	}

	cfg, err := loadConfig()
	if err != nil {
		// Non abbiamo ancora un logger strutturato: dipende esso stesso
		// dalla config (VAULTY_LOG_LEVEL) che è appena fallita a caricarsi.
		// Scriviamo quindi direttamente su stderr: è l'unico canale
		// garantito disponibile in questa fase, e il codice di uscita
		// diverso da zero permette a systemd/docker/k8s di distinguere un
		// avvio fallito da uno riuscito (e, con restart policy, da un crash
		// loop che vale la pena far emergere invece di nascondere).
		fmt.Fprintf(os.Stderr, "configurazione non valida: %v\n", err)
		os.Exit(1)
	}

	// Logger in JSON su stdout: formato strutturato pensato per essere
	// raccolto da un aggregatore di log (journald, docker logs, un sidecar
	// di raccolta...) e interrogato per campo, non per essere letto a
	// schermo durante lo sviluppo. Il livello è quello deciso da
	// VAULTY_LOG_LEVEL, non fisso: in produzione vogliamo "info" o più
	// silenzioso, in debug vogliamo vedere anche i dettagli interni.
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: cfg.LogLevel,
	}))

	// startupCtx è usato SOLO per le operazioni di avvio (migrazioni,
	// verifica connessione a Postgres/Redis): un timeout generoso ma finito,
	// così un Postgres irraggiungibile fa fallire l'avvio con un errore
	// chiaro invece di bloccare il processo all'infinito in silenzio.
	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelStartup()

	// --- Postgres: migra PRIMA di costruire qualunque pezzo che lo usa,
	// fallendo l'avvio se le migrazioni non vanno a buon fine — stesso
	// principio "mai un default silenzioso, fallire presto e rumorosamente"
	// già applicato al resto di questa configurazione. ---
	if err := pg.Migrate(startupCtx, cfg.PostgresDSN); err != nil {
		logger.Error("migrazioni Postgres fallite", "err", err)
		os.Exit(1)
	}
	pgPool, err := pg.NewPool(startupCtx, cfg.PostgresDSN)
	if err != nil {
		logger.Error("connessione a Postgres fallita", "err", err)
		os.Exit(1)
	}
	defer pgPool.Close()

	// --- Redis: un solo client condiviso. Le sessioni BFF lo usano sempre
	// (vedi config.go); lo store dei segreti lo riusa SOLO se
	// VAULTY_STORE=redis, per non aprire una seconda connessione verso lo
	// stesso Redis per un secondo scopo. ---
	redisClient := redis.NewClient(cfg.RedisOptions)
	if err := redisClient.Ping(startupCtx).Err(); err != nil {
		logger.Error("connessione a Redis fallita", "err", err)
		os.Exit(1)
	}
	defer redisClient.Close()

	sessions := auth.NewRedisSessionStore(redisClient, "vaulty:")

	// Repository condivisi tra internal/auth (sotto, via l'hook
	// OnCompanyMembershipChange) e internal/vault (vaultSrv, più sotto):
	// stessa istanza, non due connessioni/wrapper separati verso le stesse
	// tabelle Postgres.
	vaultsRepo := pg.NewVaults(pgPool)
	membersRepo := pg.NewMembers(pgPool)

	// Scelta dello store dei SEGRETI: la condizione è già stata validata in
	// loadConfig() (un valore diverso da "memory"/"redis" fa fallire
	// l'avvio prima di arrivare qui), quindi questo switch non ha bisogno
	// di un ramo default che gestisca l'errore di nuovo.
	var st store.Store
	switch cfg.StoreKind {
	case "memory":
		// store.Memory non persiste nulla: ogni riavvio del processo perde
		// tutti i segreti non ancora letti. Va bene per sviluppo/test, non
		// per un vero deploy multi-istanza (ogni replica avrebbe la sua
		// mappa isolata).
		st = store.NewMemory()
	case "redis":
		st = redisstore.New(redisClient)
	}

	// api.Config descrive "cosa salviamo": riusiamo MaxPayloadBytes dal
	// default (nessuna variabile d'ambiente lo sovrascrive, per scelta del
	// contratto di Fase 1) e sostituiamo i tre TTL con quanto deciso da
	// loadConfig() (che a sua volta è già ricaduto sui default di
	// api.DefaultConfig() se le variabili erano assenti).
	apiCfg := api.Config{
		MaxPayloadBytes: api.DefaultConfig().MaxPayloadBytes,
		DefaultTTL:      cfg.DefaultTTL,
		MinTTL:          cfg.MinTTL,
		MaxTTL:          cfg.MaxTTL,
	}

	// api.Options descrive "come ci proteggiamo": qui ci limitiamo a
	// trasportare la configurazione verso i pezzi che implementano
	// davvero la protezione (header di sicurezza in middleware.go, rate
	// limit in ratelimit.go) — main non decide policy, decide solo da dove
	// viene il numero. Sessions/PublicBaseURL sono obbligatori dalla Fase 2
	// (D10, .plan/DECISIONS.md): api.New va in panic se mancano, quindi non
	// c'è un ramo "senza auth" da poter scegliere qui per errore.
	opts := api.Options{
		Logger:          logger,
		SecurityHeaders: api.SecurityHeadersConfig{HSTS: cfg.HSTS},
		RateLimit:       cfg.RateLimit,
		Sessions:        sessions,
		PublicBaseURL:   cfg.PublicBaseURL,
	}

	srv := api.New(st, apiCfg, opts)

	// --- internal/auth: BFF OIDC verso Keycloak ---
	authSrv := auth.New(sessions, pg.NewUsers(pgPool), auth.Config{
		IssuerURL:     cfg.KeycloakIssuerURL,
		ClientID:      cfg.KeycloakClientID,
		ClientSecret:  cfg.KeycloakClientSecret,
		RedirectURL:   cfg.PublicBaseURL + "/auth/callback",
		PublicBaseURL: cfg.PublicBaseURL,
		MaxUsers:      cfg.MaxUsers,
		SessionTTL:    cfg.SessionTTL,
	}, auth.Options{
		Logger: logger,

		// Sincronizza la membership LOGICA del vault aziendale
		// (vault_members, usata da internal/vault/company.go) con
		// l'appartenenza al gruppo Keycloak /azienda appena risolta dal
		// login: vedi il commento su Options.OnCompanyMembershipChange in
		// internal/auth/types.go per il bug che questo colma (un membro
		// aziendale nuovo poteva autenticarsi e vedere il pulsante "Attiva
		// il vault aziendale", ma l'attivazione falliva sempre perché
		// nessun codice di produzione popolava mai vault_members).
		OnCompanyMembershipChange: func(ctx context.Context, userID string, isCompanyMember bool) error {
			v, err := vaultsRepo.EnsureCompany(ctx)
			if err != nil {
				return fmt.Errorf("EnsureCompany: %w", err)
			}
			if isCompanyMember {
				if err := membersRepo.AddLogicalMember(ctx, v.ID, userID, ""); err != nil {
					return fmt.Errorf("AddLogicalMember: %w", err)
				}
				return nil
			}
			// Rimosso dal gruppo /azienda: tolto anche dai membri logici.
			// Questo NON revoca da solo l'accesso crittografico già
			// stabilito (vedi "Rotazione della chiave del vault aziendale"
			// in docs/AMMINISTRAZIONE.md — serve un'azione esplicita di un
			// collega rimasto), ma evita che un ex membro compaia ancora
			// nella lista "Membri" o possa essere ri-abilitato per errore.
			if err := membersRepo.RemoveLogicalMember(ctx, v.ID, userID); err != nil {
				return fmt.Errorf("RemoveLogicalMember: %w", err)
			}
			return nil
		},
	})

	// --- internal/vault: route HTTP vault/elementi/membership/rotazione,
	// sopra i repository Postgres reali. ---
	vaultSrv := vault.New(
		vaultsRepo,
		pg.NewUserKeys(pgPool),
		membersRepo,
		pg.NewKeys(pgPool),
		pg.NewItems(pgPool),
		pg.NewAudit(pgPool),
		vault.Options{Logger: logger},
	)

	// internal/vault.Routes() non si auto-protegge (per contratto: non deve
	// conoscere la configurazione di sessioni/CSRF solo per cablare la
	// propria catena, vedi internal/vault/routes.go) — è compito di chi
	// assembla il server finale avvolgerlo, esattamente come faremmo con
	// qualunque altro middleware trasversale.
	//
	// csrfOnMutatingMethods applica auth.RequireCSRF SOLO ai metodi che
	// modificano stato (POST/PUT/PATCH/DELETE): è la stessa interpretazione
	// standard della protezione CSRF già implicita nel resto del progetto
	// (una GET non deve richiedere un token che il client potrebbe non aver
	// ancora letto da /api/me, e non ha senso proteggere una lettura pura).
	//
	// vaultSrv.Routes() va chiamato UNA SOLA VOLTA (stesso principio di
	// apiHandler sopra) e il risultato riusato per entrambe le catene sotto:
	// non c'è stato da duplicare in questo caso (vault.Routes() non crea
	// rate limiter propri), ma è comunque lo stile corretto da seguire.
	//
	// Due catene distinte, non una sola: CONTRACTS.md (sezione
	// internal/vault) è esplicito che le rotte "company" richiedono ANCHE
	// auth.RequireCompanyMember oltre a RequireSession — enforcement che
	// ogni handler aziendale applica già da solo come difesa in profondità
	// (vedi requireCompanyMember in internal/vault/vault.go), ma che va
	// comunque composto anche qui a livello di middleware per non lasciare
	// quella difesa come unico strato, come richiesto dal contratto.
	vaultMux := vaultSrv.Routes()
	vaultSecCfg := api.SecurityHeadersConfig{HSTS: cfg.HSTS}

	personalVaultProtected := api.Chain(vaultMux,
		api.Recover(logger),
		api.RequestLogger(logger),
		api.SecurityHeaders(vaultSecCfg),
		auth.RequireSession(sessions, logger),
		csrfOnMutatingMethods(auth.RequireCSRF(cfg.PublicBaseURL)),
	)
	companyVaultProtected := api.Chain(vaultMux,
		api.Recover(logger),
		api.RequestLogger(logger),
		api.SecurityHeaders(vaultSecCfg),
		auth.RequireSession(sessions, logger),
		auth.RequireCompanyMember(),
		csrfOnMutatingMethods(auth.RequireCSRF(cfg.PublicBaseURL)),
	)

	// --- mux radice: ogni sotto-sistema possiede il proprio spazio di path,
	// nessuna sovrapposizione (internal/api e internal/auth si avvolgono già
	// da soli con i propri middleware — Fase 1 e Task A — quindi qui non li
	// ri-avvolgiamo, per non loggare/intestare due volte la stessa
	// richiesta; internal/vault invece lo richiede esplicitamente, sopra). ---
	// IMPORTANTE: ogni Routes() va chiamato UNA SOLA VOLTA e il suo risultato
	// riusato per tutte le registrazioni che gli servono. api.Routes() crea
	// al suo interno nuovi rate limiter (con una propria goroutine di
	// pulizia periodica, vedi internal/api/ratelimit.go) ogni volta che
	// viene invocato: chiamarlo due volte produrrebbe due limiter
	// indipendenti — un bug di sicurezza silenzioso, perché due richieste
	// sulla stessa rotta instradate attraverso handler "gemelli" diversi
	// (es. "/api/secrets" ed "/api/secrets/") eluderebbero a vicenda il
	// limite dell'altro invece di condividerlo.
	//
	// internal/api si avvolge già da solo con Recover/RequestLogger/
	// SecurityHeaders (Fase 1): non lo ri-avvolgiamo qui, altrimenti ogni
	// richiesta verrebbe loggata due volte. internal/auth e internal/vault,
	// invece, dichiarano esplicitamente (vedi i commenti in
	// internal/auth/server.go e internal/vault/routes.go) di NON farlo da
	// soli, per contratto: è compito di chi assembla il server finale, cioè
	// qui.
	apiHandler := srv.Routes()
	authHandler := api.Chain(authSrv.Routes(),
		api.Recover(logger),
		api.RequestLogger(logger),
		api.SecurityHeaders(api.SecurityHeadersConfig{HSTS: cfg.HSTS}),
	)

	// internal/webui serve la build statica del frontend (Fase 3): avvolto
	// con Recover/RequestLogger/SecurityHeaders come auth/vault sopra (non
	// si auto-avvolge, stesso motivo), ma con una CSP DIVERSA (api.UICSP,
	// non il default "default-src 'none'" dell'API: qui c'è davvero del
	// contenuto self da permettere — vedi il commento su UICSP in
	// internal/api/middleware.go).
	//
	// scriptHashes va calcolato QUI, non una volta per tutte come costante:
	// dipende dal contenuto REALE dello shell HTML attualmente imbeddato
	// (placeholder di bootstrap o build vera), che cambia a ogni deploy.
	// Fallisce l'avvio se il calcolo va in errore (es. lo shell non è
	// leggibile per qualche motivo): un errore qui significherebbe servire
	// un frontend che non funziona affatto (CSP che blocca il proprio
	// bootstrap), meglio non partire che partire rotto in silenzio.
	scriptHashes, err := webui.ShellScriptHashes()
	if err != nil {
		logger.Error("calcolo degli hash CSP dello shell frontend fallito", "err", err)
		os.Exit(1)
	}
	uiHandler := api.Chain(webui.Handler(),
		api.Recover(logger),
		api.RequestLogger(logger),
		api.SecurityHeaders(api.SecurityHeadersConfig{HSTS: cfg.HSTS, CSP: api.UICSP(scriptHashes)}),
	)

	root := buildRootMux(rootHandlers{
		api:                    apiHandler,
		auth:                   authHandler,
		personalVaultProtected: personalVaultProtected,
		companyVaultProtected:  companyVaultProtected,
		ui:                     uiHandler,
	})

	httpServer := &http.Server{
		Addr:    cfg.Addr,
		Handler: root,

		// ReadHeaderTimeout è la difesa principale contro Slowloris: un
		// client che apre la connessione e poi manda gli header a un byte
		// alla volta (o non li manda affatto) terrebbe altrimenti occupata
		// una goroutine e un file descriptor all'infinito, visto che senza
		// questo timeout Go non impone alcun limite alla lettura degli
		// header. 5s è ampiamente sufficiente per qualunque client reale.
		ReadHeaderTimeout: 5 * time.Second,

		// ReadTimeout copre anche la lettura del BODY (header + body),
		// quindi deve stare sopra ReadHeaderTimeout e lasciare margine per
		// trasferire un body fino a MaxPayloadBytes su una rete lenta ma
		// non patologica.
		ReadTimeout: 10 * time.Second,

		// WriteTimeout è generoso (30s) perché la risposta a una create può
		// dover rispecchiare un body fino a 20 MiB (MaxPayloadBytes) e non
		// vogliamo troncare una risposta legittima solo perché il client è
		// su una connessione lenta.
		WriteTimeout: 30 * time.Second, // generoso: upload fino a 20 MiB

		// IdleTimeout chiude le connessioni keep-alive inattive dopo 120s,
		// liberando le risorse del server verso client che hanno aperto la
		// connessione e poi non la riusano più (altro scenario di
		// esaurimento risorse, più lento di Slowloris ma stesso principio).
		IdleTimeout: 120 * time.Second,
	}

	// signal.NotifyContext intercetta SIGINT (Ctrl+C in locale) e SIGTERM
	// (il segnale che systemd/docker/k8s mandano per chiedere uno stop
	// pulito prima di un eventuale SIGKILL): il contesto si chiude al primo
	// dei due, senza che dobbiamo gestire noi manualmente i channel dei
	// segnali.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("avvio server", "addr", cfg.Addr, "store", cfg.StoreKind)
		// ListenAndServe ritorna SEMPRE un errore non-nil quando termina:
		// http.ErrServerClosed è il caso "normale" (siamo noi che abbiamo
		// chiamato Shutdown), quindi lo escludiamo dal log di errore per
		// non allarmare per uno spegnimento voluto.
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("il server si è fermato in modo inatteso", "err", err)
		}
	}()

	// Blocchiamo il goroutine principale finché non arriva un segnale di
	// terminazione: tutto il lavoro vero avviene nella goroutine sopra.
	<-ctx.Done()
	stop()
	logger.Info("segnale di arresto ricevuto, avvio shutdown controllato")

	// Shutdown "controllato" (graceful): smette di accettare nuove
	// connessioni e aspetta che quelle in corso finiscano, ma non in
	// eterno — un deadline separato (10s, non collegato al ctx già scaduto
	// sopra) evita che una connessione bloccata impedisca per sempre
	// l'uscita del processo quando l'orchestratore vuole davvero fermarci.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Error("shutdown non completato entro il timeout", "err", err)
		os.Exit(1)
	}
	logger.Info("shutdown completato")
}

// rootHandlers raccoglie gli handler già completamente assemblati (ognuno
// già avvolto con i propri middleware) che buildRootMux deve solo
// registrare sui path giusti. Separato in un tipo proprio (invece di
// passare 5 parametri posizionali a buildRootMux) solo per leggibilità ai
// call site — nessun significato semantico oltre quello.
type rootHandlers struct {
	api                    http.Handler
	auth                   http.Handler
	personalVaultProtected http.Handler
	companyVaultProtected  http.Handler
	ui                     http.Handler
}

// buildRootMux assembla il mux radice: puramente cablaggio di path→handler,
// zero I/O, zero dipendenza da config/Postgres/Redis — per questo è
// un(a funzione) a parte, testabile da sola con handler finti (vedi
// routes_test.go), invece di restare inline dentro main() dove nessun test
// potrebbe mai raggiungerla senza avviare un server reale.
//
// Bug corretto qui (trovato testando il cambio passphrase in un browser
// vero, non da go build/vet/test — questo stesso file non aveva alcun
// test prima): "/api/me/identity" era registrato SENZA la seconda riga
// "/api/me/identity/" (prefisso) che invece /api/vault/personal e
// /api/vault/company hanno sempre avuto. ServeMux (Go 1.22+) non tratta un
// pattern senza "/" finale come prefisso di nulla: PUT
// /api/me/identity/passphrase non trovava corrispondenza su QUESTO mux e
// cadeva silenziosamente sul fallback SPA (root.Handle("/", ui) sotto),
// che risponde SEMPRE 200 con lo shell HTML per qualunque path non
// altrimenti registrato — un client che controlla solo res.ok (mai il
// content-type) interpreta quel 200 come una richiesta riuscita, mentre in
// realtà non ha mai raggiunto internal/vault.
func buildRootMux(h rootHandlers) *http.ServeMux {
	root := http.NewServeMux()
	root.Handle("/api/secrets", h.api)
	root.Handle("/api/secrets/", h.api)
	root.Handle("/healthz", h.api)
	root.Handle("/api/me", h.auth)
	root.Handle("/auth/", h.auth)
	root.Handle("/api/me/identity", h.personalVaultProtected) // identità crittografica: non specifica di un vault, qualunque utente autenticato
	root.Handle("/api/me/identity/", h.personalVaultProtected)
	root.Handle("/api/vault/personal", h.personalVaultProtected)
	root.Handle("/api/vault/personal/", h.personalVaultProtected)
	root.Handle("/api/vault/company", h.companyVaultProtected)
	root.Handle("/api/vault/company/", h.companyVaultProtected)
	// "/" è il pattern MENO specifico: ServeMux (Go 1.22+) fa già vincere
	// tutti i pattern sopra per le richieste che iniziano con quei prefissi,
	// quindi questo handler riceve solo tutto il resto (asset del frontend
	// e qualunque rotta che SvelteKit gestirà lato client).
	root.Handle("/", h.ui)
	return root
}

// csrfOnMutatingMethods applica csrf SOLO alle richieste che modificano
// stato (POST/PUT/PATCH/DELETE), lasciando passare senza controllo le
// richieste "sicure" (GET/HEAD/OPTIONS). internal/vault espone sulla stessa
// mux sia letture che scritture (es. GET e PATCH sullo stesso
// "/api/vault/personal/items/{id}"), quindi il controllo va fatto qui, non
// dentro auth.RequireCSRF stesso: quella funzione non conosce — e non deve
// conoscere — quali rotte di un package arbitrario sono letture pure.
// internal/api non ha questo problema perché avvolge SOLO POST /api/secrets
// con RequireCSRF direttamente al momento della registrazione (vedi
// internal/api/secrets.go), un singolo metodo noto in anticipo.
func csrfOnMutatingMethods(csrf func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		protected := csrf(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
				protected.ServeHTTP(w, r)
			default:
				next.ServeHTTP(w, r)
			}
		})
	}
}
