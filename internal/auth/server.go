package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/gabriele-annese/vaulty/internal/store"
)

// loginCookieName è il cookie TEMPORANEO che collega /auth/login a
// /auth/callback: diverso da SessionCookieName (quello è la sessione
// applicativa vera e propria, questo esiste solo per la durata di un login
// in corso). Tenerli separati evita che un login mai completato lasci in
// giro un cookie che assomigli a una sessione valida.
const loginCookieName = "vaulty_login"

// loginPendingTTL è quanto un login può restare "in corso" prima di dover
// essere ripetuto da capo: tempo ragionevole per l'interazione umana con la
// pagina di Keycloak (credenziali, eventuale 2FA), ma breve abbastanza da
// non lasciare `state`/`nonce`/verifier PKCE validi per ore nel caso in cui
// l'utente abbandoni il flusso.
const loginPendingTTL = 10 * time.Minute

// Server è il BFF di autenticazione: espone le rotte OIDC/sessione e
// racchiude le dipendenze verso Redis (sessions, pending) e Postgres
// (users, implementato altrove — vedi UserRepo in types.go).
type Server struct {
	sessions SessionStore
	users    UserRepo
	cfg      Config
	logger   *slog.Logger

	// pending salva lo stato tra /auth/login e /auth/callback. Vedi
	// pending.go per il perché non fa parte del contratto SessionStore.
	pending pendingStateStore

	// provider è il client OIDC verso Keycloak (discovery document,
	// endpoint, verifica firma). Inizializzato LAZILY (vedi getProvider)
	// perché New() non riceve un context.Context (la sua firma è fissata
	// da CONTRACTS.md) e NewProvider fa una richiesta HTTP di discovery:
	// farla già in New() legherebbe la costruzione del Server alla
	// disponibilità IMMEDIATA di Keycloak al boot del processo, mentre
	// l'ordine di avvio di Keycloak e del server Vaulty in docker compose
	// non è garantito. Meglio fallire (con un 500 esplicito) alla prima
	// richiesta reale su /auth/login o /auth/callback se Keycloak non è
	// ancora pronto, piuttosto che bloccare l'intero processo all'avvio.
	providerMu sync.Mutex
	provider   *oidc.Provider

	// onCompanyMembershipChange: vedi il commento su Options.OnCompanyMembershipChange.
	onCompanyMembershipChange func(ctx context.Context, userID string, isCompanyMember bool) error
}

// New costruisce il Server. Firma fissata da CONTRACTS.md: altri due task
// (vault e la composizione finale in internal/api) scrivono già codice
// contro questa firma esatta.
func New(sessions SessionStore, users UserRepo, cfg Config, opts Options) *Server {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	// Se il SessionStore iniettato è anche un pendingStateStore (il nostro
	// redisSessionStore lo è, vedi session_store.go), lo usiamo per lo
	// stato di login pendente: stesso backend condiviso delle sessioni,
	// corretto anche con più istanze del server dietro un load balancer.
	// Altrimenti (tipicamente nei test, con un fake SessionStore) ricadiamo
	// su un fallback in-memory, che va benissimo per un singolo processo —
	// vedi il commento su pendingStateStore in pending.go.
	var pending pendingStateStore = newMemPendingStore()
	if ps, ok := sessions.(pendingStateStore); ok {
		pending = ps
	}

	return &Server{
		sessions:                  sessions,
		users:                     users,
		cfg:                       cfg,
		logger:                    logger,
		pending:                   pending,
		onCompanyMembershipChange: opts.OnCompanyMembershipChange,
	}
}

