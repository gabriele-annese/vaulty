package vault

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/gabriele-annese/vaulty/internal/auth"
	"github.com/gabriele-annese/vaulty/internal/store"
)

// memStore è un fake in-memory che implementa TUTTE le interfacce di questo
// package (VaultRepo, UserKeyRepo, MembershipRepo, KeyRepo, ItemRepo,
// AuditRepo) sopra semplici mappe protette da un unico mutex.
//
// Tenerle in un solo tipo (invece di sei tipi separati) è una scelta
// deliberata: KeyRepo.ListMembersMissingKey ha bisogno di conoscere
// l'elenco dei membri logici per calcolare chi manca, e in Postgres questo
// sarà verosimilmente un JOIN tra due tabelle — qui replichiamo la stessa
// cosa più semplicemente condividendo lo stato tra le "interfacce", senza
// dover inventare un modo per farle comunicare tra loro attraverso la rete
// di fake separati. Il mutex unico è più grossolano di quanto sarebbe
// Postgres (che ha lock per riga), ma per un fake di test usato con
// -race è esattamente ciò che serve: corretto e semplice, non performante.
type memStore struct {
	mu sync.Mutex

	personalVaults map[string]Vault // ownerUserID -> vault
	companyVault   *Vault
	nextVaultID    int

	identities  map[string][2]string       // userID -> [publicKey, encryptedPrivateKey]
	displayInfo map[string]UserDisplayInfo // userID -> anagrafica (facoltativa, vedi setDisplayInfo)

	logicalMembers map[string]map[string]Role // vaultID -> userID -> ruolo corrente

	// activeVersion/rotatingVersion/maxVersion replicano la stessa
	// distinzione a tre stati di vault_key_versions.status in Postgres
	// (active/rotating/retired, vedi internal/store/pg/keys.go): un unico
	// contatore "versione corrente" nasconderebbe esattamente il bug che
	// questi test devono poter catturare (CurrentVersion che resta
	// sull'attiva VECCHIA per tutta la durata di una rotazione, distinta
	// dalla versione rotating verso cui si sta migrando).
	activeVersion   map[string]int    // vaultID -> versione 'active' (0 = non inizializzato)
	rotatingVersion map[string]int    // vaultID -> versione 'rotating' in corso (0 = nessuna)
	maxVersion      map[string]int    // vaultID -> massimo numero di versione mai allocato
	memberKeys      map[string]string // "vaultID|version|userID" -> wrappedKey
	retired         map[string]bool   // "vaultID|version" -> true se CompleteRotation è stata chiamata

	items      map[string]Item // itemID -> Item
	nextItemID int

	auditLog []AuditEvent
}

func newMemStore() *memStore {
	return &memStore{
		personalVaults:  map[string]Vault{},
		identities:      map[string][2]string{},
		displayInfo:     map[string]UserDisplayInfo{},
		logicalMembers:  map[string]map[string]Role{},
		activeVersion:   map[string]int{},
		rotatingVersion: map[string]int{},
		maxVersion:      map[string]int{},
		memberKeys:      map[string]string{},
		retired:         map[string]bool{},
		items:           map[string]Item{},
	}
}

func memberKeyMapKey(vaultID string, version int, userID string) string {
	return fmt.Sprintf("%s|%d|%s", vaultID, version, userID)
}

// ---------- VaultRepo ----------

func (m *memStore) GetPersonal(ctx context.Context, ownerUserID string) (Vault, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.personalVaults[ownerUserID]
	if !ok {
		return Vault{}, store.ErrNotFound
	}
	return v, nil
}

func (m *memStore) CreatePersonal(ctx context.Context, ownerUserID string) (Vault, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v, ok := m.personalVaults[ownerUserID]; ok {
		// Idempotente: due richieste concorrenti per lo stesso utente non
		// devono produrre due vault diversi.
		return v, nil
	}
	m.nextVaultID++
	v := Vault{ID: fmt.Sprintf("personal-%d", m.nextVaultID), Kind: kindPersonal}
	m.personalVaults[ownerUserID] = v
	return v, nil
}

