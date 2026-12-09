package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gabriele-annese/vaulty/internal/store"
)

// fakeSessionStore è un SessionStore in-memory, usato per testare i
// middleware SENZA bisogno di Redis: RequireSession/RequireCompanyMember/
// RequireCSRF dipendono solo dal contratto SessionStore, non dal backend
// concreto — è esattamente il punto di programmare contro un'interfaccia.
type fakeSessionStore struct {
	mu   sync.Mutex
	data map[string]Session
}

func newFakeSessionStore() *fakeSessionStore {
	return &fakeSessionStore{data: make(map[string]Session)}
}

func (f *fakeSessionStore) Create(_ context.Context, s Session, _ time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sid, err := randomToken(tokenBytes)
	if err != nil {
		return "", err
	}
	if s.CSRFToken == "" {
		tok, err := randomToken(tokenBytes)
		if err != nil {
			return "", err
		}
		s.CSRFToken = tok
	}
	f.data[sid] = s
	return sid, nil
}

func (f *fakeSessionStore) Get(_ context.Context, sid string) (Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.data[sid]
	if !ok {
		return Session{}, store.ErrNotFound
	}
	return s, nil
}

func (f *fakeSessionStore) Update(_ context.Context, sid string, s Session) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.data[sid]; !ok {
		return store.ErrNotFound
	}
	f.data[sid] = s
	return nil
}

func (f *fakeSessionStore) Delete(_ context.Context, sid string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.data, sid)
	return nil
}

var _ SessionStore = (*fakeSessionStore)(nil)

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
}

// --- RequireSession ---

func TestRequireSessionNoCookie(t *testing.T) {
	sessions := newFakeSessionStore()
	h := RequireSession(sessions, nil)(okHandler())

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status: atteso 401, ottenuto %d", rec.Code)
	}
}

func TestRequireSessionUnknownCookie(t *testing.T) {
	sessions := newFakeSessionStore()
	h := RequireSession(sessions, nil)(okHandler())

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: "sid-mai-esistito"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status: atteso 401, ottenuto %d", rec.Code)
	}
}

func TestRequireSessionValidCookieInjectsSessionInContext(t *testing.T) {
	sessions := newFakeSessionStore()
	sid, err := sessions.Create(context.Background(), Session{UserID: "u1"}, time.Hour)
	if err != nil {
		t.Fatalf("Create: errore inatteso: %v", err)
	}

	var gotSession Session
	var gotOK bool
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSession, gotOK = SessionFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	h := RequireSession(sessions, nil)(inner)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: sid})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status: atteso 200, ottenuto %d", rec.Code)
	}
	if !gotOK {
		t.Fatal("SessionFromContext: atteso ok=true dentro l'handler protetto")
	}
	if gotSession.UserID != "u1" {
		t.Fatalf("sessione inattesa nel context: %+v", gotSession)
	}
}

// --- SessionFromContext ---

func TestSessionFromContextEmpty(t *testing.T) {
	_, ok := SessionFromContext(context.Background())
	if ok {
		t.Fatal("atteso ok=false su un context senza sessione inserita")
	}
}

// --- RequireCompanyMember ---

func TestRequireCompanyMemberWithoutSessionIsUnauthorized(t *testing.T) {
	// Deliberatamente SENZA RequireSession a monte: simula un bug di
	// composizione della catena (vedi il vincolo d'ordine documentato su
	// RequireCompanyMember). Deve rispondere 401 (non autenticato), MAI 403
	// (che implicherebbe "sappiamo chi sei ma non basta").
	h := RequireCompanyMember()(okHandler())

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status: atteso 401, ottenuto %d", rec.Code)
	}
}

func TestRequireCompanyMemberForbidsNonMember(t *testing.T) {
	inner := okHandler()
	h := RequireCompanyMember()(inner)

	ctx := withSession(context.Background(), Session{UserID: "u1", IsCompanyMember: false})
	req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status: atteso 403, ottenuto %d", rec.Code)
	}
}

func TestRequireCompanyMemberAllowsMember(t *testing.T) {
	h := RequireCompanyMember()(okHandler())

	ctx := withSession(context.Background(), Session{UserID: "u1", IsCompanyMember: true})
	req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status: atteso 200, ottenuto %d", rec.Code)
	}
}

// --- RequireCSRF ---

const testAllowedOrigin = "https://sigillo.example"

func sessionWithCSRF(token string) Session {
	return Session{UserID: "u1", CSRFToken: token}
}

func TestRequireCSRFMissingHeaderIsForbidden(t *testing.T) {
	h := RequireCSRF(testAllowedOrigin)(okHandler())

	ctx := withSession(context.Background(), sessionWithCSRF("il-mio-token"))
	req := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status: atteso 403, ottenuto %d", rec.Code)
	}
}

func TestRequireCSRFWrongTokenIsForbidden(t *testing.T) {
	h := RequireCSRF(testAllowedOrigin)(okHandler())

	ctx := withSession(context.Background(), sessionWithCSRF("il-mio-token"))
	req := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)
	req.Header.Set(csrfHeaderName, "un-token-diverso")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status: atteso 403, ottenuto %d", rec.Code)
	}
}

func TestRequireCSRFWrongOriginIsForbidden(t *testing.T) {
	h := RequireCSRF(testAllowedOrigin)(okHandler())

	ctx := withSession(context.Background(), sessionWithCSRF("il-mio-token"))
	req := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)
	req.Header.Set(csrfHeaderName, "il-mio-token")
	req.Header.Set("Origin", "https://attaccante.example")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status: atteso 403, ottenuto %d", rec.Code)
	}
}

func TestRequireCSRFCorrectTokenAndOriginIsAllowed(t *testing.T) {
	h := RequireCSRF(testAllowedOrigin)(okHandler())

	ctx := withSession(context.Background(), sessionWithCSRF("il-mio-token"))
	req := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)
	req.Header.Set(csrfHeaderName, "il-mio-token")
	req.Header.Set("Origin", testAllowedOrigin)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status: atteso 200, ottenuto %d", rec.Code)
	}
}

// TestRequireCSRFCorrectTokenNoOriginHeaderIsAllowed: l'header Origin può
// mancare del tutto per alcuni client/circostanze legittime (vedi il
// commento su RequireCSRF) — in quel caso il controllo sul token resta
// l'unico obbligatorio, e un token corretto basta.
func TestRequireCSRFCorrectTokenNoOriginHeaderIsAllowed(t *testing.T) {
	h := RequireCSRF(testAllowedOrigin)(okHandler())

	ctx := withSession(context.Background(), sessionWithCSRF("il-mio-token"))
	req := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)
	req.Header.Set(csrfHeaderName, "il-mio-token")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status: atteso 200, ottenuto %d", rec.Code)
	}
}

func TestRequireCSRFWithoutSessionIsUnauthorized(t *testing.T) {
	h := RequireCSRF(testAllowedOrigin)(okHandler())

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set(csrfHeaderName, "qualunque-cosa")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status: atteso 401, ottenuto %d", rec.Code)
	}
}

func TestConstantTimeEqual(t *testing.T) {
	if !constantTimeEqual("abc", "abc") {
		t.Fatal("atteso true per stringhe identiche")
	}
	if constantTimeEqual("abc", "abd") {
		t.Fatal("atteso false per stringhe diverse")
	}
	if constantTimeEqual("abc", "abcd") {
		t.Fatal("atteso false per stringhe di lunghezza diversa")
	}
}
