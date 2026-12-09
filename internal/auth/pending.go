package auth

import (
	"context"
	"sync"
	"time"

	"github.com/gabriele-annese/vaulty/internal/store"
)

// pendingLogin è lo stato che il server deve ricordare tra il momento in cui
// genera l'URL di autorizzazione (/auth/login) e il momento in cui Keycloak
// richiama /auth/callback: `state` (anti-CSRF del protocollo OIDC: garantisce
// che la risposta di callback corrisponda a un login davvero iniziato da noi,
// concetto diverso dal CSRF applicativo di RequireCSRF), `nonce` (anti-replay
// del token ID, verificato manualmente — vedi server.go) e il verifier PKCE.
//
// Deve sopravvivere alla richiesta HTTP, che nel frattempo è andata e tornata
// dal browser dell'utente passando per Keycloak: non può quindi restare in
// memoria locale legata al singolo handler, va salvato da qualche parte
// "esterna" alla richiesta.
type pendingLogin struct {
	State    string
	Nonce    string
	Verifier string
}

// pendingStateStore è il contratto minimo per salvare/consumare lo stato di
// un login in corso. NON fa parte dei contratti pubblici fissati in
// CONTRACTS.md (che fissa solo SessionStore, UserRepo, i tipi e i
// middleware): è un dettaglio di implementazione interno a questo package.
//
// Perché un'interfaccia separata invece di aggiungere metodi a SessionStore:
// CONTRACTS.md fissa la forma ESATTA di SessionStore perché altri due task
// (C ed E) scrivono già codice contro di essa in parallelo — allargarla per
// un bisogno puramente interno di auth.Server romperebbe quella garanzia
// senza nessun beneficio per chi la consuma da fuori. Qui invece siamo
// liberi: il costruttore concreto Redis-backed (redisSessionStore, in
// session_store.go) implementa ANCHE pendingStateStore, usando lo stesso
// client Redis e lo stesso prefisso di chiavi ma un namespace diverso
// ("login:" invece di "sess:") — così in produzione (dove sessions è sempre
// un *redisSessionStore) lo stato di login è condiviso correttamente tra più
// istanze del server dietro un load balancer, esattamente come le sessioni.
//
// Se SessionStore iniettato in Server non implementa questa interfaccia
// (es. un fake in-memory nei test), Server ricade su memPendingStore: va
// benissimo per i test (singolo processo) e non deve mai succedere in
// produzione, dove la variabile concreta è sempre il nostro redisSessionStore.
type pendingStateStore interface {
	SavePending(ctx context.Context, id string, p pendingLogin, ttl time.Duration) error
	// TakePending consuma lo stato: una volta letto va rimosso, esattamente
	// come un sid OIDC `state`/`code` non deve poter essere "riusato" per
	// completare due volte lo stesso login (anti-replay).
	TakePending(ctx context.Context, id string) (pendingLogin, error) // store.ErrNotFound se assente/scaduto/già consumato
}

// memPendingStore è l'implementazione di fallback in-memory di
// pendingStateStore, usata quando il SessionStore iniettato in Server non
// offre un backend condiviso (tipicamente nei test, con un fake
// SessionStore). Non adatta a più istanze del server in produzione — ma in
// produzione il SessionStore concreto è sempre redisSessionStore, che
// implementa pendingStateStore direttamente sopra Redis.
type memPendingStore struct {
	mu   sync.Mutex
	data map[string]memPendingEntry
}

type memPendingEntry struct {
	value   pendingLogin
	expires time.Time
}

func newMemPendingStore() *memPendingStore {
	return &memPendingStore{data: make(map[string]memPendingEntry)}
}

func (m *memPendingStore) SavePending(_ context.Context, id string, p pendingLogin, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[id] = memPendingEntry{value: p, expires: time.Now().Add(ttl)}
	return nil
}

func (m *memPendingStore) TakePending(_ context.Context, id string) (pendingLogin, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.data[id]
	delete(m.data, id) // consumato comunque, anche se scaduto: usa-e-getta
	if !ok || time.Now().After(entry.expires) {
		// Riusiamo store.ErrNotFound (l'errore sentinella condiviso di
		// internal/store) invece di definirne uno nuovo locale a questo
		// package: per chi chiama TakePending "assente", "scaduto" e "mai
		// esistito" sono lo stesso caso (errors.Is(err, store.ErrNotFound)),
		// ed è la stessa convenzione già usata da SessionStore.Get e da
		// internal/store/redisstore — coerenza nel resto del progetto,
		// invece di una sentinella diversa per ogni package che fa "get".
		return pendingLogin{}, store.ErrNotFound
	}
	return entry.value, nil
}