// Routes compone il mux delle rotte di questo package. Niente Recover/
// RequestLogger/SecurityHeaders qui: quelli sono trasversali a TUTTO il
// server HTTP (incluse le rotte di internal/api e internal/vault) e per
// contratto vengono composti una sola volta da chi assembla il server
// finale (cmd/server), non ripetuti in ogni package di rotte — altrimenti,
// ad esempio, RequestLogger finirebbe per loggare due volte la stessa
// richiesta se un giorno queste rotte venissero montate sotto un mux
// comune già avvolto da quei middleware.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /auth/login", s.handleLogin)
	mux.HandleFunc("GET /auth/callback", s.handleCallback)

	// /auth/logout DEVE essere sia autenticata (sappiamo quale sessione
	// distruggere) sia CSRF-protetta (è una POST che modifica stato lato
	// server: senza RequireCSRF un sito terzo potrebbe disconnettere
	// silenziosamente un utente — innocuo quanto "fastidioso", ma è
	// comunque una richiesta che cambia stato innescata da un'origine che
	// non controlliamo, e la regola in questo progetto è che QUALSIASI
	// richiesta così va protetta, non solo quelle "pericolose").
	mux.Handle("POST /auth/logout", chain(http.HandlerFunc(s.handleLogout),
		RequireSession(s.sessions, s.logger),
		RequireCSRF(s.cfg.PublicBaseURL),
	))

	mux.Handle("GET /api/me", chain(http.HandlerFunc(s.handleMe),
		RequireSession(s.sessions, s.logger),
	))

	return mux
}

// chain è l'equivalente locale di api.Chain (stesso identico comportamento:
// la prima middleware passata è la più ESTERNA). Non lo importiamo da
// internal/api per non creare una dipendenza tra i due package in quella
// direzione — vedi il commento su writeJSON/writeErr in middleware.go per
// lo stesso principio applicato lì.
func chain(h http.Handler, mw ...func(http.Handler) http.Handler) http.Handler {
	for i := len(mw) - 1; i >= 0; i-- {
		h = mw[i](h)
	}
	return h
}

// getProvider ritorna il client OIDC verso Keycloak, inizializzandolo alla
// prima chiamata. Mettiamo in cache SOLO il risultato di SUCCESSO: se
// Keycloak era irraggiungibile al primo tentativo, le richieste successive
// devono poter ritentare invece di restare bloccate per sempre su un
// fallimento vecchio (es. Keycloak si è solo avviato più lentamente del
// nostro processo).
func (s *Server) getProvider(ctx context.Context) (*oidc.Provider, error) {
	s.providerMu.Lock()
	defer s.providerMu.Unlock()

	if s.provider != nil {
		return s.provider, nil
	}
	p, err := oidc.NewProvider(ctx, s.cfg.IssuerURL)
	if err != nil {
		return nil, err
	}
	s.provider = p
	return p, nil
}

// oauth2Config costruisce la configurazione OAuth2 per questo client,
// usando l'Endpoint scoperto da Keycloak. Scopes include "groups": è un
// claim custom (non standard OIDC) che Keycloak può essere configurato per
// includere nel token ID tramite un "client scope" dedicato — se non è
// configurato lato Keycloak, claims.Groups sarà semplicemente vuoto e
// isCompanyGroup ritornerà sempre false (nessun crash, solo nessuno
// riconosciuto come membro dell'azienda: un fail-closed su un controllo di
// autorizzazione è l'esito giusto quando la configurazione è incompleta).
func (s *Server) oauth2Config(provider *oidc.Provider) oauth2.Config {
	return oauth2.Config{
		ClientID:     s.cfg.ClientID,
		ClientSecret: s.cfg.ClientSecret,
		RedirectURL:  s.cfg.RedirectURL,
		Endpoint:     provider.Endpoint(),
		Scopes:       []string{oidc.ScopeOpenID, "profile", "email", "groups"},
	}
}

