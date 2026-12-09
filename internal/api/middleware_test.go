package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// --- SecurityHeaders -------------------------------------------------------

func TestSecurityHeaders_SetsExpectedHeaders(t *testing.T) {
	mw := SecurityHeaders(SecurityHeadersConfig{HSTS: false})
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	wantHeaders := map[string]string{
		"Referrer-Policy":         "no-referrer",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'",
	}
	for k, want := range wantHeaders {
		if got := rr.Header().Get(k); got != want {
			t.Errorf("header %s = %q, want %q", k, got, want)
		}
	}

	if got := rr.Header().Get("Strict-Transport-Security"); got != "" {
		t.Errorf("Strict-Transport-Security dovrebbe essere assente con HSTS:false, got %q", got)
	}
}

func TestSecurityHeaders_HSTSOnlyWhenEnabled(t *testing.T) {
	mw := SecurityHeaders(SecurityHeadersConfig{HSTS: true})
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	got := rr.Header().Get("Strict-Transport-Security")
	want := "max-age=63072000; includeSubDomains"
	if got != want {
		t.Errorf("Strict-Transport-Security = %q, want %q", got, want)
	}
}

// --- RequestLogger ----------------------------------------------------------

func TestRequestLogger_NeverLeaksRealID(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))

	mw := RequestLogger(logger)
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Registriamo l'handler su un vero mux Go 1.22+ in modo che r.Pattern
	// venga popolato come nel server reale.
	mux := http.NewServeMux()
	mux.Handle("GET /api/secrets/{id}/reveal", handler)

	const secretID = "SEGRETO123"
	req := httptest.NewRequest(http.MethodGet, "/api/secrets/"+secretID+"/reveal", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)

	logOutput := buf.String()

	if strings.Contains(logOutput, secretID) {
		t.Fatalf("il log contiene l'id reale del segreto, viola T11: %s", logOutput)
	}
	if !strings.Contains(logOutput, "/api/secrets/{id}/reveal") {
		t.Errorf("il log dovrebbe contenere il pattern della rotta, got: %s", logOutput)
	}

	var entry map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(logOutput)), &entry); err != nil {
		t.Fatalf("log non è JSON valido: %v (output: %s)", err, logOutput)
	}
	if entry["pattern"] != "GET /api/secrets/{id}/reveal" {
		t.Errorf("campo pattern = %v, want %q", entry["pattern"], "GET /api/secrets/{id}/reveal")
	}
	if entry["method"] != "GET" {
		t.Errorf("campo method = %v, want GET", entry["method"])
	}
	if _, ok := entry["status"]; !ok {
		t.Errorf("campo status assente nel log: %s", logOutput)
	}
}

func TestRequestLogger_StatusLevels(t *testing.T) {
	cases := []struct {
		status    int
		wantLevel string
	}{
		{http.StatusOK, "INFO"},
		{http.StatusNotFound, "WARN"},
		{http.StatusInternalServerError, "ERROR"},
	}

	for _, tc := range cases {
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, nil))

		mw := RequestLogger(logger)
		handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
		}))

		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)

		if !strings.Contains(buf.String(), tc.wantLevel) {
			t.Errorf("status %d: log level atteso %s, got: %s", tc.status, tc.wantLevel, buf.String())
		}
	}
}

// --- Recover -----------------------------------------------------------------

func TestRecover_InterceptsPanicAndReturns500(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))

	mw := Recover(logger)
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	}))

	req := httptest.NewRequest(http.MethodGet, "/panic", nil)
	rr := httptest.NewRecorder()

	// Se il panic non venisse davvero intercettato, questa chiamata
	// farebbe fallire/crashare il test stesso: il solo fatto di
	// arrivare oltre questa riga è già parte della verifica.
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusInternalServerError)
	}

	logOutput := buf.String()
	if !strings.Contains(logOutput, "boom") {
		t.Errorf("il log dovrebbe contenere il valore recuperato dal panic, got: %s", logOutput)
	}
	if !strings.Contains(logOutput, "ERROR") {
		t.Errorf("il panic dovrebbe essere loggato a livello ERROR, got: %s", logOutput)
	}
}

func TestRecover_NoPanicPassesThrough(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))

	mw := Recover(logger)
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))

	req := httptest.NewRequest(http.MethodGet, "/ok", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusTeapot {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusTeapot)
	}
	if buf.Len() != 0 {
		t.Errorf("nessun log atteso in assenza di panic, got: %s", buf.String())
	}
}

// --- Chain ---------------------------------------------------------------

func TestChain_AppliesInOuterToInnerOrder(t *testing.T) {
	var order []string

	tag := func(name string) Middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				order = append(order, name+"-before")
				next.ServeHTTP(w, r)
				order = append(order, name+"-after")
			})
		}
	}

	final := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		order = append(order, "handler")
	})

	handler := Chain(final, tag("A"), tag("B"), tag("C"))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	want := []string{
		"A-before", "B-before", "C-before",
		"handler",
		"C-after", "B-after", "A-after",
	}

	if len(order) != len(want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Errorf("order[%d] = %q, want %q (full: %v)", i, order[i], want[i], order)
		}
	}
}
