package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gabriele-annese/vaulty/internal/auth"
	"github.com/gabriele-annese/vaulty/internal/store"
)

// testPublicBaseURL è l'origine usata nei test per Options.PublicBaseURL
// (passata ad auth.RequireCSRF): stesso valore di comodo usato nei test di
// internal/auth (vedi testAllowedOrigin in middleware_test.go), non ha
// bisogno di combaciare con niente di reale perché nei test non impostiamo
// mai l'header Origin salvo quando è esplicitamente quello che vogliamo
// verificare.
const testPublicBaseURL = "https://vaulty.example"

// fakeSessionStore è un auth.SessionStore in-memory minimale, usato SOLO per
// poter costruire un Server valido nei test di questo package senza
// dipendere da Redis. Non è lo stesso tipo del fakeSessionStore privato di
// internal/auth (non esportato, non possiamo riusarlo da qui): è la stessa
// idea, duplicata deliberatamente — programmare contro l'interfaccia
// auth.SessionStore è esattamente il punto per cui i due package possono
// avere ciascuno il proprio fake senza dipendere l'uno dall'implementazione
// di test dell'altro.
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
	// newID() (definita in secrets.go) genera già un token da 128 bit di
	// crypto/rand codificato in base64url: va benissimo anche come sid di
	// test, non c'è bisogno di un generatore diverso solo per questo fake.
	sid, err := newID()
	if err != nil {
		return "", err
	}
	if s.CSRFToken == "" {
		tok, err := newID()
		if err != nil {
			return "", err
		}
		s.CSRFToken = tok
	}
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

// newTestServer crea una Server "fresca" con uno store in memoria tutto suo
// e un SessionStore finto tutto suo: ogni test deve avere il proprio store,
// altrimenti un id generato in un test potrebbe (in teoria) collidere o,
// peggio, un test potrebbe osservare lo stato lasciato da un altro — cosa che
// in produzione non succede mai (ogni richiesta ha il suo id) ma che qui va
// evitata per non rendere i test fragili.
//
// Da D10 in avanti un Server non si costruisce più senza un SessionStore
// (New va in panic se Options.Sessions è nil, vedi secrets.go): anche i test
// che non toccano affatto l'autenticazione (es. reveal, healthz) devono
// quindi passare per questa funzione invece che costruire Options{} a mano.
func newTestServer() *Server {
	return New(store.NewMemory(), DefaultConfig(), DefaultOptions(newFakeSessionStore(), testPublicBaseURL))
}

// newAuthedSession crea, su srv.opts.Sessions, una sessione valida pronta per
// autenticare una create: ritorna il cookie sid da mandare e il token CSRF
// da mettere nell'header X-Vaulty-CSRF. Centralizzare questo in un helper
// evita che ogni test "happy path" di create debba ripetere la meccanica di
// auth.SessionStore.Create solo per arrivare al punto che vuole davvero
// verificare.
func newAuthedSession(t *testing.T, srv *Server) (sid, csrfToken string) {
	t.Helper()
	sid, err := srv.opts.Sessions.Create(context.Background(), auth.Session{UserID: "u1"}, time.Hour)
	if err != nil {
		t.Fatalf("newAuthedSession: Create: errore inatteso: %v", err)
	}
	sess, err := srv.opts.Sessions.Get(context.Background(), sid)
	if err != nil {
		t.Fatalf("newAuthedSession: Get: errore inatteso: %v", err)
	}
	return sid, sess.CSRFToken
}

// doCreate è un piccolo helper per non ripetere in ogni test la costruzione
// della richiesta HTTP di creazione: i test devono leggersi come "cosa sto
// verificando", non annegare nel boilerplate di http.NewRequest.
//
// sid/csrfToken sono quelli di newAuthedSession: una stringa vuota per uno
// dei due omette deliberatamente cookie/header corrispondente, così lo stesso
// helper serve sia per il caso autenticato (happy path) sia per i casi
// negativi (D10: niente cookie → 401, cookie valido ma CSRF assente/errato →
// 403).
func doCreate(t *testing.T, srv *Server, body, contentType, sid, csrfToken string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/secrets", strings.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	if sid != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: sid})
	}
	if csrfToken != "" {
		req.Header.Set("X-Vaulty-CSRF", csrfToken)
	}
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, req)
	return rec
}