// handleLogin inizia il flusso Authorization Code + PKCE (S256) verso
// Keycloak.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	provider, err := s.getProvider(ctx)
	if err != nil {
		s.logger.Error("login: discovery OIDC fallita", "err_type", errorType(err))
		writeErr(w, http.StatusInternalServerError, "errore interno")
		return
	}

	state, err := randomToken(tokenBytes)
	if err != nil {
		s.logger.Error("login: generazione state fallita", "err", err)
		writeErr(w, http.StatusInternalServerError, "errore interno")
		return
	}
	nonce, err := randomToken(tokenBytes)
	if err != nil {
		s.logger.Error("login: generazione nonce fallita", "err", err)
		writeErr(w, http.StatusInternalServerError, "errore interno")
		return
	}

	// PKCE: usiamo i helper nativi di golang.org/x/oauth2, NON una nostra
	// implementazione. Generare/derivare un code_verifier/code_challenge è
	// esattamente il tipo di primitiva crittografica che va presa da una
	// libreria consolidata e controllata, non scritta in casa — l'unico
	// "valore aggiunto" di farlo a mano sarebbe un bug sottile in meno
	// revisionato.
	verifier := oauth2.GenerateVerifier()

	// Usiamo `state` stesso come chiave dello stato pendente (invece di un
	// id separato): è già un valore CSPRNG a 256 bit, non riusato per
	// nessun altro scopo, quindi è già una chiave perfetta — introdurne una
	// seconda non aggiungerebbe nessuna garanzia, solo un valore in più da
	// generare e portarsi dietro.
	pending := pendingLogin{State: state, Nonce: nonce, Verifier: verifier}
	if err := s.pending.SavePending(ctx, state, pending, loginPendingTTL); err != nil {
		s.logger.Error("login: salvataggio stato pendente fallito", "err_type", errorType(err))
		writeErr(w, http.StatusInternalServerError, "errore interno")
		return
	}

	// Cookie temporaneo separato dal cookie di sessione (vedi
	// loginCookieName): referenzia lo stato pendente appena salvato. Path
	// "/auth" basta e avanza: serve solo per raggiungere /auth/callback,
	// non ha senso inviarlo su /api/* o altre rotte che non lo leggono mai.
	setCookie(w, loginCookieName, state, loginPendingTTL, "/auth")

	cfg := s.oauth2Config(provider)
	authURL := cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oidc.Nonce(nonce))
	http.Redirect(w, r, authURL, http.StatusFound)
}

