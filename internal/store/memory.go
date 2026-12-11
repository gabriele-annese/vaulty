package store

import (
	"context"
	"sync"
	"time"
)

type memEntry struct {
	payload string
	expires time.Time
	burn    bool // vedi il commento su Store.Put in store.go
}

type Memory struct {
	mu   sync.Mutex
	data map[string]memEntry
	now  func() time.Time
}

// cleanupInterval è la frequenza con cui si rimuovono dalla mappa i segreti
// scaduti e mai letti. Take cancella un'entry solo quando qualcuno chiede
// esattamente quel id: senza questa pulizia periodica, un segreto creato e
// mai letto resterebbe in RAM per sempre (il contenuto è cifrato, quindi non
// è una fuga di dati, ma è comunque uno scostamento dalla garanzia "ogni
// segreto scade davvero" del threat model, oltre a una lenta crescita della
// memoria sotto uso prolungato).
const cleanupInterval = time.Minute

func NewMemory() *Memory {
	m := &Memory{
		data: make(map[string]memEntry),
		now:  time.Now,
	}
	go m.cleanupLoop()
	return m
}

// cleanupLoop gira per tutta la vita del processo: un time.Ticker libero,
// mai fermato esplicitamente, è una semplificazione accettabile qui (stesso
// spirito della pulizia periodica in ratelimit.go) perché Memory vive quanto
// il processo del server, non viene mai ricreata/distrutta a runtime.
func (m *Memory) cleanupLoop() {
	ticker := time.NewTicker(cleanupInterval)
	defer ticker.Stop()
	for range ticker.C {
		m.sweep()
	}
}

// sweep rimuove le entry scadute. Usa m.now() (non time.Now direttamente)
// per restare coerente con l'orologio iniettabile usato da Put/Take, così i
// test che controllano il tempo non vengono disturbati da questa goroutine.
func (m *Memory) sweep() {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.now()
	for id, entry := range m.data {
		if !now.Before(entry.expires) {
			delete(m.data, id)
		}
	}
}

func (m *Memory) Put(_ context.Context, id, payload string, ttl time.Duration, burnAfterRead bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.data[id]; exists {
		return ErrExists
	}
	m.data[id] = memEntry{
		payload: payload,
		expires: m.now().Add(ttl),
		burn:    burnAfterRead,
	}
	return nil
}

func (m *Memory) Take(_ context.Context, id string) (string, error) {
	// Lock mutex per assicurare l'accesso thread-safe alla mappa dei dati
	m.mu.Lock()
	defer m.mu.Unlock()

	// Controllo se il segreto esiste
	entry, exists := m.data[id]
	if !exists {
		return "", ErrNotFound
	}

	// Scaduto: va comunque rimosso qui (non solo dal sweep periodico, che
	// potrebbe non essere ancora passato) e trattato come mai esistito.
	if !m.now().Before(entry.expires) {
		delete(m.data, id)
		return "", ErrNotFound
	}

	// burn=true (il default, vedi Store.Put in store.go): questa è l'unica
	// lettura che il segreto concederà mai, quindi lo rimuoviamo subito,
	// prima ancora di restituirlo — stessa garanzia di sempre (T10).
	// burn=false: il segreto resta leggibile da chiunque abbia il link
	// finché non scade naturalmente, quindi NON lo rimuoviamo qui.
	if entry.burn {
		delete(m.data, id)
	}

	// Restituisco il payload del segreto
	return entry.payload, nil
}