func doReveal(t *testing.T, srv *Server, id string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/secrets/"+id+"/reveal", nil)
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, req)
	return rec
}

// validPayloadForTest è un payload sintatticamente valido secondo validPayload:
// prefisso "v1." seguito da abbastanza caratteri base64url (non ci interessa
// che sia un vero ciphertext AES-GCM, perché il server non lo decifra mai —
// quello è compito del client, vedi FORMAT.md).
var validPayloadForTest = "v1." + strings.Repeat("A", minPayloadChars)

func TestCreateThenRevealHappyPath(t *testing.T) {
	srv := newTestServer()
	sid, csrfToken := newAuthedSession(t, srv)

	rec := doCreate(t, srv, `{"payload":"`+validPayloadForTest+`","ttl_seconds":60}`, "application/json", sid, csrfToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("create: risposta non è JSON valido: %v", err)
	}
	id, ok := created["id"].(string)
	if !ok || id == "" {
		t.Fatalf("create: id mancante o non stringa: %v", created)
	}
	if _, ok := created["expires_at"].(string); !ok {
		t.Fatalf("create: expires_at mancante o non stringa: %v", created)
	}

	rec = doReveal(t, srv, id)
	if rec.Code != http.StatusOK {
		t.Fatalf("reveal: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var revealed map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &revealed); err != nil {
		t.Fatalf("reveal: risposta non è JSON valido: %v", err)
	}
	if revealed["payload"] != validPayloadForTest {
		t.Fatalf("reveal: payload = %q, voluto %q", revealed["payload"], validPayloadForTest)
	}
}

// TestRevealIsSingleUse verifica la garanzia centrale del threat model
// (FORMAT.md: "lettura = recupero e cancellazione atomica"): la seconda
// reveal sullo stesso id deve fallire come se l'id non fosse mai esistito.
func TestRevealIsSingleUse(t *testing.T) {
	srv := newTestServer()
	sid, csrfToken := newAuthedSession(t, srv)

	rec := doCreate(t, srv, `{"payload":"`+validPayloadForTest+`","ttl_seconds":60}`, "application/json", sid, csrfToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var created map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	id := created["id"].(string)

	rec = doReveal(t, srv, id)
	if rec.Code != http.StatusOK {
		t.Fatalf("prima reveal: status = %d, voluto 200", rec.Code)
	}

	rec = doReveal(t, srv, id)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("seconda reveal: status = %d, voluto 404 (T4: niente distinzione tra scaduto/già letto/mai esistito)", rec.Code)
	}
}

// TestCreateBurnAfterReadFalseAllowsMultipleReveal verifica il nuovo
// comportamento opzionale: con "burn_after_read":false, due reveal
// successive sullo stesso id devono riuscire entrambe (a differenza di
// TestRevealIsSingleUse, che è il default implicito quando il campo è
// assente).
func TestCreateBurnAfterReadFalseAllowsMultipleReveal(t *testing.T) {
	srv := newTestServer()
	sid, csrfToken := newAuthedSession(t, srv)

	rec := doCreate(t, srv, `{"payload":"`+validPayloadForTest+`","ttl_seconds":60,"burn_after_read":false}`, "application/json", sid, csrfToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var created map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	id := created["id"].(string)

	for i := range 2 {
		rec = doReveal(t, srv, id)
		if rec.Code != http.StatusOK {
			t.Fatalf("reveal #%d: status = %d, voluto 200 (burn_after_read:false deve permettere letture multiple)", i+1, rec.Code)
		}
		var revealed map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &revealed)
		if revealed["payload"] != validPayloadForTest {
			t.Fatalf("reveal #%d: payload = %q, voluto %q", i+1, revealed["payload"], validPayloadForTest)
		}
	}
}

// TestRevealUnknownID verifica che un id sintatticamente valido ma mai
// esistito dia la stessa risposta 404 di un id già consumato (T2/T4): il
// server non deve rivelare in nessun caso la differenza.
func TestRevealUnknownID(t *testing.T) {
	srv := newTestServer()

	id, err := newID()
	if err != nil {
		t.Fatalf("newID: %v", err)
	}
	rec := doReveal(t, srv, id)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("reveal su id mai esistito: status = %d, voluto 404", rec.Code)
	}
}

