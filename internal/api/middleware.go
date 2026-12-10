package api

import (
	"log/slog"
	"net/http"
	"time"
)

// Middleware è il tipo base per tutte le funzioni che avvolgono un
// http.Handler per aggiungere comportamento trasversale (header, log,
// rate limiting, recovery...). Tenerlo come tipo nominato (invece di usare
// solo la firma inline ovunque) rende le firme delle funzioni più leggibili
// e permette a Chain di accettarle in modo omogeneo.
type Middleware func(http.Handler) http.Handler

// Chain applica le middleware a h nell'ordine in cui vengono passate: la
// prima della lista è la più ESTERNA, cioè vede la richiesta per prima e la
// risposta per ultima (come uno strato di cipolla attorno all'handler
// finale). Per ottenere questo effetto dobbiamo avvolgere in ordine
// INVERSO: se avvolgessimo nello stesso ordine in cui sono passate,
// l'ultima della lista finirebbe più esterna e l'ordine percepito da chi
// chiama Chain(h, A, B, C) sarebbe rovesciato rispetto a quanto scritto.
func Chain(h http.Handler, mw ...Middleware) http.Handler {
	for i := len(mw) - 1; i >= 0; i-- {
		h = mw[i](h)
	}
	return h
}

// SecurityHeadersConfig controlla quali header di sicurezza aggiungere.
type SecurityHeadersConfig struct {
	// HSTS va impostato a true SOLO quando il server è effettivamente
	// servito dietro TLS reale (fase successiva, dietro Caddy). Di
	// default è false perché Strict-Transport-Security è una promessa
	// al browser: "da ora in poi parlami sempre e solo in HTTPS, per i
	// prossimi N secondi, anche per i sottodomini". Se la mandassimo
	// mentre il server è ancora in HTTP semplice (es. in sviluppo, o
	// dietro un reverse proxy che termina TLS diversamente), il browser
	// la memorizzerebbe comunque e si rifiuterebbe poi di contattare in
	// chiaro un host che in quel momento non ha TLS affatto, rompendo
	// l'accesso in modo silenzioso e difficile da diagnosticare. Meglio
	// quindi che sia un opt-in esplicito, attivato solo quando siamo
	// certi che TLS è davvero presente end-to-end.
	HSTS bool

	// CSP sovrascrive la policy di default se non vuota. Esiste da quando
	// lo stesso processo Go ha iniziato a servire anche il frontend
	// (Fase 3, internal/webui): quella parte NON può usare "default-src
	// 'none'" (bloccherebbe il caricamento stesso dell'app), quindi serve
	// poter passare una policy diversa senza toccare i call-site esistenti
	// (create/reveal dell'API, auth) che restano implicitamente sulla
	// policy di default — vedi DefaultUICSP sotto per la policy usata dal
	// frontend, e D16 in .plan/DECISIONS.md per il perché vive qui e non
	// in internal/webui.
	CSP string
}

