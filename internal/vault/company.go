package vault

import (
	"errors"
	"net/http"

	"github.com/gabriele-annese/vaulty/internal/store"
)

// maxMemberKeyBodyBytes limita il body di POST .../members/{userID}/key. Il
// blob vk1.… ha dimensione FISSA (92 byte grezzi, vedi "Wrapping della
// chiave di vault" in docs/VAULT_FORMAT.md), quindi dopo base64url resta
// ben sotto questo margine; stesso principio di maxIdentityBodyBytes.
const maxMemberKeyBodyBytes = 4 << 10

// getCompanyVault implementa GET /api/vault/company: crea il vault
// aziendale al volo se non esiste ancora (EnsureCompany è pensata per
// essere chiamata ripetutamente senza effetti collaterali) e ritorna lo
// stato. requireCompanyMember è difesa in profondità: l'enforcement vero è
// auth.RequireCompanyMember composto a monte da chi assembla il server
// (vedi routes.go).
func (s *Server) getCompanyVault(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireCompanyMember(w, r); !ok {
		return
	}

	v, err := s.vaults.EnsureCompany(r.Context())
	if err != nil {
		s.internalErr(w, "getCompanyVault: EnsureCompany fallita", err)
		return
	}

	ver, err := s.keys.CurrentVersion(r.Context(), v.ID)
	if err != nil {
		s.internalErr(w, "getCompanyVault: CurrentVersion fallita", err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":          v.ID,
		"kind":        v.Kind,
		"key_version": ver,
	})
}

// listCompanyMembers implementa GET /api/vault/company/members: l'unione
// di membership LOGICA (chi dovrebbe avere accesso, gestita fuori da questo
// package — vedi il commento su MembershipRepo in vault.go) e membership
// CRITTOGRAFICA alla versione corrente (chi ha davvero una copia wrappata
// della chiave). La distinzione è il punto centrale del rischio accettato
// descritto in docs/VAULT_FORMAT.md ("un membro che non esegue il wrap"):
// questa rotta è ciò che permette al frontend di mostrare "questi membri
// sono in attesa di accesso crittografico", così un altro membro abilitato
// possa intervenire con POST .../members/{userID}/key.
func (s *Server) listCompanyMembers(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireCompanyMember(w, r); !ok {
		return
	}

	v, err := s.vaults.EnsureCompany(r.Context())
	if err != nil {
		s.internalErr(w, "listCompanyMembers: EnsureCompany fallita", err)
		return
	}

	logical, err := s.members.ListLogicalMembers(r.Context(), v.ID)
	if err != nil {
		s.internalErr(w, "listCompanyMembers: ListLogicalMembers fallita", err)
		return
	}

	ver, err := s.keys.CurrentVersion(r.Context(), v.ID)
	if err != nil {
		s.internalErr(w, "listCompanyMembers: CurrentVersion fallita", err)
		return
	}

	missing := map[string]bool{}
	if ver > 0 {
		// Se ver==0 non esiste ancora nessuna versione di chiave: nessuno ha
		// (né può avere) una chiave crittografica, quindi ha senso solo
		// marcare tutti come "senza chiave" senza nemmeno interrogare
		// ListMembersMissingKey con una versione che non esiste.
		ids, err := s.keys.ListMembersMissingKey(r.Context(), v.ID, ver)
		if err != nil {
			s.internalErr(w, "listCompanyMembers: ListMembersMissingKey fallita", err)
			return
		}
		for _, id := range ids {
			missing[id] = true
		}
	}

	type memberView struct {
		UserID string `json:"user_id"`
		HasKey bool   `json:"has_key"`
	}
	out := make([]memberView, len(logical))
	for i, id := range logical {
		out[i] = memberView{UserID: id, HasKey: ver > 0 && !missing[id]}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"key_version": ver,
		"members":     out,
	})
}

type memberKeyReq struct {
	WrappedKey string `json:"wrapped_key"`
}

