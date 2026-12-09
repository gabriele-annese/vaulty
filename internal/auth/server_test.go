package auth

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gabriele-annese/vaulty/internal/store"
)

// newTestServer costruisce un *Server con dipendenze completamente finte
// (nessun Redis, nessun Postgres, nessun Keycloak reale): basta per
// esercitare tutto ciò che in questo package NON richiede la rete —
// composizione delle rotte, middleware, /api/me, /auth/logout — vedi il
// commento in cima a TestHandleLoginFailsWhenProviderUnreachable per la
// parte che invece richiede un Keycloak vero.
//
// cfg.IssuerURL punta a una porta locale senza nessun servizio in ascolto:
// qualunque tentativo di discovery OIDC (oidc.NewProvider) fallisce quasi
// subito con un errore di connessione, invece di restare bloccato per un
// timeout di rete lungo — utile per testare deterministicamente il
// comportamento di fail-closed quando Keycloak non è raggiungibile.
func newTestServer(t *testing.T) (*Server, *fakeSessionStore, *fakeUserRepo) {
	t.Helper()
	sessions := newFakeSessionStore()
	users := newFakeUserRepo()
	cfg := Config{
		IssuerURL:     "http://127.0.0.1:1",
		ClientID:      "sigillo-web",
		ClientSecret:  "secret",
		RedirectURL:   "https://sigillo.example/auth/callback",
		PublicBaseURL: testAllowedOrigin,
		MaxUsers:      10,
		SessionTTL:    time.Hour,
	}
	// Logger silenzioso: in questi test ci aspettiamo che alcuni percorsi
	// logghino un errore (es. discovery OIDC irraggiungibile) di proposito
	// — non vogliamo che sporchino l'output dei test, ma non è quello che
	// stiamo verificando.
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := New(sessions, users, cfg, Options{Logger: logger})
	return srv, sessions, users
}

func TestRoutesMeRequiresSession(t *testing.T) {
	srv, _, _ := newTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status: atteso 401, ottenuto %d", rec.Code)
	}
}

func TestRoutesMeReturnsUserInfo(t *testing.T) {
	srv, sessions, users := newTestServer(t)
	ctx := context.Background()

	user, err := users.Create(ctx, NewUser{
		Issuer: "https://idp.example", Subject: "sub-1", Email: "alice@example.com", DisplayName: "Alice",
	})
	if err != nil {
		t.Fatalf("seed utente: errore inatteso: %v", err)
	}

	sid, err := sessions.Create(ctx, Session{
		UserID: user.ID, Issuer: user.Issuer, Subject: user.Subject, IsCompanyMember: true,
	}, time.Hour)
	if err != nil {
		t.Fatalf("Create sessione: errore inatteso: %v", err)
	}
	sess, _ := sessions.Get(ctx, sid)

	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: sid})
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status: atteso 200, ottenuto %d, body=%s", rec.Code, rec.Body.String())
	}

	var got struct {
		UserID          string `json:"user_id"`
		Email           string `json:"email"`
		IsCompanyMember bool   `json:"is_company_member"`
		CSRFToken       string `json:"csrf_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decodifica risposta: errore inatteso: %v", err)
	}
	if got.UserID != user.ID || got.Email != "alice@example.com" || !got.IsCompanyMember {
		t.Fatalf("risposta /api/me inattesa: %+v", got)
	}
	if got.CSRFToken != sess.CSRFToken {
		t.Fatal("csrf_token in risposta diverso da quello della sessione")
	}
}

func TestRoutesLogoutRequiresSessionAndCSRF(t *testing.T) {
	srv, sessions, _ := newTestServer(t)
	ctx := context.Background()

	t.Run("senza cookie", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
		rec := httptest.NewRecorder()
		srv.Routes().ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status: atteso 401, ottenuto %d", rec.Code)
		}
	})

	sid, err := sessions.Create(ctx, Session{UserID: "u1"}, time.Hour)
	if err != nil {
		t.Fatalf("Create sessione: errore inatteso: %v", err)
	}
	sess, _ := sessions.Get(ctx, sid)

	t.Run("con cookie ma senza header CSRF", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
		req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: sid})
		rec := httptest.NewRecorder()
		srv.Routes().ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status: atteso 403, ottenuto %d", rec.Code)
		}
		// Il logout non deve essere avvenuto: la sessione deve essere
		// ancora viva per il test successivo.
		if _, err := sessions.Get(ctx, sid); err != nil {
			t.Fatalf("la sessione è stata cancellata senza un logout CSRF-valido: %v", err)
		}
	})

	t.Run("con cookie e header CSRF corretto", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
		req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: sid})
		req.Header.Set(csrfHeaderName, sess.CSRFToken)
		req.Header.Set("Origin", testAllowedOrigin)
		rec := httptest.NewRecorder()
		srv.Routes().ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status: atteso 200, ottenuto %d, body=%s", rec.Code, rec.Body.String())
		}

		var body struct {
			LogoutURL string `json:"logout_url"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decodifica risposta: errore inatteso: %v", err)
		}
		// Il discovery OIDC verso cfg.IssuerURL (porta locale senza nulla
		// in ascolto) fallisce sempre in questo test: per il design di
		// buildLogoutURL (vedi server.go) questo non deve far fallire la
		// risposta — il logout locale è comunque avvenuto, logout_url è
		// semplicemente vuoto.
		if body.LogoutURL != "" {
			t.Fatalf("atteso logout_url vuoto (discovery OIDC irraggiungibile in questo test), ottenuto %q", body.LogoutURL)
		}

		// La sessione lato server deve essere stata davvero cancellata.
		if _, err := sessions.Get(ctx, sid); err == nil {
			t.Fatal("la sessione risulta ancora presente dopo il logout")
		} else if err.Error() != store.ErrNotFound.Error() {
			t.Fatalf("atteso store.ErrNotFound, ottenuto %v", err)
		}
	})
}

