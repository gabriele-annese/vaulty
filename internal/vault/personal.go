package vault

import (
	"context"
	"errors"
	"net/http"

	"github.com/gabriele-annese/vaulty/internal/store"
)

// personalVaultFor risolve (creandolo al volo se serve) il vault personale
// dell'utente. GetPersonal→CreatePersonal, non il contrario: vogliamo
// CreatePersonal chiamata solo quando sappiamo per certo che il vault non
// esiste ancora, per non affidarci a un eventuale comportamento "upsert"
// implicito del repository che non è parte del contratto dichiarato.
func (s *Server) personalVaultFor(ctx context.Context, ownerUserID string) (Vault, error) {
	v, err := s.vaults.GetPersonal(ctx, ownerUserID)
	if errors.Is(err, store.ErrNotFound) {
		return s.vaults.CreatePersonal(ctx, ownerUserID)
	}
	return v, err
}

// getPersonalVault implementa GET /api/vault/personal: crea il vault al
// volo se è la prima visita dell'utente, e ritorna lo stato (id, kind,
// key_version). key_version a 0 significa "nessuna versione di chiave
// ancora inizializzata" — il client lo interpreta come "devo ancora
// generare/wrappare la chiave di questo vault per me stesso" (vedi
// docs/VAULT_FORMAT.md, il vault personale usa lo stesso schema di wrap di
// un vault aziendale con un solo destinatario: se stesso).
func (s *Server) getPersonalVault(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireSession(w, r)
	if !ok {
		return
	}

	v, err := s.personalVaultFor(r.Context(), sess.UserID)
	if err != nil {
		s.internalErr(w, "getPersonalVault: risoluzione vault fallita", err)
		return
	}

	ver, err := s.keys.CurrentVersion(r.Context(), v.ID)
	if err != nil {
		s.internalErr(w, "getPersonalVault: CurrentVersion fallita", err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":          v.ID,
		"kind":        v.Kind,
		"key_version": ver,
	})
}

// putPersonalKey implementa PUT /api/vault/personal/key: carica la copia
// wrappata (vk1.…) della chiave del vault personale per il proprietario
// stesso — è l'equivalente, per il vault personale, del "bootstrap" descritto
// in putMemberKey per il vault aziendale (stesso schema di wrap con un solo
// destinatario, vedi VAULT_FORMAT.md). Senza questa rotta, CurrentVersion
// resterebbe per sempre 0 e CreateItem fallirebbe contro Postgres reale per
// violazione della foreign key (vault_items.key_version → vault_key_versions):
// bug trovato in revisione di sicurezza e corretto qui.
//
// A differenza del vault aziendale, qui non serve nessun controllo "sei già
// abilitato?": il vault personale ha un solo membro possibile, sempre il
// proprietario, quindi non c'è nessun terzo per cui questa operazione
// potrebbe essere abusata. Idempotente anche dopo il bootstrap (ver>0): un
// nuovo PUT sovrascrive semplicemente la propria copia alla versione
// corrente — utile per correggere un wrap corrotto senza dover rifare
// l'intera rotazione.
func (s *Server) putPersonalKey(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireSession(w, r)
	if !ok {
		return
	}

	var req memberKeyReq
	if !decodeJSON(w, r, maxMemberKeyBodyBytes, &req) {
		return
	}
	if req.WrappedKey == "" {
		writeErr(w, http.StatusBadRequest, "wrapped_key obbligatorio")
		return
	}

	v, err := s.personalVaultFor(r.Context(), sess.UserID)
	if err != nil {
		s.internalErr(w, "putPersonalKey: risoluzione vault fallita", err)
		return
	}

	ver, err := s.keys.CurrentVersion(r.Context(), v.ID)
	if err != nil {
		s.internalErr(w, "putPersonalKey: CurrentVersion fallita", err)
		return
	}

	bootstrapping := ver == 0
	if bootstrapping {
		newVer, err := s.keys.StartRotation(r.Context(), v.ID, sess.UserID)
		if err != nil {
			s.internalErr(w, "putPersonalKey: StartRotation (bootstrap) fallita", err)
			return
		}
		ver = newVer
	}

	if err := s.keys.PutMemberKey(r.Context(), v.ID, ver, sess.UserID, req.WrappedKey, sess.UserID); err != nil {
		s.internalErr(w, "putPersonalKey: PutMemberKey fallita", err)
		return
	}

	if bootstrapping {
		// Stesso motivo del bootstrap aziendale in company.go: un vault
		// personale appena creato non ha elementi da migrare, quindi la
		// prima versione può diventare "active" nello stesso momento in cui
		// si crea.
		if err := s.keys.CompleteRotation(r.Context(), v.ID, ver); err != nil {
			s.internalErr(w, "putPersonalKey: CompleteRotation (bootstrap) fallita", err)
			return
		}
	}

	s.auditRecord(r.Context(), AuditEvent{
		ActorUserID: sess.UserID,
		Action:      "vault.personal.key_set",
		VaultID:     strPtr(v.ID),
		Metadata:    map[string]any{"key_version": ver},
	})

	writeJSON(w, http.StatusOK, map[string]any{"key_version": ver})
}

func (s *Server) listPersonalItems(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	v, err := s.personalVaultFor(r.Context(), sess.UserID)
	if err != nil {
		s.internalErr(w, "listPersonalItems: risoluzione vault fallita", err)
		return
	}
	s.listItems(w, r, v.ID, sess.UserID)
}

func (s *Server) createPersonalItem(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	v, err := s.personalVaultFor(r.Context(), sess.UserID)
	if err != nil {
		s.internalErr(w, "createPersonalItem: risoluzione vault fallita", err)
		return
	}
	s.createItem(w, r, v.ID, sess.UserID)
}

func (s *Server) getPersonalItem(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	v, err := s.personalVaultFor(r.Context(), sess.UserID)
	if err != nil {
		s.internalErr(w, "getPersonalItem: risoluzione vault fallita", err)
		return
	}
	s.getItem(w, r, v.ID, sess.UserID, r.PathValue("id"))
}

func (s *Server) updatePersonalItem(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	v, err := s.personalVaultFor(r.Context(), sess.UserID)
	if err != nil {
		s.internalErr(w, "updatePersonalItem: risoluzione vault fallita", err)
		return
	}
	s.updateItem(w, r, v.ID, sess.UserID, r.PathValue("id"))
}

func (s *Server) deletePersonalItem(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireSession(w, r)
	if !ok {
		return
	}
	v, err := s.personalVaultFor(r.Context(), sess.UserID)
	if err != nil {
		s.internalErr(w, "deletePersonalItem: risoluzione vault fallita", err)
		return
	}
	s.deleteItem(w, r, v.ID, sess.UserID, r.PathValue("id"))
}
