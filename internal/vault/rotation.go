package vault

import (
	"errors"
	"net/http"

	"github.com/gabriele-annese/vaulty/internal/store"
)

// startOrContinueRotation implementa POST /api/vault/company/rotate.
//
// "rotazione in corso" = esiste una versione con status='rotating' per
// questo vault (keys.RotatingVersion(vaultID) != 0): è il campo che lo
// schema (vault_key_versions.status) tiene appositamente per questo, fonte
// di verità singola invece di una regola derivata da altri segnali.
//
//   - Se è in corso, la chiamata è un NO-OP idempotente: ritorniamo la
//     versione rotating esistente senza incrementare di nuovo — protegge da
//     un doppio click o da due membri che premono "ruota" nello stesso
//     momento, che altrimenti produrrebbe due incrementi di versione
//     inutili (bug corretto: la versione precedente di questo handler
//     derivava "è in corso?" da CurrentVersion, che per costruzione resta
//     sulla versione ATTIVA vecchia per tutta la rotazione — vedi il
//     commento su CurrentVersion in internal/store/pg/keys.go — quindi quel
//     controllo guardava sempre la versione sbagliata e non rilevava MAI
//     una rotazione già in corso, creandone una nuova a ogni chiamata).
//   - Se nessuna rotazione risulta in corso, chiamiamo KeyRepo.StartRotation
//     per avviarne una NUOVA: questo è il comportamento esplicitamente
//     richiesto quando un membro corrente vuole far partire una rotazione
//     (es. dopo che qualcuno è stato rimosso dal gruppo aziendale).
//   - Se CurrentVersion è 0 (vault mai inizializzato), la rotazione non ha
//     senso: non c'è nulla da "ruotare via". Rispondiamo 409 chiedendo di
//     stabilire prima una chiave iniziale (vedi putMemberKey, caso di
//     bootstrap).
//
// Il wrapping della nuova chiave per i membri NON lo fa questo endpoint
// (il server non ha le chiavi, vedi docs/VAULT_FORMAT.md): si limita a far
// avanzare la versione lato dati. I client poi richiamano POST
// .../members/{userID}/key (lo stesso endpoint di sempre) per ciascun
// membro restante, alla nuova versione.
func (s *Server) startOrContinueRotation(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireCompanyMember(w, r)
	if !ok {
		return
	}
	vaultID, ok := s.companyVaultID(w, r)
	if !ok {
		return
	}

	active, err := s.keys.CurrentVersion(r.Context(), vaultID)
	if err != nil {
		s.internalErr(w, "rotate: CurrentVersion fallita", err)
		return
	}
	if active == 0 {
		writeErr(w, http.StatusConflict, "nessuna versione di chiave esiste ancora: inizializza prima una chiave (vedi members/key)")
		return
	}

	rotating, err := s.keys.RotatingVersion(r.Context(), vaultID)
	if err != nil {
		s.internalErr(w, "rotate: RotatingVersion fallita", err)
		return
	}
	if rotating > 0 {
		writeJSON(w, http.StatusOK, map[string]any{"key_version": rotating, "status": "rotating"})
		return
	}

	// Gate admin-only, ma SOLO sul ramo che avvia davvero una rotazione
	// NUOVA: il ramo "rotating > 0" sopra (continuare/riprendere una
	// rotazione già in corso) resta deliberatamente aperto a tutti i ruoli
	// — VAULT_FORMAT.md si basa esplicitamente su "qualunque membro
	// corrente può riprendere" come backstop di resilienza se chi l'ha
	// avviata sparisce, e restringerlo romperebbe quella garanzia già
	// documentata (vedi .plan/DECISIONS.md D38).
	if !s.requireCompanyRole(w, r, sess, vaultID, RoleAdmin) {
		return
	}

	newVer, err := s.keys.StartRotation(r.Context(), vaultID, sess.UserID)
	if errors.Is(err, store.ErrExists) {
		// Qualcun altro ha vinto la corsa tra il controllo RotatingVersion
		// sopra (che per questa richiesta ha visto 0) e questa chiamata:
		// un'altra richiesta concorrente ha creato la versione rotating nel
		// frattempo (vedi il commento su store.ErrExists in
		// internal/store/pg/keys.go — l'indice parziale a livello di
		// database è l'UNICA cosa che rende impossibile una seconda
		// versione rotating simultanea; il controllo sopra da solo non
		// basta). Non è un errore: è esattamente lo stesso esito idempotente
		// "rotazione già in corso" che avremmo risposto se l'avessimo vista
		// fin da subito — rileggiamo RotatingVersion per sapere a quale
		// versione rispondere.
		rotating, rvErr := s.keys.RotatingVersion(r.Context(), vaultID)
		if rvErr != nil {
			s.internalErr(w, "rotate: RotatingVersion (dopo corsa persa) fallita", rvErr)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"key_version": rotating, "status": "rotating"})
		return
	}
	if err != nil {
		s.internalErr(w, "rotate: StartRotation fallita", err)
		return
	}

	s.auditRecord(r.Context(), AuditEvent{
		ActorUserID: sess.UserID,
		Action:      "vault.rotation.start",
		VaultID:     strPtr(vaultID),
		Metadata:    map[string]any{"key_version": newVer},
	})

	writeJSON(w, http.StatusOK, map[string]any{"key_version": newVer, "status": "started"})
}

