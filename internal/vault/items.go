package vault

import (
	"errors"
	"net/http"
	"time"

	"github.com/gabriele-annese/vaulty/internal/store"
)

// maxItemBodyBytes limita il body delle rotte che portano un ciphertext di
// elemento. docs/VAULT_FORMAT.md fissa i limiti per elemento di FORMAT.md
// (64 KiB per testo semplice, 10 MiB per file) anche per gli elementi del
// vault: dopo la codifica base64url (~33% di overhead) e l'involucro
// nonce+tag, 16 MiB di margine bastano abbondantemente anche per il caso
// più grande (file da 10 MiB) senza essere così larghi da vanificare lo
// scopo del limite.
const maxItemBodyBytes = 16 << 20

// itemReq è il body di POST/PATCH sugli elementi. KeyVersion è dichiarato
// dal client: è lui che ha appena cifrato (o ricifrato) il contenuto e sa
// con quale versione della chiave di vault l'ha fatto (è parte dell'AAD,
// vedi docs/VAULT_FORMAT.md — un valore sbagliato qui produce un elemento
// che il client stesso non riuscirà più a decifrare, non è un problema che
// il server possa o debba individuare "per contenuto"). Il server valida
// solo che sia un intero positivo: un vincolo di forma, non di merito
// crittografico.
type itemReq struct {
	Ciphertext string `json:"ciphertext"`
	KeyVersion int    `json:"key_version"`
}