// handleCallback completa il flusso: valida state/PKCE/nonce/firma/iss/aud,
// provisiona l'utente, ruota il sid e crea la sessione.
//
// NOTA PER CHI VERIFICA MANUALMENTE: la parte di questo handler che
// scambia il code con Keycloak (oauth2Cfg.Exchange) e verifica la firma
// JWKS reale (provider.Verifier(...).Verify) richiede un Keycloak VERO in
// esecuzione — non è testata automaticamente in questo package (vedi
// server_test.go e il report del task per il dettaglio di cosa è testato
// vs cosa richiede verifica manuale con `docker compose`).
func (s *Server) handleCallback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if errParam := r.URL.Query().Get("error"); errParam != "" {
		writeErr(w, http.StatusBadRequest, "login annullato o rifiutato dall'identity provider")
		return
	}

	cookie, err := r.Cookie(loginCookieName)
	if err != nil || cookie.Value == "" {
		writeErr(w, http.StatusBadRequest, "nessun login in corso")
		return
	}
	// Il cookie temporaneo si consuma qui, indipendentemente dall'esito del
	// resto del callback: non deve mai restare valido per un secondo
	// tentativo con lo stesso `state` (già TakePending lo cancella da
	// Redis, ma il cookie lato browser va invalidato comunque).
	clearCookie(w, loginCookieName, "/auth")

	pending, err := s.pending.TakePending(ctx, cookie.Value)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.logger.Error("callback: lettura stato pendente fallita", "err_type", errorType(err))
		}
		writeErr(w, http.StatusBadRequest, "login scaduto o non valido")
		return
	}

	// Anti-CSRF del flusso OIDC stesso (T.M. OIDC "state" — concetto
	// diverso dal CSRF applicativo di RequireCSRF, che protegge le API
	// dopo il login). Dato che pending è stato recuperato usando il valore
	// del COOKIE come chiave, e quella chiave è lo stesso `state` che
	// avevamo generato, questo confronto scopre anche il caso in cui un
	// attaccante avesse forgiato un link di callback con un `state`/`code`
	// propri: lo stato letto dal cookie della vittima (il suo login
	// legittimo) non corrisponderebbe comunque al parametro nella query
	// dell'URL malevolo.
	queryState := r.URL.Query().Get("state")
	if queryState == "" || queryState != pending.State {
		writeErr(w, http.StatusBadRequest, "state non corrispondente")
		return
	}

	code := r.URL.Query().Get("code")
	if code == "" {
		writeErr(w, http.StatusBadRequest, "codice di autorizzazione assente")
		return
	}

	provider, err := s.getProvider(ctx)
	if err != nil {
		s.logger.Error("callback: discovery OIDC fallita", "err_type", errorType(err))
		writeErr(w, http.StatusInternalServerError, "errore interno")
		return
	}
	oauth2Cfg := s.oauth2Config(provider)

	// --- Da qui in giù: rete verso Keycloak (Exchange) e verifica JWKS
	// reale (Verify) — vedi la nota in cima alla funzione: questo è il
	// pezzo NON testabile automaticamente senza un Keycloak vero.
	token, err := oauth2Cfg.Exchange(ctx, code, oauth2.VerifierOption(pending.Verifier))
	if err != nil {
		s.logger.Warn("callback: scambio del codice fallito", "err_type", errorType(err))
		writeErr(w, http.StatusBadGateway, "scambio del codice con l'identity provider fallito")
		return
	}

	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		s.logger.Error("callback: risposta token senza id_token")
		writeErr(w, http.StatusInternalServerError, "errore interno")
		return
	}

	// Verify valida GIÀ firma, issuer, audience e scadenza. Quello che NON
	// valida (lo dice esplicitamente la doc di IDToken.Nonce in go-oidc:
	// "This package does NOT provide verification on the value of this
	// field") è il nonce: tocca a noi, subito sotto.
	idToken, err := provider.Verifier(&oidc.Config{ClientID: s.cfg.ClientID}).Verify(ctx, rawIDToken)
	if err != nil {
		s.logger.Warn("callback: verifica del token ID fallita", "err_type", errorType(err))
		writeErr(w, http.StatusUnauthorized, "token non valido")
		return
	}
	// --- Fine della parte che richiede un Keycloak vero per essere
	// esercitata end-to-end. Da qui in giù (nonce, claims, provisioning,
	// sessione) è di nuovo logica pura testabile con un fake UserRepo/
	// SessionStore: vedi provisioning_test.go.

	// Replay: un id_token valido emesso per UN'ALTRA sessione di
	// autenticazione (es. rubato da un log, o da un redirect intercettato
	// altrove) non deve poter essere "ripresentato" qui con successo. Il
	// nonce che confrontiamo è quello che NOI avevamo generato e associato
	// a QUESTO specifico tentativo di login: se non combacia, il token non
	// è la risposta al login che abbiamo iniziato noi.
	if idToken.Nonce == "" || idToken.Nonce != pending.Nonce {
		writeErr(w, http.StatusUnauthorized, "nonce non corrispondente")
		return
	}

	var claims struct {
		Email             string   `json:"email"`
		Name              string   `json:"name"`
		PreferredUsername string   `json:"preferred_username"`
		Groups            []string `json:"groups"`
	}
	if err := idToken.Claims(&claims); err != nil {
		s.logger.Error("callback: parsing claims fallito", "err_type", errorType(err))
		writeErr(w, http.StatusInternalServerError, "errore interno")
		return
	}

	displayName := claims.Name
	if displayName == "" {
		displayName = claims.PreferredUsername
	}

	user, err := provisionUser(ctx, s.users, s.cfg.MaxUsers,
		idToken.Issuer, idToken.Subject, claims.Email, displayName,
		isCompanyGroup(claims.Groups), time.Now())
	if err != nil {
		if errors.Is(err, ErrUserLimitReached) {
			writeErr(w, http.StatusForbidden, ErrUserLimitReached.Error())
			return
		}
		s.logger.Error("callback: provisioning utente fallito", "err_type", errorType(err))
		writeErr(w, http.StatusInternalServerError, "errore interno")
		return
	}

	// Vedi il commento su Options.OnCompanyMembershipChange: effetto
	// collaterale del login, non una precondizione per autenticarsi — un
	// suo fallimento viene solo loggato, mai propagato come errore del
	// login stesso.
	if s.onCompanyMembershipChange != nil {
		if err := s.onCompanyMembershipChange(ctx, user.ID, user.IsCompanyMember); err != nil {
			s.logger.Error("callback: sincronizzazione membership vault aziendale fallita", "err_type", errorType(err))
		}
	}

	// Rotazione del sid (anti session-fixation): se il browser porta GIÀ
	// un cookie di sessione (es. un sid rimasto da prima, o scelto da un
	// attaccante che sperava la vittima completasse un login "dentro" la
	// sua sessione), lo cancelliamo lato server e ne creiamo SEMPRE uno
	// NUOVO, mai riusato. Se un server "aggiornasse" la sessione esistente
	// invece di generarne una diversa, un attaccante che conoscesse già
	// quel sid (perché l'ha fissato lui) si ritroverebbe con accesso alla
	// sessione autenticata della vittima subito dopo il login — è
	// esattamente lo scenario che la rotazione del sid previene.
	if oldCookie, err := r.Cookie(SessionCookieName); err == nil && oldCookie.Value != "" {
		_ = s.sessions.Delete(ctx, oldCookie.Value)
	}

	sess := Session{
		UserID:          user.ID,
		Issuer:          user.Issuer,
		Subject:         user.Subject,
		IsCompanyMember: user.IsCompanyMember,
		AccessToken:     token.AccessToken,
		RefreshToken:    token.RefreshToken,
		AccessExpiresAt: token.Expiry,
	}
	sid, err := s.sessions.Create(ctx, sess, s.cfg.SessionTTL)
	if err != nil {
		s.logger.Error("callback: creazione sessione fallita", "err_type", errorType(err))
		writeErr(w, http.StatusInternalServerError, "errore interno")
		return
	}

	setCookie(w, SessionCookieName, sid, s.cfg.SessionTTL, "/")
	http.Redirect(w, r, s.cfg.PublicBaseURL, http.StatusFound)
}

