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

	dbName := fmt.Sprintf("vaulty_test_%d", time.Now().UnixNano())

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

	// 6. GET /api/vault/personal/key deve ritornare esattamente il blob
	// caricato al passo 3 — questa è la rotta aggiunta per permettere di
	// rileggere la propria chiave dopo un refresh, contro Postgres reale.
	rr = doAs(t, sessions, handler, sess, http.MethodGet, "/api/vault/personal/key", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET personal/key: status = %d, body = %s", rr.Code, rr.Body.String())
	}
	var keyResp struct {
		WrappedKey string `json:"wrapped_key"`
		KeyVersion int    `json:"key_version"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &keyResp); err != nil || keyResp.WrappedKey != "vk1.self-wrap" || keyResp.KeyVersion != 1 {
		t.Fatalf("GET personal/key: risposta inattesa %+v (err=%v)", keyResp, err)
	}

	// 7. Cambio passphrase: PUT .../identity/passphrase sostituisce solo la
	// chiave privata, GET /api/me/identity deve riflettere il nuovo blob
	// con la stessa chiave pubblica.
	rr = doAs(t, sessions, handler, sess, http.MethodPut, "/api/me/identity",
		map[string]any{"public_key": "pub-" + u.ID, "encrypted_private_key": "pk1.vecchia"})
	if rr.Code != http.StatusCreated {
		t.Fatalf("PUT identity: status = %d, body = %s", rr.Code, rr.Body.String())
	}
	rr = doAs(t, sessions, handler, sess, http.MethodPut, "/api/me/identity/passphrase",
		map[string]any{"encrypted_private_key": "pk1.nuova"})
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT identity/passphrase: status = %d, body = %s", rr.Code, rr.Body.String())
	}
	rr = doAs(t, sessions, handler, sess, http.MethodGet, "/api/me/identity", nil)
	var idResp struct {
		PublicKey           string `json:"public_key"`
		EncryptedPrivateKey string `json:"encrypted_private_key"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &idResp); err != nil || idResp.PublicKey != "pub-"+u.ID || idResp.EncryptedPrivateKey != "pk1.nuova" {
		t.Fatalf("GET identity dopo il cambio passphrase: risposta inattesa %+v (err=%v)", idResp, err)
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

	// 2.5. GET company/key per u1 deve ritornare esattamente il blob del
	// bootstrap (rotta aggiunta per permettere di riprendere una rotazione
	// o rileggere la propria chiave dopo un refresh).
	rr = doAs(t, sessions, handler, sess1, http.MethodGet, "/api/vault/company/key", nil)
	var keyResp struct {
		WrappedKey string `json:"wrapped_key"`
		KeyVersion int    `json:"key_version"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &keyResp); err != nil || keyResp.WrappedKey != "vk1.self-wrap-u1" || keyResp.KeyVersion != 1 {
		t.Fatalf("GET company/key per u1: risposta inattesa %+v (err=%v)", keyResp, err)
	}

	// u2 fa l'onboarding della propria identità: senza questo, GET
	// public-key per u2 (sotto) darebbe correttamente 404 — nel flusso
	// reale il client di u1 deve poter leggere la chiave pubblica di u2
	// PRIMA di poter wrappare la chiave di vault per lui.
	rr = doAs(t, sessions, handler, sess2, http.MethodPut, "/api/me/identity",
		map[string]any{"public_key": "pub-" + u2.ID, "encrypted_private_key": "pk1.enc-" + u2.ID})
	if rr.Code != http.StatusCreated {
		t.Fatalf("PUT identity u2: status = %d, body = %s", rr.Code, rr.Body.String())
	}
	rr = doAs(t, sessions, handler, sess1, http.MethodGet, "/api/vault/company/members/"+u2.ID+"/public-key", nil)
	var pubResp struct {
		PublicKey string `json:"public_key"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &pubResp); err != nil || pubResp.PublicKey != "pub-"+u2.ID {
		t.Fatalf("GET public-key u2: risposta inattesa %+v (err=%v)", pubResp, err)
	}

	// 3. u1 (ora abilitato alla versione corrente) carica la chiave per u2,
	// usando la chiave pubblica appena letta (opaca per il server: qui
	// simuliamo solo che il client l'abbia usata, non il wrap crittografico
	// reale, che è compito di web/src/lib/crypto/vault.ts).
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

	// 6. Rinnovo vero e proprio della chiave (il nome del test lo promette
	// da tempo, ma fino a questa correzione non veniva mai esercitato
	// davvero): questo è ESATTAMENTE il punto in cui un bug critico,
	// invisibile ai test unitari contro il fake in memoria (che non
	// riproduceva la distinzione active/rotating di
	// vault_key_versions.status — vedi il commento su memStore in
	// internal/vault/fakes_test.go), è stato trovato testando l'app in un
	// browser vero contro Postgres reale: POST /rotate ripetuto creava
	// all'infinito nuove versioni orfane (CurrentVersion resta sull'attiva
	// vecchia per tutta la rotazione, quindi il vecchio controllo di
	// idempotenza guardava sempre la versione sbagliata), e ogni tentativo
	// reale di migrazione falliva con 409 (stesso motivo).
	var rotateResp struct {
		KeyVersion int    `json:"key_version"`
		Status     string `json:"status"`
	}
	rr = doAs(t, sessions, handler, sess1, http.MethodPost, "/api/vault/company/rotate", nil)
	if err := json.Unmarshal(rr.Body.Bytes(), &rotateResp); err != nil || rotateResp.Status != "started" || rotateResp.KeyVersion != 2 {
		t.Fatalf("POST rotate: risposta inattesa %+v (err=%v, body=%s)", rotateResp, err, rr.Body.String())
	}

	// Ripetuta: deve restare un no-op idempotente su "2", mai una terza versione.
	rr = doAs(t, sessions, handler, sess2, http.MethodPost, "/api/vault/company/rotate", nil)
	if err := json.Unmarshal(rr.Body.Bytes(), &rotateResp); err != nil || rotateResp.Status != "rotating" || rotateResp.KeyVersion != 2 {
		t.Fatalf("POST rotate ripetuta: risposta inattesa %+v (err=%v)", rotateResp, err)
	}

	// u1 genera/autoabilita la nuova chiave per sé, poi abilita u2.
	rr = doAs(t, sessions, handler, sess1, http.MethodPost, "/api/vault/company/members/"+u1.ID+"/key",
		map[string]any{"wrapped_key": "vk1.self-wrap-u1-v2"})
	if rr.Code != http.StatusOK {
		t.Fatalf("u1 autoabilitazione a v2: status = %d, body = %s", rr.Code, rr.Body.String())
	}
	rr = doAs(t, sessions, handler, sess1, http.MethodPost, "/api/vault/company/members/"+u2.ID+"/key",
		map[string]any{"wrapped_key": "vk1.wrap-u2-by-u1-v2"})
	if rr.Code != http.StatusOK {
		t.Fatalf("u1 abilita u2 a v2: status = %d, body = %s", rr.Code, rr.Body.String())
	}

	// pending-items deve riportare l'unico item esistente (scritto da u2 a
	// v1), con key_version=2 (la versione VERSO cui si migra).
	rr = doAs(t, sessions, handler, sess1, http.MethodGet, "/api/vault/company/rotate/pending-items", nil)
	var pendingResp struct {
		KeyVersion int `json:"key_version"`
		Items      []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &pendingResp); err != nil || pendingResp.KeyVersion != 2 || len(pendingResp.Items) != 1 {
		t.Fatalf("GET pending-items: risposta inattesa %+v (err=%v, body=%s)", pendingResp, err, rr.Body.String())
	}
	itemID := pendingResp.Items[0].ID

	rr = doAs(t, sessions, handler, sess2, http.MethodPatch, "/api/vault/company/rotate/items/"+itemID,
		map[string]any{"ciphertext": "vi1.scritto-da-u2-v2", "key_version": 2})
	if rr.Code != http.StatusOK {
		t.Fatalf("PATCH rotate/items: status = %d, body = %s", rr.Code, rr.Body.String())
	}

	// La rotazione deve essersi auto-completata: la versione corrente è
	// ora 2 per entrambi, e non resta nulla da migrare.
	rr = doAs(t, sessions, handler, sess1, http.MethodGet, "/api/vault/company/key", nil)
	if err := json.Unmarshal(rr.Body.Bytes(), &keyResp); err != nil || keyResp.KeyVersion != 2 || keyResp.WrappedKey != "vk1.self-wrap-u1-v2" {
		t.Fatalf("GET company/key (u1) dopo il completamento: risposta inattesa %+v (err=%v)", keyResp, err)
	}
	rr = doAs(t, sessions, handler, sess2, http.MethodGet, "/api/vault/company/key", nil)
	if err := json.Unmarshal(rr.Body.Bytes(), &keyResp); err != nil || keyResp.KeyVersion != 2 || keyResp.WrappedKey != "vk1.wrap-u2-by-u1-v2" {
		t.Fatalf("GET company/key (u2) dopo il completamento: risposta inattesa %+v (err=%v)", keyResp, err)
	}
	rr = doAs(t, sessions, handler, sess1, http.MethodGet, "/api/vault/company/rotate/pending-items", nil)
	if err := json.Unmarshal(rr.Body.Bytes(), &pendingResp); err != nil || len(pendingResp.Items) != 0 {
		t.Fatalf("GET pending-items dopo il completamento dovrebbe essere vuoto: %+v (err=%v)", pendingResp, err)
	}
}
