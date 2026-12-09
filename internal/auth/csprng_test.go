package auth

import (
	"encoding/base64"
	"testing"
)

func TestRandomTokenLength(t *testing.T) {
	tok, err := randomToken(tokenBytes)
	if err != nil {
		t.Fatalf("randomToken: errore inatteso: %v", err)
	}
	want := base64.RawURLEncoding.EncodedLen(tokenBytes)
	if len(tok) != want {
		t.Fatalf("lunghezza inattesa: ottenuto %d, atteso %d", len(tok), want)
	}
}

// TestRandomTokenIsUnpredictable non "dimostra" l'entropia statisticamente
// (non è lo scopo di un test unitario), ma verifica il minimo indispensabile
// per accorgersi se il generatore fosse rotto in modo grossolano (es. un
// buffer mai riempito, o sempre uguale): due chiamate consecutive non devono
// mai produrre lo stesso valore.
func TestRandomTokenIsUnpredictable(t *testing.T) {
	a, err := randomToken(tokenBytes)
	if err != nil {
		t.Fatalf("randomToken: errore inatteso: %v", err)
	}
	b, err := randomToken(tokenBytes)
	if err != nil {
		t.Fatalf("randomToken: errore inatteso: %v", err)
	}
	if a == b {
		t.Fatal("due chiamate consecutive a randomToken hanno prodotto lo stesso valore")
	}
}

// NOTA su randomToken/rand.Read e il bug di Fase 1 (newID() in
// internal/api/secrets.go ignorava l'errore di crypto/rand.Read): qui
// controlliamo esplicitamente quell'errore per lo stesso motivo e con lo
// stesso pattern — ma a partire da Go 1.24 (vedi
// https://go.dev/issue/66821, e il commento sopra crypto/rand.Read nella
// toolchain usata da questo modulo, go 1.27) la funzione NON RITORNA PIÙ
// un errore in caso di fallimento del lettore di sistema: se Reader.Read
// fallisce, crypto/rand.Read chiama runtime.fatal e termina il processo
// IRRECUPERABILMENTE, invece di propagare l'errore al chiamante. In altre
// parole: il ramo `if err != nil` in randomToken (come in newID) oggi non
// può più essere raggiunto con un valore non-nil tramite un test — il
// processo sarebbe già morto prima che randomToken possa ritornare.
//
// Non lo testiamo quindi iniettando un rand.Reader che fallisce (lo
// avevamo fatto: il test uccideva l'intero processo `go test`, non solo il
// singolo test, perché runtime.fatal non è recuperabile né con recover()).
// Il controllo dell'errore resta comunque nel codice: è ancora la cosa
// corretta da scrivere (coerenza con newID, portabilità verso una toolchain
// Go più vecchia o un fork di crypto/rand con semantica diversa, e
// documenta l'intento anche se oggi è irraggiungibile), semplicemente non
// è più un ramo verificabile da un test di unità in questa versione di Go.
func TestRandomTokenNeverIgnoresZeroLength(t *testing.T) {
	// Verifica di buon senso alternativa, raggiungibile senza toccare
	// rand.Reader: con nBytes=0 non c'è nulla da leggere, e randomToken non
	// deve comunque andare in panic né ritornare un errore spurio.
	tok, err := randomToken(0)
	if err != nil {
		t.Fatalf("randomToken(0): errore inatteso: %v", err)
	}
	if tok != "" {
		t.Fatalf("randomToken(0): atteso stringa vuota, ottenuto %q", tok)
	}
}