// handleLogout è protetta da RequireSession+RequireCSRF (vedi Routes).
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if cookie, err := r.Cookie(SessionCookieName); err == nil && cookie.Value != "" {
		if err := s.sessions.Delete(ctx, cookie.Value); err != nil {
			// La cancellazione lato server è la parte critica del logout:
			// se fallisce lo logghiamo, ma continuiamo comunque a
			// invalidare il cookie e a rispondere — un utente che ha
			// chiesto il logout deve vedere il browser "dimenticare" la
			// sessione anche se Redis ha un problema momentaneo; la
			// sessione lato server scadrà comunque al suo TTL.
			s.logger.Warn("logout: cancellazione sessione fallita", "err_type", errorType(err))
		}
	}
	clearCookie(w, SessionCookieName, "/")

	writeJSON(w, http.StatusOK, map[string]string{"logout_url": s.buildLogoutURL(ctx)})
}

// buildLogoutURL costruisce l'URL di RP-Initiated Logout di Keycloak
// (https://openid.net/specs/openid-connect-rpinitiated-1_0.html).
//
// Perché serve, e non basta la cancellazione locale sopra: Keycloak gestisce
// il Single Sign-On a livello di BROWSER, con un proprio cookie di sessione
// sull'IdP, del tutto indipendente dal nostro SessionCookieName. Se ci
// limitassimo a cancellare solo la sessione locale, l'utente risulterebbe
// disconnesso da Vaulty ma la sessione SSO su Keycloak resterebbe attiva:
// al primo /auth/login successivo (anche involontario, es. riapertura di un
// bookmark) Keycloak riconoscerebbe l'utente già autenticato e lo
// rimanderebbe indietro con un nuovo codice SENZA alcuna interazione —
// nessuna richiesta di credenziali, nessuna possibilità per l'utente di
// accorgersene. Per l'utente sembrerebbe un logout "finto" che si annulla
// da solo. Serve quindi dire ESPLICITAMENTE a Keycloak di terminare anche
// la sua sessione.
//
// Normalmente l'endpoint di RP-Initiated Logout si chiama con
// id_token_hint (il token ID grezzo ricevuto al login). Session — per
// contratto fissato in CONTRACTS.md, già usato da altri due task in
// parallelo — NON lo conserva: ha solo AccessToken/RefreshToken, non il
// token ID. Estendere quella struct per questo solo scopo avrebbe
// richiesto di rinegoziare una firma condivisa già fissata. La specifica
// OIDC RP-Initiated Logout prevede però un parametro alternativo: in
// assenza di id_token_hint, il client può identificarsi con client_id, che
// l'IdP usa (Keycloak lo fa) per determinare comunque quali
// post_logout_redirect_uri sono validi per questo client. Usiamo quindi
// client_id + post_logout_redirect_uri al posto di id_token_hint.
func (s *Server) buildLogoutURL(ctx context.Context) string {
	provider, err := s.getProvider(ctx)
	if err != nil {
		// Il logout LOCALE (sopra) è già avvenuto: anche se il discovery
		// OIDC fallisse qui (es. Keycloak momentaneamente irraggiungibile),
		// l'utente è già disconnesso da Vaulty. Rispondiamo comunque 200
		// con logout_url vuoto, invece di un 500 che farebbe pensare al
		// frontend che il logout non sia riuscito per niente.
		s.logger.Warn("logout: discovery OIDC fallita, nessun logout RP-Initiated", "err_type", errorType(err))
		return ""
	}

	var discovery struct {
		EndSessionEndpoint string `json:"end_session_endpoint"`
	}
	if err := provider.Claims(&discovery); err != nil || discovery.EndSessionEndpoint == "" {
		s.logger.Warn("logout: end_session_endpoint non disponibile nel discovery document")
		return ""
	}

	u, err := url.Parse(discovery.EndSessionEndpoint)
	if err != nil {
		s.logger.Warn("logout: end_session_endpoint non è un URL valido", "err_type", errorType(err))
		return ""
	}
	q := u.Query()
	q.Set("client_id", s.cfg.ClientID)
	if s.cfg.PublicBaseURL != "" {
		q.Set("post_logout_redirect_uri", s.cfg.PublicBaseURL)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// handleMe è protetta da RequireSession (vedi Routes). Il csrf_token viene
// esposto SOLO qui, una volta: il frontend lo tiene in memoria/
// sessionStorage e lo rimanda sull'header X-Vaulty-CSRF per le richieste
// che modificano stato. Nessun altro endpoint deve ripeterlo nella
// risposta, altrimenti basterebbe intercettare QUALSIASI risposta JSON per
// ottenerlo, vanificando il senso di tenerlo fuori dal cookie.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	sess, ok := SessionFromContext(r.Context())
	if !ok {
		// Non dovrebbe succedere dietro RequireSession (vedi Routes): lo
		// trattiamo comunque come "non autenticato" invece di un
		// panic/zero-value silenzioso, per lo stesso motivo spiegato sul
		// vincolo d'ordine in RequireCompanyMember (middleware.go).
		writeErr(w, http.StatusUnauthorized, "non autenticato")
		return
	}

	// L'email non è nella Session (per contratto): la leggiamo da UserRepo,
	// che Server ha già come dipendenza. Evita di dover estendere Session
	// solo per un campo che serve a UN endpoint di sola lettura.
	user, err := s.users.FindByIdentity(r.Context(), sess.Issuer, sess.Subject)
	if err != nil {
		s.logger.Error("me: utente di sessione non trovato", "err_type", errorType(err))
		writeErr(w, http.StatusInternalServerError, "errore interno")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":           sess.UserID,
		"email":             user.Email,
		"is_company_member": sess.IsCompanyMember,
		"csrf_token":        sess.CSRFToken,
	})
}

// setCookie imposta un cookie HttpOnly+Secure+SameSite=Lax con scadenza
// ttl. Secure=true assume che il servizio sia dietro TLS (Caddy, vedi
// THREAT_MODEL.md): in sviluppo locale senza TLS il browser scarterebbe
// questi cookie, ma è una scelta deliberata — non vogliamo un'opzione che
// disattivi Secure "solo per i test", perché diventerebbe facile lasciarla
// disattivata per sbaglio anche in un ambiente che si crede di produzione.
func setCookie(w http.ResponseWriter, name, value string, ttl time.Duration, path string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     path,
		MaxAge:   int(ttl.Seconds()),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}

// clearCookie invalida un cookie precedentemente impostato con setCookie
// (MaxAge negativo: istruisce il browser a cancellarlo subito).
func clearCookie(w http.ResponseWriter, name, path string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     path,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
}