// UICSP costruisce la policy usata per servire il frontend statico
// (internal/webui): a differenza dell'API (default-src 'none', nessuna
// risorsa da eseguire/renderizzare), qui 'self' è corretto perché esiste
// davvero del contenuto "self" da permettere — script/stili/immagini
// servite dallo stesso processo, mai da un CDN o da un dominio terzo (il
// brief lo richiede esplicitamente: niente unsafe-inline/unsafe-eval,
// niente CDN, font self-hosted o di sistema). object-src/base-uri a 'none'
// e form-action 'self' sono difesa in profondità aggiuntiva, non richieste
// dal funzionamento dell'app ma a costo zero.
//
// scriptHashes (da webui.ShellScriptHashes(), tipicamente una stringa tipo
// "'sha256-AbCd…'") è OBBLIGATORIO in pratica, non opzionale: SvelteKit
// avvia sempre l'app con uno script inline nello shell HTML (il bootstrap
// che importa i moduli reali, generato da SvelteKit stesso, non da questo
// progetto — non esiste un'opzione per spostarlo in un file esterno). Senza
// gli hash corrispondenti in script-src, un `script-src 'self'` rigido
// blocca SILENZIOSAMENTE quello script e l'intera app resta una pagina
// bianca — bug reale trovato testando l'app in un browser vero (nessuno dei
// controlli automatici — go build/vet, npm run check/build, vitest — lo
// intercetta, perché nessuno di questi esegue davvero l'enforcement della
// CSP di un browser). Se scriptHashes è vuota (es. il placeholder di
// bootstrap, senza script), la policy resta comunque valida: significa solo
// che quella pagina non ha script inline da permettere.
//
// 'wasm-unsafe-eval' — SECONDO bug trovato nello stesso modo (solo
// testando in un browser vero, mai dai controlli automatici): `hash-wasm`
// (Argon2id per la passphrase del vault, vedi web/src/lib/crypto/vault.ts)
// compila un modulo WebAssembly a runtime con `WebAssembly.compile`, e
// QUALUNQUE compilazione WASM — anche la più innocua — richiede questo
// permesso in `script-src`, non è un'eccezione per questo progetto. È
// deliberatamente un permesso DIVERSO e più stretto di `'unsafe-eval'`
// (introdotto apposta nello spec CSP per questo caso d'uso): continua a
// vietare `eval()`/`new Function()`/stringhe eseguite come codice JS, i
// vettori di XSS che la CSP vuole davvero bloccare — permette SOLO la
// compilazione di moduli WebAssembly, che non eseguono mai stringhe come
// codice.
func UICSP(scriptHashes string) string {
	scriptSrc := "script-src 'self' 'wasm-unsafe-eval'"
	if scriptHashes != "" {
		scriptSrc += " " + scriptHashes
	}
	return "default-src 'self'; " + scriptSrc + "; style-src 'self'; " +
		"img-src 'self'; font-src 'self'; connect-src 'self'; object-src 'none'; " +
		"base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
}

// SecurityHeaders imposta gli header HTTP di difesa "passiva" su ogni
// risposta. In questa fase il servizio è una pura API JSON: non serve mai
// pagine HTML, non esegue mai script nel contesto del browser per conto
// proprio. Per questo la CSP più corretta è la più restrittiva possibile
// (default-src 'none'): non esiste nessuna risorsa "self" (nessun file
// statico, nessuno script) che valga la pena permettere, quindi usare
// 'self' sarebbe comunque più permissivo del necessario e darebbe un falso
// senso di dover "lasciare qualcosa aperto". Se in futuro questo stesso
// processo servirà anche il frontend statico, la CSP andrà rivista insieme
// a T6 del threat model.
func SecurityHeaders(cfg SecurityHeadersConfig) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()

			// Referrer-Policy: no-referrer — il link di un segreto contiene
			// l'id (e, lato frontend, la chiave nel fragment) nell'URL. Se il
			// browser seguisse un link in uscita da questa pagina e mandasse
			// l'URL corrente come Referer, l'id (o peggio) finirebbe su un
			// server terzo. Niente referrer, mai (vedi T2 nel threat model).
			h.Set("Referrer-Policy", "no-referrer")

			// X-Content-Type-Options: nosniff — impedisce al browser di
			// "indovinare" un Content-Type diverso da quello dichiarato
			// dal server (es. interpretare una risposta JSON come HTML
			// eseguibile). Rilevante soprattutto per T12 (file malevoli
			// condivisi): il MIME dichiarato dal client non è fidato, e
			// non vogliamo che un browser lo reinterpreti da solo.
			h.Set("X-Content-Type-Options", "nosniff")

			// Content-Security-Policy: niente di niente, a meno che il
			// chiamante non abbia passato una policy diversa in cfg.CSP
			// (vedi DefaultUICSP: il frontend ne ha bisogno, un'API JSON
			// pura no). 'none' impedisce anche che qualcuno la incapsuli
			// in un iframe (protezione in profondità, anche se qui non ci
			// sono pagine da "clickjackare").
			csp := cfg.CSP
			if csp == "" {
				csp = "default-src 'none'; frame-ancestors 'none'"
			}
			h.Set("Content-Security-Policy", csp)

			if cfg.HSTS {
				// max-age=63072000 (2 anni) + includeSubDomains è il
				// valore "da manuale" per un sito che vuole essere
				// precaricabile nelle HSTS preload list dei browser.
				h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
			}

			next.ServeHTTP(w, r)
		})
	}
}