// putMemberKey implementa POST /api/vault/company/members/{userID}/key:
// carica una copia wrappata (vk1.…) della chiave di vault alla versione
// corrente per il membro {userID}.
//
// Autorizzazione CRUCIALE (non ridondante con RequireCompanyMember): il
// CHIAMANTE deve essere già abilitato crittograficamente alla versione
// corrente — cioè deve già avere una propria riga in KeyRepo per (vaultID,
// ver, sess.UserID) — PRIMA di poter scrivere una chiave per qualcun
// altro. Senza questo controllo, chiunque avesse solo accesso LOGICO (es.
// nel gruppo Keycloak /azienda, ma senza ancora una chiave) potrebbe
// iniettare un vk1.… arbitrario (magari wrappato per una chiave pubblica
// sotto il proprio controllo, non quella reale del destinatario) spacciandolo
// per la chiave del terzo — il server non può verificare la correttezza
// crittografica del blob (è opaco), quindi l'unica difesa possibile è
// SOCIALE/organizzativa: solo chi ha già dimostrato di possedere un wrap
// valido (eseguendo con successo il flusso client che gli ha dato accesso)
// può produrne altri.
//
// Caso speciale di bootstrap (non descritto esplicitamente in
// CONTRACTS.md, aggiunto qui per chiudere un vuoto altrimenti bloccante —
// vedi il report finale): se CurrentVersion è 0 (nessuna versione di
// chiave esiste ancora per questo vault), non c'è ancora NESSUNO abilitato
// da verificare. Permettiamo quindi l'UNICO caso in cui questo è sicuro:
// un utente carica una chiave per SÉ STESSO, stabilendo così la versione 1.
// Non permettiamo di farlo per un altro utente: non avrebbe senso fidarsi
// di un wrap "per conto di terzi" quando ancora nessuno è verificato.
func (s *Server) putMemberKey(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireCompanyMember(w, r)
	if !ok {
		return
	}

	targetUserID := r.PathValue("userID")

	var req memberKeyReq
	if !decodeJSON(w, r, maxMemberKeyBodyBytes, &req) {
		return
	}
	if req.WrappedKey == "" {
		writeErr(w, http.StatusBadRequest, "wrapped_key obbligatorio")
		return
	}

	v, err := s.vaults.EnsureCompany(r.Context())
	if err != nil {
		s.internalErr(w, "putMemberKey: EnsureCompany fallita", err)
		return
	}

	ver, err := s.keys.CurrentVersion(r.Context(), v.ID)
	if err != nil {
		s.internalErr(w, "putMemberKey: CurrentVersion fallita", err)
		return
	}

	bootstrapping := ver == 0
	if bootstrapping {
		// Bootstrap: vedi il commento sopra la funzione. Permesso solo per
		// se stessi.
		if targetUserID != sess.UserID {
			writeErr(w, http.StatusForbidden, "nessuna versione di chiave esiste ancora: solo un membro può stabilire la propria chiave iniziale")
			return
		}
		newVer, err := s.keys.StartRotation(r.Context(), v.ID, sess.UserID)
		if err != nil {
			s.internalErr(w, "putMemberKey: StartRotation (bootstrap) fallita", err)
			return
		}
		ver = newVer
	} else {
		// Il chiamante deve già avere una chiave valida alla versione
		// corrente — qualunque errore diverso da "non trovato" è un
		// problema infrastrutturale, non un diniego di autorizzazione.
		_, err := s.keys.GetMemberKey(r.Context(), v.ID, ver, sess.UserID)
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusForbidden, "non sei ancora abilitato crittograficamente alla versione corrente")
			return
		}
		if err != nil {
			s.internalErr(w, "putMemberKey: GetMemberKey fallita", err)
			return
		}
	}

	// Il destinatario deve essere un membro LOGICO: non ha senso caricare
	// una chiave per un utente che non dovrebbe nemmeno avere accesso al
	// vault aziendale (risposta uniforme 404, stessa logica "non esiste/non
	// è tuo" vista altrove: qui "non esiste" significa "non è un membro
	// autorizzato", che è l'informazione che NON vogliamo confermare o
	// negare esplicitamente con un 403 distinto).
	isMember, err := s.members.IsLogicalMember(r.Context(), v.ID, targetUserID)
	if err != nil {
		s.internalErr(w, "putMemberKey: IsLogicalMember fallita", err)
		return
	}
	if !isMember {
		writeErr(w, http.StatusNotFound, "utente non trovato tra i membri")
		return
	}

	if err := s.keys.PutMemberKey(r.Context(), v.ID, ver, targetUserID, req.WrappedKey, sess.UserID); err != nil {
		s.internalErr(w, "putMemberKey: PutMemberKey fallita", err)
		return
	}

	if bootstrapping {
		// Senza questo, StartRotation lascerebbe la versione per sempre a
		// status='rotating': CurrentVersion continuerebbe a vedere 0,
		// ListMembersMissingKey non la troverebbe mai, e nessun secondo
		// membro potrebbe mai ricevere la chiave (il ramo "else" sopra
		// richiede ver>0 per verificare chi è già abilitato). Il bootstrap
		// non ha nulla da migrare (è la primissima versione del vault, zero
		// elementi preesistenti): può quindi completarsi nello stesso
		// momento in cui si crea, a differenza di una rotazione vera e
		// propria che deve aspettare che tutti gli elementi esistenti siano
		// stati migrati (vedi rotation.go).
		if err := s.keys.CompleteRotation(r.Context(), v.ID, ver); err != nil {
			s.internalErr(w, "putMemberKey: CompleteRotation (bootstrap) fallita", err)
			return
		}
	}

	s.auditRecord(r.Context(), AuditEvent{
		ActorUserID:  sess.UserID,
		Action:       "vault.member.key_added",
		VaultID:      strPtr(v.ID),
		TargetUserID: strPtr(targetUserID),
		Metadata:     map[string]any{"key_version": ver},
	})

	writeJSON(w, http.StatusOK, map[string]any{"key_version": ver})
}

