package auth

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/gabriele-annese/vaulty/internal/store"
)

// writeJSON/writeErr sono helper locali, deliberatamente NON condivisi con
// internal/api (che ha i suoi, identici nello spirito, in secrets.go):
// internal/api non deve dipendere da internal/auth per scrivere una risposta
// JSON, e viceversa — sarebbe un accoppiamento tra due package che altrimenti
// comunicano solo attraverso le interfacce/tipi esplicitamente condivisi
// (SessionStore, Session, SessionFromContext). Duplicare quattro righe di
// http.ResponseWriter è un prezzo accettabile per non creare quella
// dipendenza nella direzione sbagliata.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// RequireSession legge il cookie SessionCookieName, risolve la sessione
// tramite sessions.Get e, se valida, la inserisce nel context con
// withSession perché gli handler successivi (e SessionFromContext) possano
// leggerla. Se il cookie è assente, o sessions.Get fallisce per qualunque
// motivo (store.ErrNotFound o un errore infrastrutturale), risponde 401 con
// un corpo JSON generico — non distinguiamo "cookie assente" da "sessione
// scaduta" da "errore di Redis" nella risposta HTTP: dal punto di vista del
// client sono tutti "non sei autenticato", e distinguerli non aiuterebbe un
// client legittimo (che deve solo rifare login) mentre darebbe informazione
// gratuita a chi sta sondando le rotte.
func RequireSession(sessions SessionStore, logger *slog.Logger) func(http.Handler) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cookie, err := r.Cookie(SessionCookieName)
			if err != nil || cookie.Value == "" {
				writeErr(w, http.StatusUnauthorized, "non autenticato")
				return
			}

			sess, err := sessions.Get(r.Context(), cookie.Value)
			if err != nil {
				if !errors.Is(err, store.ErrNotFound) {
					// Un errore diverso da "non trovato" è anomalo (es.
					// Redis irraggiungibile): vale la pena saperlo lato
					// server, ma il client vede comunque lo stesso 401 di
					// sempre — stesso principio di reveal() in
					// internal/api/secrets.go: mai distinguere nella
					// risposta HTTP, ma non per questo buttare via il
					// segnale lato log.
					logger.Warn("RequireSession: errore anomalo dal session store", "error_type", errorType(err))
				}
				writeErr(w, http.StatusUnauthorized, "non autenticato")
				return
			}

			next.ServeHTTP(w, r.WithContext(withSession(r.Context(), sess)))
		})
	}
}

// errorType ritorna solo il TIPO dinamico dell'errore (es. "*net.OpError"),
// mai err.Error(): un errore proveniente da una dipendenza esterna (qui il
// client Redis) non è un messaggio sotto il nostro controllo, e non c'è
// garanzia che oggi o in una versione futura di quella dipendenza non finisca
// per includere dati sensibili (valori di chiavi, frammenti di payload).
// Loggare solo il tipo basta per la diagnosi (distinguere un timeout da un
// errore di rete) senza correre quel rischio — stesso principio già
// applicato in internal/api/secrets.go.
func errorType(err error) string {
	return fmt.Sprintf("%T", err)
}