// pendingRotationItems implementa GET /api/vault/company/rotate/pending-items:
// gli elementi ancora cifrati con la versione ATTIVA (vecchia) mentre una
// rotazione verso una nuova versione è in corso. Se non è in corso nessuna
// rotazione (keys.RotatingVersion == 0), non esiste nulla da migrare:
// ritorniamo una lista vuota invece di interrogare il repository con una
// versione priva di significato. "key_version" nella risposta è la
// versione VERSO cui si sta migrando (quella rotating, se una rotazione è
// in corso; altrimenti la versione attiva corrente) — è il valore che il
// frontend confronta con la propria `keyVersion` per decidere se può
// davvero eseguire una migrazione (vedi avviaORiprendiRinnovo in
// web/src/routes/vault/aziendale/+page.svelte).
func (s *Server) pendingRotationItems(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireCompanyMember(w, r); !ok {
		return
	}
	vaultID, ok := s.companyVaultID(w, r)
	if !ok {
		return
	}

	active, err := s.keys.CurrentVersion(r.Context(), vaultID)
	if err != nil {
		s.internalErr(w, "pending-items: CurrentVersion fallita", err)
		return
	}

	rotating, err := s.keys.RotatingVersion(r.Context(), vaultID)
	if err != nil {
		s.internalErr(w, "pending-items: RotatingVersion fallita", err)
		return
	}

	var items []Item
	target := active
	if rotating > 0 {
		target = rotating
		items, err = s.items.ListByKeyVersion(r.Context(), vaultID, active)
		if err != nil {
			s.internalErr(w, "pending-items: ListByKeyVersion fallita", err)
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"key_version": target,
		"items":       toItemViews(items),
	})
}