func (m *memStore) GetCompany(ctx context.Context) (Vault, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.companyVault == nil {
		return Vault{}, store.ErrNotFound
	}
	return *m.companyVault, nil
}

func (m *memStore) EnsureCompany(ctx context.Context) (Vault, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.companyVault == nil {
		m.nextVaultID++
		v := Vault{ID: fmt.Sprintf("company-%d", m.nextVaultID), Kind: kindCompany}
		m.companyVault = &v
	}
	return *m.companyVault, nil
}

// ---------- UserKeyRepo ----------

func (m *memStore) SetIdentity(ctx context.Context, userID, publicKey, encryptedPrivateKey string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.identities[userID]; ok {
		return store.ErrExists
	}
	m.identities[userID] = [2]string{publicKey, encryptedPrivateKey}
	return nil
}

func (m *memStore) GetIdentity(ctx context.Context, userID string) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.identities[userID]
	if !ok {
		return "", "", store.ErrNotFound
	}
	return id[0], id[1], nil
}

func (m *memStore) GetPublicKey(ctx context.Context, userID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.identities[userID]
	if !ok {
		return "", store.ErrNotFound
	}
	return id[0], nil
}

func (m *memStore) UpdatePrivateKey(ctx context.Context, userID, newEncryptedPrivateKey string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.identities[userID]
	if !ok {
		return store.ErrNotFound
	}
	m.identities[userID] = [2]string{id[0], newEncryptedPrivateKey}
	return nil
}

// setDisplayInfo imposta l'anagrafica fake di userID, per i test che devono
// verificare che listCompanyMembers la esponga. Senza chiamarla, un utente
// semplicemente non compare nella mappa ritornata da GetDisplayInfo (stesso
// comportamento dell'implementazione Postgres per un id senza riga/colonne
// nulle).
func (m *memStore) setDisplayInfo(userID string, info UserDisplayInfo) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.displayInfo[userID] = info
}

func (m *memStore) GetDisplayInfo(ctx context.Context, userIDs []string) (map[string]UserDisplayInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]UserDisplayInfo{}
	for _, id := range userIDs {
		if info, ok := m.displayInfo[id]; ok {
			out[id] = info
		}
	}
	return out, nil
}

// ---------- MembershipRepo ----------

func (m *memStore) ListLogicalMembers(ctx context.Context, vaultID string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for id := range m.logicalMembers[vaultID] {
		out = append(out, id)
	}
	return out, nil
}

// AddLogicalMember imposta RoleCollaborator di default SOLO se l'utente non
// è già presente: un re-add idempotente (es. il login che rilegge il gruppo
// Keycloak /azienda) non deve mai azzerare un ruolo già assegnato in
// precedenza — stessa idempotenza concettuale già garantita da Postgres con
// ON CONFLICT DO NOTHING (vedi internal/store/pg/members.go), qui replicata
// a mano perché il fake non ha un vero upsert condizionale sulla sola
// "prima volta".
func (m *memStore) AddLogicalMember(ctx context.Context, vaultID, userID, addedByUserID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.logicalMembers[vaultID] == nil {
		m.logicalMembers[vaultID] = map[string]Role{}
	}
	if _, ok := m.logicalMembers[vaultID][userID]; !ok {
		m.logicalMembers[vaultID][userID] = RoleCollaborator
	}
	return nil
}

func (m *memStore) RemoveLogicalMember(ctx context.Context, vaultID, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.logicalMembers[vaultID], userID)
	return nil
}

func (m *memStore) IsLogicalMember(ctx context.Context, vaultID, userID string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.logicalMembers[vaultID][userID]
	return ok, nil
}