// RequireCompanyMember richiede che la sessione nel context (già validata da
// RequireSession) appartenga a un membro dell'azienda (Session.IsCompanyMember).
//
// VINCOLO D'ORDINE: questo middleware DEVE sempre essere composto DOPO
// RequireSession nella Chain (cioè più vicino all'handler finale, o
// equivalentemente: RequireSession deve aver già girato e scritto la
// sessione nel context prima che RequireCompanyMember la legga). Se venisse
// composto prima, o usato senza RequireSession a monte, SessionFromContext
// non troverebbe nulla (ok=false) e qui lo trattiamo come "non autenticato",
// MAI come "autenticato ma non membro" — un bug di composizione della catena
// non deve mai tradursi in un falso permesso.
func RequireCompanyMember() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sess, ok := SessionFromContext(r.Context())
			if !ok {
				// Vedi il commento sul vincolo d'ordine sopra: trattiamo
				// l'assenza di sessione come "non autenticato" (401), non
				// come "autenticato ma non autorizzato" (403) — sono due
				// condizioni diverse e qui non siamo nemmeno certi che la
				// prima si sia verificata.
				writeErr(w, http.StatusUnauthorized, "non autenticato")
				return
			}
			if !sess.IsCompanyMember {
				writeErr(w, http.StatusForbidden, "riservato ai membri dell'azienda")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// csrfHeaderName è l'header applicativo con il token anti-CSRF. Un nome
// personalizzato (non il generico "X-CSRF-Token") non aggiunge sicurezza di
// per sé, ma rende impossibile confondere questo controllo con un
// meccanismo CSRF "standard" di qualche libreria/proxy che potrebbe
// accettarne il nome comune senza la nostra stessa logica di validazione.
const csrfHeaderName = "X-Sigillo-CSRF"

// RequireCSRF implementa un SECONDO strato di difesa CSRF, indipendente da
// SameSite=Lax sul cookie di sessione (vedi il commento su SessionCookieName
// in types.go). Non è l'unica difesa, è difesa in profondità: SameSite=Lax
// copre la maggior parte dei casi "standard" (form POST cross-site), ma non
// protegge da configurazioni di browser legacy, da un subdomain-takeover che
// renderebbe "same-site" un'origine che non dovremmo fidarci, o da CDN/proxy
// che normalizzano gli header dei cookie in modo inatteso. Un controllo
// applicativo che il browser NON invia automaticamente su una richiesta
// cross-site (l'header custom X-Sigillo-CSRF, che richiede JavaScript
// nell'origine corretta per essere impostato, e il controllo esplicito di
// Origin) è una garanzia indipendente da qualunque comportamento dei cookie.
//
// Richiede due condizioni, ENTRAMBE, altrimenti 403:
//  1. l'header X-Sigillo-CSRF è presente ed è uguale, byte per byte, a
//     Session.CSRFToken — confrontati a TEMPO COSTANTE
//     (crypto/subtle.ConstantTimeCompare). Un confronto normale (==, o
//     bytes.Equal) termina al primo byte diverso: un attaccante che potesse
//     misurare con precisione il tempo di risposta (su una rete locale, o
//
// con molte richieste per mediare il rumore) potrebbe in teoria
//
//	   ricostruire il token un byte alla volta. Lo stesso principio di
//	   attenzione ai timing è già nel threat model (T4, sugli id dei
//	   segreti): qui il token è un valore altrettanto sensibile quanto un sid
//	   di sessione, quindi vale lo stesso standard.
//	2. se il browser manda l'header Origin (lo fa per le richieste "non
//	   safe" come POST/PATCH/DELETE), deve essere uguale ad allowedOrigin
//	   (tipicamente Config.PublicBaseURL). Se Origin è assente del tutto
//	   (alcuni client non-browser, o richieste same-origin in certe
//	   condizioni) non lo trattiamo come fallimento da solo: il controllo sul
//	   token CSRF resta comunque obbligatorio ed è lui il controllo
//	   principale.
//
// VINCOLO D'ORDINE: come RequireCompanyMember, deve girare DOPO RequireSession
// (legge la sessione dal context).
func RequireCSRF(allowedOrigin string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sess, ok := SessionFromContext(r.Context())
			if !ok {
				writeErr(w, http.StatusUnauthorized, "non autenticato")
				return
			}

			got := r.Header.Get(csrfHeaderName)
			if got == "" || !constantTimeEqual(got, sess.CSRFToken) {
				writeErr(w, http.StatusForbidden, "token CSRF non valido")
				return
			}

			if origin := r.Header.Get("Origin"); origin != "" && origin != allowedOrigin {
				writeErr(w, http.StatusForbidden, "origine non consentita")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// constantTimeEqual confronta due stringhe byte per byte in tempo costante.
// subtle.ConstantTimeCompare richiede slice della stessa lunghezza
// (altrimenti ritorna 0 immediatamente) — questo di per sé rivela la
// lunghezza del token via timing, ma la lunghezza di CSRFToken è FISSA
// (sempre tokenBytes byte codificati in base64, vedi csprng.go) e quindi non
// è un segreto: non varia in base al valore corretto, quindi non c'è nulla
// da "indovinare" osservando se il confronto fallisce rapidamente per una
// lunghezza sbagliata.
func constantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
