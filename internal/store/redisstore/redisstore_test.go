package redisstore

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

// newTestStore avvia un Redis finto in memoria (miniredis) e ci collega un
// client go-redis vero: dal punto di vista del nostro Store, è indistinguibile
// da un Redis reale, ma non serve un server esterno per lanciare i test.
func newTestStore(t *testing.T) (*Store, *miniredis.Miniredis) {
	t.Helper()

	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("avvio miniredis: errore inatteso: %v", err)
	}
	t.Cleanup(mr.Close)

	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	return New(client), mr
}

func TestPutThenTake(t *testing.T) {
	st, _ := newTestStore(t)
	ctx := context.Background()

	if err := st.Put(ctx, "id1", "v1.abc", time.Minute, true); err != nil {
		t.Fatalf("Put: errore inatteso: %v", err)
	}
	got, err := st.Take(ctx, "id1")
	if err != nil {
		t.Fatalf("Take: errore inatteso: %v", err)
	}
	if got != "v1.abc" {
		t.Fatalf("Take: atteso %q, ottenuto %q", "v1.abc", got)
	}
}

func TestTakeOnlyOnce(t *testing.T) {
	st, _ := newTestStore(t)
	ctx := context.Background()

	_ = st.Put(ctx, "id1", "v1.abc", time.Minute, true)
	_, _ = st.Take(ctx, "id1")

	if _, err := st.Take(ctx, "id1"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("seconda Take: atteso ErrNotFound, ottenuto %v", err)
	}
}

func TestTakeUnknownID(t *testing.T) {
	st, _ := newTestStore(t)

	if _, err := st.Take(context.Background(), "non-esiste"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("atteso ErrNotFound, ottenuto %v", err)
	}
}

// burnAfterRead=false: il segreto deve restare leggibile più volte, non
// solo alla prima Take — il comportamento opposto di TestTakeOnlyOnce.
// Verifica anche che takeScript (lo script Lua di Take) sappia distinguere
// correttamente le due modalità sullo STESSO backend Redis.
func TestTakeBurnFalseAllowsMultipleReads(t *testing.T) {
	st, _ := newTestStore(t)
	ctx := context.Background()

	_ = st.Put(ctx, "id1", "v1.abc", time.Minute, false)

	for i := range 3 {
		got, err := st.Take(ctx, "id1")
		if err != nil {
			t.Fatalf("Take #%d: errore inatteso: %v", i+1, err)
		}
		if got != "v1.abc" {
			t.Fatalf("Take #%d: atteso %q, ottenuto %q", i+1, "v1.abc", got)
		}
	}
}

// burnAfterRead=false non significa "per sempre": la scadenza impostata da
// SetNX in Put (mai toccata da Take) resta l'unico limite.
func TestTakeBurnFalseStillExpires(t *testing.T) {
	st, mr := newTestStore(t)
	ctx := context.Background()

	_ = st.Put(ctx, "id1", "v1.abc", time.Minute, false)
	_, _ = st.Take(ctx, "id1") // una lettura non lo consuma...

	mr.FastForward(2 * time.Minute) // ...ma il tempo sì

	if _, err := st.Take(ctx, "id1"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("atteso ErrNotFound dopo la scadenza, ottenuto %v", err)
	}
}

func TestPutDuplicateID(t *testing.T) {
	st, _ := newTestStore(t)
	ctx := context.Background()

	_ = st.Put(ctx, "id1", "v1.primo", time.Minute, true)
	if err := st.Put(ctx, "id1", "v1.secondo", time.Minute, true); !errors.Is(err, store.ErrExists) {
		t.Fatalf("atteso ErrExists, ottenuto %v", err)
	}
	// Il primo segreto non deve essere stato sovrascritto.
	if got, _ := st.Take(ctx, "id1"); got != "v1.primo" {
		t.Fatalf("il segreto è stato sovrascritto: %q", got)
	}
}

// Test "a tabella": stessi passaggi, tempi diversi.
// Qui la scadenza non è un orologio finto come in memory_test.go, ma il
// tempo simulato di miniredis: mr.FastForward(d) fa avanzare (cioè decrementa)
// i TTL impostati lato Redis, incluso quello impostato da SET ... EX dentro
// a SetNX — è l'equivalente, per questo pacchetto, del clock finto usato
// da memory_test.go.
func TestExpiry(t *testing.T) {
	cases := []struct {
		name    string
		advance time.Duration // quanto tempo passa dopo il Put
		wantOK  bool
	}{
		{"prima della scadenza", 59 * time.Second, true},
		{"dopo la scadenza", 2 * time.Minute, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st, mr := newTestStore(t)
			ctx := context.Background()

			_ = st.Put(ctx, "id1", "v1.abc", time.Minute, true)
			mr.FastForward(c.advance)
			_, err := st.Take(ctx, "id1")

			if c.wantOK && err != nil {
				t.Fatalf("atteso valido, ottenuto %v", err)
			}
			if !c.wantOK && !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("atteso ErrNotFound, ottenuto %v", err)
			}
		})
	}
}

// Il test più importante per la sicurezza: 50 goroutine provano a leggere
// lo stesso segreto nello stesso momento. Deve riuscirci UNA sola, perché
// takeScript (GET+DEL condizionale in un solo EVAL) è atomico lato server.
// Lancialo con -race per far controllare a Go anche gli accessi concorrenti
// al client Redis.
func TestConcurrentTakeOnlyOneWins(t *testing.T) {
	st, _ := newTestStore(t)
	ctx := context.Background()
	_ = st.Put(ctx, "id1", "v1.abc", time.Minute, true)

	const readers = 50
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		wins int
	)
	for range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := st.Take(ctx, "id1"); err == nil {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if wins != 1 {
		t.Fatalf("il segreto è stato letto %d volte, atteso 1", wins)
	}
}
