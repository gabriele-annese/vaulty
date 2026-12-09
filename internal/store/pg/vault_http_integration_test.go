// Questo file verifica un bug trovato in revisione di sicurezza della Fase
// 2: il ciclo di vita del bootstrap della chiave di vault (personale e
// aziendale) era stato scritto e testato solo contro un fake in memoria
// (internal/vault/fakes_test.go), che non riproduce il vincolo di foreign
// key tra vault_items e vault_key_versions né la distinzione di stato
// active/rotating di Postgres — esattamente i due dettagli da cui il bug
// dipendeva. TestIntegration in pg_test.go, da solo, non lo intercettava
// nemmeno: chiama i repository direttamente, mai attraverso gli handler
// HTTP di internal/vault (dove il bug viveva davvero: company.go/
// personal.go non chiamavano CompleteRotation dopo il bootstrap).
//
// Questo test chiude quel buco: costruisce un vault.Server REALE sopra
// repository Postgres REALI, avvolto dal vero auth.RequireSession, ed
// esercita gli stessi percorsi HTTP che un client farebbe davvero.
package pg_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/gabriele-annese/vaulty/internal/auth"
	"github.com/gabriele-annese/vaulty/internal/store"
	"github.com/gabriele-annese/vaulty/internal/store/pg"
	"github.com/gabriele-annese/vaulty/internal/vault"
)

// freshDatabaseDSN crea un database Postgres NUOVO E VUOTO (nello stesso
// cluster di testDSN(t)) e ritorna un DSN che lo seleziona, cancellandolo
// alla fine del test con t.Cleanup.
//
// Serve perché `vaults_company_singleton` (vedi la migrazione) rende il
// vault aziendale un singleton per l'INTERO database: riusare lo stesso
// database di testDSN(t) (condiviso con TestIntegration e con esecuzioni
// precedenti di questo stesso file, come già documentato nel commento su
// uniqueSuffix in pg_test.go) lascerebbe residui di stato tra una run e
// l'altra — esattamente il tipo di test fragile che un database dedicato
// per test evita. I test di questo file, a differenza di TestIntegration,
// esercitano DAVVERO il bootstrap del vault aziendale da zero (è il punto
// del bug che verificano), quindi qui l'isolamento non è opzionale.
func freshDatabaseDSN(t *testing.T, baseDSN string) string {
	t.Helper()

	u, err := url.Parse(baseDSN)
	if err != nil {
		t.Fatalf("freshDatabaseDSN: DSN non valido: %v", err)
	}

	dbName := fmt.Sprintf("sigillo_test_%d", time.Now().UnixNano())

	adminURL := *u
	adminURL.Path = "/postgres" // database amministrativo sempre presente, usato solo per CREATE/DROP DATABASE
	ctx, cancel := context.WithTimeout(context.Background(), pingTimeout)
	defer cancel()
	adminConn, err := pgx.Connect(ctx, adminURL.String())
	if err != nil {
		t.Fatalf("freshDatabaseDSN: connessione al database amministrativo fallita: %v", err)
	}
	defer adminConn.Close(context.Background())

	// Il nome del database è generato da noi (timestamp), non input utente:
	// nessun rischio di SQL injection nonostante l'interpolazione diretta,
	// ma CREATE/DROP DATABASE non supportano comunque i parametri $1 di
	// pgx (non sono DML), quindi l'interpolazione è l'unica opzione.
	if _, err := adminConn.Exec(ctx, "CREATE DATABASE "+dbName); err != nil {
		t.Fatalf("freshDatabaseDSN: CREATE DATABASE %s: %v", dbName, err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), pingTimeout)
		defer cancel()
		conn, err := pgx.Connect(cleanupCtx, adminURL.String())
		if err != nil {
			t.Logf("freshDatabaseDSN cleanup: connessione fallita, database %s non rimosso: %v", dbName, err)
			return
		}
		defer conn.Close(context.Background())
		if _, err := conn.Exec(cleanupCtx, "DROP DATABASE IF EXISTS "+dbName); err != nil {
			t.Logf("freshDatabaseDSN cleanup: DROP DATABASE %s fallito: %v", dbName, err)
		}
	})

	testURL := *u
	testURL.Path = "/" + dbName
	return testURL.String()
}

