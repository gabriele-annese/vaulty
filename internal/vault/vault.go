// Package vault implementa le rotte HTTP del vault zero-knowledge di
// Vaulty: identità crittografica dell'utente, vault personale, vault
// aziendale (con membership e rotazione della chiave) ed elementi cifrati.
//
// Punto cardine dell'intero package, da non perdere mai di vista mentre si
// legge il codice: il server qui dentro NON vede mai una chiave in chiaro,
// una passphrase o un contenuto decifrato. Ogni blob (`pk1.…`/`vk1.…`/
// `vi1.…`, vedi docs/VAULT_FORMAT.md) arriva e riparte come stringa opaca.
// Quello che il server valida è SOLO:
//   - la forma minima (il campo non è vuoto) — non il contenuto crittografico,
//     che non sa e non deve sapere interpretare;
//   - l'autorizzazione: chi può leggere/scrivere quale vault/elemento/chiave.
//
// Le interfacce sotto (VaultRepo, UserKeyRepo, MembershipRepo, KeyRepo,
// ItemRepo, AuditRepo) sono "consumer-defined": le definiamo qui, dal lato
// di chi le usa, e un altro package (internal/store/pg) scrive i tipi
// concreti che le implementano sopra Postgres. È il pattern idiomatico Go
// per questo caso — evita che internal/vault debba importare internal/store/pg
// (e quindi pgx) solo per conoscere un'interfaccia che userebbe comunque in
// modo generico.
package vault

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gabriele-annese/vaulty/internal/auth"
	"github.com/gabriele-annese/vaulty/internal/store"
)

// Vault è la rappresentazione minima di un vault esposta a questo package:
// un id opaco e il tipo ("personal" | "company"). Il contenuto (chiave,
// membri, elementi) vive nelle altre interfacce/tipi sotto.
type Vault struct {
	ID   string
	Kind string // "personal" | "company"
}

const (
	kindPersonal = "personal"
	kindCompany  = "company"
)

// Role è il ruolo di un membro nel vault aziendale (il vault personale non
// ha ruoli: ha un solo membro, il proprietario, che può sempre tutto su di
// esso). Slug inglesi minuscoli, come kindPersonal/kindCompany sopra: le
// etichette italiane ("Amministratore"/"Collaboratore"/"Lettore") sono
// responsabilità esclusiva del frontend, qui contano solo come valore di
// protocollo stabile (persistito in vault_members.role, vedi la migrazione
// 0002_vault_member_roles.sql).
type Role string

const (
	RoleAdmin        Role = "admin"
	RoleCollaborator Role = "collaborator"
	RoleReader       Role = "reader"
)

// VaultRepo gestisce l'esistenza dei due vault "speciali" di Vaulty: quello
// personale (uno per utente, creato al volo alla prima richiesta) e quello
// aziendale (uno solo per l'intera istanza, condiviso dai membri del gruppo
// aziendale). Non esiste un terzo tipo di vault in v1 (vedi
// docs/VAULT_FORMAT.md): niente CreateArbitrary, niente List generico.
type VaultRepo interface {
	GetPersonal(ctx context.Context, ownerUserID string) (Vault, error) // store.ErrNotFound
	CreatePersonal(ctx context.Context, ownerUserID string) (Vault, error)
	GetCompany(ctx context.Context) (Vault, error)
	EnsureCompany(ctx context.Context) (Vault, error)
}

// UserDisplayInfo è l'anagrafica minima, non crittografica, di un utente —
// usata SOLO per mostrare "chi è" nella UI (es. "Membri" del vault
// aziendale), MAI per decisioni di autorizzazione (quelle restano
// IsLogicalMember/Role). Campi vuoti se non impostati (colonne nullable di
// users, vedi 0001_initial.sql).
type UserDisplayInfo struct {
	Email       string
	DisplayName string
}

