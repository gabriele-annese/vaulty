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
	ts.addCompanyMember(t, "admin")
	ts.addCompanyMember(t, "bob") // membro logico, ma senza identità crittografica ancora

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
