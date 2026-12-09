package vault

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gabriele-annese/vaulty/internal/auth"
)

// testLogger scrive su io.Discard: i test non devono sporcare l'output di
// `go test` con i log applicativi (che qui sono attesi, es. 404/409 sono
// esiti normali di alcuni test, non errori da investigare).
func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// testServer raccoglie un Server pienamente cablato sui fake e lo store di
// sessioni condiviso, così ogni test può costruire richieste autenticate
// senza ripetere il boilerplate di New().
type testServer struct {
	handler http.Handler
	sess    *fakeSessionStore
	store   *memStore
}

func newTestServer() *testServer {
	st := newMemStore()
	s := New(st, st, st, st, st, st, Options{Logger: testLogger()})
	return &testServer{
		handler: s.Routes(),
		sess:    newFakeSessionStore(),
		store:   st,
	}
}

// addCompanyMember registra userID come membro LOGICO del vault aziendale,
// creandolo al volo se serve. Nel sistema reale questo avviene altrove
// (sincronizzazione col gruppo Keycloak /azienda, fuori dallo scope di
// questo package — vedi il commento su MembershipRepo in vault.go): qui lo
// facciamo direttamente sul fake, bypassando l'HTTP, perché in questo
// package non esiste (giustamente) una rotta per farlo.
func (ts *testServer) addCompanyMember(t *testing.T, userID string) string {
	t.Helper()
	v, err := ts.store.EnsureCompany(t.Context())
	if err != nil {
		t.Fatalf("EnsureCompany: %v", err)
	}
	if err := ts.store.AddLogicalMember(t.Context(), v.ID, userID, "test-setup"); err != nil {
		t.Fatalf("AddLogicalMember: %v", err)
	}
	return v.ID
}

