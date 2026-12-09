package vault

import (
	"net/http"
)

// startOrContinueRotation implementa POST /api/vault/company/rotate.
//
// Scelte progettuali che vanno oltre la lettera di CONTRACTS.md (il
// contratto fissa solo le firme di KeyRepo, non QUANDO l'handler deve
// considerare una rotazione "già in corso" — lo documentiamo qui e nel
// report finale):
//
//   - "rotazione in corso" = esistono ancora elementi alla versione
//     precedente (items.ListByKeyVersion(vaultID, cur-1) non vuota) OPPURE
//     esistono membri senza chiave alla versione corrente
//     (keys.ListMembersMissingKey(vaultID, cur) non vuota). In quel caso la
//     chiamata è un NO-OP idempotente: ritorniamo lo stato attuale senza
//     incrementare di nuovo la versione — è esattamente la proprietà di
//     idempotenza richiesta ("avvia/continua una rotazione"), e protegge da
//     un doppio click o da due membri che premono "ruota" nello stesso
//     momento, che altrimenti produrrebbe due incrementi di versione
//     inutili.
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

	cur, err := s.keys.CurrentVersion(r.Context(), vaultID)
	if err != nil {
		s.internalErr(w, "rotate: CurrentVersion fallita", err)
		return
	}
	if cur == 0 {
		writeErr(w, http.StatusConflict, "nessuna versione di chiave esiste ancora: inizializza prima una chiave (vedi members/key)")
		return
	}

	if cur > 1 {
		pending, err := s.items.ListByKeyVersion(r.Context(), vaultID, cur-1)
		if err != nil {
			s.internalErr(w, "rotate: ListByKeyVersion fallita", err)
			return
		}
		if len(pending) > 0 {
			writeJSON(w, http.StatusOK, map[string]any{"key_version": cur, "status": "rotating"})
			return
		}
	}
	missingKeys, err := s.keys.ListMembersMissingKey(r.Context(), vaultID, cur)
	if err != nil {
		s.internalErr(w, "rotate: ListMembersMissingKey fallita", err)
		return
	}
	if len(missingKeys) > 0 {
		writeJSON(w, http.StatusOK, map[string]any{"key_version": cur, "status": "rotating"})
		return
	}

	newVer, err := s.keys.StartRotation(r.Context(), vaultID, sess.UserID)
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
// gli elementi ancora cifrati con la versione IMMEDIATAMENTE precedente a
// quella corrente. Se cur<=1 non esiste una versione precedente da
// migrare: ritorniamo una lista vuota invece di interrogare il repository
// con una versione 0 o negativa priva di significato.
func (s *Server) pendingRotationItems(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireCompanyMember(w, r); !ok {
		return
	}
	vaultID, ok := s.companyVaultID(w, r)
	if !ok {
		return
	}

	cur, err := s.keys.CurrentVersion(r.Context(), vaultID)
	if err != nil {
		s.internalErr(w, "pending-items: CurrentVersion fallita", err)
		return
	}

	var items []Item
	if cur > 1 {
		items, err = s.items.ListByKeyVersion(r.Context(), vaultID, cur-1)
		if err != nil {
			s.internalErr(w, "pending-items: ListByKeyVersion fallita", err)
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"key_version": cur,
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

	cur, err := s.keys.CurrentVersion(r.Context(), vaultID)
	if err != nil {
		s.internalErr(w, "migrate-item: CurrentVersion fallita", err)
		return
	}
	if cur == 0 {
		writeErr(w, http.StatusConflict, "nessuna versione di chiave corrente")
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
	if req.KeyVersion != cur {
		writeErr(w, http.StatusConflict, "key_version deve corrispondere alla versione corrente del vault")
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

	// Se non resta più nessun elemento alla vecchia versione, la rotazione
	// è completa: marchiamo la vecchia versione come superata.
	if cur > 1 {
		remaining, err := s.items.ListByKeyVersion(r.Context(), vaultID, cur-1)
		if err != nil {
			s.internalErr(w, "migrate-item: ListByKeyVersion (verifica completamento) fallita", err)
			return
		}
		if len(remaining) == 0 {
			if err := s.keys.CompleteRotation(r.Context(), vaultID, cur-1); err != nil {
				s.internalErr(w, "migrate-item: CompleteRotation fallita", err)
				return
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
