package store

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound  = errors.New("segreto non trovato")
	ErrExists    = errors.New("id già esistente")
	ErrLastAdmin = errors.New("ultimo amministratore del vault: operazione rifiutata")
)

// Store salva un segreto cifrato in attesa che qualcuno lo legga.
//
// burnAfterRead (Put) decide cosa succede a Take: true (il default scelto
// da internal/api) cancella il segreto alla prima lettura riuscita, come
// sempre fatto finora — ogni lettura successiva trova ErrNotFound. false fa
// restare il segreto leggibile più volte, fino alla scadenza naturale di
// ttl: comodo per un link condiviso con più persone o riletto dallo stesso
// destinatario, ma più rischioso (chi intercetta il link può rileggerlo
// quante volte vuole prima della scadenza) — per questo chi lo richiede lo
// fa esplicitamente (vedi createReq.BurnAfterRead in internal/api/secrets.go),
// non è mai il comportamento implicito.
type Store interface {
	Put(ctx context.Context, id, payload string, ttl time.Duration, burnAfterRead bool) error
	Take(ctx context.Context, id string) (string, error)
}