// TestHandleLoginFailsClosedWhenProviderUnreachable verifica il
// comportamento di /auth/login quando Keycloak non è raggiungibile: deve
// rispondere 500 (fail-closed), non un redirect verso un URL costruito a
// metà o un panic. È il massimo che si può verificare automaticamente per
// questa rotta SENZA un Keycloak reale: il resto del flusso (redirect
// riuscito verso una pagina di login reale) richiede l'integrazione
// manuale con `docker compose` che farà l'orchestratore.
func TestHandleLoginFailsClosedWhenProviderUnreachable(t *testing.T) {
	srv, _, _ := newTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/auth/login", nil)
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status: atteso 500, ottenuto %d", rec.Code)
	}
}

// TestHandleCallbackWithoutPendingCookieIsBadRequest verifica la parte di
// /auth/callback che non richiede alcuna rete: senza il cookie temporaneo
// sigillo_login (es. l'utente arriva su questo URL direttamente, o il
// cookie è scaduto/bloccato dal browser), la richiesta va rifiutata PRIMA
// di qualunque tentativo di parlare con Keycloak.
func TestHandleCallbackWithoutPendingCookieIsBadRequest(t *testing.T) {
	srv, _, _ := newTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/auth/callback?state=x&code=y", nil)
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status: atteso 400, ottenuto %d", rec.Code)
	}
}

// TestHandleCallbackStateMismatchIsBadRequest verifica l'anti-CSRF del
// flusso OIDC (il parametro `state`) SENZA bisogno di rete: lo stato
// pendente esiste già (salvato direttamente, come farebbe /auth/login), ma
// il parametro `state` nella query non combacia.
func TestHandleCallbackStateMismatchIsBadRequest(t *testing.T) {
	srv, _, _ := newTestServer(t)
	ctx := context.Background()

	if err := srv.pending.SavePending(ctx, "login-id", pendingLogin{State: "state-corretto", Nonce: "n", Verifier: "v"}, loginPendingTTL); err != nil {
		t.Fatalf("SavePending: errore inatteso: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/auth/callback?state=state-sbagliato&code=abc", nil)
	req.AddCookie(&http.Cookie{Name: loginCookieName, Value: "login-id"})
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status: atteso 400, ottenuto %d, body=%s", rec.Code, rec.Body.String())
	}
}

// TestHandleCallbackIdpErrorIsBadRequest: Keycloak può richiamare
// /auth/callback con ?error=... invece di ?code=... (es. l'utente ha
// annullato il login, o ha negato il consenso): va riconosciuto e rifiutato
// subito, senza nemmeno guardare lo stato pendente.
func TestHandleCallbackIdpErrorIsBadRequest(t *testing.T) {
	srv, _, _ := newTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/auth/callback?error=access_denied", nil)
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status: atteso 400, ottenuto %d", rec.Code)
	}
}