// GetRole ritorna store.ErrNotFound se userID non è membro logico — stessa
// semantica dell'implementazione Postgres (vedi members.go).
func (m *memStore) GetRole(ctx context.Context, vaultID, userID string) (Role, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	role, ok := m.logicalMembers[vaultID][userID]
	if !ok {
		return "", store.ErrNotFound
	}
	return role, nil
}

func (m *memStore) ListLogicalMembersWithRoles(ctx context.Context, vaultID string) ([]MemberWithRole, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []MemberWithRole
	for id, role := range m.logicalMembers[vaultID] {
		out = append(out, MemberWithRole{UserID: id, Role: role})
	}
	return out, nil
}

// SetRole applica la stessa guardia "ultimo admin" dell'implementazione
// Postgres (store.ErrLastAdmin se il cambio lascerebbe zero admin), ma qui
// basta il mutex già esistente del fake: non serve un lock a livello di
// riga separato, l'intero memStore è già serializzato da m.mu per ogni
// operazione.
func (m *memStore) SetRole(ctx context.Context, vaultID, userID string, newRole Role) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	members := m.logicalMembers[vaultID]
	if _, ok := members[userID]; !ok {
		return store.ErrNotFound
	}
	adminCount := 0
	for id, role := range members {
		effective := role
		if id == userID {
			effective = newRole
		}
		if effective == RoleAdmin {
			adminCount++
		}
	}
	if adminCount == 0 {
		return store.ErrLastAdmin
	}
	members[userID] = newRole
	return nil
}

// ---------- KeyRepo ----------

func (m *memStore) CurrentVersion(ctx context.Context, vaultID string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activeVersion[vaultID], nil
}

func (m *memStore) RotatingVersion(ctx context.Context, vaultID string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rotatingVersion[vaultID], nil
}

func (m *memStore) StartRotation(ctx context.Context, vaultID, createdBy string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Stessa invariante imposta a livello di database dal vero Postgres
	// (indice parziale, vedi internal/store/pg/keys.go): al più una
	// versione 'rotating' per vault. Senza questo controllo anche qui, il
	// fake nasconderebbe di nuovo la classe di bug che ha già reso invisibile
	// il bug di D22 ai test unitari la prima volta.
	if m.rotatingVersion[vaultID] != 0 {
		return 0, store.ErrExists
	}
	m.maxVersion[vaultID]++
	v := m.maxVersion[vaultID]
	m.rotatingVersion[vaultID] = v
	return v, nil
}

func (m *memStore) PutMemberKey(ctx context.Context, vaultID string, version int, userID, wrappedKey, createdBy string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.memberKeys[memberKeyMapKey(vaultID, version, userID)] = wrappedKey
	return nil
}

func (m *memStore) GetMemberKey(ctx context.Context, vaultID string, version int, userID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, ok := m.memberKeys[memberKeyMapKey(vaultID, version, userID)]
	if !ok {
		return "", store.ErrNotFound
	}
	return k, nil
}

func (m *memStore) ListMembersMissingKey(ctx context.Context, vaultID string, version int) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for userID := range m.logicalMembers[vaultID] {
		if _, ok := m.memberKeys[memberKeyMapKey(vaultID, version, userID)]; !ok {
			out = append(out, userID)
		}
	}
	return out, nil
}

func (m *memStore) CompleteRotation(ctx context.Context, vaultID string, version int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if prevActive := m.activeVersion[vaultID]; prevActive != 0 && prevActive != version {
		m.retired[fmt.Sprintf("%s|%d", vaultID, prevActive)] = true
	}
	if m.rotatingVersion[vaultID] == version {
		m.rotatingVersion[vaultID] = 0
	}
	m.activeVersion[vaultID] = version
	return nil
}

// ---------- ItemRepo ----------

func (m *memStore) List(ctx context.Context, vaultID string) ([]Item, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Item
	for _, it := range m.items {
		if it.VaultID == vaultID {
			out = append(out, it)
		}
	}
	return out, nil
}