// UserKeyRepo gestisce l'identità dell'utente sulla tabella users: la coppia
// di chiavi crittografiche X25519 (vedi "Identità utente" in
// docs/VAULT_FORMAT.md — chiave pubblica in chiaro, chiave privata cifrata
// con la passphrase dell'utente, blob `pk1.…` opaco per noi) e la sua
// anagrafica minima non crittografica (email/nome, mai usata per
// autorizzare nulla).
type UserKeyRepo interface {
	// SetIdentity salva l'identità UNA SOLA VOLTA: store.ErrExists se
	// l'utente ne ha già una. Non è un limite tecnico ma una garanzia di
	// sicurezza deliberata (vedi putIdentity sotto): un client compromesso
	// non deve poter sovrascrivere silenziosamente l'identità di un utente.
	SetIdentity(ctx context.Context, userID, publicKey, encryptedPrivateKey string) error
	GetIdentity(ctx context.Context, userID string) (publicKey, encryptedPrivateKey string, err error) // store.ErrNotFound
	GetPublicKey(ctx context.Context, userID string) (string, error)

	// UpdatePrivateKey SOSTITUISCE il blob della chiave privata cifrata di
	// un utente che ha GIÀ un'identità (store.ErrNotFound se non ne ha
	// ancora una: va fatto l'onboarding con SetIdentity, non questo). A
	// differenza di SetIdentity, qui non c'è alcun vincolo "una sola volta":
	// questo metodo esiste apposta per cambiare la passphrase di sblocco
	// (il client ricifra la STESSA chiave privata con una NUOVA passphrase
	// e manda solo il nuovo blob). Non accetta mai una nuova public_key: la
	// chiave pubblica deve restare fissa, perché tutti i vk1.… già
	// wrappati per questo utente (vault personale e aziendale) sono legati
	// a quella chiave pubblica — cambiarla li renderebbe tutti inutilizzabili.
	UpdatePrivateKey(ctx context.Context, userID, newEncryptedPrivateKey string) error

	// GetDisplayInfo risolve l'anagrafica di un insieme di userID in una
	// sola query batch — pensata per listCompanyMembers, che altrimenti
	// dovrebbe fare N query separate per mostrare email/nome di ogni membro.
	// Nessuna voce nella mappa di ritorno per un userID inesistente (non è
	// un errore: un membro logico può referenziare un utente Keycloak che
	// non ha più una riga corrispondente, caso limite non bloccante per la
	// sola visualizzazione).
	GetDisplayInfo(ctx context.Context, userIDs []string) (map[string]UserDisplayInfo, error)
}

// MembershipRepo gestisce l'appartenenza LOGICA a un vault (aziendale):
// "chi dovrebbe avere accesso", indipendentemente da "chi ha già la chiave
// crittografica per leggerlo" (quello è KeyRepo sotto). La distinzione è
// voluta: un amministratore può aggiungere un membro al gruppo Keycloak
// /azienda (membership logica, gestita altrove — non c'è una rotta HTTP in
// questo package per Add/Remove, vedi routes.go) prima che qualcuno gli
// wrappi la chiave di vault corrente (membership crittografica).
type MembershipRepo interface {
	ListLogicalMembers(ctx context.Context, vaultID string) ([]string, error)
	AddLogicalMember(ctx context.Context, vaultID, userID, addedByUserID string) error
	RemoveLogicalMember(ctx context.Context, vaultID, userID string) error
	IsLogicalMember(ctx context.Context, vaultID, userID string) (bool, error)

	// GetRole ritorna il ruolo del membro, store.ErrNotFound se non è
	// (ancora) membro logico — non esiste un ruolo "di default" per un non
	// membro, serve prima una AddLogicalMember.
	GetRole(ctx context.Context, vaultID, userID string) (Role, error)

	// ListLogicalMembersWithRoles sostituisce ListLogicalMembers SOLO per
	// listCompanyMembers, che deve mostrare anche il ruolo di ciascuno:
	// ListLogicalMembers resta invariata per gli altri chiamanti che hanno
	// bisogno solo degli ID (es. putMemberKey, ListMembersMissingKey).
	ListLogicalMembersWithRoles(ctx context.Context, vaultID string) ([]MemberWithRole, error)

	// SetRole cambia il ruolo di un membro già esistente. store.ErrLastAdmin
	// se l'operazione lascerebbe il vault senza nemmeno un Amministratore
	// (vedi requireCompanyRole/putMemberRole sotto per l'enforcement HTTP):
	// l'implementazione Postgres la rifiuta a livello transazionale, non
	// solo con un controllo applicativo precedente, per chiudere la stessa
	// finestra di corsa già vista altrove in questo package (due admin che
	// si retrocedono a vicenda nello stesso istante).
	SetRole(ctx context.Context, vaultID, userID string, newRole Role) error
}

// MemberWithRole è un membro logico insieme al proprio ruolo corrente —
// vedi ListLogicalMembersWithRoles sopra.
type MemberWithRole struct {
	UserID string
	Role   Role
}

