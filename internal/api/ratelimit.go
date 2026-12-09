package api

import (
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// RateLimiterConfig descrive un singolo limite: quante richieste al minuto
// sono ammesse "in regime" e quante possono passare in un colpo solo
// (il "burst", cioè la capienza del secchio a token).
type RateLimiterConfig struct {
	RequestsPerMinute float64
	Burst             int
}

// RateLimitConfig raggruppa i due limiti distinti richiesti dalla minaccia T9
// (abuso del servizio): creare un segreto e leggerlo sono operazioni con
// costi/rischi diversi, quindi hanno limiti indipendenti. La creazione è più
// restrittiva (previene lo spam/hosting di contenuti), la lettura più permissiva
// (un destinatario legittimo potrebbe ricaricare la pagina o riprovare dopo un
// errore di rete).
type RateLimitConfig struct {
	Create RateLimiterConfig
	Reveal RateLimiterConfig
}

// visitor abbina a ciascun IP il suo token bucket (*rate.Limiter) e il momento
// dell'ultima richiesta vista. Il timestamp serve solo alla pulizia periodica
// (vedi sotto): non ha nulla a che fare con la logica di rate limiting in sé,
// che è delegata interamente a x/time/rate.
type visitor struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// ipRateLimiter è lo stato condiviso fra tutte le goroutine che servono
// richieste HTTP: ogni IP ha il proprio *rate.Limiter, quindi il traffico di
// un IP non consuma la quota di un altro (bucket indipendenti). La mappa è
// protetta da un mutex perché più richieste concorrenti possono arrivare da
// IP diversi (o dallo stesso IP) in parallelo.
type ipRateLimiter struct {
	mu       sync.Mutex
	visitors map[string]*visitor
	cfg      RateLimiterConfig
}

// cleanupInterval e cleanupMaxIdle governano la goroutine di pulizia: ogni
// cleanupInterval si scandisce la mappa e si eliminano gli IP inattivi da più
// di cleanupMaxIdle. Senza questa pulizia la mappa crescerebbe senza limiti:
// scanner e bot che ruotano IP (o anche solo il normale traffico su un
// servizio a lungo termine) lascerebbero dietro di sé un *rate.Limiter per
// ogni IP visto almeno una volta, per sempre. È un memory leak lento ma reale,
// non un crash immediato: proprio per questo è facile non accorgersene finché
// non si guarda l'uso di memoria dopo settimane di uptime.
const (
	cleanupInterval = 5 * time.Minute
	cleanupMaxIdle  = 10 * time.Minute
)

// getVisitor ritorna il limiter associato a un IP, creandolo al primo
// accesso. Aggiorna sempre lastSeen: è il "tocco" che la goroutine di pulizia
// controlla per decidere se un IP è ancora attivo.
func (l *ipRateLimiter) getVisitor(ip string) *rate.Limiter {
	l.mu.Lock()
	defer l.mu.Unlock()

	v, ok := l.visitors[ip]
	if !ok {
		// rate.Limit è espresso in token al SECONDO, ma il requisito di
		// prodotto (e il contratto in CONTRACTS.md) è in token al MINUTO:
		// dividiamo per 60 per convertire. Esempio: 5 richieste/min diventa
		// un rifornimento di 5/60 token al secondo, cioè un token ogni 12s,
		// con Burst token disponibili subito per gli scatti iniziali.
		limiter := rate.NewLimiter(rate.Limit(l.cfg.RequestsPerMinute/60.0), l.cfg.Burst)
		v = &visitor{limiter: limiter}
		l.visitors[ip] = v
	}
	v.lastSeen = time.Now()
	return v.limiter
}

// cleanupLoop rimuove periodicamente gli IP inattivi. Gira per tutta la vita
// del processo: non c'è un context o un modo elegante per fermarla, perché in
// questa fase il server non ha un percorso di shutdown pulito che la
// richieda. È una semplificazione accettabile ora (il processo intero termina
// insieme alla goroutine); se in futuro servirà uno spegnimento controllato
// (per i test, o per un graceful shutdown in produzione), andrà convertita a
// un ciclo che ascolta anche su un canale/context di cancellazione.
func (l *ipRateLimiter) cleanupLoop() {
	ticker := time.NewTicker(cleanupInterval)
	defer ticker.Stop()

	for range ticker.C {
		cutoff := time.Now().Add(-cleanupMaxIdle)
		l.mu.Lock()
		for ip, v := range l.visitors {
			if v.lastSeen.Before(cutoff) {
				delete(l.visitors, ip)
			}
		}
		l.mu.Unlock()
	}
}

// clientIP estrae l'IP del client da r.RemoteAddr.
//
// Deliberatamente NON leggiamo gli header X-Forwarded-For o X-Real-IP in
// questa fase (D4 in .plan/DECISIONS.md). Questi header hanno senso solo se
// c'è un reverse proxy fidato davanti al server che li imposta lui stesso,
// sovrascrivendo qualunque valore arrivato dal client. In Fase 1 non esiste
// ancora quel proxy (Caddy arriverà in Fase 4): se leggessimo quegli header
// ora, chiunque potrebbe scrivere "X-Forwarded-For: 1.2.3.4" nella propria
// richiesta e farsi assegnare un bucket diverso ogni volta, bypassando
// completamente il rate limiting. r.RemoteAddr invece lo imposta Go stesso
// leggendo la connessione TCP reale: non è falsificabile dal client.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		// RemoteAddr non è nel formato "host:porta" (può succedere in test
		// o con alcuni listener non standard): usiamo il valore grezzo
		// come fallback, meglio che non avere alcun bucket.
		return r.RemoteAddr
	}
	return host
}

// NewIPRateLimiter costruisce un middleware di rate limiting per IP, con un
// *rate.Limiter (token bucket) indipendente per ciascun IP visto. Due
// chiamate a questa funzione con config diverse producono due limiter del
// tutto separati: è così che il chiamante ottiene limiti indipendenti per
// creazione e lettura (NewIPRateLimiter(cfg.Create) / NewIPRateLimiter(cfg.Reveal)).
//
// Il valore di ritorno è un func(http.Handler) http.Handler anonimo. In Go
// questo è assegnabile al tipo nominato Middleware (definito in middleware.go)
// perché i due hanno lo stesso underlying type: non serve importare o
// nominare Middleware qui per restare compatibili con quella firma.
func NewIPRateLimiter(cfg RateLimiterConfig) func(http.Handler) http.Handler {
	l := &ipRateLimiter{
		visitors: make(map[string]*visitor),
		cfg:      cfg,
	}

	// La goroutine di pulizia parte subito e vive quanto il processo (vedi
	// il commento su cleanupLoop sopra per il perché di questa scelta).
	go l.cleanupLoop()

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := clientIP(r)
			limiter := l.getVisitor(ip)

			if !limiter.Allow() {
				// Reserve() ci dice quanto dovremmo aspettare per il
				// prossimo token disponibile: lo usiamo solo per dare al
				// client un'indicazione ragionevole in Retry-After, non per
				// un conteggio esatto al millisecondo (va bene una stima).
				// Cancel() rilascia subito la riserva: non vogliamo
				// consumare un token reale solo per stimare l'attesa, altrimenti
				// penalizzeremmo ulteriormente un client già bloccato.
				res := limiter.Reserve()
				wait := res.Delay()
				res.Cancel()

				seconds := int(wait.Seconds()) + 1 // arrotondo verso l'alto, minimo 1s
				w.Header().Set("Retry-After", strconv.Itoa(seconds))
				writeErr(w, http.StatusTooManyRequests, "troppi tentativi, riprova più tardi")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}
