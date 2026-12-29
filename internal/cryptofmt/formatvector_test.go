// Package cryptofmt NON è una libreria crittografica applicativa.
//
// Esiste solo per verificare, con test automatici, che il formato descritto
// in docs/FORMAT.md sia implementato correttamente — sia qui in Go (per
// documentazione/confronto) sia, soprattutto, che i test vector condivisi
// con il client TypeScript (web/src/lib/crypto/crypto.ts) producano
// esattamente gli stessi byte su entrambi i lati.
//
// Perché un backend "zero-knowledge" contiene codice AES-GCM?
// Il server Go di Vaulty NON decifra MAI nulla in produzione: riceve e
// restituisce sempre byte opachi (vedi docs/FORMAT.md, sezione "Principi" —
// "La cifratura avviene solo sul client. Il server riceve e restituisce
// byte opachi."). Questo package non viene importato da nessun altro
// package applicativo (cmd/server, internal/...): è un pacchetto di SOLO
// TEST, isolato apposta, che usa esclusivamente la standard library di Go
// (crypto/aes, crypto/cipher, encoding/base64) per avere un'implementazione
// di riferimento indipendente con cui controllare i test vector del
// documento di formato. Non esporta alcun simbolo (tutto minuscolo): non è
// un'API da richiamare altrove, è "carta e penna" per verificare la specifica.
package cryptofmt

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
)

// --- Costanti del test vector, da docs/FORMAT.md ("Test vector") ---

const (
	testKeyHex   = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
	testNonceHex = "000102030405060708090a0b"
	testAAD      = "vaulty/v1"

	vector1Plain   = `{"t":"text","d":"ciao"}`
	vector1Payload = "v1.AAECAwQFBgcICQoLPCCiOf_Htn71NbWnk41aV6G17lWfWSL-749AtRfqvA4u-PTSHHyh"

	vector2Plain   = `{"t":"text","d":"password: S3gr3t0!"}`
	vector2Payload = "v1.AAECAwQFBgcICQoLPCCiOf_Htn71NbWnk41aV6Gm5keDDDAOXF3F1i4OcoF1II_e0saw2oymYcrbITfDbPAx6R8"

	// Vettori 3 e 4: le varianti applicative nate con la condivisione diretta
	// dal vault (D41) — una credenziale e una raccolta di più voci.
	// L'INVOLUCRO NON CAMBIA: stesso prefisso "v1.", stesso AES-256-GCM,
	// stessa AAD "vaulty/v1" — cambia solo il JSON che ci sta dentro, ed è
	// esattamente ciò che questi due vettori dimostrano. Se avessero avuto
	// bisogno di un involucro diverso, sarebbero stati un formato "v2".
	vector3Plain   = `{"t":"credential","title":"Acme","username":"mario","password":"S3gr3t0!","url":"https://acme.example","note":""}`
	vector3Payload = "v1.AAECAwQFBgcICQoLPCCiOf_HoWnoJfLlxYAZAaH6pUCZDzMZGl3HxH4EZZAtMtuPyrN8-RnBXdeq6klKhzZCoXimwqlM4EVrfMHPzKMPoQjgpRZAPniIG53jLNIa4r0WBhBpR9Kc_aEd3tz1qpUpisFj5Djwc0rXak8DXcdrQpRes0vMiU1IWBxSqpGW"

	vector4Plain   = `{"t":"bundle","items":[{"t":"credential","title":"Acme","username":"mario","password":"S3gr3t0!","url":"https://acme.example","note":""},{"t":"text","d":"ciao"}]}`
	vector4Payload = "v1.AAECAwQFBgcICQoLPCCiOf_HoG7jJfvuk8VaBPez6kfSQQQHGhPHvz8KctdldcCIxqB-uliGC4T8600a1Hsh7jezgfYd4ll8ao2Ug5Ue_Fi-sFQIc3aGTJ_ufZtP5bsGVFlxO86a7P8MwJiv59oslMhj8jj2aErCO08OUNsED87NoF37II87qKDKTGDUJmXkjvXpLiSaatUf4G62U4yXFxkz92i2fYsem73Lk87qZ0544IxsUOjcazNuFgk8TA"

	// Dimensioni fisse del formato v1 (docs/FORMAT.md): nonce 12 byte,
	// tag GCM 16 byte. Qualunque payload più corto di questo, dopo la
	// decodifica base64url, non può nemmeno contenere nonce+tag, quindi
	// va rifiutato PRIMA di provare a decifrare.
	nonceLen = 12
	tagLen   = 16
	minLen   = nonceLen + tagLen // 28 byte: nonce + tag, zero byte di ciphertext
)