func TestCreateInvalidPayload(t *testing.T) {
	srv := newTestServer()
	sid, csrfToken := newAuthedSession(t, srv)

	// Prefisso sbagliato: validPayload richiede "v1." esatto.
	rec := doCreate(t, srv, `{"payload":"v2.AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","ttl_seconds":60}`, "application/json", sid, csrfToken)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("create con prefisso payload errato: status = %d, voluto 400, body = %s", rec.Code, rec.Body.String())
	}
}

func TestCreateInvalidTTL(t *testing.T) {
	cases := []struct {
		name string
		ttl  time.Duration
	}{
		{"sotto MinTTL", DefaultConfig().MinTTL - time.Second},
		{"sopra MaxTTL", DefaultConfig().MaxTTL + time.Second},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestServer()
			sid, csrfToken := newAuthedSession(t, srv)
			body := `{"payload":"` + validPayloadForTest + `","ttl_seconds":` + ttlSecondsJSON(tc.ttl) + `}`
			rec := doCreate(t, srv, body, "application/json", sid, csrfToken)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("TTL %v: status = %d, voluto 400, body = %s", tc.ttl, rec.Code, rec.Body.String())
			}
		})
	}
}

// ttlSecondsJSON evita di dover fare il cast a mano in ogni caso tabellare:
// trasforma una Duration nel numero di secondi che il client manderebbe nel JSON.
func ttlSecondsJSON(d time.Duration) string {
	return strconv.FormatInt(int64(d/time.Second), 10)
}

func TestCreateWrongContentType(t *testing.T) {
	srv := newTestServer()
	sid, csrfToken := newAuthedSession(t, srv)

	rec := doCreate(t, srv, `{"payload":"`+validPayloadForTest+`","ttl_seconds":60}`, "text/plain", sid, csrfToken)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("Content-Type errato: status = %d, voluto 415, body = %s", rec.Code, rec.Body.String())
	}
}

// TestCreateBodyTooLarge verifica il limite di dimensione (T9: abuso del
// servizio con body enormi che saturano la memoria del server prima ancora
// di validare il payload).
func TestCreateBodyTooLarge(t *testing.T) {
	srv := newTestServer()
	sid, csrfToken := newAuthedSession(t, srv)

	// Un payload "v1." seguito da molti più byte di MaxPayloadBytes: non deve
	// nemmeno arrivare alla validazione, MaxBytesReader lo taglia prima.
	huge := "v1." + strings.Repeat("A", DefaultConfig().MaxPayloadBytes+2048)
	body := `{"payload":"` + huge + `","ttl_seconds":60}`

	rec := doCreate(t, srv, body, "application/json", sid, csrfToken)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("body troppo grande: status = %d, voluto 413, body (troncato) = %s", rec.Code, firstN(rec.Body.String(), 200))
	}
}

// --- D10: POST /api/secrets richiede sessione + CSRF ---

// TestCreateWithoutSessionIsUnauthorized verifica il requisito 1 del brief
// ("chiunque sia autenticato condivide un segreto"): senza alcun cookie di
// sessione, create deve rispondere 401, PRIMA di arrivare a validare
// Content-Type/payload/TTL (qui il body è intenzionalmente valido: se create
// rispondesse comunque 201 vorrebbe dire che RequireSession non è davvero
// composto intorno all'handler).
func TestCreateWithoutSessionIsUnauthorized(t *testing.T) {
	srv := newTestServer()

	rec := doCreate(t, srv, `{"payload":"`+validPayloadForTest+`","ttl_seconds":60}`, "application/json", "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("create senza sessione: status = %d, voluto 401, body = %s", rec.Code, rec.Body.String())
	}
}

// TestCreateWithSessionButNoCSRFHeaderIsForbidden verifica il secondo strato
// di difesa CSRF (RequireCSRF, indipendente da SameSite=Lax): una sessione
// valida da sola non basta, senza l'header X-Vaulty-CSRF la richiesta deve
// essere rifiutata con 403 (non 401: il client QUI è autenticato, solo non
// autorizzato per questa specifica richiesta non verificabile come
// same-origin).
func TestCreateWithSessionButNoCSRFHeaderIsForbidden(t *testing.T) {
	srv := newTestServer()
	sid, _ := newAuthedSession(t, srv)

	rec := doCreate(t, srv, `{"payload":"`+validPayloadForTest+`","ttl_seconds":60}`, "application/json", sid, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("create con sessione valida ma senza CSRF: status = %d, voluto 403, body = %s", rec.Code, rec.Body.String())
	}
}

