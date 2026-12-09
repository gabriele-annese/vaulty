package auth

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/gabriele-annese/vaulty/internal/store"
)

// newTestSessionStore avvia un Redis finto in memoria (miniredis), stesso
// pattern di internal/store/redisstore/redisstore_test.go: dal punto di
// vista del nostro store è indistinguibile da un Redis reale, senza bisogno
// di un server esterno per lanciare i test.
func newTestSessionStore(t *testing.T) (*redisSessionStore, *miniredis.Miniredis) {
	t.Helper()

	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("avvio miniredis: errore inatteso: %v", err)
	}
	t.Cleanup(mr.Close)

	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	// Costruiamo direttamente il tipo concreto (non tramite
	// NewRedisSessionStore, che ritorna l'interfaccia SessionStore) perché
	// alcuni test qui controllano anche pendingStateStore, che non fa parte
	// dell'interfaccia pubblica.
	return &redisSessionStore{client: client, prefix: "test:auth:"}, mr
}

func testSession() Session {
	return Session{
		UserID:  "u1",
		Issuer:  "https://idp.example/realms/sigillo",
		Subject: "sub-123",
	}
}

func TestSessionCreateThenGet(t *testing.T) {
	st, _ := newTestSessionStore(t)
	ctx := context.Background()

	sid, err := st.Create(ctx, testSession(), time.Hour)
	if err != nil {
		t.Fatalf("Create: errore inatteso: %v", err)
	}
	if sid == "" {
		t.Fatal("Create: sid vuoto")
	}

	got, err := st.Get(ctx, sid)
	if err != nil {
		t.Fatalf("Get: errore inatteso: %v", err)
	}
	if got.UserID != "u1" || got.Subject != "sub-123" {
		t.Fatalf("Get: sessione inattesa: %+v", got)
	}
}

// TestSessionCreateGeneratesDistinctSids verifica che due sessioni create
// in sequenza ottengano sid DIVERSI e imprevedibili: se il CSPRNG fosse
// rotto (es. l'errore di crypto/rand.Read venisse ignorato, come il bug
// corretto in Fase 1 su newID in internal/api/secrets.go) due sid potrebbero
// finire identici o seguire un pattern.
func TestSessionCreateGeneratesDistinctSids(t *testing.T) {
	st, _ := newTestSessionStore(t)
	ctx := context.Background()

	sid1, err := st.Create(ctx, testSession(), time.Hour)
	if err != nil {
		t.Fatalf("Create: errore inatteso: %v", err)
	}
	sid2, err := st.Create(ctx, testSession(), time.Hour)
	if err != nil {
		t.Fatalf("Create: errore inatteso: %v", err)
	}
	if sid1 == sid2 {
		t.Fatal("due Create consecutive hanno prodotto lo stesso sid")
	}
}

// TestSessionCreateAssignsCSRFTokenIfMissing verifica che Create generi un
// CSRFToken quando il chiamante non lo ha già impostato (il caso normale:
// il CSRFToken nasce con la sessione, non prima).
func TestSessionCreateAssignsCSRFTokenIfMissing(t *testing.T) {
	st, _ := newTestSessionStore(t)
	ctx := context.Background()

	sid, err := st.Create(ctx, testSession(), time.Hour)
	if err != nil {
		t.Fatalf("Create: errore inatteso: %v", err)
	}
	got, err := st.Get(ctx, sid)
	if err != nil {
		t.Fatalf("Get: errore inatteso: %v", err)
	}
	if got.CSRFToken == "" {
		t.Fatal("CSRFToken non generato da Create")
	}
}

func TestSessionGetUnknownSid(t *testing.T) {
	st, _ := newTestSessionStore(t)

	if _, err := st.Get(context.Background(), "non-esiste"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("atteso store.ErrNotFound, ottenuto %v", err)
	}
}

func TestSessionExpiry(t *testing.T) {
	st, mr := newTestSessionStore(t)
	ctx := context.Background()

	sid, err := st.Create(ctx, testSession(), time.Minute)
	if err != nil {
		t.Fatalf("Create: errore inatteso: %v", err)
	}

	mr.FastForward(2 * time.Minute)

	if _, err := st.Get(ctx, sid); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("atteso store.ErrNotFound dopo la scadenza, ottenuto %v", err)
	}
}

// TestSessionUpdatePreservesRemainingTTL è il test più importante per
// Update: verifica che un aggiornamento NON resetti la scadenza al massimo,
// altrimenti una sessione toccata di continuo non scadrebbe mai (vedi il
// commento su Update in session_store.go).
func TestSessionUpdatePreservesRemainingTTL(t *testing.T) {
	st, mr := newTestSessionStore(t)
	ctx := context.Background()

	sid, err := st.Create(ctx, testSession(), time.Hour)
	if err != nil {
		t.Fatalf("Create: errore inatteso: %v", err)
	}

	mr.FastForward(50 * time.Minute) // restano ~10 minuti di TTL

	updated := testSession()
	updated.IsCompanyMember = true
	if err := st.Update(ctx, sid, updated); err != nil {
		t.Fatalf("Update: errore inatteso: %v", err)
	}

	// Il TTL residuo deve essere rimasto vicino ai ~10 minuti pre-Update,
	// NON essere tornato a 1 ora: se Update avesse resettato la scadenza,
	// qui vedremmo di nuovo ~1h.
	ttl := mr.TTL(st.sessionKey(sid))
	if ttl <= 0 || ttl > 15*time.Minute {
		t.Fatalf("Update ha alterato il TTL residuo: ttl=%v, atteso intorno a ~10 minuti", ttl)
	}

	got, err := st.Get(ctx, sid)
	if err != nil {
		t.Fatalf("Get dopo Update: errore inatteso: %v", err)
	}
	if !got.IsCompanyMember {
		t.Fatal("Update non ha salvato il nuovo valore di IsCompanyMember")
	}
}