// prefix è il prefisso di versione in chiaro del formato v1.
// "Il prefisso v1. è in chiaro e serve solo a scegliere il decoder." (FORMAT.md)
const prefix = "v1."

// erroreTest identifica le categorie di fallimento che vogliamo poter
// distinguere nei test, senza pretendere di replicare i messaggi
// dell'implementazione TypeScript: qui serve solo capire QUALE controllo
// ha fatto scattare il rifiuto.
type erroreTest string

const (
	errVersioneNonSupportata erroreTest = "versione non supportata"
	errPayloadNonValido      erroreTest = "payload non valido"
	errAutenticazione        erroreTest = "errore di autenticazione GCM"
)

// vaultyError incapsula la categoria di errore per i test negativi.
type vaultyError struct {
	kind erroreTest
	err  error
}

func (e *vaultyError) Error() string {
	if e.err != nil {
		return string(e.kind) + ": " + e.err.Error()
	}
	return string(e.kind)
}

// sealVettore cifra plaintext con AES-256-GCM usando key/nonce/aad fissi e
// restituisce il payload "v1.<base64url(nonce||ciphertext||tag)>".
//
// Nota: cipher.AEAD.Seal(dst, nonce, plaintext, aad) in Go accoda il tag
// di autenticazione (16 byte) in coda al ciphertext — esattamente il
// comportamento richiesto dal formato ("Tag di autenticazione: 16 byte,
// accodato al ciphertext, comportamento standard di Web Crypto e Go").
// Quindi out := gcm.Seal(nil, nonce, plaintext, aad) è già "ciphertext||tag".
func sealVettore(key, nonce []byte, aad string, plaintext []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(nonce) != gcm.NonceSize() {
		return "", &vaultyError{kind: errPayloadNonValido, err: nil}
	}

	ciphertextConTag := gcm.Seal(nil, nonce, plaintext, []byte(aad))

	buf := make([]byte, 0, len(nonce)+len(ciphertextConTag))
	buf = append(buf, nonce...)
	buf = append(buf, ciphertextConTag...)

	return prefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

// openVettore esegue il percorso inverso: valida il prefisso, decodifica il
// base64url, controlla la lunghezza minima e infine chiama gcm.Open.
// È la logica "minima" richiesta dal task — vive solo in questo file di
// test, non è pensata per essere riusata da codice applicativo.
func openVettore(key []byte, aad string, payload string) ([]byte, error) {
	// 1. Controllo esplicito del prefisso di versione, PRIMA di qualunque
	// tentativo di decodifica/decifratura (FORMAT.md: "Payload con
	// prefisso diverso da v1. -> errore versione non supportata").
	if !strings.HasPrefix(payload, prefix) {
		return nil, &vaultyError{kind: errVersioneNonSupportata}
	}

	raw, err := base64.RawURLEncoding.DecodeString(payload[len(prefix):])
	if err != nil {
		return nil, &vaultyError{kind: errPayloadNonValido, err: err}
	}

	// 2. Controllo esplicito della lunghezza minima PRIMA di invocare
	// gcm.Open: un payload più corto di nonce+tag non può essere valido,
	// a prescindere da GCM (FORMAT.md: "Payload più corto di 12+16 byte
	// dopo la decodifica -> errore payload non valido").
	if len(raw) < minLen {
		return nil, &vaultyError{kind: errPayloadNonValido}
	}

	nonce := raw[:nonceLen]
	ciphertextConTag := raw[nonceLen:]

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	plaintext, err := gcm.Open(nil, nonce, ciphertextConTag, []byte(aad))
	if err != nil {
		// 3. Qualunque fallimento di autenticazione GCM (AAD errata,
		// tamper sul ciphertext/tag, chiave errata, ...) arriva qui.
		return nil, &vaultyError{kind: errAutenticazione, err: err}
	}
	return plaintext, nil
}

func decodeHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("hex non valido %q: %v", s, err)
	}
	return b
}

