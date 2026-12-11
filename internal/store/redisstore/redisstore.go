// Package redisstore implementa store.Store usando Redis come backend
// condiviso al posto della mappa in memoria di store.Memory.
//
// Il motivo per usare Redis non è solo "persistenza": è che in produzione
// Vaulty può girare su più istanze del server (orizzontale), e la garanzia
// di lettura singola (T10 nel threat model) deve valere tra TUTTE le istanze,
// non solo dentro al processo di una. Una mappa in memoria con un mutex
// funziona benissimo con una sola istanza, ma con più istanze ognuna avrebbe
// la sua copia dei dati: due utenti potrebbero "vincere" la stessa lettura
// se finiscono su istanze diverse. Redis è lo stato condiviso che risolve
// questo problema, a patto di usare comandi atomici lato server (vedi sotto).
package redisstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/gabriele-annese/vaulty/internal/store"
)

// Store implementa store.Store sopra un client Redis.
type Store struct {
	client *redis.Client
	prefix string // namespacing delle chiavi, es. "vaulty:secret:"
}

// envelope è ciò che finisce DAVVERO come valore Redis sotto key(id): non il
// payload nudo come nella versione precedente, ma payload+flag insieme —
// serve a Take per sapere, con una sola lettura, se questo segreto va
// cancellato ora o può restare leggibile fino alla scadenza (vedi il
// commento su Store.Put in internal/store/store.go). Il JSON resta privato
// a questo file: dall'esterno lo store continua a restituire solo il
// payload, mai l'involucro.
type envelope struct {
	Payload string `json:"payload"`
	Burn    bool   `json:"burn"`
}

// takeScript implementa Take in UN SOLO comando atomico lato server (stessa
// garanzia di GETDEL usato nella versione precedente, vedi il commento
// esteso su Take sotto): legge il valore, lo decodifica, e cancella la
// chiave SOLO se l'involucro ha burn=true. redis.NewScript gestisce da solo
// la cache EVALSHA/fallback EVAL — non dobbiamo occuparcene qui.
var takeScript = redis.NewScript(`
local v = redis.call('GET', KEYS[1])
if v == false then
	return false
end
local decoded = cjson.decode(v)
if decoded.burn then
	redis.call('DEL', KEYS[1])
end
return v
`)

// New crea un redisstore.Store a partire da un client già configurato
// (indirizzo, auth, TLS ecc. sono responsabilità di chi costruisce il client,
// non di questo pacchetto).
func New(client *redis.Client) *Store {
	return &Store{
		client: client,
		prefix: "vaulty:secret:",
	}
}

// key applica il prefisso di namespacing all'id del segreto.
//
// Perché un prefisso: Redis è spesso condiviso tra più servizi/scopi
// (cache, code, sessioni...) sulla stessa istanza. Senza un prefisso dedicato
// un id generato da Vaulty potrebbe collidere per puro caso con una chiave
// usata da un'altra parte del sistema, oppure rendere impossibile fare
// pulizia/osservabilità mirata (es. "quante chiavi di Vaulty ci sono?").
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
//
// Il valore scritto non è il payload nudo ma envelope{Payload, Burn}
// serializzato in JSON (vedi sopra): Take deve poter decidere se cancellare
// la chiave SENZA un secondo round-trip per andare a leggere altrove il
// flag burnAfterRead, quindi il flag viaggia insieme al payload nello
// stesso valore Redis.
func (s *Store) Put(ctx context.Context, id, payload string, ttl time.Duration, burnAfterRead bool) error {
	data, err := json.Marshal(envelope{Payload: payload, Burn: burnAfterRead})
	if err != nil {
		return fmt.Errorf("redisstore: serializzazione envelope: %w", err)
	}
	set, err := s.client.SetNX(ctx, s.key(id), data, ttl).Result()
	if err != nil {
		return err
	}
	if !set {
		// La chiave esisteva già: non l'abbiamo toccata (niente sovrascrittura).
		return store.ErrExists
	}
	return nil
}

// Take legge il payload associato a id, e lo cancella da Redis SOLO se era
// stato salvato con burnAfterRead=true (il default, vedi Store.Put in
// internal/store/store.go) — altrimenti resta leggibile da chiunque abbia
// il link finché non scade naturalmente (il TTL impostato da SetNX in Put
// continua a valere invariato, Take non lo tocca). store.ErrNotFound se
// l'id non esiste: mai esistito, già consumato da una lettura precedente
// (solo per i segreti "a lettura unica"), o scaduto.
//
// takeScript (sopra) esegue GET+decodifica+DEL-condizionale in UN SOLO
// comando EVAL, eseguito atomicamente dal server Redis: la stessa identica
// garanzia che prima otteneva GETDEL in un solo comando, applicata qui con
// una condizione in più. Se facessimo "GET key" e poi, solo se
// decoded.Burn, "DEL key" come due comandi Go separati, si riapre la
// finestra di race condition di T10: due richieste concorrenti potrebbero
// entrambe superare il GET prima che una delle due arrivi al DEL, e
// leggerebbero lo stesso segreto "a lettura unica" due volte. Lo script è
// invece un'unica unità di esecuzione lato server, Redis è single-threaded
// per l'esecuzione dei comandi (e degli script): nessuna altra richiesta
// può intromettersi a metà.
//
// Script.Run ritorna (any, error). Lo script Lua ritorna `false` quando la
// chiave non esiste (GET fallito): go-redis traduce un `false` Lua in un
// reply nil, che arriva qui come redis.Nil — lo mappiamo su
// store.ErrNotFound, lo stesso contratto di sempre. Altri errori (rete,
// timeout, protocollo, o un envelope corrotto che fallisce la decodifica
// Go) li propaghiamo tali e quali: NON sono "segreto non trovato", sono
// guasti anomali, e il livello sopra (internal/api) decide se e come
// uniformarli nella risposta HTTP.
func (s *Store) Take(ctx context.Context, id string) (string, error) {
	res, err := takeScript.Run(ctx, s.client, []string{s.key(id)}).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return "", store.ErrNotFound
		}
		return "", err
	}
	raw, ok := res.(string)
	if !ok {
		return "", fmt.Errorf("redisstore: risposta inattesa dallo script take: %T", res)
	}
	var env envelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return "", fmt.Errorf("redisstore: envelope non decodificabile: %w", err)
	}
	return env.Payload, nil
}