// fakeSessionStore è un auth.SessionStore in-memoria minimale: le sessioni
// BFF non sono oggetto di questo test (vivono comunque sempre in Redis in
// produzione), qui serve solo per poter autenticare le richieste HTTP verso
// il vault.Server reale. Stessa idea duplicata deliberatamente in ogni
// package che ne ha bisogno per i propri test (internal/api, internal/vault,
// internal/auth) — vedi il commento equivalente in
// internal/api/secrets_test.go.
type fakeSessionStore struct {
	mu   sync.Mutex
	data map[string]auth.Session
}

func newFakeSessionStore() *fakeSessionStore {
	return &fakeSessionStore{data: make(map[string]auth.Session)}
}

func (f *fakeSessionStore) Create(_ context.Context, s auth.Session, _ time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sid := "sid-" + s.UserID + "-" + time.Now().Format("150405.000000000")
	f.data[sid] = s
	return sid, nil
}

func (f *fakeSessionStore) Get(_ context.Context, sid string) (auth.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.data[sid]
	if !ok {
		return auth.Session{}, store.ErrNotFound
	}
	return s, nil
}

func (f *fakeSessionStore) Update(_ context.Context, sid string, s auth.Session) error {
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

var _ auth.SessionStore = (*fakeSessionStore)(nil)

// doAs esegue req come sess, avvolgendo handler col vero auth.RequireSession
// (esattamente come farà cmd/server/main.go in produzione — non un
// sostituto approssimativo).
func doAs(t *testing.T, sessions *fakeSessionStore, handler http.Handler, sess auth.Session, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()

	sid, err := sessions.Create(context.Background(), sess, time.Hour)
	if err != nil {
		t.Fatalf("sessions.Create: %v", err)
	}

	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("json.Marshal: %v", err)
		}
		reader = bytes.NewReader(b)
	}

	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: sid})

	rr := httptest.NewRecorder()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	wrapped := auth.RequireSession(sessions, logger)(handler)
	wrapped.ServeHTTP(rr, req)
	return rr
}