// migrateRotationItem implementa PATCH /api/vault/company/rotate/items/{id}:
// il client ha decifrato l'elemento con la vecchia chiave, lo ha ricifrato
// con la nuova chiave e la nuova AAD (key_version aggiornato, vedi
// "Rotazione della chiave di vault" in docs/VAULT_FORMAT.md) e consegna qui
// il risultato. Validiamo che la versione dichiarata sia esattamente quella
// corrente: accettarne una diversa permetterebbe di "migrare" un elemento
// verso una versione che non è né quella attuale né quella in uscita,
// lasciando il vault in uno stato di versioni incoerente.
//
// Scelta su CompleteRotation (CONTRACTS.md lascia la scelta "a discrezione"
// di quale endpoint la triggera): la facciamo scattare qui, subito dopo il
// salvataggio, controllando se la lista degli elementi alla vecchia
// versione è ora vuota. È il punto naturale in cui il server scopre che non
// resta più nulla da migrare — l'alternativa (un endpoint dedicato
// POST .../rotate/complete, o richiamare di nuovo POST .../rotate) richiederebbe
// comunque che QUALCUNO chiami qualcosa dopo l'ultima migrazione; farlo
// scattare automaticamente qui evita un giro di rete aggiuntivo lato
// client e non rischia di essere "dimenticato" dal frontend.
func (s *Server) migrateRotationItem(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireCompanyMember(w, r)
	if !ok {
		return
	}
	vaultID, ok := s.companyVaultID(w, r)
	if !ok {
		return
	}
	itemID := r.PathValue("id")

	rotating, err := s.keys.RotatingVersion(r.Context(), vaultID)
	if err != nil {
		s.internalErr(w, "migrate-item: RotatingVersion fallita", err)
		return
	}
	if rotating == 0 {
		writeErr(w, http.StatusConflict, "nessun rinnovo della chiave è in corso")
		return
	}

	var req itemReq
	if !decodeJSON(w, r, maxItemBodyBytes, &req) {
		return
	}
	if req.Ciphertext == "" {
		writeErr(w, http.StatusBadRequest, "ciphertext obbligatorio")
		return
	}
	if req.KeyVersion != rotating {
		// Bug corretto: questo controllo confrontava prima con
		// CurrentVersion (la versione ATTIVA vecchia, verso cui nessuna
		// migrazione deve mai scrivere) invece che con la versione
		// rotating (quella verso cui si migra davvero) — rifiutava quindi
		// SEMPRE ogni migrazione reale con 409, rendendo la rotazione
		// irraggiungibile oltre il suo avvio.
		writeErr(w, http.StatusConflict, "key_version deve corrispondere alla versione verso cui è in corso il rinnovo")
		return
	}

	// Stesso controllo di appartenenza usato da updateItem/deleteItem in
	// items.go: l'item deve davvero appartenere al vault aziendale che
	// stiamo ruotando.
	existing, err := s.items.Get(r.Context(), vaultID, itemID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "elemento non trovato")
		return
	}
	if existing.VaultID != vaultID {
		writeErr(w, http.StatusNotFound, "elemento non trovato")
		return
	}

	if err := s.items.Update(r.Context(), vaultID, itemID, req.KeyVersion, req.Ciphertext); err != nil {
		s.internalErr(w, "migrate-item: Update fallita", err)
		return
	}

	s.auditRecord(r.Context(), AuditEvent{
		ActorUserID: sess.UserID,
		Action:      "vault.rotation.item_migrated",
		VaultID:     strPtr(vaultID),
		ItemID:      strPtr(itemID),
		Metadata:    map[string]any{"key_version": req.KeyVersion},
	})

	// Se non resta più nessun elemento alla vecchia versione attiva, la
	// rotazione è completa: promuoviamo la versione rotating ad active
	// (CompleteRotation ritira da sola la vecchia attiva, vedi il suo
	// commento in internal/store/pg/keys.go).
	//
	// Bug corretto: la versione precedente di questo blocco calcolava "la
	// vecchia versione" come cur-1 con cur=CurrentVersion() (l'attiva, che
	// qui non si muove mai durante una rotazione) — cur-1 non è mai la
	// versione vecchia reale, e la chiamata a CompleteRotation che ne
	// derivava non promuoveva mai correttamente la nuova versione,
	// lasciando la rotazione bloccata in stato 'rotating' per sempre anche
	// dopo l'ultima migrazione.
	active, err := s.keys.CurrentVersion(r.Context(), vaultID)
	if err != nil {
		s.internalErr(w, "migrate-item: CurrentVersion (verifica completamento) fallita", err)
		return
	}
	remaining, err := s.items.ListByKeyVersion(r.Context(), vaultID, active)
	if err != nil {
		s.internalErr(w, "migrate-item: ListByKeyVersion (verifica completamento) fallita", err)
		return
	}
	if len(remaining) == 0 {
		if err := s.keys.CompleteRotation(r.Context(), vaultID, rotating); err != nil {
			s.internalErr(w, "migrate-item: CompleteRotation fallita", err)
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
