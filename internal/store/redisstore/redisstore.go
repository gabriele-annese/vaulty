// Package redisstore implementa store.Store usando Redis come backend
// condiviso al posto della mappa in memoria di store.Memory.
//
// Il motivo per usare Redis non è solo "persistenza": è che in produzione
// Sigillo può girare su più istanze del server (orizzontale), e la garanzia
// di lettura singola (T10 nel threat model) deve valere tra TUTTE le istanze,
// non solo dentro al processo di una. Una mappa in memoria con un mutex
// funziona benissimo con una sola istanza, ma con più istanze ognuna avrebbe
// la sua copia dei dati: due utenti potrebbero "vincere" la stessa lettura
// se finiscono su istanze diverse. Redis è lo stato condiviso che risolve
// questo problema, a patto di usare comandi atomici lato server (vedi sotto).
package redisstore

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/gabriele-annese/vaulty/internal/store"
)

// Store implementa store.Store sopra un client Redis.
type Store struct {
	client *redis.Client
	prefix string // namespacing delle chiavi, es. "sigillo:secret:"
}

// New crea un redisstore.Store a partire da un client già configurato
// (indirizzo, auth, TLS ecc. sono responsabilità di chi costruisce il client,
// non di questo pacchetto).
func New(client *redis.Client) *Store {
	return &Store{
		client: client,
		prefix: "sigillo:secret:",
	}
}

// key applica il prefisso di namespacing all'id del segreto.
//
// Perché un prefisso: Redis è spesso condiviso tra più servizi/scopi
// (cache, code, sessioni...) sulla stessa istanza. Senza un prefisso dedicato
// un id generato da Sigillo potrebbe collidere per puro caso con una chiave
// usata da un'altra parte del sistema, oppure rendere impossibile fare
// pulizia/osservabilità mirata (es. "quante chiavi di Sigillo ci sono?").
func (s *Store) key(id string) string {
	return s.prefix + id
}

// Put salva il payload cifrato associato a id, con scadenza ttl, SOLO se
// l'id non esiste già.
//
// Usiamo client.SetNX, che sul protocollo Redis corrisponde a un singolo
// comando "SET key value NX EX seconds": un solo round-trip di rete,
// eseguito atomicamente dal server Redis (Redis è single-threaded per
// l'esecuzione dei comandi, quindi "singolo comando" implica "nessuna
// finestra di race condition" per definizione).
//
// Sarebbe un errore fare invece una sequenza come "EXISTS key" seguito da
// "SET key value EX seconds": tra i due comandi un'altra richiesta client
// potrebbe intromettersi e creare la chiave, e noi la sovrascriveremmo senza
// accorgercene — esattamente il tipo di race condition che la garanzia
// "Put su id esistente non sovrascrive mai" vuole escludere. SetNX invece è
// un comando unico: NX (= "not exists") fa fallire l'operazione lato server
// se la chiave c'è già, prima che chiunque altro possa interferire.
//
// SetNX ritorna (bool, error): il bool indica se la chiave è STATA
// impostata ora (true = non esisteva ed è stata creata, false = esisteva
// già e non è stata toccata). NON è un booleano "esiste" — occhio a non
// leggerlo al contrario.
func (s *Store) Put(ctx context.Context, id, payload string, ttl time.Duration) error {
	set, err := s.client.SetNX(ctx, s.key(id), payload, ttl).Result()
	if err != nil {
		return err
	}
	if !set {
		// La chiave esisteva già: non l'abbiamo toccata (niente sovrascrittura).
		return store.ErrExists
	}
	return nil
}

// Take legge il payload associato a id e lo cancella da Redis nella stessa
// operazione, restituendo store.ErrNotFound se l'id non esiste (più non
// esiste MAI, perché l'abbiamo appena consumato, oppure perché non è mai
// esistito o è già scaduto).
//
// Usiamo client.GetDel, che corrisponde al comando Redis GETDEL: anche
// questo è UN SOLO comando, eseguito atomicamente dal server. La stessa
// identica garanzia di SetNX, applicata alla lettura: se facessimo "GET key"
// e poi, solo se trovato, "DEL key" come due comandi separati, si riapre
// proprio la finestra di race condition di T10 — due client potrebbero
// entrambi fare GET con successo prima che uno dei due arrivi a fare DEL,
// e leggerebbero lo stesso segreto due volte. Con GETDEL invece Redis
// garantisce che solo UNA richiesta possa effettivamente "vedere" il valore
// e cancellarlo: le richieste concorrenti successive trovano semplicemente
// la chiave già assente.
//
// Non serve quindi WATCH/MULTI (le transazioni Redis): quelle servono per
// comporre PIÙ comandi in modo atomico, ma qui ci basta UN comando che fa
// già tutto da solo — usare MULTI qui sarebbe complessità in più senza
// nessun beneficio di sicurezza aggiuntivo.
//
// GetDel ritorna (string, error). Se la chiave non esiste, l'errore è
// redis.Nil: lo traduciamo in store.ErrNotFound, che è il contratto
// dell'interfaccia Store. Altri errori (rete, timeout, protocollo...) li
// propaghiamo tali e quali: NON sono "segreto non trovato", sono guasti
// infrastrutturali, e il livello sopra (internal/api) decide se e come
// uniformarli nella risposta HTTP — non è compito di questo store nascondere
// la differenza.
func (s *Store) Take(ctx context.Context, id string) (string, error) {
	payload, err := s.client.GetDel(ctx, s.key(id)).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return "", store.ErrNotFound
		}
		return "", err
	}
	return payload, nil
}
