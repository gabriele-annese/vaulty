package main

import (
	"context"
	"net/http"
	"os"
	"time"
)

// runHealthcheckAndExit implementa `vaulty --healthcheck`: una sonda HTTP
// locale verso /healthz, pensata per l'istruzione HEALTHCHECK del
// Dockerfile. L'immagine runtime è distroless (nessuna shell, nessun
// curl/wget — vedi deploy/Dockerfile): il binario deve quindi poter
// controllare se stesso, non c'è nient'altro nel container in grado di
// farlo. Intercettata PRIMA di loadConfig() in main(): una sonda di salute
// non deve richiedere tutte le variabili d'ambiente obbligatorie del server
// vero (Postgres/Redis/Keycloak) — le legge al minimo, solo VAULTY_ADDR,
// con lo stesso default di config.go.
//
// os.Exit(0) = sano (200 da /healthz), os.Exit(1) = qualunque altro esito
// (status diverso, timeout, connessione rifiutata): sono le due uscite che
// Docker interpreta come "healthy"/"unhealthy".
func runHealthcheckAndExit() {
	addr := os.Getenv("VAULTY_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	// VAULTY_ADDR è pensato per http.Server.Addr ("" o ":PORTA" = ascolta su
	// tutte le interfacce): per la sonda, che gira nello STESSO container/
	// stesso network namespace del processo da controllare, 127.0.0.1 va
	// sempre bene indipendentemente da come Addr è scritto.
	host := addr
	if host == "" || host[0] == ':' {
		host = "127.0.0.1" + addr
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+host+"/healthz", nil)
	if err != nil {
		os.Exit(1)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		os.Exit(1)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		os.Exit(0)
	}
	os.Exit(1)
}