// TestCreateWithSessionButWrongCSRFIsForbidden: stessa garanzia di sopra,
// ma con un token CSRF presente e sbagliato invece che assente del tutto —
// RequireCSRF deve rifiutare in entrambi i casi.
func TestCreateWithSessionButWrongCSRFIsForbidden(t *testing.T) {
	srv := newTestServer()
	sid, _ := newAuthedSession(t, srv)

	rec := doCreate(t, srv, `{"payload":"`+validPayloadForTest+`","ttl_seconds":60}`, "application/json", sid, "un-token-sbagliato")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("create con CSRF errato: status = %d, voluto 403, body = %s", rec.Code, rec.Body.String())
	}
}

// TestCreateWithValidSessionAndCSRFSucceeds è il comportamento preesistente
// di create (Fase 1), verificato di nuovo qui dopo l'aggiunta dei passaggi
// di autenticazione: sessione valida + CSRF corretto devono ancora
// produrre 201, l'auth non deve rompere il percorso di successo.
func TestCreateWithValidSessionAndCSRFSucceeds(t *testing.T) {
	srv := newTestServer()
	sid, csrfToken := newAuthedSession(t, srv)

	rec := doCreate(t, srv, `{"payload":"`+validPayloadForTest+`","ttl_seconds":60}`, "application/json", sid, csrfToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create con sessione e CSRF validi: status = %d, voluto 201, body = %s", rec.Code, rec.Body.String())
	}
}

// TestCreateMiddlewareOrderSessionRunsBeforeCSRF verifica DAVVERO (non solo
// leggendo il codice) che la catena di middleware intorno a create sia
// composta nell'ordine giusto: RequireSession deve eseguire PRIMA di
// RequireCSRF (vedi il commento sul vincolo d'ordine in Routes(), secrets.go,
// e su RequireCSRF in internal/auth/middleware.go, che legge la sessione dal
// context).
//
// Se l'ordine fosse invertito per errore (RequireCSRF avvolto più
// esternamente di RequireSession), una richiesta senza cookie di sessione E
// senza header CSRF arriverebbe a RequireCSRF per prima: RequireCSRF legge
// SessionFromContext, non la troverebbe (nessun RequireSession ha ancora
// girato) e risponderebbe comunque 401 "non autenticato" — stesso status
// finale di un ordine corretto in QUESTO caso specifico, che quindi da solo
// non basterebbe a distinguere i due ordini.
//
// Il test discriminante è invece quello già sopra
// (TestCreateWithSessionButNoCSRFHeaderIsForbidden): con un cookie di
// sessione VALIDO ma senza header CSRF, l'ordine corretto (RequireSession
// prima) fa sì che RequireSession lasci passare la richiesta (la sessione
// esiste ed è valida) e sia RequireCSRF, eseguito dopo, a rifiutarla con 403.
// Se l'ordine fosse invertito, RequireCSRF eseguirebbe PRIMA che
// RequireSession abbia scritto la sessione nel context: SessionFromContext
// tornerebbe ok=false anche con un cookie di sessione perfettamente valido,
// e la risposta sarebbe 401 invece di 403. Questo test ripete esplicitamente
// quel confronto, fianco a fianco con il caso "nessuna credenziale affatto",
// per rendere la verifica dell'ordine un test a sé e non solo un effetto
// collaterale di un altro test.
func TestCreateMiddlewareOrderSessionRunsBeforeCSRF(t *testing.T) {
	srv := newTestServer()
	sid, _ := newAuthedSession(t, srv)
	body := `{"payload":"` + validPayloadForTest + `","ttl_seconds":60}`

	// Nessuna credenziale affatto: RequireSession rifiuta per primo, 401.
	recNoAuth := doCreate(t, srv, body, "application/json", "", "")
	if recNoAuth.Code != http.StatusUnauthorized {
		t.Fatalf("senza cookie né header CSRF: status = %d, voluto 401", recNoAuth.Code)
	}

	// Cookie di sessione valido, ma nessun header CSRF: se RequireSession ha
	// davvero girato PRIMA di RequireCSRF, la sessione nel context è valida
	// e il rifiuto arriva da RequireCSRF con 403 — non di nuovo 401.
	recNoCSRF := doCreate(t, srv, body, "application/json", sid, "")
	if recNoCSRF.Code != http.StatusForbidden {
		t.Fatalf("cookie valido senza header CSRF: status = %d, voluto 403 (se fosse 401, RequireCSRF sta girando PRIMA di RequireSession: ordine di composizione invertito in Routes())", recNoCSRF.Code)
	}
}