// companyVaultID è il piccolo helper comune alle rotte sugli elementi del
// vault aziendale: risolve l'id del vault (creandolo al volo se serve,
// EnsureCompany). Il controllo di membership va fatto dal chiamante PRIMA
// di invocare questo helper (vedi i quattro handler sotto): qui ci
// limitiamo a risolvere l'id, non a autorizzare.
func (s *Server) companyVaultID(w http.ResponseWriter, r *http.Request) (string, bool) {
	v, err := s.vaults.EnsureCompany(r.Context())
	if err != nil {
		s.internalErr(w, "companyVaultID: EnsureCompany fallita", err)
		return "", false
	}
	return v.ID, true
}

func (s *Server) listCompanyItems(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireCompanyMember(w, r)
	if !ok {
		return
	}
	vaultID, ok := s.companyVaultID(w, r)
	if !ok {
		return
	}
	s.listItems(w, r, vaultID, sess.UserID)
}

func (s *Server) createCompanyItem(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireCompanyMember(w, r)
	if !ok {
		return
	}
	vaultID, ok := s.companyVaultID(w, r)
	if !ok {
		return
	}
	s.createItem(w, r, vaultID, sess.UserID)
}

func (s *Server) getCompanyItem(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireCompanyMember(w, r)
	if !ok {
		return
	}
	vaultID, ok := s.companyVaultID(w, r)
	if !ok {
		return
	}
	s.getItem(w, r, vaultID, sess.UserID, r.PathValue("id"))
}

func (s *Server) updateCompanyItem(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireCompanyMember(w, r)
	if !ok {
		return
	}
	vaultID, ok := s.companyVaultID(w, r)
	if !ok {
		return
	}
	s.updateItem(w, r, vaultID, sess.UserID, r.PathValue("id"))
}

func (s *Server) deleteCompanyItem(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireCompanyMember(w, r)
	if !ok {
		return
	}
	vaultID, ok := s.companyVaultID(w, r)
	if !ok {
		return
	}
	s.deleteItem(w, r, vaultID, sess.UserID, r.PathValue("id"))
}
