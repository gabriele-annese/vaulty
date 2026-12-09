package auth

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
)

// tokenBytes è la quantità di entropia (in byte) usata per OGNI valore che
// un attaccante non deve poter indovinare né forzare a bruteforce: il sid di
// sessione, CSRFToken, e lo `state`/`nonce` del flusso OIDC. 32 byte = 256
// bit: più dei 128 bit già usati per gli id dei segreti in
// internal/api/secrets.go, perché un sid di sessione o un CSRFToken valgono
// per l'intera durata della sessione (ore/giorni), non per la vita breve di
// un singolo segreto — più tempo di esposizione giustifica più margine.
const tokenBytes = 32

// randomToken genera nBytes byte da crypto/rand e li codifica in base64
// URL-safe senza padding (comodo da metterre in cookie/header/URL senza
// escaping aggiuntivo).
//
// Stesso identico pattern di newID() in internal/api/secrets.go, e per lo
// stesso identico motivo: in Fase 1 un revisore di sicurezza ha trovato che
// quella funzione ignorava l'errore di crypto/rand.Read, il che avrebbe
// lasciato silenziosamente il buffer parzialmente a zero (quindi un id a
// entropia molto più bassa di quella attesa) in caso di esaurimento
// dell'entropia di sistema. Qui controlliamo ESPLICITAMENTE sia l'errore sia
// il numero di byte effettivamente letti, e propaghiamo l'errore al
// chiamante invece di proseguire con un buffer incompleto: è l'unico modo
// per non ripetere quel bug in un posto ancora più sensibile (qui si tratta
// di sessioni e CSRF, non di singoli segreti).
func randomToken(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	n, err := rand.Read(b)
	if err != nil {
		return "", err
	}
	if n != nBytes {
		return "", errors.New("crypto/rand: byte insufficienti")
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