// statusRecorder avvolge un http.ResponseWriter per intercettare il codice
// di stato che l'handler sottostante decide di scrivere. http.ResponseWriter
// non espone un metodo per "leggere" lo status già scritto: l'unico modo
// per saperlo è intercettare la chiamata a WriteHeader prima che arrivi al
// ResponseWriter reale.
type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.wroteHeader = true
	r.ResponseWriter.WriteHeader(code)
}

// Write, se chiamato senza una precedente WriteHeader esplicita, fa scrivere
// a net/http uno status 200 implicito: replichiamo qui la stessa regola per
// tenere lo status registrato coerente con quello davvero inviato al client.
func (r *statusRecorder) Write(b []byte) (int, error) {
	if !r.wroteHeader {
		r.status = http.StatusOK
		r.wroteHeader = true
	}
	return r.ResponseWriter.Write(b)
}

// RequestLogger registra, per ogni richiesta completata, SOLO metadati non
// sensibili: pattern di rotta, metodo, status, durata.
//
// Usiamo deliberatamente r.Pattern (il pattern registrato nel mux di
// net/http, disponibile da Go 1.22, es. "POST /api/secrets/{id}/reveal") e
// MAI r.URL.Path. r.URL.Path contiene i valori reali dei parametri — in
// particolare l'id del segreto — e loggarlo violerebbe direttamente la
// garanzia T11 del threat model ("nessun log di body, query string o id
// reale; solo id troncati, codici di stato, tempi"). Il pattern invece è
// sempre lo stesso template statico, indipendentemente dalla richiesta, e
// quindi non rivela nulla sul segreto specifico coinvolto.
func RequestLogger(logger *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w}

			next.ServeHTTP(rec, r)

			duration := time.Since(start)
			status := rec.status
			if !rec.wroteHeader {
				// L'handler non ha mai scritto nulla (raro, ma possibile
				// per risposte vuote): net/http si comporta come se fosse
				// stato scritto 200 OK.
				status = http.StatusOK
			}

			pattern := r.Pattern
			if pattern == "" {
				// Richieste che non hanno fatto match con nessuna rotta
				// registrata (es. 404 su un path arbitrario): r.Pattern è
				// vuoto in quel caso. Usiamo un segnaposto fisso invece di
				// cadere su r.URL.Path, che per definizione non è un
				// template e potrebbe contenere dati sensibili se un
				// client indovina/costruisce un path simile a uno reale.
				pattern = "(no route)"
			}

			attrs := []any{
				"pattern", pattern,
				"method", r.Method,
				"status", status,
				"duration_ms", duration.Milliseconds(),
			}

			switch {
			case status >= 500:
				logger.Error("http request", attrs...)
			case status >= 400:
				logger.Warn("http request", attrs...)
			default:
				logger.Info("http request", attrs...)
			}
		})
	}
}

// Recover intercetta eventuali panic risalenti dall'handler sottostante.
// Senza questo middleware, un panic in un singolo handler farebbe crashare
// l'intero goroutine della richiesta: net/http.Server lo recupera già a
// livello di connessione (quindi il processo non muore), ma il client si
// troverebbe la connessione chiusa brutalmente senza nessuna risposta, e noi
// non avremmo nessuna traccia del problema nei log.
//
// Come per RequestLogger, logghiamo r.Pattern e non r.URL.Path: anche in un
// log di errore non vogliamo far fuoriuscire l'id di un segreto (T11).
func Recover(logger *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					pattern := r.Pattern
					if pattern == "" {
						pattern = "(no route)"
					}
					logger.Error("panic recovered",
						"pattern", pattern,
						"method", r.Method,
						"panic", rec,
					)

					// Se l'handler aveva già scritto (parte del)la
					// risposta prima del panic, questa seconda
					// WriteHeader non ha alcun effetto dannoso: net/http
					// si limita a stampare un warning "superfluous
					// response.WriteHeader call" sullo stderr del
					// processo, non genera un secondo crash né corrompe
					// la risposta già inviata. È quindi sempre sicuro
					// tentare di rispondere qui, anche senza sapere in
					// che stato fosse rimasta la risposta.
					w.Header().Set("Content-Type", "application/json; charset=utf-8")
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte(`{"error":"internal server error"}`))
				}
			}()

			next.ServeHTTP(w, r)
		})
	}
}
