package vault

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gabriele-annese/vaulty/internal/store"
)

// maxMemberKeyBodyBytes limita il body di POST .../members/{userID}/key. Il
// blob vk1.… ha dimensione FISSA (92 byte grezzi, vedi "Wrapping della
// chiave di vault" in docs/VAULT_FORMAT.md), quindi dopo base64url resta
// ben sotto questo margine; stesso principio di maxIdentityBodyBytes.
const maxMemberKeyBodyBytes = 4 << 10

// maxMemberRoleBodyBytes limita il body di PUT .../members/{userID}/role:
// il body è un solo slug breve ({"role":"admin"|"collaborator"|"reader"}),
// 1 KiB è già largamente abbondante — stesso principio di maxMemberKeyBodyBytes.
const maxMemberRoleBodyBytes = 1 << 10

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

// getCompanyKey implementa GET /api/vault/company/key[?version=N]: ritorna
// la propria copia wrappata (vk1.…) della chiave di vault aziendale.
//
// A differenza del vault personale, qui il parametro `version` è
// deliberatamente OPZIONALE E SELEZIONABILE (default: la versione corrente
// "active"), non solo "quella corrente": un membro che riprende una
// rotazione già in corso (vedi "Rotazione della chiave di vault" in
// VAULT_FORMAT.md, punto 4 — "qualunque altro membro corrente può
// riprendere") deve poter unwrappare la VECCHIA versione per decifrare gli
// elementi non ancora migrati, non solo quella nuova. Senza questo
// parametro, un membro che si connette a metà rotazione non potrebbe
// recuperare la vecchia chiave e la migrazione si bloccherebbe.
func (s *Server) getCompanyKey(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireCompanyMember(w, r)
	if !ok {
		return
	}

	v, err := s.vaults.EnsureCompany(r.Context())
	if err != nil {
		s.internalErr(w, "getCompanyKey: EnsureCompany fallita", err)
		return
	}

	ver := s.resolveCompanyKeyVersion(w, r, v.ID)
	if ver == 0 { // resolveCompanyKeyVersion ha già scritto la risposta di errore
		return
	}

	wrapped, err := s.keys.GetMemberKey(r.Context(), v.ID, ver, sess.UserID)
	if errors.Is(err, store.ErrNotFound) {
		// Caso normale (non un'anomalia, a differenza del vault personale):
		// un membro può legittimamente non avere ancora una chiave a questa
		// versione (è il "rischio accettato" documentato in VAULT_FORMAT.md
		// — in attesa che un collega lo abiliti).
		writeErr(w, http.StatusNotFound, "non hai ancora accesso crittografico a questa versione della chiave")
		return
	}
	if err != nil {
		s.internalErr(w, "getCompanyKey: GetMemberKey fallita", err)
		return
	}

	s.auditRecord(r.Context(), AuditEvent{
		ActorUserID: sess.UserID,
		Action:      "vault.company.key_read",
		VaultID:     strPtr(v.ID),
		Metadata:    map[string]any{"key_version": ver},
	})

	writeJSON(w, http.StatusOK, map[string]any{"wrapped_key": wrapped, "key_version": ver})
}

// resolveCompanyKeyVersion legge ?version=N dalla query string, oppure
// ritorna la versione corrente se assente. Ritorna ver==0 SOLO dopo aver già
// scritto una risposta di errore (400 per un valore malformato, 404 se non
// esiste ancora alcuna versione) — il chiamante controlla `ver == 0` per
// decidere se interrompersi, perché 0 non è mai una versione valida da
// restituire con successo (stesso significato "non ancora inizializzato"
// usato ovunque in questo package).
func (s *Server) resolveCompanyKeyVersion(w http.ResponseWriter, r *http.Request, vaultID string) int {
	raw := r.URL.Query().Get("version")
	if raw == "" {
		cur, err := s.keys.CurrentVersion(r.Context(), vaultID)
		if err != nil {
			s.internalErr(w, "resolveCompanyKeyVersion: CurrentVersion fallita", err)
			return 0
		}
		if cur == 0 {
			writeErr(w, http.StatusNotFound, "chiave del vault non ancora inizializzata")
			return 0
		}
		return cur
	}

	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		writeErr(w, http.StatusBadRequest, "version deve essere un intero positivo")
		return 0
	}
	return v
}

