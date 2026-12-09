package api

import "net/http"

// healthz è un controllo di liveness, non di readiness: risponde senza
// toccare lo store (Redis, ecc.), così segnala "il processo Go è vivo e
// serve richieste" anche quando un backend a valle è irraggiungibile — se
// dipendesse dallo store, un load balancer vedrebbe il processo come morto
// proprio nel momento in cui servirebbe riavviarlo con calma, non di colpo.
func healthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
