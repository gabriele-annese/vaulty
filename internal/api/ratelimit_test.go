package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// okHandler è l'handler "a valle" usato nei test: risponde sempre 200,
// così possiamo osservare solo l'effetto del middleware di rate limiting.
func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
}

// doRequest simula una richiesta da un dato indirizzo remoto (ip:porta),
// passandola attraverso il middleware mw e ritornando la risposta registrata.
func doRequest(mw func(http.Handler) http.Handler, remoteAddr string) *httptest.ResponseRecorder {
	handler := mw(okHandler())

	req := httptest.NewRequest("POST", "/api/secrets", nil)
	req.RemoteAddr = remoteAddr

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestNewIPRateLimiter_AllowsUpToBurstThenBlocks(t *testing.T) {
	// 60 richieste/min = 1 token/secondo, burst 2: le prime 2 richieste
	// consumano il burst iniziale (disponibile subito), la terza immediata
	// deve essere respinta perché il rifornimento (1 token/s) non ha ancora
	// avuto tempo di maturare.
	mw := NewIPRateLimiter(RateLimiterConfig{RequestsPerMinute: 60, Burst: 2})

	const ip = "1.2.3.4:5555"

	for i := 0; i < 2; i++ {
		rec := doRequest(mw, ip)
		if rec.Code != http.StatusOK {
			t.Fatalf("richiesta %d: atteso 200, ottenuto %d", i+1, rec.Code)
		}
	}

	rec := doRequest(mw, ip)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("terza richiesta: atteso 429, ottenuto %d", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("terza richiesta: atteso header Retry-After presente, assente")
	}
}

func TestNewIPRateLimiter_IndependentBucketsPerIP(t *testing.T) {
	// Un IP che esaurisce il proprio burst non deve influenzare un IP diverso:
	// ogni IP ha il proprio *rate.Limiter in mappa.
	mw := NewIPRateLimiter(RateLimiterConfig{RequestsPerMinute: 60, Burst: 1})

	const ipA = "10.0.0.1:1111"
	const ipB = "10.0.0.2:2222"

	// ipA esaurisce subito il suo burst (1 token).
	if rec := doRequest(mw, ipA); rec.Code != http.StatusOK {
		t.Fatalf("ipA prima richiesta: atteso 200, ottenuto %d", rec.Code)
	}
	if rec := doRequest(mw, ipA); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("ipA seconda richiesta: atteso 429, ottenuto %d", rec.Code)
	}

	// ipB non è mai stato usato: deve avere il suo bucket pieno, indipendente
	// da quello (ora vuoto) di ipA.
	if rec := doRequest(mw, ipB); rec.Code != http.StatusOK {
		t.Fatalf("ipB prima richiesta: atteso 200, ottenuto %d (penalizzato dal traffico di ipA?)", rec.Code)
	}
}

func TestNewIPRateLimiter_RefillsOverTime(t *testing.T) {
	// Rate molto alto (600 richieste/min = 10 token/secondo) così il
	// rifornimento di un singolo token è quasi immediato: il test resta
	// veloce e deterministico senza bisogno di un clock iniettabile.
	mw := NewIPRateLimiter(RateLimiterConfig{RequestsPerMinute: 600, Burst: 1})

	const ip = "9.9.9.9:4444"

	if rec := doRequest(mw, ip); rec.Code != http.StatusOK {
		t.Fatalf("prima richiesta: atteso 200, ottenuto %d", rec.Code)
	}
	if rec := doRequest(mw, ip); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("seconda richiesta immediata: atteso 429, ottenuto %d", rec.Code)
	}

	// A 10 token/s, un nuovo token matura dopo 100ms: aspettiamo un po' di
	// margine per non essere fragili su CI lenta.
	time.Sleep(150 * time.Millisecond)

	if rec := doRequest(mw, ip); rec.Code != http.StatusOK {
		t.Fatalf("richiesta dopo attesa: atteso 200 (token ricaricato), ottenuto %d", rec.Code)
	}
}
