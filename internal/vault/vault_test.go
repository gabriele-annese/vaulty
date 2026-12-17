package vault

import (
	"bytes"
	"context"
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

// addCompanyMemberWithRole è addCompanyMember seguito da un SetRole
// esplicito: comodo per i test sui ruoli che devono partire da uno stato
// noto (es. "bob è Lettore fin dall'inizio") senza passare dal flusso HTTP
// reale di bootstrap/promozione per arrivarci.
func (ts *testServer) addCompanyMemberWithRole(t *testing.T, userID string, role Role) string {
	t.Helper()
	vaultID := ts.addCompanyMember(t, userID)
	if err := ts.store.SetRole(t.Context(), vaultID, userID, role); err != nil {
		t.Fatalf("SetRole (setup %s=%s): %v", userID, role, err)
	}
	return vaultID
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
		Issuer:          "https://keycloak.example/realms/vaulty",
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

// ---------------------------------------------------------------------
// Rotazione, flusso REALISTICO multi-membro: a differenza di
// TestCompanyRotation_Flow (che migra un item senza che nessuno abbia mai
// stabilito la chiave alla versione rotating — valido perché
// migrateRotationItem non lo richiede, ma non è il percorso che il
// frontend reale segue), qui si segue esattamente la sequenza di
// web/src/routes/vault/aziendale/+page.svelte::avviaORiprendiRinnovo: chi
// avvia il rinnovo genera la nuova chiave e la autoabilita per sé, POI
// abilita gli altri membri, POI migra gli elementi. Regressione diretta
// del bug scoperto testando l'app in un browser vero (mai dai soli test
// unitari contro il fake precedente, che non distingueva affatto active da
// rotating — vedi il commento su memStore in fakes_test.go): chiamate
// ripetute a /rotate durante una rotazione in corso creavano all'infinito
// nuove versioni orfane, e ogni tentativo reale di migrazione falliva con
// 409 perché il controllo confrontava con la versione ATTIVA invece che
// con quella rotating.
// ---------------------------------------------------------------------

func TestCompanyRotation_MultiMemberFlow(t *testing.T) {
	ts := newTestServer()
	admin := newSession("admin", true)
	bob := newSession("bob", true)
	ts.addCompanyMember(t, "admin")
	ts.addCompanyMember(t, "bob")

	// Bootstrap: admin stabilisce la versione 1 per sé stesso, poi abilita bob.
	rr := ts.do(t, admin, "POST", "/api/vault/company/members/admin/key", map[string]any{"wrapped_key": "vk1.admin-v1"})
	if rr.Code != http.StatusOK {
		t.Fatalf("bootstrap admin: status = %d, body = %s", rr.Code, rr.Body)
	}
	rr = ts.do(t, admin, "POST", "/api/vault/company/members/bob/key", map[string]any{"wrapped_key": "vk1.bob-v1"})
	if rr.Code != http.StatusOK {
		t.Fatalf("abilita bob a v1: status = %d, body = %s", rr.Code, rr.Body)
	}

	rr = ts.do(t, admin, "POST", "/api/vault/company/items", map[string]any{
		"ciphertext":  "vi1.company-secret-v1",
		"key_version": 1,
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST item aziendale: status = %d, body = %s", rr.Code, rr.Body)
	}
	var item itemView
	decodeBody(t, rr, &item)

	// admin avvia il rinnovo.
	var rotateResp struct {
		KeyVersion int    `json:"key_version"`
		Status     string `json:"status"`
	}
	rr = ts.do(t, admin, "POST", "/api/vault/company/rotate", nil)
	decodeBody(t, rr, &rotateResp)
	if rotateResp.KeyVersion != 2 || rotateResp.Status != "started" {
		t.Fatalf("POST rotate (admin): risposta inattesa %+v", rotateResp)
	}

	// Chiamarla ripetutamente (anche da bob) NON deve mai produrre una
	// terza versione: deve restare un no-op idempotente su "2".
	for i, caller := range []auth.Session{admin, bob, admin} {
		rr = ts.do(t, caller, "POST", "/api/vault/company/rotate", nil)
		decodeBody(t, rr, &rotateResp)
		if rotateResp.KeyVersion != 2 || rotateResp.Status != "rotating" {
			t.Fatalf("chiamata ripetuta #%d a /rotate non idempotente: %+v", i, rotateResp)
		}
	}

	// admin genera la nuova chiave e la autoabilita per sé (come fa
	// davvero il frontend subito dopo aver ricevuto status:"started").
	rr = ts.do(t, admin, "POST", "/api/vault/company/members/admin/key", map[string]any{"wrapped_key": "vk1.admin-v2"})
	if rr.Code != http.StatusOK {
		t.Fatalf("admin autoabilitazione a v2: status = %d, body = %s", rr.Code, rr.Body)
	}

	// bob (NON ancora abilitato a v2) prova a "autoabilitarsi" inventando
	// una propria chiave: deve fallire con 409, admin ha già stabilito la
	// vera chiave per questa versione — bob deve essere abilitato da chi
	// la possiede già, non generarne una seconda in conflitto.
	rr = ts.do(t, bob, "POST", "/api/vault/company/members/bob/key", map[string]any{"wrapped_key": "vk1.bob-FORGED-v2"})
	if rr.Code != http.StatusConflict {
		t.Fatalf("bob autoabilitazione dopo admin (atteso 409): status = %d, body = %s", rr.Code, rr.Body)
	}

	// admin (che possiede già v2) abilita bob correttamente.
	rr = ts.do(t, admin, "POST", "/api/vault/company/members/bob/key", map[string]any{"wrapped_key": "vk1.bob-v2"})
	if rr.Code != http.StatusOK {
		t.Fatalf("admin abilita bob a v2: status = %d, body = %s", rr.Code, rr.Body)
	}

	// pending-items deve riportare key_version=2 (la versione VERSO cui si
	// migra), con l'item ancora alla versione 1.
	rr = ts.do(t, admin, "GET", "/api/vault/company/rotate/pending-items", nil)
	var pending struct {
		KeyVersion int        `json:"key_version"`
		Items      []itemView `json:"items"`
	}
	decodeBody(t, rr, &pending)
	if pending.KeyVersion != 2 || len(pending.Items) != 1 || pending.Items[0].ID != item.ID {
		t.Fatalf("pending-items inatteso: %+v", pending)
	}

	// bob (ora abilitato a v2) migra l'item.
	rr = ts.do(t, bob, "PATCH", "/api/vault/company/rotate/items/"+item.ID, map[string]any{
		"ciphertext":  "vi1.company-secret-v2",
		"key_version": 2,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("PATCH rotate/items (bob): status = %d, body = %s", rr.Code, rr.Body)
	}

	// La rotazione deve essersi auto-completata: GET company/key (default,
	// senza ?version) deve ora risolversi sulla versione 2 per entrambi.
	rr = ts.do(t, admin, "GET", "/api/vault/company/key", nil)
	var got struct {
		WrappedKey string `json:"wrapped_key"`
		KeyVersion int    `json:"key_version"`
	}
	decodeBody(t, rr, &got)
	if got.KeyVersion != 2 || got.WrappedKey != "vk1.admin-v2" {
		t.Fatalf("GET company/key (default, admin) dopo completamento: %+v", got)
	}
	rr = ts.do(t, bob, "GET", "/api/vault/company/key", nil)
	decodeBody(t, rr, &got)
	if got.KeyVersion != 2 || got.WrappedKey != "vk1.bob-v2" {
		t.Fatalf("GET company/key (default, bob) dopo completamento: %+v", got)
	}

	// pending-items torna vuoto.
	rr = ts.do(t, admin, "GET", "/api/vault/company/rotate/pending-items", nil)
	decodeBody(t, rr, &pending)
	if len(pending.Items) != 0 {
		t.Fatalf("pending-items dopo il completamento dovrebbe essere vuoto: %+v", pending)
	}

	// Un NUOVO rinnovo, dopo il completamento del precedente, deve partire
	// pulito dalla versione 3 (non restare bloccato sulla 2, non saltare
	// alla 4).
	rr = ts.do(t, admin, "POST", "/api/vault/company/rotate", nil)
	decodeBody(t, rr, &rotateResp)
	if rotateResp.KeyVersion != 3 || rotateResp.Status != "started" {
		t.Fatalf("nuovo rinnovo dopo il completamento del precedente: %+v", rotateResp)
	}
}

// racingKeys decora KeyRepo per simulare DETERMINISTICAMENTE (senza
// goroutine, senza contare sulla fortuna dello scheduler) la finestra di
// corsa che startOrContinueRotation ha tra il suo controllo RotatingVersion
// e la sua chiamata a StartRotation: alla PRIMA RotatingVersion() per il
// vault bersaglio, prima di rispondere eseguiamo DAVVERO lo StartRotation
// di un "concorrente" — esattamente ciò che accadrebbe se un'altra
// richiesta completasse l'intero check-then-act nella finestra tra le due
// chiamate del chiamante reale. La chiamata reale, subito dopo, deve quindi
// trovare StartRotation già vinta da qualcun altro (store.ErrExists) — è
// la stessa sequenza di eventi dimostrata con un test di concorrenza reale
// contro Postgres (vedi D22 in .plan/DECISIONS.md), qui resa riproducibile
// a comando invece che dipendente dai tempi del sistema operativo.
type racingKeys struct {
	*memStore
	t           *testing.T
	vaultID     string
	racerUserID string
	triggered   bool
}

func (r *racingKeys) RotatingVersion(ctx context.Context, vaultID string) (int, error) {
	v, err := r.memStore.RotatingVersion(ctx, vaultID)
	if err == nil && v == 0 && !r.triggered && vaultID == r.vaultID {
		r.triggered = true
		if _, racerErr := r.memStore.StartRotation(ctx, vaultID, r.racerUserID); racerErr != nil {
			r.t.Fatalf("racingKeys: StartRotation del concorrente simulato fallita: %v", racerErr)
		}
	}
	return v, err
}

// TestCompanyRotation_ConcurrentStartIsIdempotent è la regressione diretta
// di un bug di concorrenza reale: due membri che cliccano "rinnova" nello
// stesso istante, con nessuna rotazione ancora in corso. Senza una
// protezione a livello di repository (l'indice unico parziale in Postgres,
// replicato nel fake da memStore.StartRotation), questo produceva DUE
// versioni 'rotating' simultanee per lo stesso vault — confermato con un
// test di concorrenza reale contro Postgres prima di questa correzione.
func TestCompanyRotation_ConcurrentStartIsIdempotent(t *testing.T) {
	st := newMemStore()
	raceKeys := &racingKeys{memStore: st, t: t, racerUserID: "bob"}
	s := New(st, st, st, raceKeys, st, st, Options{Logger: testLogger()})
	ts := &testServer{handler: s.Routes(), sess: newFakeSessionStore(), store: st}

	admin := newSession("admin", true)
	ts.addCompanyMember(t, "admin")
	ts.addCompanyMember(t, "bob")

	rr := ts.do(t, admin, "POST", "/api/vault/company/members/admin/key", map[string]any{"wrapped_key": "vk1.admin-v1"})
	if rr.Code != http.StatusOK {
		t.Fatalf("bootstrap admin: status = %d, body = %s", rr.Code, rr.Body)
	}
	rr = ts.do(t, admin, "POST", "/api/vault/company/members/bob/key", map[string]any{"wrapped_key": "vk1.bob-v1"})
	if rr.Code != http.StatusOK {
		t.Fatalf("abilita bob a v1: status = %d, body = %s", rr.Code, rr.Body)
	}

	companyID, err := st.EnsureCompany(t.Context())
	if err != nil {
		t.Fatalf("EnsureCompany: %v", err)
	}
	raceKeys.vaultID = companyID.ID

	// La chiamata di admin triggera, dentro la SUA STESSA RotatingVersion(),
	// uno StartRotation "del concorrente" (bob) — poi prosegue a chiamare
	// StartRotation per sé stessa, che deve trovarla già persa.
	rr = ts.do(t, admin, "POST", "/api/vault/company/rotate", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST rotate con corsa simulata: atteso 200 (mai 500), status = %d, body = %s", rr.Code, rr.Body)
	}
	var resp struct {
		KeyVersion int    `json:"key_version"`
		Status     string `json:"status"`
	}
	decodeBody(t, rr, &resp)
	if resp.Status != "rotating" {
		t.Fatalf("admin ha perso la corsa (lo StartRotation del concorrente è partito per primo dentro RotatingVersion): atteso status=rotating, ottenuto %+v", resp)
	}
	if !raceKeys.triggered {
		t.Fatalf("il concorrente simulato non è mai scattato: il test non ha esercitato la finestra di corsa")
	}

	// Una sola versione rotating deve esistere alla fine: nessuna versione
	// orfana creata dalla corsa, ed è quella del concorrente (bob), non una
	// terza inventata da admin dopo aver fallito.
	rv, err := st.RotatingVersion(t.Context(), companyID.ID)
	if err != nil || rv != resp.KeyVersion {
		t.Fatalf("RotatingVersion dopo la corsa: rv=%d err=%v (atteso %d, la versione del concorrente)", rv, err, resp.KeyVersion)
	}
}

// ---------------------------------------------------------------------
// GET /api/vault/personal/key: 404 prima del bootstrap, poi ritorna
// esattamente il blob caricato con PUT. Correzione di una lacuna trovata
// in fase di progettazione del frontend (Fase 3): senza questa rotta il
// vault personale sarebbe illeggibile dopo la primissima sessione.
// ---------------------------------------------------------------------

func TestPersonalKey_GetBeforeAndAfterBootstrap(t *testing.T) {
	ts := newTestServer()
	alice := newSession("alice", false)

	rr := ts.do(t, alice, "GET", "/api/vault/personal/key", nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("GET personal/key prima del bootstrap: status = %d (atteso 404), body = %s", rr.Code, rr.Body)
	}

	rr = ts.do(t, alice, "PUT", "/api/vault/personal/key", map[string]any{"wrapped_key": "vk1.alice-self-wrap"})
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT personal/key: status = %d, body = %s", rr.Code, rr.Body)
	}

	rr = ts.do(t, alice, "GET", "/api/vault/personal/key", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET personal/key dopo il bootstrap: status = %d, body = %s", rr.Code, rr.Body)
	}
	var got struct {
		WrappedKey string `json:"wrapped_key"`
		KeyVersion int    `json:"key_version"`
	}
	decodeBody(t, rr, &got)
	if got.WrappedKey != "vk1.alice-self-wrap" || got.KeyVersion != 1 {
		t.Fatalf("GET personal/key: risposta inattesa %+v", got)
	}
}

// ---------------------------------------------------------------------
// GET /api/vault/company/key: senza ?version usa la versione corrente;
// con ?version=N (anche una vecchia) permette di riprendere una rotazione
// in corso, come richiesto da VAULT_FORMAT.md; 404 se il chiamante non ha
// (ancora) una chiave a quella versione.
// ---------------------------------------------------------------------

func TestCompanyKey_DefaultAndExplicitVersion(t *testing.T) {
	ts := newTestServer()
	admin := newSession("admin", true)
	ts.addCompanyMember(t, "admin")

	rr := ts.do(t, admin, "POST", "/api/vault/company/members/admin/key", map[string]any{"wrapped_key": "vk1.admin-v1"})
	if rr.Code != http.StatusOK {
		t.Fatalf("bootstrap: status = %d, body = %s", rr.Code, rr.Body)
	}

	// Default: versione corrente (1).
	rr = ts.do(t, admin, "GET", "/api/vault/company/key", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET company/key (default): status = %d, body = %s", rr.Code, rr.Body)
	}
	var got struct {
		WrappedKey string `json:"wrapped_key"`
		KeyVersion int    `json:"key_version"`
	}
	decodeBody(t, rr, &got)
	if got.WrappedKey != "vk1.admin-v1" || got.KeyVersion != 1 {
		t.Fatalf("GET company/key (default): risposta inattesa %+v", got)
	}

	// Avvio una rotazione: ora esiste anche una versione 2, ma admin non ha
	// ancora una chiave lì (la ridistribuzione è un passo separato, non
	// automatico) — deve poter comunque rileggere la versione 1 passando
	// ?version=1 esplicitamente, per poter decifrare gli elementi non
	// ancora migrati.
	rr = ts.do(t, admin, "POST", "/api/vault/company/rotate", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST rotate: status = %d, body = %s", rr.Code, rr.Body)
	}

	rr = ts.do(t, admin, "GET", "/api/vault/company/key?version=1", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET company/key?version=1: status = %d, body = %s", rr.Code, rr.Body)
	}
	decodeBody(t, rr, &got)
	if got.KeyVersion != 1 || got.WrappedKey != "vk1.admin-v1" {
		t.Fatalf("GET company/key?version=1: risposta inattesa %+v", got)
	}

	// La versione ATTIVA resta 1 per tutta la durata della rotazione (vedi
	// il commento su CurrentVersion in internal/store/pg/keys.go): la
	// richiesta senza parametro continua quindi a risolversi sulla stessa
	// chiave di prima, non sulla 2.
	rr = ts.do(t, admin, "GET", "/api/vault/company/key", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET company/key (default, durante rotazione): status = %d, body = %s", rr.Code, rr.Body)
	}
	decodeBody(t, rr, &got)
	if got.KeyVersion != 1 || got.WrappedKey != "vk1.admin-v1" {
		t.Fatalf("GET company/key (default, durante rotazione): risposta inattesa %+v", got)
	}

	// admin non ha ancora una chiave alla versione rotating (2): richiesta
	// esplicita per quella versione deve dare 404 ("rischio accettato"
	// documentato in VAULT_FORMAT.md — nessuno è automaticamente abilitato
	// alla nuova versione quando si avvia una rotazione).
	rr = ts.do(t, admin, "GET", "/api/vault/company/key?version=2", nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("GET company/key?version=2 (admin non abilitato): status = %d (atteso 404), body = %s", rr.Code, rr.Body)
	}

	// Un valore non numerico per ?version è un 400, non un 500/comportamento indefinito.
	rr = ts.do(t, admin, "GET", "/api/vault/company/key?version=abc", nil)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("GET company/key?version=abc: status = %d (atteso 400), body = %s", rr.Code, rr.Body)
	}
}

// ---------------------------------------------------------------------
// GET /api/vault/company/members/{userID}/public-key: necessaria per
// abilitare un collega (wrap client-side della chiave di vault per lui).
// 404 se l'utente non è membro, o se è membro ma non ha ancora fatto
// l'onboarding crittografico.
// ---------------------------------------------------------------------

func TestCompanyMemberPublicKey(t *testing.T) {
	ts := newTestServer()
	admin := newSession("admin", true)
	vaultID := ts.addCompanyMember(t, "admin")
	ts.addCompanyMember(t, "bob") // membro logico, ma senza identità crittografica ancora

	// Questa rotta è admin-only (vedi TestCompanyMemberPublicKey_AdminOnly
	// per il test dedicato a QUELLA regola): qui promuoviamo admin perché
	// il comportamento che questo test esercita (public-key di un membro
	// esistente/assente, con/senza identità) non dipende dai ruoli, serve
	// solo che il chiamante abbia il permesso di chiamare la rotta.
	if err := ts.store.SetRole(t.Context(), vaultID, "admin", RoleAdmin); err != nil {
		t.Fatalf("SetRole (setup admin=admin): %v", err)
	}

	rr := ts.do(t, admin, "PUT", "/api/me/identity", map[string]any{
		"public_key":            "pub-admin",
		"encrypted_private_key": "pk1.enc-admin",
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("PUT identity admin: status = %d, body = %s", rr.Code, rr.Body)
	}

	rr = ts.do(t, admin, "GET", "/api/vault/company/members/admin/public-key", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET public-key admin: status = %d, body = %s", rr.Code, rr.Body)
	}
	var got struct {
		PublicKey string `json:"public_key"`
	}
	decodeBody(t, rr, &got)
	if got.PublicKey != "pub-admin" {
		t.Fatalf("public-key inattesa: %+v", got)
	}

	// bob è membro ma non ha ancora un'identità crittografica.
	rr = ts.do(t, admin, "GET", "/api/vault/company/members/bob/public-key", nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("GET public-key bob (senza identità): status = %d (atteso 404), body = %s", rr.Code, rr.Body)
	}

	// carol non è nemmeno membro logico.
	rr = ts.do(t, admin, "GET", "/api/vault/company/members/carol/public-key", nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("GET public-key carol (non membro): status = %d (atteso 404), body = %s", rr.Code, rr.Body)
	}
}

// GET /api/vault/company/members include l'anagrafica (email/display_name)
// di ciascun membro, quando nota — usata dal frontend per mostrare un nome
// riconoscibile invece del solo user_id. Un membro senza anagrafica
// registrata (carol, qui) riceve semplicemente campi vuoti: il fallback a
// mostrare l'id resta responsabilità del frontend, non di questa rotta.
func TestListCompanyMembers_IncludesDisplayInfo(t *testing.T) {
	ts := newTestServer()
	admin := newSession("admin", true)
	ts.addCompanyMemberWithRole(t, "admin", RoleAdmin)
	ts.addCompanyMember(t, "carol")

	ts.store.setDisplayInfo("admin", UserDisplayInfo{Email: "admin@vaulty.test", DisplayName: "Admin Dev"})

	rr := ts.do(t, admin, "GET", "/api/vault/company/members", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET members: status = %d, body = %s", rr.Code, rr.Body)
	}

	var got struct {
		Members []struct {
			UserID      string `json:"user_id"`
			Email       string `json:"email"`
			DisplayName string `json:"display_name"`
		} `json:"members"`
	}
	decodeBody(t, rr, &got)

	byID := map[string]struct{ Email, DisplayName string }{}
	for _, m := range got.Members {
		byID[m.UserID] = struct{ Email, DisplayName string }{m.Email, m.DisplayName}
	}

	if admin := byID["admin"]; admin.Email != "admin@vaulty.test" || admin.DisplayName != "Admin Dev" {
		t.Fatalf("anagrafica admin inattesa: %+v", admin)
	}
	if carol := byID["carol"]; carol.Email != "" || carol.DisplayName != "" {
		t.Fatalf("anagrafica carol attesa vuota (nessuna registrata), ottenuto: %+v", carol)
	}
}

// ---------------------------------------------------------------------
// PUT /api/me/identity/passphrase: cambia SOLO la chiave privata cifrata,
// mai la pubblica; richiede che un'identità esista già (404 altrimenti);
// non è soggetto al vincolo 409 di PUT /api/me/identity (si può chiamare
// quante volte serve).
// ---------------------------------------------------------------------

func TestIdentityPassphrase_ChangeKeepsPublicKey(t *testing.T) {
	ts := newTestServer()
	alice := newSession("alice", false)

	// Senza identità ancora impostata, il cambio deve fallire con 404 (non
	// c'è nulla da cambiare, va fatto l'onboarding con PUT /api/me/identity).
	rr := ts.do(t, alice, "PUT", "/api/me/identity/passphrase", map[string]any{
		"encrypted_private_key": "pk1.nuovo-prima-dell-onboarding",
	})
	if rr.Code != http.StatusNotFound {
		t.Fatalf("cambio passphrase senza identità: status = %d (atteso 404), body = %s", rr.Code, rr.Body)
	}

	rr = ts.do(t, alice, "PUT", "/api/me/identity", map[string]any{
		"public_key":            "pub-alice",
		"encrypted_private_key": "pk1.vecchia",
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("PUT identity: status = %d, body = %s", rr.Code, rr.Body)
	}

	rr = ts.do(t, alice, "PUT", "/api/me/identity/passphrase", map[string]any{
		"encrypted_private_key": "pk1.nuova",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("cambio passphrase: status = %d, body = %s", rr.Code, rr.Body)
	}

	rr = ts.do(t, alice, "GET", "/api/me/identity", nil)
	var id struct {
		PublicKey           string `json:"public_key"`
		EncryptedPrivateKey string `json:"encrypted_private_key"`
	}
	decodeBody(t, rr, &id)
	if id.PublicKey != "pub-alice" {
		t.Fatalf("la chiave pubblica non deve cambiare: %+v", id)
	}
	if id.EncryptedPrivateKey != "pk1.nuova" {
		t.Fatalf("la chiave privata non è stata aggiornata: %+v", id)
	}

	// Può essere richiamato più volte (nessun vincolo "una sola volta").
	rr = ts.do(t, alice, "PUT", "/api/me/identity/passphrase", map[string]any{
		"encrypted_private_key": "pk1.nuovissima",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("secondo cambio passphrase: status = %d (non deve dare 409), body = %s", rr.Code, rr.Body)
	}
}

// ---------------------------------------------------------------------
// Ruoli nel vault aziendale (D38 in .plan/DECISIONS.md): il primo
// bootstrapper diventa Amministratore automaticamente.
// ---------------------------------------------------------------------

func TestCompanyRole_FirstBootstrapperBecomesAdmin(t *testing.T) {
	ts := newTestServer()
	admin := newSession("admin", true)
	vaultID := ts.addCompanyMember(t, "admin")

	rr := ts.do(t, admin, "POST", "/api/vault/company/members/admin/key", map[string]any{
		"wrapped_key": "vk1.admin-v1",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("bootstrap: status = %d, body = %s", rr.Code, rr.Body)
	}

	role, err := ts.store.GetRole(t.Context(), vaultID, "admin")
	if err != nil {
		t.Fatalf("GetRole: %v", err)
	}
	if role != RoleAdmin {
		t.Fatalf("il primo bootstrapper deve diventare admin, ruolo ottenuto = %q", role)
	}
}

// ---------------------------------------------------------------------
// Solo un Amministratore può concedere la chiave a UN ALTRO membro;
// autoabilitarsi resta sempre permesso, indipendentemente dal ruolo.
// ---------------------------------------------------------------------

func TestCompanyMemberKey_OnlyAdminCanGrantToOthers(t *testing.T) {
	ts := newTestServer()
	admin := newSession("admin", true)
	bob := newSession("bob", true)
	ts.addCompanyMember(t, "admin")
	ts.addCompanyMember(t, "bob") // default: collaborator
	ts.addCompanyMember(t, "carol")

	rr := ts.do(t, admin, "POST", "/api/vault/company/members/admin/key", map[string]any{"wrapped_key": "vk1.admin-v1"})
	if rr.Code != http.StatusOK {
		t.Fatalf("bootstrap admin: status = %d, body = %s", rr.Code, rr.Body)
	}

	// admin (ora Amministratore) può abilitare bob.
	rr = ts.do(t, admin, "POST", "/api/vault/company/members/bob/key", map[string]any{"wrapped_key": "vk1.bob-v1"})
	if rr.Code != http.StatusOK {
		t.Fatalf("admin abilita bob: status = %d, body = %s", rr.Code, rr.Body)
	}

	// bob (Collaboratore, già abilitato) NON può abilitare carol: non è
	// Amministratore.
	rr = ts.do(t, bob, "POST", "/api/vault/company/members/carol/key", map[string]any{"wrapped_key": "vk1.carol-v1"})
	if rr.Code != http.StatusForbidden {
		t.Fatalf("bob (collaboratore) tenta di abilitare carol: status = %d (atteso 403), body = %s", rr.Code, rr.Body)
	}
}

// ---------------------------------------------------------------------
// Solo un Amministratore può cambiare il ruolo di un altro membro.
// ---------------------------------------------------------------------

func TestCompanyRole_OnlyAdminCanChangeRoles(t *testing.T) {
	ts := newTestServer()
	admin := newSession("admin", true)
	bob := newSession("bob", true)
	ts.addCompanyMember(t, "admin")
	ts.addCompanyMember(t, "bob") // default: collaborator

	rr := ts.do(t, admin, "POST", "/api/vault/company/members/admin/key", map[string]any{"wrapped_key": "vk1.admin-v1"})
	if rr.Code != http.StatusOK {
		t.Fatalf("bootstrap admin: status = %d, body = %s", rr.Code, rr.Body)
	}

	// admin (Amministratore) cambia il ruolo di bob.
	rr = ts.do(t, admin, "PUT", "/api/vault/company/members/bob/role", map[string]any{"role": "reader"})
	if rr.Code != http.StatusOK {
		t.Fatalf("admin cambia ruolo di bob: status = %d, body = %s", rr.Code, rr.Body)
	}
	var got struct {
		Role string `json:"role"`
	}
	decodeBody(t, rr, &got)
	if got.Role != "reader" {
		t.Fatalf("ruolo di bob dopo il cambio: %+v (atteso reader)", got)
	}

	// bob (ora Lettore) non può cambiare il ruolo di admin.
	rr = ts.do(t, bob, "PUT", "/api/vault/company/members/admin/role", map[string]any{"role": "reader"})
	if rr.Code != http.StatusForbidden {
		t.Fatalf("bob tenta di cambiare il ruolo di admin: status = %d (atteso 403), body = %s", rr.Code, rr.Body)
	}

	// Un ruolo non riconosciuto è un 400.
	rr = ts.do(t, admin, "PUT", "/api/vault/company/members/bob/role", map[string]any{"role": "superuser"})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("ruolo sconosciuto: status = %d (atteso 400), body = %s", rr.Code, rr.Body)
	}

	// Un target che non è membro logico è un 404.
	rr = ts.do(t, admin, "PUT", "/api/vault/company/members/carol/role", map[string]any{"role": "reader"})
	if rr.Code != http.StatusNotFound {
		t.Fatalf("target non membro: status = %d (atteso 404), body = %s", rr.Code, rr.Body)
	}
}

// ---------------------------------------------------------------------
// Non si può retrocedere l'ultimo Amministratore rimasto (409), ma si può
// retrocedere un Amministratore se ce n'è un altro.
// ---------------------------------------------------------------------

func TestCompanyRole_CannotDemoteLastAdmin(t *testing.T) {
	ts := newTestServer()
	admin := newSession("admin", true)
	vaultID := ts.addCompanyMember(t, "admin")

	rr := ts.do(t, admin, "POST", "/api/vault/company/members/admin/key", map[string]any{"wrapped_key": "vk1.admin-v1"})
	if rr.Code != http.StatusOK {
		t.Fatalf("bootstrap admin: status = %d, body = %s", rr.Code, rr.Body)
	}

	// admin è l'UNICO membro, quindi l'UNICO admin: retrocederlo deve
	// fallire con 409.
	rr = ts.do(t, admin, "PUT", "/api/vault/company/members/admin/role", map[string]any{"role": "reader"})
	if rr.Code != http.StatusConflict {
		t.Fatalf("retrocessione dell'ultimo admin: status = %d (atteso 409), body = %s", rr.Code, rr.Body)
	}

	// Aggiungo un secondo admin: ora retrocedere il primo deve riuscire,
	// perché il secondo resta admin.
	ts.addCompanyMemberWithRole(t, "bob", RoleAdmin)
	rr = ts.do(t, admin, "PUT", "/api/vault/company/members/admin/role", map[string]any{"role": "reader"})
	if rr.Code != http.StatusOK {
		t.Fatalf("retrocessione di admin quando esiste un altro admin: status = %d, body = %s", rr.Code, rr.Body)
	}

	role, err := ts.store.GetRole(t.Context(), vaultID, "admin")
	if err != nil {
		t.Fatalf("GetRole: %v", err)
	}
	if role != RoleReader {
		t.Fatalf("il ruolo di admin dopo la retrocessione riuscita: %q (atteso reader)", role)
	}
}

// ---------------------------------------------------------------------
// Un Lettore non può scrivere elementi (403) ma può leggerli (200).
// ---------------------------------------------------------------------

func TestCompanyRole_ReaderCannotWriteButCanRead(t *testing.T) {
	ts := newTestServer()
	admin := newSession("admin", true)
	bob := newSession("bob", true)
	ts.addCompanyMember(t, "admin")
	vaultID := ts.addCompanyMember(t, "bob")

	rr := ts.do(t, admin, "POST", "/api/vault/company/members/admin/key", map[string]any{"wrapped_key": "vk1.admin-v1"})
	if rr.Code != http.StatusOK {
		t.Fatalf("bootstrap admin: status = %d, body = %s", rr.Code, rr.Body)
	}

	// Solo ORA admin è davvero Amministratore (promosso dal bootstrap
	// sopra): retrocedere bob a Lettore via SetRole diretto sul fake
	// (bypassando l'HTTP, come addCompanyMember) deve avvenire DOPO,
	// altrimenti la guardia "ultimo admin" rifiuterebbe l'operazione (in
	// quel momento admin non sarebbe ancora admin).
	if err := ts.store.SetRole(t.Context(), vaultID, "bob", RoleReader); err != nil {
		t.Fatalf("SetRole (setup bob=reader): %v", err)
	}

	rr = ts.do(t, admin, "POST", "/api/vault/company/items", map[string]any{
		"ciphertext":  "vi1.company-secret",
		"key_version": 1,
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST item (admin): status = %d, body = %s", rr.Code, rr.Body)
	}
	var item itemView
	decodeBody(t, rr, &item)

	// bob (Lettore) non può creare un elemento.
	rr = ts.do(t, bob, "POST", "/api/vault/company/items", map[string]any{
		"ciphertext":  "vi1.bob-tenta-di-scrivere",
		"key_version": 1,
	})
	if rr.Code != http.StatusForbidden {
		t.Fatalf("POST item (bob, reader): status = %d (atteso 403), body = %s", rr.Code, rr.Body)
	}

	// Ma può leggere la lista e il singolo elemento.
	rr = ts.do(t, bob, "GET", "/api/vault/company/items", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET items (bob, reader): status = %d, body = %s", rr.Code, rr.Body)
	}
	rr = ts.do(t, bob, "GET", "/api/vault/company/items/"+item.ID, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET item (bob, reader): status = %d, body = %s", rr.Code, rr.Body)
	}

	// Non può modificarlo né eliminarlo.
	rr = ts.do(t, bob, "PATCH", "/api/vault/company/items/"+item.ID, map[string]any{
		"ciphertext":  "vi1.bob-tenta-di-modificare",
		"key_version": 1,
	})
	if rr.Code != http.StatusForbidden {
		t.Fatalf("PATCH item (bob, reader): status = %d (atteso 403), body = %s", rr.Code, rr.Body)
	}
	rr = ts.do(t, bob, "DELETE", "/api/vault/company/items/"+item.ID, nil)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("DELETE item (bob, reader): status = %d (atteso 403), body = %s", rr.Code, rr.Body)
	}
}

// ---------------------------------------------------------------------
// Un Collaboratore scrive elementi, ma non gestisce membri/ruoli né avvia
// una rotazione.
// ---------------------------------------------------------------------

func TestCompanyRole_CollaboratorWritesButDoesNotManage(t *testing.T) {
	ts := newTestServer()
	admin := newSession("admin", true)
	bob := newSession("bob", true)
	ts.addCompanyMember(t, "admin")
	ts.addCompanyMember(t, "bob") // default: collaborator

	rr := ts.do(t, admin, "POST", "/api/vault/company/members/admin/key", map[string]any{"wrapped_key": "vk1.admin-v1"})
	if rr.Code != http.StatusOK {
		t.Fatalf("bootstrap admin: status = %d, body = %s", rr.Code, rr.Body)
	}

	// bob (Collaboratore) può creare un elemento.
	rr = ts.do(t, bob, "POST", "/api/vault/company/items", map[string]any{
		"ciphertext":  "vi1.bob-item",
		"key_version": 1,
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST item (bob, collaboratore): status = %d, body = %s", rr.Code, rr.Body)
	}

	// Ma non può cambiare ruoli altrui.
	rr = ts.do(t, bob, "PUT", "/api/vault/company/members/admin/role", map[string]any{"role": "reader"})
	if rr.Code != http.StatusForbidden {
		t.Fatalf("PUT role (bob, collaboratore): status = %d (atteso 403), body = %s", rr.Code, rr.Body)
	}

	// Non può abilitare un altro membro con una chiave.
	rr = ts.do(t, bob, "POST", "/api/vault/company/members/admin/key", map[string]any{"wrapped_key": "vk1.bob-forging-admin"})
	if rr.Code != http.StatusForbidden {
		t.Fatalf("POST members/key (bob verso admin, collaboratore): status = %d (atteso 403), body = %s", rr.Code, rr.Body)
	}

	// Non può avviare una NUOVA rotazione (nessuna è ancora in corso: il
	// vault ha già una versione attiva dal bootstrap di admin).
	rr = ts.do(t, bob, "POST", "/api/vault/company/rotate", nil)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("POST rotate (bob, collaboratore): status = %d (atteso 403), body = %s", rr.Code, rr.Body)
	}
}

// ---------------------------------------------------------------------
// Continuare una rotazione già in corso e migrare elementi resta aperto a
// TUTTI i ruoli, incluso Lettore: docs/VAULT_FORMAT.md si basa
// esplicitamente su questo come backstop di resilienza.
// ---------------------------------------------------------------------

func TestCompanyRotation_ContinueAndMigrateOpenToAllRoles(t *testing.T) {
	ts := newTestServer()
	admin := newSession("admin", true)
	bob := newSession("bob", true)
	ts.addCompanyMember(t, "admin")
	vaultID := ts.addCompanyMember(t, "bob")

	rr := ts.do(t, admin, "POST", "/api/vault/company/members/admin/key", map[string]any{"wrapped_key": "vk1.admin-v1"})
	if rr.Code != http.StatusOK {
		t.Fatalf("bootstrap admin: status = %d, body = %s", rr.Code, rr.Body)
	}
	// Solo ORA (dopo il bootstrap) admin è davvero Amministratore: la
	// retrocessione di bob a Lettore deve avvenire dopo, altrimenti la
	// guardia "ultimo admin" la rifiuterebbe.
	if err := ts.store.SetRole(t.Context(), vaultID, "bob", RoleReader); err != nil {
		t.Fatalf("SetRole (setup bob=reader): %v", err)
	}
	rr = ts.do(t, admin, "POST", "/api/vault/company/members/bob/key", map[string]any{"wrapped_key": "vk1.bob-v1"})
	if rr.Code != http.StatusOK {
		t.Fatalf("admin abilita bob a v1: status = %d, body = %s", rr.Code, rr.Body)
	}

	rr = ts.do(t, admin, "POST", "/api/vault/company/items", map[string]any{
		"ciphertext":  "vi1.company-secret-v1",
		"key_version": 1,
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("POST item: status = %d, body = %s", rr.Code, rr.Body)
	}
	var item itemView
	decodeBody(t, rr, &item)

	// Solo admin può avviare la rotazione.
	var rotateResp struct {
		KeyVersion int    `json:"key_version"`
		Status     string `json:"status"`
	}
	rr = ts.do(t, admin, "POST", "/api/vault/company/rotate", nil)
	decodeBody(t, rr, &rotateResp)
	if rr.Code != http.StatusOK || rotateResp.Status != "started" {
		t.Fatalf("admin avvia la rotazione: status = %d, risposta = %+v", rr.Code, rotateResp)
	}

	// bob (Lettore) PUÒ "continuare" la rotazione: la chiamata è un no-op
	// idempotente perché una rotazione è già in corso, nessun gate la
	// blocca su questo ramo.
	rr = ts.do(t, bob, "POST", "/api/vault/company/rotate", nil)
	decodeBody(t, rr, &rotateResp)
	if rr.Code != http.StatusOK || rotateResp.Status != "rotating" {
		t.Fatalf("bob (reader) continua una rotazione in corso: status = %d, risposta = %+v", rr.Code, rotateResp)
	}

	// bob (Lettore) PUÒ autoabilitarsi alla nuova versione: è l'unico
	// caso di scrittura su members/key aperto a tutti, perché il target
	// coincide col chiamante.
	rr = ts.do(t, bob, "POST", "/api/vault/company/members/bob/key", map[string]any{"wrapped_key": "vk1.bob-v2"})
	if rr.Code != http.StatusOK {
		t.Fatalf("bob (reader) si autoabilita a v2: status = %d, body = %s", rr.Code, rr.Body)
	}

	// bob (Lettore) PUÒ migrare l'elemento alla nuova versione.
	rr = ts.do(t, bob, "PATCH", "/api/vault/company/rotate/items/"+item.ID, map[string]any{
		"ciphertext":  "vi1.company-secret-v2",
		"key_version": 2,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("bob (reader) migra l'elemento: status = %d, body = %s", rr.Code, rr.Body)
	}
}

// ---------------------------------------------------------------------
// GET .../members/{userID}/public-key è admin-only: è utile solo come
// precursore di putMemberKey per un altro membro.
// ---------------------------------------------------------------------

func TestCompanyMemberPublicKey_AdminOnly(t *testing.T) {
	ts := newTestServer()
	admin := newSession("admin", true)
	bob := newSession("bob", true)
	vaultID := ts.addCompanyMember(t, "admin")
	ts.addCompanyMember(t, "bob") // default: collaborator

	// Questo test non passa dal flusso di bootstrap (PUT members/{id}/key):
	// promuoviamo admin direttamente sul fake, è il ruolo che qui ci
	// interessa esercitare, non il percorso che ce lo fa ottenere (già
	// coperto da TestCompanyRole_FirstBootstrapperBecomesAdmin).
	if err := ts.store.SetRole(t.Context(), vaultID, "admin", RoleAdmin); err != nil {
		t.Fatalf("SetRole (setup admin=admin): %v", err)
	}

	rr := ts.do(t, admin, "PUT", "/api/me/identity", map[string]any{
		"public_key":            "pub-admin",
		"encrypted_private_key": "pk1.enc-admin",
	})
	if rr.Code != http.StatusCreated {
		t.Fatalf("PUT identity admin: status = %d, body = %s", rr.Code, rr.Body)
	}

	// admin (Amministratore) può leggere la public-key.
	rr = ts.do(t, admin, "GET", "/api/vault/company/members/admin/public-key", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET public-key (admin): status = %d, body = %s", rr.Code, rr.Body)
	}

	// bob (Collaboratore, non admin) non può.
	rr = ts.do(t, bob, "GET", "/api/vault/company/members/admin/public-key", nil)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("GET public-key (bob, collaboratore): status = %d (atteso 403), body = %s", rr.Code, rr.Body)
	}
}