// TestVettoriCifratura verifica che cifrare i plaintext dei test vector con
// chiave/nonce/AAD fissi produca BYTE PER BYTE il payload atteso dal
// documento di formato. Se questo test fallisce, l'interpretazione del
// formato (ordine nonce||ciphertext||tag, AAD, encoding) non è quella
// condivisa col client TypeScript.
func TestVettoriCifratura(t *testing.T) {
	key := decodeHex(t, testKeyHex)
	nonce := decodeHex(t, testNonceHex)

	casi := []struct {
		nome    string
		plain   string
		attesoV string
	}{
		{"vettore1", vector1Plain, vector1Payload},
		{"vettore2", vector2Plain, vector2Payload},
		{"vettore3_credenziale", vector3Plain, vector3Payload},
		{"vettore4_raccolta", vector4Plain, vector4Payload},
	}

	for _, c := range casi {
		t.Run(c.nome, func(t *testing.T) {
			got, err := sealVettore(key, nonce, testAAD, []byte(c.plain))
			if err != nil {
				t.Fatalf("sealVettore ha fallito inaspettatamente: %v", err)
			}
			if got != c.attesoV {
				t.Fatalf("payload cifrato non corrisponde al test vector di FORMAT.md:\n  atteso: %s\n  ottenuto: %s", c.attesoV, got)
			}
		})
	}
}

// TestVettoriDecifratura fa il percorso inverso: parte dal payload atteso
// (copiato da docs/FORMAT.md) e verifica che decifrarlo con la stessa
// chiave/nonce/AAD produca ESATTAMENTE il JSON atteso, byte per byte
// (incluse le assenza di spazi richieste dal formato: "serializzato senza
// spazi").
func TestVettoriDecifratura(t *testing.T) {
	key := decodeHex(t, testKeyHex)

	casi := []struct {
		nome    string
		payload string
		plain   string
	}{
		{"vettore1", vector1Payload, vector1Plain},
		{"vettore2", vector2Payload, vector2Plain},
		{"vettore3_credenziale", vector3Payload, vector3Plain},
		{"vettore4_raccolta", vector4Payload, vector4Plain},
	}

	for _, c := range casi {
		t.Run(c.nome, func(t *testing.T) {
			got, err := openVettore(key, testAAD, c.payload)
			if err != nil {
				t.Fatalf("openVettore ha fallito inaspettatamente: %v", err)
			}
			if !bytes.Equal(got, []byte(c.plain)) {
				t.Fatalf("plaintext decifrato non corrisponde al test vector di FORMAT.md:\n  atteso:   %q\n  ottenuto: %q", c.plain, string(got))
			}
		})
	}
}

// TestCasoNegativo_AADSbagliata verifica che decifrare il vettore 1 con
// un'AAD diversa da quella usata in cifratura ("vaulty/v1") faccia
// fallire l'autenticazione GCM — è esattamente a cosa serve l'AAD: legare
// il ciphertext a un contesto, qui la versione del formato.
func TestCasoNegativo_AADSbagliata(t *testing.T) {
	key := decodeHex(t, testKeyHex)

	_, err := openVettore(key, "vaulty/v2", vector1Payload)
	if err == nil {
		t.Fatal("ci si aspettava un errore decifrando con AAD sbagliata, ma la decifratura è riuscita")
	}
	se, ok := err.(*vaultyError)
	if !ok || se.kind != errAutenticazione {
		t.Fatalf("errore inatteso: %v (tipo %T)", err, err)
	}
}

// TestCasoNegativo_PayloadManomesso verifica che alterare anche un solo
// carattere del payload base64url venga rilevato da GCM come tamper e
// faccia fallire l'autenticazione (proprietà fondamentale di un AEAD).
func TestCasoNegativo_PayloadManomesso(t *testing.T) {
	key := decodeHex(t, testKeyHex)

	// Alteriamo un carattere vicino alla fine del payload (dentro il tag
	// di autenticazione/ciphertext), scegliendo un carattere diverso da
	// quello originale per garantire che il payload cambi davvero.
	runes := []rune(vector1Payload)
	i := len(runes) - 5
	if runes[i] == 'A' {
		runes[i] = 'B'
	} else {
		runes[i] = 'A'
	}
	tampered := string(runes)
	if tampered == vector1Payload {
		t.Fatal("la manomissione non ha modificato il payload, test non significativo")
	}

	_, err := openVettore(key, testAAD, tampered)
	if err == nil {
		t.Fatal("ci si aspettava un errore decifrando un payload manomesso, ma la decifratura è riuscita")
	}
	se, ok := err.(*vaultyError)
	if !ok || se.kind != errAutenticazione {
		t.Fatalf("errore inatteso: %v (tipo %T)", err, err)
	}
}