func TestSessionUpdateUnknownSid(t *testing.T) {
	st, _ := newTestSessionStore(t)

	err := st.Update(context.Background(), "non-esiste", testSession())
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("atteso store.ErrNotFound, ottenuto %v", err)
	}
}

// TestSessionUpdateOnExpiredDoesNotResurrect verifica che Update non possa
// "far rivivere" una sessione già scaduta senza TTL: SetXX fallisce sulla
// chiave assente, quindi non viene creata nessuna nuova entry persistente.
func TestSessionUpdateOnExpiredDoesNotResurrect(t *testing.T) {
	st, mr := newTestSessionStore(t)
	ctx := context.Background()

	sid, _ := st.Create(ctx, testSession(), time.Minute)
	mr.FastForward(2 * time.Minute)

	if err := st.Update(ctx, sid, testSession()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("atteso store.ErrNotFound su sessione scaduta, ottenuto %v", err)
	}
	if _, err := st.Get(ctx, sid); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Update ha fatto rivivere una sessione scaduta: Get ha ritornato %v", err)
	}
}

func TestSessionDelete(t *testing.T) {
	st, _ := newTestSessionStore(t)
	ctx := context.Background()

	sid, _ := st.Create(ctx, testSession(), time.Hour)
	if err := st.Delete(ctx, sid); err != nil {
		t.Fatalf("Delete: errore inatteso: %v", err)
	}
	if _, err := st.Get(ctx, sid); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("atteso store.ErrNotFound dopo Delete, ottenuto %v", err)
	}
}

// TestSessionDeleteUnknownSidIsNotAnError: cancellare un sid già assente
// (es. doppio logout, o logout dopo scadenza naturale) non deve essere
// trattato come un errore: il risultato finale ("non più presente") è lo
// stesso.
func TestSessionDeleteUnknownSidIsNotAnError(t *testing.T) {
	st, _ := newTestSessionStore(t)

	if err := st.Delete(context.Background(), "non-esiste"); err != nil {
		t.Fatalf("Delete su sid inesistente: atteso nil, ottenuto %v", err)
	}
}

// TestPendingSaveThenTakeIsSingleUse verifica il comportamento "usa e
// getta" di TakePending: una seconda lettura dello stesso id non deve
// trovare più nulla (anti-replay dello `state` OIDC).
func TestPendingSaveThenTakeIsSingleUse(t *testing.T) {
	st, _ := newTestSessionStore(t)
	ctx := context.Background()

	want := pendingLogin{State: "s1", Nonce: "n1", Verifier: "v1"}
	if err := st.SavePending(ctx, "login-id", want, 10*time.Minute); err != nil {
		t.Fatalf("SavePending: errore inatteso: %v", err)
	}

	got, err := st.TakePending(ctx, "login-id")
	if err != nil {
		t.Fatalf("TakePending: errore inatteso: %v", err)
	}
	if got != want {
		t.Fatalf("TakePending: atteso %+v, ottenuto %+v", want, got)
	}

	if _, err := st.TakePending(ctx, "login-id"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("seconda TakePending: atteso store.ErrNotFound, ottenuto %v", err)
	}
}

func TestPendingExpiry(t *testing.T) {
	st, mr := newTestSessionStore(t)
	ctx := context.Background()

	_ = st.SavePending(ctx, "login-id", pendingLogin{State: "s1"}, time.Minute)
	mr.FastForward(2 * time.Minute)

	if _, err := st.TakePending(ctx, "login-id"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("atteso store.ErrNotFound dopo la scadenza, ottenuto %v", err)
	}
}

// TestSessionStoreConcurrentAccess esercita Create/Get/Update/Delete da
// molte goroutine concorrenti: non c'è un invariante "una sola vince" da
// verificare come in internal/store/redisstore (qui ogni sid è indipendente
// dagli altri), ma -race deve restare silenzioso: nessuno stato mutabile è
// condiviso nel nostro codice oltre al client Redis, che è progettato per
// essere usato concorrentemente da più goroutine.
func TestSessionStoreConcurrentAccess(t *testing.T) {
	st, _ := newTestSessionStore(t)
	ctx := context.Background()

	const workers = 50
	var wg sync.WaitGroup
	errs := make(chan error, workers)

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sid, err := st.Create(ctx, testSession(), time.Hour)
			if err != nil {
				errs <- err
				return
			}
			if _, err := st.Get(ctx, sid); err != nil {
				errs <- err
				return
			}
			if err := st.Update(ctx, sid, testSession()); err != nil {
				errs <- err
				return
			}
			if err := st.Delete(ctx, sid); err != nil {
				errs <- err
				return
			}
			errs <- nil
		}()
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Fatalf("goroutine concorrente: errore inatteso: %v", err)
		}
	}
}

// Verifica statica (non un vero test runtime) che redisSessionStore
// implementi davvero entrambe le interfacce che server.go si aspetta via
// type assertion: se in futuro uno dei due metodi venisse rinominato per
// errore, questo fallisce a compile-time invece che silenziosamente a
// runtime (il type assertion in New tornerebbe "ok=false" e si
// ricadrebbe sul fallback in-memory senza nessun errore visibile).
var (
	_ SessionStore      = (*redisSessionStore)(nil)
	_ pendingStateStore = (*redisSessionStore)(nil)
)
