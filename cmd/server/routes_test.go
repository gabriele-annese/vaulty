package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// marker risponde con un corpo che identifica se stesso, così un test può
// distinguere "la richiesta ha raggiunto l'handler giusto" da "è caduta sul
// fallback SPA" semplicemente leggendo il corpo — senza bisogno di una vera
// internal/vault o di Postgres/Redis: buildRootMux è puro cablaggio di
// path→handler, non deve sapere nulla di cosa c'è dietro ciascuno.
func marker(name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(name))
	})
}

// TestBuildRootMux_RoutesAllRegisteredPaths è la regressione diretta del
// bug trovato testando il cambio passphrase in un browser vero: PUT
// /api/me/identity/passphrase cadeva silenziosamente sul fallback "ui"
// (che risponde sempre 200) perché "/api/me/identity" era registrato senza
// il pattern-prefisso "/api/me/identity/" gemello. Nessun test esisteva
// prima per questo file (main() fa I/O reale, non era testabile) — questo
// verifica SOLO il cablaggio puro estratto in buildRootMux, per ogni path
// che il frontend reale chiama davvero (vedi web/src/lib/api/*.ts).
func TestBuildRootMux_RoutesAllRegisteredPaths(t *testing.T) {
	root := buildRootMux(rootHandlers{
		api:                    marker("api"),
		auth:                   marker("auth"),
		personalVaultProtected: marker("personal"),
		companyVaultProtected:  marker("company"),
		ui:                     marker("ui"),
	})

	cases := []struct {
		method, path, want string
	}{
		{"POST", "/api/secrets", "api"},
		{"POST", "/api/secrets/abc/reveal", "api"},
		{"GET", "/healthz", "api"},
		{"GET", "/api/me", "auth"},
		{"GET", "/auth/login", "auth"},
		{"GET", "/auth/callback", "auth"},

		// La regressione vera e propria: SENZA la correzione, queste tre
		// finivano tutte su "ui" invece che su "personal".
		{"GET", "/api/me/identity", "personal"},
		{"PUT", "/api/me/identity", "personal"},
		{"PUT", "/api/me/identity/passphrase", "personal"},

		{"GET", "/api/vault/personal", "personal"},
		{"GET", "/api/vault/personal/items/abc", "personal"},
		{"GET", "/api/vault/company", "company"},
		{"GET", "/api/vault/company/members", "company"},
		{"POST", "/api/vault/company/rotate", "company"},

		// Tutto il resto (asset del frontend, rotte client-side di
		// SvelteKit) deve cadere sul fallback SPA, non sparire nel nulla.
		{"GET", "/", "ui"},
		{"GET", "/condividi", "ui"},
		{"GET", "/vault/aziendale", "ui"},
		{"GET", "/_app/immutable/chunks/qualunque.js", "ui"},
	}

	for _, c := range cases {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			req := httptest.NewRequest(c.method, c.path, nil)
			rr := httptest.NewRecorder()
			root.ServeHTTP(rr, req)
			if got := rr.Body.String(); got != c.want {
				t.Fatalf("%s %s: instradato a %q, atteso %q", c.method, c.path, got, c.want)
			}
		})
	}
}