// Get ritorna store.ErrNotFound sia se l'item non esiste, sia se esiste ma
// appartiene a un vault diverso da vaultID: questo è ESATTAMENTE il
// comportamento di scoping su cui si basa l'autorizzazione degli handler
// (vedi il commento su ItemRepo in vault.go) — un'implementazione reale
// (Postgres) lo ottiene con un WHERE vault_id=$1 AND id=$2.
func (m *memStore) Get(ctx context.Context, vaultID, itemID string) (Item, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	it, ok := m.items[itemID]
	if !ok || it.VaultID != vaultID {
		return Item{}, store.ErrNotFound
	}
	return it, nil
}

func (m *memStore) Create(ctx context.Context, vaultID string, keyVersion int, ciphertext, createdBy string) (Item, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextItemID++
	now := time.Now()
	it := Item{
		ID:         fmt.Sprintf("item-%d", m.nextItemID),
		VaultID:    vaultID,
		KeyVersion: keyVersion,
		Ciphertext: ciphertext,
		CreatedBy:  createdBy,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	m.items[it.ID] = it
	return it, nil
}

func (m *memStore) Update(ctx context.Context, vaultID, itemID string, keyVersion int, ciphertext string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	it, ok := m.items[itemID]
	if !ok || it.VaultID != vaultID {
		return store.ErrNotFound
	}
	it.KeyVersion = keyVersion
	it.Ciphertext = ciphertext
	it.UpdatedAt = time.Now()
	m.items[itemID] = it
	return nil
}

func (m *memStore) Delete(ctx context.Context, vaultID, itemID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	it, ok := m.items[itemID]
	if !ok || it.VaultID != vaultID {
		return store.ErrNotFound
	}
	delete(m.items, itemID)
	return nil
}

func (m *memStore) ListByKeyVersion(ctx context.Context, vaultID string, version int) ([]Item, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Item
	for _, it := range m.items {
		if it.VaultID == vaultID && it.KeyVersion == version {
			out = append(out, it)
		}
	}
	return out, nil
}

// ---------- AuditRepo ----------

func (m *memStore) Record(ctx context.Context, e AuditEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.auditLog = append(m.auditLog, e)
	return nil
}

// ---------- fake auth.SessionStore, per iniettare sessioni nei test ----------

// fakeSessionStore implementa auth.SessionStore. Lo usiamo nei test per
// avvolgere l'handler sotto test con il VERO auth.RequireSession (middleware
// esportato da internal/auth): è l'UNICO modo supportato per scrivere una
// auth.Session nel context da fuori il package auth (la chiave di context è
// privata lì dentro, di proposito — vedi il commento su contextKey in
// internal/auth/types.go), ed è esattamente il meccanismo che userà anche
// cmd/server/main.go in produzione, solo con un backend Redis vero al posto
// di questa mappa.
type fakeSessionStore struct {
	mu       sync.Mutex
	sessions map[string]auth.Session
	nextID   int
}

func newFakeSessionStore() *fakeSessionStore {
	return &fakeSessionStore{sessions: map[string]auth.Session{}}
}

func (f *fakeSessionStore) Create(ctx context.Context, s auth.Session, ttl time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	sid := fmt.Sprintf("sid-%d", f.nextID)
	f.sessions[sid] = s
	return sid, nil
}

func (f *fakeSessionStore) Get(ctx context.Context, sid string) (auth.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.sessions[sid]
	if !ok {
		return auth.Session{}, store.ErrNotFound
	}
	return s, nil
}

func (f *fakeSessionStore) Update(ctx context.Context, sid string, s auth.Session) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.sessions[sid]; !ok {
		return store.ErrNotFound
	}
	f.sessions[sid] = s
	return nil
}

func (f *fakeSessionStore) Delete(ctx context.Context, sid string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sessions, sid)
	return nil
}