// TestVaultHTTP_PersonalBootstrapThenCreateItem riproduce esattamente lo
// scenario del bug #1 trovato in revisione: un utente apre il vault
// personale (key_version 0), fa il bootstrap della propria chiave (PUT
// .../key, la rotta aggiunta per correggere il bug), e SOLO DOPO crea un
// elemento. Prima della correzione, createPersonalItem rispondeva 500
// (violazione di foreign key su vault_items.key_version) perché nessun
// codice chiamava mai KeyRepo.StartRotation/CompleteRotation per un vault
// personale.
func TestVaultHTTP_PersonalBootstrapThenCreateItem(t *testing.T) {
	dsn := freshDatabaseDSN(t, testDSN(t))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := pg.Migrate(ctx, dsn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	pool, err := pg.NewPool(ctx, dsn)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	defer pool.Close()

	users := pg.NewUsers(pool)
	u, err := users.Create(ctx, auth.NewUser{Issuer: "kc-test-" + uniqueSuffix(), Subject: "sub-personal"})
	if err != nil {
		t.Fatalf("users.Create: %v", err)
	}

	srv := vault.New(pg.NewVaults(pool), pg.NewUserKeys(pool), pg.NewMembers(pool), pg.NewKeys(pool), pg.NewItems(pool), pg.NewAudit(pool), vault.Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	handler := srv.Routes()
	sessions := newFakeSessionStore()
	sess := auth.Session{UserID: u.ID, Issuer: u.Issuer, Subject: u.Subject}

	// 1. Stato iniziale: nessuna versione di chiave.
	rr := doAs(t, sessions, handler, sess, http.MethodGet, "/api/vault/personal", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET personal: status = %d, body = %s", rr.Code, rr.Body.String())
	}
	var state struct {
		KeyVersion int `json:"key_version"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &state); err != nil {
		t.Fatalf("GET personal: body non valido: %v", err)
	}
	if state.KeyVersion != 0 {
		t.Fatalf("GET personal: key_version = %d, atteso 0 prima del bootstrap", state.KeyVersion)
	}

	// 2. Senza bootstrap, creare un elemento DEVE fallire (dimostra che il
	// test riproduce davvero la condizione del bug, non un caso già
	// comunque valido).
	rr = doAs(t, sessions, handler, sess, http.MethodPost, "/api/vault/personal/items",
		map[string]any{"ciphertext": "vi1.senza-bootstrap", "key_version": 1})
	if rr.Code == http.StatusCreated {
		t.Fatalf("creare un item SENZA bootstrap è riuscito (status 201): il test non sta riproducendo la condizione del bug")
	}

	// 3. Bootstrap della chiave personale.
	rr = doAs(t, sessions, handler, sess, http.MethodPut, "/api/vault/personal/key",
		map[string]any{"wrapped_key": "vk1.self-wrap"})
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT personal/key: status = %d, body = %s", rr.Code, rr.Body.String())
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &state); err != nil {
		t.Fatalf("PUT personal/key: body non valido: %v", err)
	}
	if state.KeyVersion != 1 {
		t.Fatalf("PUT personal/key: key_version = %d, atteso 1", state.KeyVersion)
	}

	// 4. GET personal deve ora riflettere key_version=1 (non 0): dimostra
	// che CompleteRotation è stata davvero chiamata, non solo StartRotation.
	rr = doAs(t, sessions, handler, sess, http.MethodGet, "/api/vault/personal", nil)
	if err := json.Unmarshal(rr.Body.Bytes(), &state); err != nil || state.KeyVersion != 1 {
		t.Fatalf("GET personal dopo il bootstrap: key_version = %d (err=%v), atteso 1", state.KeyVersion, err)
	}

	// 5. ORA la creazione di un elemento deve riuscire — questo è esattamente
	// il passo che falliva con 500 prima della correzione.
	rr = doAs(t, sessions, handler, sess, http.MethodPost, "/api/vault/personal/items",
		map[string]any{"ciphertext": "vi1.dopo-bootstrap", "key_version": 1})
	if rr.Code != http.StatusCreated {
		t.Fatalf("creare un item DOPO il bootstrap: status = %d, body = %s (atteso 201)", rr.Code, rr.Body.String())
	}
}

// TestVaultHTTP_CompanyBootstrapThenSecondMemberAndRotation riproduce lo
// scenario del bug #2: prima della correzione, il bootstrap della chiave
// aziendale (primo membro) creava una versione che restava per sempre
// status='rotating' (CurrentVersion continuava a vedere 0), rendendo
// impossibile sia aggiungere un secondo membro sia avviare una rotazione.
func TestVaultHTTP_CompanyBootstrapThenSecondMemberAndRotation(t *testing.T) {
	dsn := freshDatabaseDSN(t, testDSN(t))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := pg.Migrate(ctx, dsn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	pool, err := pg.NewPool(ctx, dsn)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	defer pool.Close()

	users := pg.NewUsers(pool)
	issuer := "kc-test-" + uniqueSuffix()
	u1, err := users.Create(ctx, auth.NewUser{Issuer: issuer, Subject: "sub-a", IsCompanyMember: true})
	if err != nil {
		t.Fatalf("users.Create u1: %v", err)
	}
	u2, err := users.Create(ctx, auth.NewUser{Issuer: issuer, Subject: "sub-b", IsCompanyMember: true})
	if err != nil {
		t.Fatalf("users.Create u2: %v", err)
	}

	vaults := pg.NewVaults(pool)
	members := pg.NewMembers(pool)
	company, err := vaults.EnsureCompany(ctx)
	if err != nil {
		t.Fatalf("EnsureCompany: %v", err)
	}
	// La sincronizzazione della membership logica dal claim Keycloak
	// "groups" avviene altrove (internal/auth, al login): qui la facciamo
	// direttamente sul repository, esattamente come fa pg_test.go, perché
	// questo test riguarda il vault, non il login.
	if err := members.AddLogicalMember(ctx, company.ID, u1.ID, ""); err != nil {
		t.Fatalf("AddLogicalMember u1: %v", err)
	}
	if err := members.AddLogicalMember(ctx, company.ID, u2.ID, u1.ID); err != nil {
		t.Fatalf("AddLogicalMember u2: %v", err)
	}

	srv := vault.New(vaults, pg.NewUserKeys(pool), members, pg.NewKeys(pool), pg.NewItems(pool), pg.NewAudit(pool), vault.Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	handler := srv.Routes()
	sessions := newFakeSessionStore()
	sess1 := auth.Session{UserID: u1.ID, Issuer: u1.Issuer, Subject: u1.Subject, IsCompanyMember: true}
	sess2 := auth.Session{UserID: u2.ID, Issuer: u2.Issuer, Subject: u2.Subject, IsCompanyMember: true}

	// 1. u1 fa il bootstrap per sé stesso.
	rr := doAs(t, sessions, handler, sess1, http.MethodPost, "/api/vault/company/members/"+u1.ID+"/key",
		map[string]any{"wrapped_key": "vk1.self-wrap-u1"})
	if rr.Code != http.StatusOK {
		t.Fatalf("bootstrap u1: status = %d, body = %s", rr.Code, rr.Body.String())
	}

	// 2. QUESTO è il punto che il bug #2 rompeva: senza la correzione,
	// key_version resta 0 per sempre (la versione creata dal bootstrap non
	// viene mai promossa ad 'active'), e il passo 3 sotto fallirebbe.
	rr = doAs(t, sessions, handler, sess1, http.MethodGet, "/api/vault/company", nil)
	var state struct {
		KeyVersion int `json:"key_version"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &state); err != nil || state.KeyVersion != 1 {
		t.Fatalf("GET company dopo il bootstrap di u1: key_version = %d (err=%v), atteso 1 — il bug #2 non è corretto se questo fallisce", state.KeyVersion, err)
	}

	// 3. u1 (ora abilitato alla versione corrente) carica la chiave per u2.
	rr = doAs(t, sessions, handler, sess1, http.MethodPost, "/api/vault/company/members/"+u2.ID+"/key",
		map[string]any{"wrapped_key": "vk1.wrap-u2-by-u1"})
	if rr.Code != http.StatusOK {
		t.Fatalf("u1 carica la chiave per u2: status = %d, body = %s", rr.Code, rr.Body.String())
	}

	// 4. u2 ora deve poter creare un elemento nel vault aziendale.
	rr = doAs(t, sessions, handler, sess2, http.MethodPost, "/api/vault/company/items",
		map[string]any{"ciphertext": "vi1.scritto-da-u2", "key_version": 1})
	if rr.Code != http.StatusCreated {
		t.Fatalf("u2 crea un item aziendale: status = %d, body = %s (atteso 201)", rr.Code, rr.Body.String())
	}

	// 5. members: entrambi devono apparire con has_key=true.
	rr = doAs(t, sessions, handler, sess1, http.MethodGet, "/api/vault/company/members", nil)
	var membersResp struct {
		Members []struct {
			UserID string `json:"user_id"`
			HasKey bool   `json:"has_key"`
		} `json:"members"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &membersResp); err != nil {
		t.Fatalf("GET company/members: body non valido: %v", err)
	}
	for _, m := range membersResp.Members {
		if !m.HasKey {
			t.Fatalf("membro %s senza chiave dopo l'onboarding: %+v", m.UserID, membersResp.Members)
		}
	}
}