// KeyRepo gestisce le VERSIONI della chiave simmetrica di un vault e le sue
// copie wrappate (`vk1.…`) per membro. Il server non genera né wrappa mai
// questa chiave (non la possiede): può solo far avanzare il numero di
// versione (StartRotation) e immagazzinare blob che un client già abilitato
// gli consegna (PutMemberKey) — vedi "Rotazione della chiave di vault" in
// docs/VAULT_FORMAT.md per la semantica completa.
type KeyRepo interface {
	CurrentVersion(ctx context.Context, vaultID string) (int, error) // 0 = non ancora inizializzato

	// RotatingVersion ritorna la versione con status='rotating' per questo
	// vault se una rotazione (o la primissima inizializzazione) è
	// attualmente in corso, 0 se nessuna. Invariante mantenuta da
	// StartRotation/CompleteRotation: al più UNA versione 'rotating' per
	// vault alla volta. È la fonte di verità per "è in corso un rinnovo
	// adesso?" — CurrentVersion da sola non basta: resta deliberatamente
	// sulla versione attiva VECCHIA per tutta la durata di una rotazione
	// (vedi il suo commento), quindi non può essere usata per rilevare se
	// una rotazione sia in corso né per sapere verso quale versione si sta
	// migrando.
	RotatingVersion(ctx context.Context, vaultID string) (int, error)

	// StartRotation crea una nuova versione 'rotating'. store.ErrExists se
	// un'altra versione 'rotating' esiste già per questo vault (invariante
	// "al più una alla volta" imposta a livello di database, non solo
	// controllata prima della chiamata — un controllo precedente via
	// RotatingVersion()==0 non basta da solo: due chiamate concorrenti
	// possono entrambe superarlo prima che l'altra scriva, vedi il commento
	// sull'indice parziale in internal/store/pg/keys.go). Il chiamante
	// (startOrContinueRotation) tratta store.ErrExists come lo stesso esito
	// idempotente "rotazione già in corso" che avrebbe ottenuto vedendo
	// RotatingVersion()>0 fin dall'inizio, non come un errore.
	StartRotation(ctx context.Context, vaultID, createdBy string) (newVersion int, err error)
	PutMemberKey(ctx context.Context, vaultID string, version int, userID, wrappedKey, createdBy string) error
	GetMemberKey(ctx context.Context, vaultID string, version int, userID string) (string, error) // store.ErrNotFound
	ListMembersMissingKey(ctx context.Context, vaultID string, version int) ([]string, error)
	CompleteRotation(ctx context.Context, vaultID string, version int) error
}

// Item è un elemento cifrato del vault (blob `vi1.…`, opaco). KeyVersion
// dice con quale versione della chiave di vault è stato cifrato: è il campo
// che guida tutta la logica di rotazione (vedi rotation.go).
type Item struct {
	ID, VaultID          string
	KeyVersion           int
	Ciphertext           string
	CreatedBy            string
	CreatedAt, UpdatedAt time.Time
}

// ItemRepo gestisce il CRUD degli elementi. Ogni metodo richiede vaultID: è
// la base del controllo di autorizzazione in tutto questo package — non
// risolviamo MAI un item per solo ID, sempre per (vaultID, itemID) insieme,
// dove vaultID viene SEMPRE dalla sessione corrente (il vault personale
// dell'utente, o il vault aziendale), mai da un parametro fornito dal
// client. Questo è ciò che impedisce a un utente di leggere/scrivere un
// item di un vault che non è il suo semplicemente indovinandone l'id (vedi
// i commenti in items.go).
type ItemRepo interface {
	List(ctx context.Context, vaultID string) ([]Item, error)
	Get(ctx context.Context, vaultID, itemID string) (Item, error) // store.ErrNotFound
	Create(ctx context.Context, vaultID string, keyVersion int, ciphertext, createdBy string) (Item, error)
	Update(ctx context.Context, vaultID, itemID string, keyVersion int, ciphertext string) error
	Delete(ctx context.Context, vaultID, itemID string) error
	ListByKeyVersion(ctx context.Context, vaultID string, version int) ([]Item, error) // per riprendere una rotazione
}

// AuditEvent è una singola riga dell'audit log. Metadata deve contenere
// SOLO numeri/id/stringhe non sensibili (es. {"key_version": 3}): MAI
// ciphertext, chiavi wrappate o qualunque blob crittografico — l'audit log
// esiste per capire "chi ha fatto cosa e quando", non per diventare esso
// stesso un secondo posto dove un bug potrebbe far fuoriuscire un segreto.
type AuditEvent struct {
	ActorUserID, Action           string
	VaultID, ItemID, TargetUserID *string
	Metadata                      map[string]any
}

type AuditRepo interface {
	Record(ctx context.Context, e AuditEvent) error
}

// Options raccoglie la configurazione trasversale del server (oggi solo il
// logger) — stesso pattern di internal/api.Options e internal/auth.Options:
// se Logger è nil, New risolve a slog.Default() una volta, così nessun
// handler deve controllare "è nil?" ad ogni log.
type Options struct {
	Logger *slog.Logger
}