// getMemberPublicKey implementa GET /api/vault/company/members/{userID}/public-key:
// ritorna la chiave pubblica di un membro, necessaria lato client per
// wrappare la chiave di vault per lui (abilitarlo, o ridistribuire dopo una
// rotazione — vedi putMemberKey). Lacuna scoperta in fase di progettazione
// del frontend: senza questa rotta, chi abilita un collega non ha modo di
// conoscere la sua chiave pubblica. Non è un segreto (è pensata per essere
// condivisa), ma non c'è motivo di esporla fuori dal team aziendale, quindi
// resta dietro RequireCompanyMember come le altre rotte di questo file.
//
// Admin-only (vedi requireCompanyRole sotto): questa rotta è utile SOLO come
// precursore di putMemberKey per un altro membro (bisogna conoscerne la
// chiave pubblica per wrappargli la chiave di vault) — da quando
// putMemberKey verso un altro utente è admin-only, non ha più senso
// lasciare questa aperta a ruoli che poi non potrebbero comunque completare
// l'operazione per cui serve.
func (s *Server) getMemberPublicKey(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireCompanyMember(w, r)
	if !ok {
		return
	}

	targetUserID := r.PathValue("userID")

	v, err := s.vaults.EnsureCompany(r.Context())
	if err != nil {
		s.internalErr(w, "getMemberPublicKey: EnsureCompany fallita", err)
		return
	}
	if !s.requireCompanyRole(w, r, sess, v.ID, RoleAdmin) {
		return
	}
	isMember, err := s.members.IsLogicalMember(r.Context(), v.ID, targetUserID)
	if err != nil {
		s.internalErr(w, "getMemberPublicKey: IsLogicalMember fallita", err)
		return
	}
	if !isMember {
		writeErr(w, http.StatusNotFound, "utente non trovato tra i membri")
		return
	}

	pub, err := s.userKeys.GetPublicKey(r.Context(), targetUserID)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "l'utente non ha ancora impostato la propria identità crittografica")
		return
	}
	if err != nil {
		s.internalErr(w, "getMemberPublicKey: GetPublicKey fallita", err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"public_key": pub})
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

	logical, err := s.members.ListLogicalMembersWithRoles(r.Context(), v.ID)
	if err != nil {
		s.internalErr(w, "listCompanyMembers: ListLogicalMembersWithRoles fallita", err)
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

	ids := make([]string, len(logical))
	for i, mem := range logical {
		ids[i] = mem.UserID
	}
	displayInfo, err := s.userKeys.GetDisplayInfo(r.Context(), ids)
	if err != nil {
		s.internalErr(w, "listCompanyMembers: GetDisplayInfo fallita", err)
		return
	}

	type memberView struct {
		UserID      string `json:"user_id"`
		HasKey      bool   `json:"has_key"`
		Role        string `json:"role"`
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
	}
	out := make([]memberView, len(logical))
	for i, mem := range logical {
		info := displayInfo[mem.UserID]
		out[i] = memberView{
			UserID:      mem.UserID,
			HasKey:      ver > 0 && !missing[mem.UserID],
			Role:        string(mem.Role),
			Email:       info.Email,
			DisplayName: info.DisplayName,
		}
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

	// Autorizzazione PRIMA della precondizione crittografica sotto: se il
	// chiamante sta caricando una chiave per QUALCUN ALTRO (non per sé
	// stesso — autoabilitarsi resta aperto a tutti, vedi i casi più sotto),
	// deve essere Amministratore. Un non-admin riceve così un 403 pulito e
	// immediato invece di un esito che dipenderebbe dallo stato
	// crittografico corrente (es. un 409 "chiave già stabilita" che non
	// c'entra nulla col vero motivo del rifiuto).
	if targetUserID != sess.UserID {
		if !s.requireCompanyRole(w, r, sess, v.ID, RoleAdmin) {
			return
		}
	}

	active, err := s.keys.CurrentVersion(r.Context(), v.ID)
	if err != nil {
		s.internalErr(w, "putMemberKey: CurrentVersion fallita", err)
		return
	}
	rotating, err := s.keys.RotatingVersion(r.Context(), v.ID)
	if err != nil {
		s.internalErr(w, "putMemberKey: RotatingVersion fallita", err)
		return
	}

	// "firstEverVersion" (non "bootstrapping": vedi sotto, i due non
	// coincidono più) è vero sia nel caso pulito (nessuna versione è mai
	// esistita) sia nel caso di recupero da un crash avvenuto PRIMA che il
	// primissimo bootstrap si completasse (StartRotation già eseguita,
	// CompleteRotation no: active==0 ma rotating>0). In entrambi i casi non
	// esiste ancora nessun elemento da migrare (è letteralmente la prima
	// versione del vault), quindi può completarsi da sola non appena
	// qualcuno vi stabilisce la propria chiave — vedi più sotto.
	firstEverVersion := active == 0

	ver := rotating
	if ver == 0 {
		ver = active
	}

	switch {
	case ver == 0:
		// Nessuna versione esiste affatto: bisogna crearne la primissima.
		// Permesso solo per se stessi (vedi il commento sopra la
		// funzione): non avrebbe senso fidarsi di un wrap "per conto di
		// terzi" quando ancora nessuno è verificato.
		if targetUserID != sess.UserID {
			writeErr(w, http.StatusForbidden, "nessuna versione di chiave esiste ancora: solo un membro può stabilire la propria chiave iniziale")
			return
		}
		newVer, err := s.keys.StartRotation(r.Context(), v.ID, sess.UserID)
		if errors.Is(err, store.ErrExists) {
			// Un'altra richiesta concorrente ha vinto la stessa corsa
			// (es. due membri che attivano il vault aziendale nello stesso
			// istante, la primissima volta in assoluto): l'indice a
			// livello di database (vedi lo stesso store.ErrExists in
			// internal/store/pg/keys.go) ha impedito una seconda versione
			// simultanea. Non proviamo a "agganciarci" alla versione
			// dell'altra richiesta qui: il nostro `firstEverVersion`
			// resterebbe vero mentre la rotazione non è più "nostra" da
			// completare, un percorso più complesso da chiudere bene per
			// un caso estremamente raro (il primo bootstrap in assoluto,
			// non una rotazione ordinaria). Più semplice e sicuro chiedere
			// al client di ricaricare e riprovare: a quel punto vedrà la
			// versione già stabilita dall'altra richiesta.
			writeErr(w, http.StatusConflict, "un altro membro ha appena stabilito la chiave iniziale: ricarica e riprova")
			return
		}
		if err != nil {
			s.internalErr(w, "putMemberKey: StartRotation (bootstrap) fallita", err)
			return
		}
		ver = newVer

	default:
		// Il chiamante deve già avere una chiave valida a `ver` —
		// qualunque errore diverso da "non trovato" è un problema
		// infrastrutturale, non un diniego di autorizzazione.
		_, err := s.keys.GetMemberKey(r.Context(), v.ID, ver, sess.UserID)
		switch {
		case err != nil && !errors.Is(err, store.ErrNotFound):
			s.internalErr(w, "putMemberKey: GetMemberKey fallita", err)
			return

		case errors.Is(err, store.ErrNotFound) && rotating > 0 && ver == rotating && targetUserID == sess.UserID:
			// Il chiamante non ha ancora una chiave alla versione in
			// rinnovo: unico caso in cui questo è permesso, l'autoabilitazione
			// di chi ha appena avviato (o sta riprendendo) il rinnovo e deve
			// stabilire la PROPRIA copia della nuova chiave simmetrica
			// (generata lato client, vedi avviaORiprendiRinnovo in
			// web/src/routes/vault/aziendale/+page.svelte — il server non
			// genera né vede mai questa chiave, docs/VAULT_FORMAT.md).
			//
			// Due controlli aggiuntivi, entrambi necessari:
			//  1. Se esisteva una versione attiva precedente, il chiamante
			//     deve già avervi accesso: prova che fosse già un membro
			//     legittimo PRIMA del rinnovo, non solo un membro logico
			//     (Keycloak) senza ancora alcuna chiave.
			//  2. Nessun altro membro deve avere ancora stabilito la chiave
			//     a questa versione: altrimenti non staremmo riconoscendo
			//     "chi ha generato la vera chiave", ma permettendo a un
			//     secondo chiamante di inventarne una DIVERSA per la
			//     STESSA versione — due "verità" in conflitto per lo
			//     stesso key_version (rischio residuo accettato: rimane
			//     una finestra di corsa teorica fra il controllo e la
			//     scrittura se due membri già abilitati cliccano "rinnova"
			//     nello stesso istante, nello stesso spirito di "rischio
			//     accettato" già documentato altrove in VAULT_FORMAT.md).
			if active > 0 {
				if _, err := s.keys.GetMemberKey(r.Context(), v.ID, active, sess.UserID); errors.Is(err, store.ErrNotFound) {
					writeErr(w, http.StatusForbidden, "non avevi accesso crittografico nemmeno alla versione precedente del vault aziendale")
					return
				} else if err != nil {
					s.internalErr(w, "putMemberKey: GetMemberKey (versione precedente) fallita", err)
					return
				}
			}
			logical, err := s.members.ListLogicalMembers(r.Context(), v.ID)
			if err != nil {
				s.internalErr(w, "putMemberKey: ListLogicalMembers fallita", err)
				return
			}
			missing, err := s.keys.ListMembersMissingKey(r.Context(), v.ID, ver)
			if err != nil {
				s.internalErr(w, "putMemberKey: ListMembersMissingKey fallita", err)
				return
			}
			if len(missing) != len(logical) {
				writeErr(w, http.StatusConflict, "un collega ha già stabilito la chiave per questa versione: chiedi a lui/lei di abilitarti")
				return
			}

		case errors.Is(err, store.ErrNotFound):
			writeErr(w, http.StatusForbidden, "non sei ancora abilitato crittograficamente alla versione corrente")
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

	if firstEverVersion {
		// Senza questo, StartRotation lascerebbe la versione per sempre a
		// status='rotating': CurrentVersion continuerebbe a vedere 0,
		// ListMembersMissingKey non la troverebbe mai, e nessun secondo
		// membro potrebbe mai ricevere la chiave (il ramo "default" sopra
		// richiede ver>0 per verificare chi è già abilitato). La
		// primissima versione non ha nulla da migrare (zero elementi
		// preesistenti): può quindi completarsi nello stesso momento in
		// cui si stabilisce, a differenza di una rotazione vera e propria
		// che deve aspettare che tutti gli elementi esistenti siano stati
		// migrati (vedi rotation.go).
		if err := s.keys.CompleteRotation(r.Context(), v.ID, ver); err != nil {
			s.internalErr(w, "putMemberKey: CompleteRotation (prima versione) fallita", err)
			return
		}

		// Auto-promozione del primo bootstrapper ad Amministratore: chi
		// stabilisce la primissima versione della chiave è, per
		// costruzione, l'unico membro verificato che esista in questo
		// momento (vedi il caso "ver == 0" sopra: solo per sé stessi) —
		// deve quindi diventare l'Amministratore iniziale, altrimenti il
		// vault aziendale nascerebbe senza nessuno autorizzato a gestire
		// membri/ruoli/rotazioni. Promuovere *a* admin non può mai
		// scatenare store.ErrLastAdmin (quell'errore scatta solo togliendo
		// l'ultimo admin, mai aggiungendone uno).
		if err := s.members.SetRole(r.Context(), v.ID, sess.UserID, RoleAdmin); err != nil {
			s.internalErr(w, "putMemberKey: SetRole (auto-promozione bootstrap) fallita", err)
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

type memberRoleReq struct {
	Role string `json:"role"`
}

// putMemberRole implementa PUT /api/vault/company/members/{userID}/role:
// cambia il ruolo di un membro logico esistente. Admin-only (solo un
// Amministratore può cambiare il ruolo di un altro membro, vedi la matrice
// dei permessi in .plan/DECISIONS.md D38) — a differenza di putMemberKey,
// qui non esiste alcun caso di "cambio per sé stessi" permesso a tutti: il
// frontend disabilita esplicitamente il proprio controllo di ruolo nella
// propria riga ("non puoi cambiare il tuo stesso ruolo"), ma lo facciamo
// rispettare anche qui lato server — requireCompanyRole(..., RoleAdmin)
// sotto non fa distinzione fra "sto cambiando il mio ruolo" e "quello di un
// altro", è sempre admin-only.
//
// Validazione dei 3 slug prima di toccare lo storage (400 su un valore che
// non è uno dei tre ruoli noti): un valore arbitrario scriverebbe comunque
// nel CHECK constraint lato database (vedi la migrazione
// 0002_vault_member_roles.sql), ma farlo fallire prima, con un messaggio
// chiaro, evita di propagare un errore SQL grezzo al client.
func (s *Server) putMemberRole(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.requireCompanyMember(w, r)
	if !ok {
		return
	}

	targetUserID := r.PathValue("userID")

	v, err := s.vaults.EnsureCompany(r.Context())
	if err != nil {
		s.internalErr(w, "putMemberRole: EnsureCompany fallita", err)
		return
	}

	if !s.requireCompanyRole(w, r, sess, v.ID, RoleAdmin) {
		return
	}

	var req memberRoleReq
	if !decodeJSON(w, r, maxMemberRoleBodyBytes, &req) {
		return
	}
	newRole := Role(req.Role)
	if newRole != RoleAdmin && newRole != RoleCollaborator && newRole != RoleReader {
		writeErr(w, http.StatusBadRequest, "role deve essere uno tra admin, collaborator, reader")
		return
	}

	isMember, err := s.members.IsLogicalMember(r.Context(), v.ID, targetUserID)
	if err != nil {
		s.internalErr(w, "putMemberRole: IsLogicalMember fallita", err)
		return
	}
	if !isMember {
		writeErr(w, http.StatusNotFound, "utente non trovato tra i membri")
		return
	}

	// Letto PRIMA del cambio: serve solo per l'audit (old_role/new_role),
	// non per decidere se procedere — quella decisione la prende SetRole
	// stessa, a livello transazionale (vedi il suo commento in
	// internal/store/pg/members.go).
	oldRole, err := s.members.GetRole(r.Context(), v.ID, targetUserID)
	if err != nil {
		s.internalErr(w, "putMemberRole: GetRole (per audit) fallita", err)
		return
	}

	if err := s.members.SetRole(r.Context(), v.ID, targetUserID, newRole); err != nil {
		if errors.Is(err, store.ErrLastAdmin) {
			writeErr(w, http.StatusConflict, "non puoi togliere il ruolo di amministratore all'ultimo amministratore rimasto")
			return
		}
		s.internalErr(w, "putMemberRole: SetRole fallita", err)
		return
	}

	s.auditRecord(r.Context(), AuditEvent{
		ActorUserID:  sess.UserID,
		Action:       "vault.company.role_changed",
		VaultID:      strPtr(v.ID),
		TargetUserID: strPtr(targetUserID),
		Metadata:     map[string]any{"old_role": string(oldRole), "new_role": string(newRole)},
	})

	writeJSON(w, http.StatusOK, map[string]any{"role": string(newRole)})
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
	if !s.requireCompanyRole(w, r, sess, vaultID, RoleAdmin, RoleCollaborator) {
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
	if !s.requireCompanyRole(w, r, sess, vaultID, RoleAdmin, RoleCollaborator) {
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
	if !s.requireCompanyRole(w, r, sess, vaultID, RoleAdmin, RoleCollaborator) {
		return
	}
	s.deleteItem(w, r, vaultID, sess.UserID, r.PathValue("id"))
}
