package vault

import (
	"encoding/json"
	"errors"
	"net/http"
)

// writeJSON/writeErr sono helper locali, deliberatamente NON condivisi con
// internal/api o internal/auth (che hanno i propri, identici nello
// spirito): ognuno di questi package comunica con gli altri solo attraverso
// le interfacce/tipi esplicitamente condivisi (qui: le interfacce Repo e
// auth.Session/auth.SessionFromContext), mai importando funzioni private
// l'uno dall'altro. Duplicare quattro righe di http.ResponseWriter è un
// prezzo accettabile per non creare un accoppiamento nella direzione
// sbagliata.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// decodeJSON decodifica il body in dst, limitando prima la lettura a
// maxBytes (stesso principio di internal/api/secrets.go: un client non deve
// poter saturare la memoria del server mandando un body arbitrariamente
// grande) e rifiutando campi non riconosciuti (DisallowUnknownFields: un
// client che manda campi inattesi è più probabilmente un bug o un tentativo
// di esplorazione dell'API che un uso legittimo, meglio segnalarlo con un
// 400 esplicito che ignorarlo in silenzio). Scrive già la risposta di errore
// e ritorna ok=false in caso di problema, così i chiamanti restano concisi.
func decodeJSON(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeErr(w, http.StatusRequestEntityTooLarge, "payload troppo grande")
			return false
		}
		writeErr(w, http.StatusBadRequest, "JSON non valido")
		return false
	}
	return true
}

// internalErr risponde 500 generico e logga solo il tipo dinamico
// dell'errore quando proviene da una dipendenza esterna non sotto il nostro
// controllo. Per gli errori dei nostri stessi repository (store/pg, i fake
// dei test) logghiamo invece l'errore per intero: sono generati da codice
// di questo progetto, non da una libreria terza che potrebbe in futuro
// includervi dati sensibili senza preavviso (stesso ragionamento già fatto
// in internal/api/secrets.go e internal/auth/middleware.go per i client
// Redis).
func (s *Server) internalErr(w http.ResponseWriter, context string, err error) {
	s.logger.Error(context, "err", err)
	writeErr(w, http.StatusInternalServerError, "errore interno")
}