// Server raccoglie tutte le dipendenze (le interfacce sopra) e la
// configurazione. Tenere i repository come campi di interfaccia, non come
// tipi concreti *pg.Xxx, è ciò che permette ai test di questo package di
// usare fake in-memory senza mai avviare un Postgres vero (vedi
// vault_test.go).
type Server struct {
	vaults   VaultRepo
	userKeys UserKeyRepo
	members  MembershipRepo
	keys     KeyRepo
	items    ItemRepo
	audit    AuditRepo
	opts     Options
	logger   *slog.Logger
}

func New(vaults VaultRepo, userKeys UserKeyRepo, members MembershipRepo, keys KeyRepo, items ItemRepo, audit AuditRepo, opts Options) *Server {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{
		vaults:   vaults,
		userKeys: userKeys,
		members:  members,
		keys:     keys,
		items:    items,
		audit:    audit,
		opts:     opts,
		logger:   logger,
	}
}

// =================== helper condivisi tra tutti gli handler ===================

// requireSession legge la sessione dal context e, se assente, scrive
// direttamente la risposta 401 e ritorna ok=false. In produzione questo
// caso non dovrebbe mai verificarsi: chi assembla il server finale compone
// auth.RequireSession SOPRA Routes() (vedi il commento in routes.go), quindi
// la sessione c'è sempre quando un handler di questo package viene
// eseguito. Lo controlliamo comunque qui come difesa in profondità — e
// perché è l'unico modo per testare questo package con httptest senza far
// girare l'intera catena di auth ogni volta (anche se i test "veri" la
// fanno girare per davvero, vedi vault_test.go) — mai andare in panic su
// una Session zero-value per un bug di composizione altrui.
func (s *Server) requireSession(w http.ResponseWriter, r *http.Request) (auth.Session, bool) {
	sess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		writeErr(w, http.StatusUnauthorized, "sessione non trovata")
		return auth.Session{}, false
	}
	return sess, true
}

// requireCompanyMember è requireSession + un controllo aggiuntivo che la
// sessione appartenga a un membro aziendale. Come sopra: difesa in
// profondità, l'enforcement "vero" è auth.RequireCompanyMember a monte.
func (s *Server) requireCompanyMember(w http.ResponseWriter, r *http.Request) (auth.Session, bool) {
	sess, ok := s.requireSession(w, r)
	if !ok {
		return auth.Session{}, false
	}
	if !sess.IsCompanyMember {
		writeErr(w, http.StatusForbidden, "riservato ai membri dell'azienda")
		return auth.Session{}, false
	}
	return sess, true
}

// requireCompanyRole verifica che sess.UserID abbia, per il vault aziendale
// vaultID, uno dei ruoli in allowed — altrimenti scrive 403 e ritorna
// ok=false. Risolve il ruolo tramite s.members.GetRole: se il chiamante non
// è nemmeno membro LOGICO (store.ErrNotFound), lo trattiamo come lo stesso
// 403 "non autorizzato", non come un errore interno — è difesa in
// profondità, lo stesso principio di requireCompanyMember sopra, applicata
// qui a un livello più fine (non solo "sei membro", ma "sei il ruolo
// giusto"). Chi chiama questo helper deve aver già risolto vaultID (es. via
// EnsureCompany/companyVaultID) PRIMA di invocarlo: qui ci limitiamo ad
// autorizzare, non a risolvere il vault.
func (s *Server) requireCompanyRole(w http.ResponseWriter, r *http.Request, sess auth.Session, vaultID string, allowed ...Role) bool {
	role, err := s.members.GetRole(r.Context(), vaultID, sess.UserID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internalErr(w, "requireCompanyRole: GetRole fallita", err)
		return false
	}
	for _, a := range allowed {
		if role == a {
			return true
		}
	}
	writeErr(w, http.StatusForbidden, "il tuo ruolo non ha i permessi per questa operazione")
	return false
}

// auditRecord scrive un evento di audit senza mai far fallire la richiesta
// HTTP per questo. Motivazione: quando arriviamo qui l'operazione
// principale (es. l'elemento è già stato salvato cifrato) è già riuscita —
// un utente non deve ricevere un 500 perché il sistema di audit interno ha
// un problema. Logghiamo comunque l'errore per non perdere visibilità: un
// audit log che silenziosamente perde eventi senza che nessuno se ne accorga
// è un problema di sicurezza a sua volta (D9/D-security del progetto: se
// serve indagare un incidente, un buco nell'audit log è l'ultima cosa che
// si vuole scoprire in quel momento).
func (s *Server) auditRecord(ctx context.Context, e AuditEvent) {
	if err := s.audit.Record(ctx, e); err != nil {
		s.logger.Error("audit: scrittura evento fallita", "action", e.Action, "err", err)
	}
}

func strPtr(v string) *string { return &v }