// TestCasoNegativo_PrefissoSconosciuto verifica che un payload con un
// prefisso di versione diverso da "v1." venga rifiutato dal controllo
// esplicito del prefisso, PRIMA che si tenti qualunque decodifica o
// decifratura. Non riproduciamo messaggi d'errore specifici
// dell'implementazione TypeScript: verifichiamo solo che il controllo di
// prefisso avvenga esplicitamente e blocchi il flusso.
func TestCasoNegativo_PrefissoSconosciuto(t *testing.T) {
	key := decodeHex(t, testKeyHex)

	prefissiSconosciuti := []string{
		"v2." + vector1Payload[len(prefix):],
		"v0." + vector1Payload[len(prefix):],
		vector1Payload[len(prefix):], // nessun prefisso affatto
	}

	for _, payload := range prefissiSconosciuti {
		_, err := openVettore(key, testAAD, payload)
		if err == nil {
			t.Fatalf("ci si aspettava un rifiuto per prefisso sconosciuto, payload: %q", payload)
		}
		se, ok := err.(*vaultyError)
		if !ok || se.kind != errVersioneNonSupportata {
			t.Fatalf("per il payload %q era atteso un errore di versione non supportata, ottenuto: %v", payload, err)
		}
	}
}

// TestCasoNegativo_PayloadTroppoCorto verifica che un payload la cui parte
// dopo "v1." decodifica a MENO di 28 byte (12 di nonce + 16 di tag, senza
// alcun byte di ciphertext) venga rifiutato come "troppo corto" dal
// controllo esplicito di lunghezza, PRIMA ANCORA di provare gcm.Open.
func TestCasoNegativo_PayloadTroppoCorto(t *testing.T) {
	key := decodeHex(t, testKeyHex)

	// 27 byte casuali (uno in meno del minimo 28 = nonce 12 + tag 16):
	// non contengono nemmeno lo spazio per nonce+tag, figuriamoci per un
	// ciphertext.
	corto := make([]byte, minLen-1)
	for i := range corto {
		corto[i] = byte(i)
	}
	payload := prefix + base64.RawURLEncoding.EncodeToString(corto)

	_, err := openVettore(key, testAAD, payload)
	if err == nil {
		t.Fatal("ci si aspettava un rifiuto per payload troppo corto, ma la decifratura è riuscita")
	}
	se, ok := err.(*vaultyError)
	if !ok || se.kind != errPayloadNonValido {
		t.Fatalf("errore inatteso: %v (tipo %T)", err, err)
	}

	// Caso limite: ESATTAMENTE 28 byte (nonce+tag, zero byte di
	// ciphertext) deve invece superare il controllo di lunghezza — e poi
	// fallire comunque l'autenticazione GCM, perché non è un ciphertext
	// valido per questa chiave/nonce/AAD. Verifichiamo che il fallimento
	// arrivi da GCM (errAutenticazione) e non dal controllo di lunghezza,
	// per confermare che la soglia "minLen" è quella giusta (>= 28 byte
	// passano il controllo di lunghezza).
	esatto := make([]byte, minLen)
	for i := range esatto {
		esatto[i] = byte(i)
	}
	payloadEsatto := prefix + base64.RawURLEncoding.EncodeToString(esatto)
	_, err = openVettore(key, testAAD, payloadEsatto)
	if err == nil {
		t.Fatal("un payload di 28 byte casuali non dovrebbe mai autenticarsi correttamente")
	}
	se, ok = err.(*vaultyError)
	if !ok || se.kind != errAutenticazione {
		t.Fatalf("per un payload di esattamente 28 byte ci si aspettava un fallimento di autenticazione GCM (non di lunghezza), ottenuto: %v", err)
	}
}