type itemView struct {
	ID         string `json:"id"`
	VaultID    string `json:"vault_id"`
	KeyVersion int    `json:"key_version"`
	Ciphertext string `json:"ciphertext"`
	CreatedBy  string `json:"created_by"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

func toItemView(it Item) itemView {
	return itemView{
		ID:         it.ID,
		VaultID:    it.VaultID,
		KeyVersion: it.KeyVersion,
		Ciphertext: it.Ciphertext,
		CreatedBy:  it.CreatedBy,
		CreatedAt:  it.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:  it.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func toItemViews(items []Item) []itemView {
	out := make([]itemView, len(items))
	for i, it := range items {
		out[i] = toItemView(it)
	}
	return out
}

// Le quattro funzioni sotto (listItems/getItem/createItem/updateItem/
// deleteItem) sono il nucleo CONDIVISO fra le rotte /api/vault/personal/items
// e /api/vault/company/items: la logica di autorizzazione e CRUD è
// identica, cambia solo COME si risolve il vaultID (il vault personale
// della sessione corrente, o il vault aziendale) — risoluzione che avviene
// nei chiamanti (personal.go, company.go) PRIMA di arrivare qui. Passare
// vaultID è deliberatamente l'UNICO modo in cui queste funzioni apprendono
// "su quale vault operare": non lo leggiamo mai da un parametro di path o
// dal body, altrimenti un client potrebbe scegliersi da solo il vault.
//
// Controllo di autorizzazione cruciale (vedi anche il commento su ItemRepo
// in vault.go): dopo items.Get(ctx, vaultID, itemID), verifichiamo ANCHE
// esplicitamente it.VaultID == vaultID prima di procedere. Con un
// repository implementato correttamente questo controllo è ridondante (Get
// è già definito per filtrare su (vaultID, itemID) insieme, quindi
// non potrebbe mai tornare un item di un altro vault), ma lo manteniamo
// come difesa in profondità a basso costo: se un'implementazione concreta
// avesse un bug e ignorasse vaultID nel filtro WHERE, questo controllo
// resta l'ultima barriera che impedisce a un utente di leggere/modificare
// l'elemento di un vault che non è il suo semplicemente indovinandone
// l'id. In entrambi i casi (item mai esistito, o esistito ma in un vault
// diverso) rispondiamo l'identico 404: la stessa logica di risposta
// uniforme già usata in Fase 1 per reveal() — rivelare "esiste ma non è
// tuo" invece di "non esiste" darebbe a un attaccante un oracolo gratuito.

func (s *Server) listItems(w http.ResponseWriter, r *http.Request, vaultID, actorID string) {
	items, err := s.items.List(r.Context(), vaultID)
	if err != nil {
		s.internalErr(w, "listItems: List fallita", err)
		return
	}

	s.auditRecord(r.Context(), AuditEvent{
		ActorUserID: actorID,
		Action:      "vault.item.list",
		VaultID:     strPtr(vaultID),
		Metadata:    map[string]any{"count": len(items)},
	})

	writeJSON(w, http.StatusOK, map[string]any{"items": toItemViews(items)})
}

func (s *Server) getItem(w http.ResponseWriter, r *http.Request, vaultID, actorID, itemID string) {
	it, err := s.items.Get(r.Context(), vaultID, itemID)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "elemento non trovato")
		return
	}
	if err != nil {
		s.internalErr(w, "getItem: Get fallita", err)
		return
	}
	if it.VaultID != vaultID {
		// Difesa in profondità: vedi il commento sopra la funzione.
		writeErr(w, http.StatusNotFound, "elemento non trovato")
		return
	}

	s.auditRecord(r.Context(), AuditEvent{
		ActorUserID: actorID,
		Action:      "vault.item.read",
		VaultID:     strPtr(vaultID),
		ItemID:      strPtr(itemID),
	})

	writeJSON(w, http.StatusOK, toItemView(it))
}

func (s *Server) createItem(w http.ResponseWriter, r *http.Request, vaultID, actorID string) {
	var req itemReq
	if !decodeJSON(w, r, maxItemBodyBytes, &req) {
		return
	}
	if req.Ciphertext == "" {
		writeErr(w, http.StatusBadRequest, "ciphertext obbligatorio")
		return
	}
	if req.KeyVersion <= 0 {
		writeErr(w, http.StatusBadRequest, "key_version deve essere un intero positivo")
		return
	}

	it, err := s.items.Create(r.Context(), vaultID, req.KeyVersion, req.Ciphertext, actorID)
	if err != nil {
		s.internalErr(w, "createItem: Create fallita", err)
		return
	}

	s.auditRecord(r.Context(), AuditEvent{
		ActorUserID: actorID,
		Action:      "vault.item.create",
		VaultID:     strPtr(vaultID),
		ItemID:      strPtr(it.ID),
		Metadata:    map[string]any{"key_version": req.KeyVersion},
	})

	writeJSON(w, http.StatusCreated, toItemView(it))
}

func (s *Server) updateItem(w http.ResponseWriter, r *http.Request, vaultID, actorID, itemID string) {
	// Stesso controllo di appartenenza di getItem/deleteItem, PRIMA di
	// accettare l'update: altrimenti un utente potrebbe sovrascrivere il
	// ciphertext di un item che non è suo anche senza mai averne letto il
	// contenuto (l'autorizzazione in scrittura non può dipendere solo da
	// quella in lettura).
	existing, err := s.items.Get(r.Context(), vaultID, itemID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && existing.VaultID != vaultID) {
		writeErr(w, http.StatusNotFound, "elemento non trovato")
		return
	}
	if err != nil {
		s.internalErr(w, "updateItem: Get fallita", err)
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
	if req.KeyVersion <= 0 {
		writeErr(w, http.StatusBadRequest, "key_version deve essere un intero positivo")
		return
	}

	if err := s.items.Update(r.Context(), vaultID, itemID, req.KeyVersion, req.Ciphertext); err != nil {
		s.internalErr(w, "updateItem: Update fallita", err)
		return
	}

	s.auditRecord(r.Context(), AuditEvent{
		ActorUserID: actorID,
		Action:      "vault.item.update",
		VaultID:     strPtr(vaultID),
		ItemID:      strPtr(itemID),
		Metadata:    map[string]any{"key_version": req.KeyVersion},
	})

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) deleteItem(w http.ResponseWriter, r *http.Request, vaultID, actorID, itemID string) {
	existing, err := s.items.Get(r.Context(), vaultID, itemID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && existing.VaultID != vaultID) {
		writeErr(w, http.StatusNotFound, "elemento non trovato")
		return
	}
	if err != nil {
		s.internalErr(w, "deleteItem: Get fallita", err)
		return
	}

	if err := s.items.Delete(r.Context(), vaultID, itemID); err != nil {
		s.internalErr(w, "deleteItem: Delete fallita", err)
		return
	}

	s.auditRecord(r.Context(), AuditEvent{
		ActorUserID: actorID,
		Action:      "vault.item.delete",
		VaultID:     strPtr(vaultID),
		ItemID:      strPtr(itemID),
	})

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
