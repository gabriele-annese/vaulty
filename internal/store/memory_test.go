package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// fakeClock è un orologio finto: parte da un'ora fissa e avanza solo quando lo diciamo noi.
type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time          { return c.t }
func (c *fakeClock) Advance(d time.Duration) { c.t = c.t.Add(d) }

// newTestMemory crea uno store con l'orologio finto al posto di time.Now.
func newTestMemory() (*Memory, *fakeClock) {
	clock := &fakeClock{t: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)}
	m := NewMemory()
	m.now = clock.Now // possibile perché il test è nello stesso package
	return m, clock
}

func TestPutThenTake(t *testing.T) {
	m, _ := newTestMemory()
	ctx := context.Background()

	if err := m.Put(ctx, "id1", "v1.abc", time.Minute, true); err != nil {
		t.Fatalf("Put: errore inatteso: %v", err)
	}
	got, err := m.Take(ctx, "id1")
	if err != nil {
		t.Fatalf("Take: errore inatteso: %v", err)
	}
	if got != "v1.abc" {
		t.Fatalf("Take: atteso %q, ottenuto %q", "v1.abc", got)
	}
}

func TestTakeOnlyOnce(t *testing.T) {
	m, _ := newTestMemory()
	ctx := context.Background()

	_ = m.Put(ctx, "id1", "v1.abc", time.Minute, true)
	_, _ = m.Take(ctx, "id1")

	if _, err := m.Take(ctx, "id1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("seconda Take: atteso ErrNotFound, ottenuto %v", err)
	}
}

func TestTakeUnknownID(t *testing.T) {
	m, _ := newTestMemory()

	if _, err := m.Take(context.Background(), "non-esiste"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("atteso ErrNotFound, ottenuto %v", err)
	}
}

// burnAfterRead=false: il segreto deve restare leggibile più volte, non
// solo alla prima Take — il comportamento opposto di TestTakeOnlyOnce.
func TestTakeBurnFalseAllowsMultipleReads(t *testing.T) {
	m, _ := newTestMemory()
	ctx := context.Background()

	_ = m.Put(ctx, "id1", "v1.abc", time.Minute, false)

	for i := range 3 {
		got, err := m.Take(ctx, "id1")
		if err != nil {
			t.Fatalf("Take #%d: errore inatteso: %v", i+1, err)
		}
		if got != "v1.abc" {
			t.Fatalf("Take #%d: atteso %q, ottenuto %q", i+1, "v1.abc", got)
		}
	}
}

// burnAfterRead=false non significa "per sempre": la scadenza naturale
// (ttl) resta l'unico limite.
func TestTakeBurnFalseStillExpires(t *testing.T) {
	m, clock := newTestMemory()
	ctx := context.Background()

	_ = m.Put(ctx, "id1", "v1.abc", time.Minute, false)
	_, _ = m.Take(ctx, "id1") // una lettura non lo consuma...

	clock.Advance(2 * time.Minute) // ...ma il tempo sì

	if _, err := m.Take(ctx, "id1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("atteso ErrNotFound dopo la scadenza, ottenuto %v", err)
	}
}

func TestPutDuplicateID(t *testing.T) {
	m, _ := newTestMemory()
	ctx := context.Background()

	_ = m.Put(ctx, "id1", "v1.primo", time.Minute, true)
	if err := m.Put(ctx, "id1", "v1.secondo", time.Minute, true); !errors.Is(err, ErrExists) {
		t.Fatalf("atteso ErrExists, ottenuto %v", err)
	}
	// Il primo segreto non deve essere stato sovrascritto.
	if got, _ := m.Take(ctx, "id1"); got != "v1.primo" {
		t.Fatalf("il segreto è stato sovrascritto: %q", got)
	}
}

// Test "a tabella": stessi passaggi, tempi diversi.
// Ogni riga è un caso; t.Run li mostra separati nell'output.
func TestExpiry(t *testing.T) {
	cases := []struct {
		name    string
		advance time.Duration // quanto tempo passa dopo il Put
		wantOK  bool
	}{
		{"prima della scadenza", 59 * time.Second, true},
		{"esattamente alla scadenza", time.Minute, false},
		{"dopo la scadenza", 2 * time.Minute, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, clock := newTestMemory()
			ctx := context.Background()

			_ = m.Put(ctx, "id1", "v1.abc", time.Minute, true)
			clock.Advance(c.advance)
			_, err := m.Take(ctx, "id1")

			if c.wantOK && err != nil {
				t.Fatalf("atteso valido, ottenuto %v", err)
			}
			if !c.wantOK && !errors.Is(err, ErrNotFound) {
				t.Fatalf("atteso ErrNotFound, ottenuto %v", err)
			}
		})
	}
}

// Il test più importante per la sicurezza: 50 goroutine provano a leggere
// lo stesso segreto nello stesso momento. Deve riuscirci UNA sola.
// Lancialo con -race per far controllare a Go anche gli accessi concorrenti.
func TestConcurrentTakeOnlyOneWins(t *testing.T) {
	m, _ := newTestMemory()
	ctx := context.Background()
	_ = m.Put(ctx, "id1", "v1.abc", time.Minute, true)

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
			if _, err := m.Take(ctx, "id1"); err == nil {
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