// do esegue una richiesta autenticata come sess: avvolge l'handler con il
// VERO middleware auth.RequireSession (vedi il commento su fakeSessionStore
// in fakes_test.go), esattamente come farà cmd/server/main.go in produzione.
func (ts *testServer) do(t *testing.T, sess auth.Session, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()

	sid, err := ts.sess.Create(t.Context(), sess, 0)
	if err != nil {
		t.Fatalf("sess.Create: %v", err)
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
	wrapped := auth.RequireSession(ts.sess, testLogger())(ts.handler)
	wrapped.ServeHTTP(rr, req)
	return rr
}

func decodeBody(t *testing.T, rr *httptest.ResponseRecorder, dst any) {
	t.Helper()
	if err := json.Unmarshal(rr.Body.Bytes(), dst); err != nil {
		t.Fatalf("json.Unmarshal body %q: %v", rr.Body.String(), err)
	}
}

func newSession(userID string, isCompanyMember bool) auth.Session {
	return auth.Session{
		UserID:          userID,
		Issuer:          "https://keycloak.example/realms/sigillo",
		Subject:         "sub-" + userID,
		IsCompanyMember: isCompanyMember,
		CSRFToken:       "csrf-" + userID,
	}
}

// ---------------------------------------------------------------------
// Flusso base: vault personale creato al volo, item creato/letto/
// aggiornato/eliminato.
// ---------------------------------------------------------------------

func TestPersonalVault_BasicFlow(t *testing.T) {
	ts := newTestServer()
	alice := newSession("alice", false)

	// 1. GET /api/vault/personal crea il vault al volo.
	rr := ts.do(t, alice, "GET", "/api/vault/personal", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET personal: status = %d, body = %s", rr.Code, rr.Body)
	}
	var status struct {
		ID         string `json:"id"`
		Kind       string `json:"kind"`
		KeyVersion int    `json:"key_version"`
	}
	decodeBody(t, rr, &status)
	if status.Kind != "personal" || status.ID == "" {
		t.Fatalf("stato vault personale inatteso: %+v", status)
	}
	if status.KeyVersion != 0 {
		t.Fatalf("key_version attesa 0 per un vault appena creato, trovata %d", status.KeyVersion)
	}

	// 2. Creo un item.
	rr = ts.do(t, alice, "POST", "/api/vault/personal/items", map[string]any{
		"ciphertext":  "vi1.fake-ciphertext",
		"key_version": 1,
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST item: status = %d, body = %s", rr.Code, rr.Body)
	}
	var created itemView
	decodeBody(t, rr, &created)
	if created.ID == "" || created.Ciphertext != "vi1.fake-ciphertext" {
		t.Fatalf("item creato inatteso: %+v", created)
	}

	// 3. Lo leggo.
	rr = ts.do(t, alice, "GET", "/api/vault/personal/items/"+created.ID, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET item: status = %d, body = %s", rr.Code, rr.Body)
	}

	// 4. Lo aggiorno.
	rr = ts.do(t, alice, "PATCH", "/api/vault/personal/items/"+created.ID, map[string]any{
		"ciphertext":  "vi1.updated-ciphertext",
		"key_version": 1,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("PATCH item: status = %d, body = %s", rr.Code, rr.Body)
	}
	rr = ts.do(t, alice, "GET", "/api/vault/personal/items/"+created.ID, nil)
	var updated itemView
	decodeBody(t, rr, &updated)
	if updated.Ciphertext != "vi1.updated-ciphertext" {
		t.Fatalf("ciphertext non aggiornato: %+v", updated)
	}

	// 5. Lo elimino.
	rr = ts.do(t, alice, "DELETE", "/api/vault/personal/items/"+created.ID, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("DELETE item: status = %d, body = %s", rr.Code, rr.Body)
	}
	rr = ts.do(t, alice, "GET", "/api/vault/personal/items/"+created.ID, nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("GET item dopo delete: status = %d, attesa 404", rr.Code)
	}
}

// ---------------------------------------------------------------------
// Un utente non può leggere/modificare un item del vault personale di un
// altro utente: la risposta deve essere 404 (uniforme), mai 403 — altrimenti
// un 403 rivelerebbe che l'item ESISTE ma non è suo, un oracolo che il
// threat model vieta esplicitamente (stessa logica di reveal() in Fase 1).
// ---------------------------------------------------------------------

func TestPersonalVault_CrossUserAccessDenied(t *testing.T) {
	ts := newTestServer()
	alice := newSession("alice", false)
	bob := newSession("bob", false)

	rr := ts.do(t, alice, "POST", "/api/vault/personal/items", map[string]any{
		"ciphertext":  "vi1.alice-secret",
		"key_version": 1,
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("setup: POST item di alice: status = %d, body = %s", rr.Code, rr.Body)
	}
	var aliceItem itemView
	decodeBody(t, rr, &aliceItem)

	// Bob tenta di leggere l'item di alice indovinandone l'id.
	rr = ts.do(t, bob, "GET", "/api/vault/personal/items/"+aliceItem.ID, nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("GET item di alice come bob: status = %d (atteso 404), body = %s", rr.Code, rr.Body)
	}

	// Bob tenta di modificarlo.
	rr = ts.do(t, bob, "PATCH", "/api/vault/personal/items/"+aliceItem.ID, map[string]any{
		"ciphertext":  "vi1.bob-overwrite-attempt",
		"key_version": 1,
	})
	if rr.Code != http.StatusNotFound {
		t.Fatalf("PATCH item di alice come bob: status = %d (atteso 404), body = %s", rr.Code, rr.Body)
	}

	// Bob tenta di eliminarlo.
	rr = ts.do(t, bob, "DELETE", "/api/vault/personal/items/"+aliceItem.ID, nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("DELETE item di alice come bob: status = %d (atteso 404), body = %s", rr.Code, rr.Body)
	}

	// L'item di alice deve essere intatto: bob non è riuscito a toccarlo.
	rr = ts.do(t, alice, "GET", "/api/vault/personal/items/"+aliceItem.ID, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET item di alice come alice dopo i tentativi di bob: status = %d", rr.Code)
	}
	var stillThere itemView
	decodeBody(t, rr, &stillThere)
	if stillThere.Ciphertext != "vi1.alice-secret" {
		t.Fatalf("l'item di alice è stato alterato: %+v", stillThere)
	}
}

// ---------------------------------------------------------------------
// PUT /api/me/identity è idempotente una sola volta: la seconda chiamata
// sullo stesso utente fallisce con 409.
// ---------------------------------------------------------------------

func TestIdentity_SecondPutConflicts(t *testing.T) {
	ts := newTestServer()
	alice := newSession("alice", false)

	rr := ts.do(t, alice, "PUT", "/api/me/identity", map[string]any{
		"public_key":            "pub-key-1",
		"encrypted_private_key": "pk1.encrypted-1",
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("prima PUT identity: status = %d, body = %s", rr.Code, rr.Body)
	}

	rr = ts.do(t, alice, "PUT", "/api/me/identity", map[string]any{
		"public_key":            "pub-key-2-attacker",
		"encrypted_private_key": "pk1.encrypted-2-attacker",
	})
	if rr.Code != http.StatusConflict {
		t.Fatalf("seconda PUT identity: status = %d (atteso 409), body = %s", rr.Code, rr.Body)
	}

	// L'identità originale deve restare quella della prima chiamata.
	rr = ts.do(t, alice, "GET", "/api/me/identity", nil)
	var id struct {
		PublicKey string `json:"public_key"`
	}
	decodeBody(t, rr, &id)
	if id.PublicKey != "pub-key-1" {
		t.Fatalf("l'identità è stata sovrascritta: %+v", id)
	}
}

// ---------------------------------------------------------------------
// POST /api/vault/company/members/{userID}/key fallisce se il chiamante
// non è ancora abilitato crittograficamente alla versione corrente.
// ---------------------------------------------------------------------

func TestCompanyMemberKey_RequiresCallerAlreadyEnabled(t *testing.T) {
	ts := newTestServer()
	admin := newSession("admin", true)
	bob := newSession("bob", true)
	ts.addCompanyMember(t, "admin")

	// admin fa il bootstrap: nessuna versione esiste ancora, quindi può
	// caricare una chiave SOLO per se stesso (vedi il commento in
	// company.go). Questo porta la versione corrente a 1.
	rr := ts.do(t, admin, "POST", "/api/vault/company/members/admin/key", map[string]any{
		"wrapped_key": "vk1.admin-self-wrap",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("bootstrap chiave admin: status = %d, body = %s", rr.Code, rr.Body)
	}

	// bob (che NON ha ancora alcuna chiave) tenta di caricare una chiave
	// per carol: deve fallire, perché bob stesso non è ancora abilitato
	// crittograficamente alla versione corrente (1).
	rr = ts.do(t, bob, "POST", "/api/vault/company/members/carol/key", map[string]any{
		"wrapped_key": "vk1.bob-forging-carol-key",
	})
	if rr.Code != http.StatusForbidden {
		t.Fatalf("bob (non abilitato) tenta di caricare la chiave di carol: status = %d (atteso 403), body = %s", rr.Code, rr.Body)
	}
}

// ---------------------------------------------------------------------
// Rotazione: avvio, pending-items non vuoto finché non migrati tutti gli
// elementi, poi vuoto; CompleteRotation scatta all'ultima migrazione.
// ---------------------------------------------------------------------

func TestCompanyRotation_Flow(t *testing.T) {
	ts := newTestServer()
	admin := newSession("admin", true)
	ts.addCompanyMember(t, "admin")

	// Bootstrap: admin stabilisce la versione 1 per sé stesso.
	rr := ts.do(t, admin, "POST", "/api/vault/company/members/admin/key", map[string]any{
		"wrapped_key": "vk1.admin-self-wrap-v1",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("bootstrap chiave admin: status = %d, body = %s", rr.Code, rr.Body)
	}

	// Creo un item cifrato alla versione 1.
	rr = ts.do(t, admin, "POST", "/api/vault/company/items", map[string]any{
		"ciphertext":  "vi1.company-secret-v1",
		"key_version": 1,
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST item aziendale: status = %d, body = %s", rr.Code, rr.Body)
	}
	var item itemView
	decodeBody(t, rr, &item)

	// Avvio la rotazione: admin è l'unico membro logico e ha già la
	// chiave alla versione corrente (1), quindi non c'è nulla "in
	// corso" e la chiamata deve avviare una NUOVA rotazione (versione 2).
	rr = ts.do(t, admin, "POST", "/api/vault/company/rotate", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST rotate: status = %d, body = %s", rr.Code, rr.Body)
	}
	var rotateResp struct {
		KeyVersion int    `json:"key_version"`
		Status     string `json:"status"`
	}
	decodeBody(t, rr, &rotateResp)
	if rotateResp.KeyVersion != 2 || rotateResp.Status != "started" {
		t.Fatalf("risposta rotate inattesa: %+v", rotateResp)
	}

	// pending-items deve mostrare l'item ancora alla versione 1.
	rr = ts.do(t, admin, "GET", "/api/vault/company/rotate/pending-items", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET pending-items: status = %d, body = %s", rr.Code, rr.Body)
	}
	var pending struct {
		KeyVersion int        `json:"key_version"`
		Items      []itemView `json:"items"`
	}
	decodeBody(t, rr, &pending)
	if len(pending.Items) != 1 || pending.Items[0].ID != item.ID {
		t.Fatalf("pending-items inatteso (attesi 1 item id=%s): %+v", item.ID, pending)
	}

	// Richiamare POST /rotate ora deve essere un no-op idempotente
	// ("rotating"), non avviare una TERZA versione.
	rr = ts.do(t, admin, "POST", "/api/vault/company/rotate", nil)
	decodeBody(t, rr, &rotateResp)
	if rotateResp.KeyVersion != 2 || rotateResp.Status != "rotating" {
		t.Fatalf("seconda chiamata a rotate non idempotente: %+v", rotateResp)
	}

	// Migro l'item alla versione 2.
	rr = ts.do(t, admin, "PATCH", "/api/vault/company/rotate/items/"+item.ID, map[string]any{
		"ciphertext":  "vi1.company-secret-v2",
		"key_version": 2,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("PATCH rotate/items: status = %d, body = %s", rr.Code, rr.Body)
	}

	// Ora pending-items deve essere vuoto: non resta nulla alla versione 1.
	rr = ts.do(t, admin, "GET", "/api/vault/company/rotate/pending-items", nil)
	decodeBody(t, rr, &pending)
	if len(pending.Items) != 0 {
		t.Fatalf("pending-items dopo la migrazione dovrebbe essere vuoto: %+v", pending)
	}

	// L'item deve riflettere il nuovo ciphertext/versione.
	rr = ts.do(t, admin, "GET", "/api/vault/company/items/"+item.ID, nil)
	var migrated itemView
	decodeBody(t, rr, &migrated)
	if migrated.KeyVersion != 2 || migrated.Ciphertext != "vi1.company-secret-v2" {
		t.Fatalf("item non migrato correttamente: %+v", migrated)
	}
}
