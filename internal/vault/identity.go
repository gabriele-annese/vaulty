package vault

import (
	"errors"
	"net/http"

	"github.com/gabriele-annese/vaulty/internal/store"
)

// maxIdentityBodyBytes limita il body di PUT /api/me/identity. Il blob
// pk1.… ha una dimensione FISSA (83 byte grezzi, vedi docs/VAULT_FORMAT.md
// — versione+memoria+iterazioni+parallelismo+salt+nonce+ciphertext+tag),
// quindi dopo la codifica base64url non supera mai qualche centinaio di
// caratteri; la chiave pubblica X25519 è ancora più corta (32 byte grezzi).
// 4 KiB è già un margine abbondante: non è un limite "stretto al byte", è
// solo per impedire a un client di mandare un body arbitrariamente grande
// su questa rotta (stesso principio di MaxBytesReader in
// internal/api/secrets.go).
const maxIdentityBodyBytes = 4 << 10

type identityReq struct {
	PublicKey           string `json:"public_key"`
	EncryptedPrivateKey string `json:"encrypted_private_key"`
}

// putIdentity implementa l'onboarding della chiave utente: PUT
// /api/me/identity. È VOLUTAMENTE idempotente una sola volta: una seconda
// chiamata sullo stesso utente fallisce con 409, non sovrascrive. Non è un
// dettaglio implementativo ma una garanzia di sicurezza esplicita — un
// client compromesso (o un bug) che tentasse di rimpiazzare silenziosamente
// la chiave privata cifrata di un utente gli farebbe perdere l'accesso a
// tutto ciò che aveva cifrato con la chiave precedente, o peggio
// permetterebbe un attacco mirato (sostituire la chiave pubblica con una
// sotto controllo dell'attaccante, così che i futuri wrap della chiave di
// vault destinati a questo utente vengano cifrati per l'attaccante invece
// che per lui). Chi vuole davvero ruotare la propria identità deve farlo
// con un flusso dedicato e consapevole (fuori scope v1), non con una PUT
// che "funziona anche la seconda volta".
func (s *Server) putIdentity(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireSession(w, r)
	if !ok {
		return
	}

	var req identityReq
	if !decodeJSON(w, r, maxIdentityBodyBytes, &req) {
		return
	}

	// Validiamo solo la FORMA minima (non vuoto): il contenuto crittografico
	// del blob pk1.… non è nostro compito validarlo, né potremmo farlo senza
	// la passphrase dell'utente (vedi il commento di package).
	if req.PublicKey == "" || req.EncryptedPrivateKey == "" {
		writeErr(w, http.StatusBadRequest, "public_key e encrypted_private_key sono obbligatori")
		return
	}

	err := s.userKeys.SetIdentity(r.Context(), sess.UserID, req.PublicKey, req.EncryptedPrivateKey)
	if errors.Is(err, store.ErrExists) {
		writeErr(w, http.StatusConflict, "identità già impostata")
		return
	}
	if err != nil {
		s.internalErr(w, "putIdentity: SetIdentity fallita", err)
		return
	}

	s.auditRecord(r.Context(), AuditEvent{
		ActorUserID: sess.UserID,
		Action:      "vault.identity.create",
	})

	writeJSON(w, http.StatusCreated, map[string]string{"status": "ok"})
}

type identityPassphraseReq struct {
	EncryptedPrivateKey string `json:"encrypted_private_key"`
}

// putIdentityPassphrase implementa PUT /api/me/identity/passphrase: il
// cambio della passphrase di sblocco. Deliberatamente un endpoint SEPARATO
// da putIdentity, non una relax del vincolo 409 di quest'ultimo: qui si
// accetta SOLO encrypted_private_key (mai public_key, vedi il commento su
// UpdatePrivateKey in vault.go), e si richiede che un'identità esista già
// (store.ErrNotFound altrimenti — "cambiare" presuppone che ci sia già
// qualcosa da cambiare, l'onboarding iniziale resta compito di putIdentity).
//
// Il client ha già dimostrato, per arrivare a chiamare questa rotta, di
// possedere la vecchia passphrase (l'ha dovuta usare per decifrare la
// chiave privata in memoria prima di poterla ri-cifrare con la nuova) — il
// server non verifica né può verificare questo fatto (zero-knowledge), si
// fida della sessione autenticata come unico controllo di autorizzazione,
// esattamente come per ogni altra rotta di questo package.
func (s *Server) putIdentityPassphrase(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireSession(w, r)
	if !ok {
		return
	}

	var req identityPassphraseReq
	if !decodeJSON(w, r, maxIdentityBodyBytes, &req) {
		return
	}
	if req.EncryptedPrivateKey == "" {
		writeErr(w, http.StatusBadRequest, "encrypted_private_key obbligatorio")
		return
	}

	err := s.userKeys.UpdatePrivateKey(r.Context(), sess.UserID, req.EncryptedPrivateKey)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "nessuna identità impostata")
		return
	}
	if err != nil {
		s.internalErr(w, "putIdentityPassphrase: UpdatePrivateKey fallita", err)
		return
	}

	s.auditRecord(r.Context(), AuditEvent{
		ActorUserID: sess.UserID,
		Action:      "vault.identity.passphrase_changed",
	})

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// getIdentity implementa GET /api/me/identity. 404 se l'utente non ha
// ancora completato l'onboarding (il frontend lo usa per decidere se
// mostrare il flusso di generazione della coppia di chiavi).
func (s *Server) getIdentity(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireSession(w, r)
	if !ok {
		return
	}

	pub, enc, err := s.userKeys.GetIdentity(r.Context(), sess.UserID)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "nessuna identità impostata")
		return
	}
	if err != nil {
		s.internalErr(w, "getIdentity: GetIdentity fallita", err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"public_key":            pub,
		"encrypted_private_key": enc,
	})
}