// --- D10: reveal NON cambia ---

// TestRevealWorksWithoutAnySession è il test più importante di questo task
// (D10): il destinatario di un link temporaneo non è necessariamente un
// utente Vaulty autenticato (THREAT_MODEL.md: "chiunque abbia il link
// completo"), quindi reveal deve continuare a funzionare SENZA cookie di
// sessione e SENZA header CSRF, esattamente come in Fase 1 — è il test che
// si rompe più facilmente per errore mentre si aggiunge auth a create, se
// per sbaglio reveal finisse avvolta dagli stessi middleware.
func TestRevealWorksWithoutAnySession(t *testing.T) {
	srv := newTestServer()
	sid, csrfToken := newAuthedSession(t, srv) // serve solo per creare il segreto da leggere

	rec := doCreate(t, srv, `{"payload":"`+validPayloadForTest+`","ttl_seconds":60}`, "application/json", sid, csrfToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("create: risposta non è JSON valido: %v", err)
	}
	id := created["id"].(string)

	// doReveal non manda NESSUN cookie né header CSRF: deve comunque
	// rispondere 200, il destinatario del link non ha (e non deve avere
	// bisogno di) una sessione Vaulty.
	rec = doReveal(t, srv, id)
	if rec.Code != http.StatusOK {
		t.Fatalf("reveal senza alcuna sessione: status = %d, voluto 200 (D10: reveal resta senza autenticazione), body = %s", rec.Code, rec.Body.String())
	}
	var revealed map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &revealed); err != nil {
		t.Fatalf("reveal: risposta non è JSON valido: %v", err)
	}
	if revealed["payload"] != validPayloadForTest {
		t.Fatalf("reveal: payload = %q, voluto %q", revealed["payload"], validPayloadForTest)
	}
}

func firstN(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// --- fail loud: New() non deve mai produrre un Server con auth "spenta" ---

// TestNewPanicsWithoutSessions verifica la scelta "fail loud" documentata su
// Options.Sessions in secrets.go: un Server costruito con Options.Sessions
// nil non deve esistere affatto (il processo non parte), invece di esistere
// con create silenziosamente senza autenticazione. Preferiamo un panic
// rumoroso qui, scoperto subito in sviluppo/CI, a un default permissivo che
// lascerebbe D10 disapplicato per una semplice dimenticanza in main.go.
func TestNewPanicsWithoutSessions(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("New: atteso panic con Options.Sessions nil, nessun panic ottenuto")
		}
	}()
	_ = New(store.NewMemory(), DefaultConfig(), Options{
		Logger:        slog.Default(),
		PublicBaseURL: testPublicBaseURL,
		// Sessions deliberatamente omesso (nil).
	})
}

// TestNewPanicsWithoutPublicBaseURL: stessa garanzia per PublicBaseURL, visto
// che una stringa vuota renderebbe RequireCSRF rotto in modo silenzioso
// (ogni richiesta con Origin impostato verrebbe confrontata con "" e
// rifiutata) invece che un errore chiaro all'avvio.
func TestNewPanicsWithoutPublicBaseURL(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("New: atteso panic con Options.PublicBaseURL vuoto, nessun panic ottenuto")
		}
	}()
	_ = New(store.NewMemory(), DefaultConfig(), Options{
		Logger:   slog.Default(),
		Sessions: newFakeSessionStore(),
		// PublicBaseURL deliberatamente omesso ("").
	})
}

func TestHealthz(t *testing.T) {
	srv := newTestServer()

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("healthz: status = %d, voluto 200", rec.Code)
	}
	var resp map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("healthz: risposta non è JSON valido: %v", err)
	}
	if resp["status"] != "ok" {
		t.Fatalf("healthz: status field = %q, voluto \"ok\"", resp["status"])
	}
}
