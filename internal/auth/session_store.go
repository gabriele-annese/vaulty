package auth

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/gabriele-annese/vaulty/internal/store"
)

// redisSessionStore implementa SessionStore (e, internamente, anche
// pendingStateStore — vedi pending.go) sopra un client Redis condiviso.
//
// Stesso motivo architetturale di internal/store/redisstore: Sigillo può
// girare su più istanze dietro un load balancer, e sia le sessioni sia lo
// stato di login pendente devono essere visibili da TUTTE le istanze, non
// solo da quella che ha gestito la richiesta precedente (/auth/login può
// finire su un'istanza e /auth/callback su un'altra).
type redisSessionStore struct {
	client *redis.Client
	prefix string
}

// NewRedisSessionStore crea un SessionStore Redis-backed. keyPrefix fa da
// namespace (es. "sigillo:auth:"), stesso motivo del prefisso in
// internal/store/redisstore: Redis è spesso condiviso tra più scopi sulla
// stessa istanza, e senza un prefisso dedicato le chiavi di sessione
// potrebbero collidere per caso con quelle usate da internal/store/redisstore
// (segreti) o da qualsiasi altro uso futuro di Redis nel progetto.
func NewRedisSessionStore(client *redis.Client, keyPrefix string) SessionStore {
	return &redisSessionStore{client: client, prefix: keyPrefix}
}

func (r *redisSessionStore) sessionKey(sid string) string { return r.prefix + "sess:" + sid }
func (r *redisSessionStore) pendingKey(id string) string  { return r.prefix + "login:" + id }

// Create genera un sid imprevedibile e salva la sessione con scadenza ttl.
func (r *redisSessionStore) Create(ctx context.Context, s Session, ttl time.Duration) (string, error) {
	sid, err := randomToken(tokenBytes)
	if err != nil {
		return "", err
	}

	// CSRFToken va generato UNA VOLTA alla creazione della sessione (vedi il
	// commento su Session.CSRFToken in types.go): se il chiamante non lo ha
	// già impostato, lo generiamo qui, nel posto che "possiede" il ciclo di
	// vita della sessione — evita che ogni chiamante di Create debba
	// ricordarsi di farlo da sé, e garantisce che non resti mai vuoto.
	if s.CSRFToken == "" {
		tok, err := randomToken(tokenBytes)
		if err != nil {
			return "", err
		}
		s.CSRFToken = tok
	}

	data, err := json.Marshal(s)
	if err != nil {
		return "", err
	}

	// SET semplice, non SetNX come in internal/store/redisstore.Put: lì
	// evitare la sovrascrittura è una garanzia di sicurezza esplicita (l'id
	// è scelto dal server ma la minaccia è un attaccante che ne indovina
	// uno esistente, T4). Qui invece il sid ha 256 bit di CSPRNG (vedi
	// csprng.go) generati da NOI in questa stessa chiamata: la probabilità
	// di collidere con un sid già esistente è trascurabile al punto da non
	// giustificare un retry-loop solo per gestirla, e anche nel caso
	// remotissimo in cui accadesse l'effetto sarebbe "sovrascrivere una
	// sessione il cui sid nessun attaccante avrebbe mai potuto indovinare",
	// non una falla di sicurezza.
	if err := r.client.Set(ctx, r.sessionKey(sid), data, ttl).Err(); err != nil {
		return "", err
	}
	return sid, nil
}

// Get legge e deserializza la sessione. store.ErrNotFound se il sid non
// esiste (mai esistito, scaduto, o cancellato da Delete).
func (r *redisSessionStore) Get(ctx context.Context, sid string) (Session, error) {
	data, err := r.client.Get(ctx, r.sessionKey(sid)).Bytes()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return Session{}, store.ErrNotFound
		}
		return Session{}, err
	}
	var s Session
	if err := json.Unmarshal(data, &s); err != nil {
		return Session{}, err
	}
	return s, nil
}

// Update sovrascrive la sessione esistente PRESERVANDO il TTL residuo.
//
// Scelta implementativa: un singolo comando atomico `SET key value KEEPTTL
// XX` (via client.SetXX con expiration=redis.KeepTTL), non una sequenza
// "leggi il TTL residuo con TTL key, poi SET key value EX quel-ttl": quella
// sequenza avrebbe una finestra di race (il TTL potrebbe scadere, o essere
// cambiato da un'altra richiesta, tra le due operazioni) e costerebbe due
// round-trip di rete invece di uno. KEEPTTL fa fare a Redis esattamente
// "aggiorna il valore, lascia la scadenza come sta" in un solo comando lato
// server — stesso principio di SetNX/GetDel in internal/store/redisstore:
// un comando singolo elimina la finestra di race per definizione.
//
// XX (= "solo se la chiave esiste già") è il motivo per cui usiamo SetXX
// invece di Set: senza XX, un SET con KEEPTTL su una chiave INESISTENTE la
// creerebbe comunque, ma SENZA scadenza (KEEPTTL su una chiave assente
// equivale a "nessun TTL da preservare" lato Redis) — una sessione così
// creata non scadrebbe mai. Con XX, se il sid non esiste più (es. sessione
// già scaduta) il comando non fa nulla e SetXX ritorna false: lo traduciamo
// in store.ErrNotFound, coerente col resto del contratto SessionStore.
func (r *redisSessionStore) Update(ctx context.Context, sid string, s Session) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	set, err := r.client.SetXX(ctx, r.sessionKey(sid), data, redis.KeepTTL).Result()
	if err != nil {
		return err
	}
	if !set {
		return store.ErrNotFound
	}
	return nil
}

// Delete rimuove la sessione (logout). Cancellare un sid già assente non è
// un errore: il risultato finale è lo stesso ("non più presente").
func (r *redisSessionStore) Delete(ctx context.Context, sid string) error {
	return r.client.Del(ctx, r.sessionKey(sid)).Err()
}

// SavePending/TakePending implementano pendingStateStore (vedi pending.go)
// sullo stesso client Redis, in un namespace di chiavi separato
// ("login:" invece di "sess:"): stato di login pendente e sessioni attive
// non devono mai potersi confondere, anche solo per leggibilità quando si
// ispeziona Redis manualmente (es. KEYS "sigillo:auth:*" in debug).
func (r *redisSessionStore) SavePending(ctx context.Context, id string, p pendingLogin, ttl time.Duration) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return r.client.Set(ctx, r.pendingKey(id), data, ttl).Err()
}

func (r *redisSessionStore) TakePending(ctx context.Context, id string) (pendingLogin, error) {
	// GetDel: stessa garanzia atomica "leggi e cancella in un solo comando"
	// già motivata in internal/store/redisstore.Take — qui serve perché lo
	// `state` OIDC è un valore usa-e-getta, non deve poter essere riusato
	// per completare due volte lo stesso login (anti-replay).
	data, err := r.client.GetDel(ctx, r.pendingKey(id)).Bytes()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return pendingLogin{}, store.ErrNotFound
		}
		return pendingLogin{}, err
	}
	var p pendingLogin
	if err := json.Unmarshal(data, &p); err != nil {
		return pendingLogin{}, err
	}
	return p, nil
}
