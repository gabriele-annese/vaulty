// Questo file testa pg CONTRO UN POSTGRES VERO, non contro un mock: le query
// SQL scritte in questo package (in particolare StartRotation, che dipende
// da un comportamento preciso di Postgres sotto concorrenza — vedi
// keys.go — e EnsureCompany, che dipende da un ON CONFLICT su un indice
// parziale) sono esattamente il tipo di codice che un test con un fake in
// memoria non potrebbe verificare per davvero: un fake non riproduce i
// vincoli UNIQUE, le foreign key, il comportamento di FOR UPDATE sotto
// transazioni concorrenti reali.
//
// Niente in questo progetto garantisce che un Postgres sia disponibile
// nell'ambiente in cui girano i test (CI, sandbox di sviluppo...): per
// questo il test si attiva SOLO se VAULTY_TEST_POSTGRES_DSN è impostata, e
// si salta da solo (t.Skip, non t.Fatal: un ambiente senza Postgres non è un
// test fallito, è un test non applicabile) se la variabile è assente o se
// la connessione non risponde entro un timeout breve.
package pg_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/gabriele-annese/vaulty/internal/auth"
	"github.com/gabriele-annese/vaulty/internal/store"
	"github.com/gabriele-annese/vaulty/internal/store/pg"
	"github.com/gabriele-annese/vaulty/internal/vault"
)

// pingTimeout è deliberatamente breve: questo non è il timeout delle query
// del test (quello usa il context passato ai singoli metodi), è solo il
// tempo che siamo disposti ad aspettare per scoprire che NON c'è nessun
// Postgres raggiungibile, prima di rinunciare e saltare — un valore alto
// qui renderebbe lenta ogni esecuzione di `go test ./...` in un ambiente
// senza Postgres, che è il caso comune (CI, sandbox).
const pingTimeout = 2 * time.Second

// testDSN ritorna il DSN da usare per il test, oppure segnala con t.Skip
// perché il test non può procedere (variabile assente, oppure presente ma
// Postgres non risponde in tempo). Centralizza questa logica in modo che
// ogni funzione di test nel file la richiami con una riga sola, invece di
// duplicare il controllo "env assente o ping fallito" ovunque.
func testDSN(t *testing.T) string {
	t.Helper()

	dsn := os.Getenv("VAULTY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("VAULTY_TEST_POSTGRES_DSN non impostata: salto i test di integrazione con Postgres reale")
	}

	ctx, cancel := context.WithTimeout(context.Background(), pingTimeout)
	defer cancel()

	pool, err := pg.NewPool(ctx, dsn)
	if err != nil {
		t.Skipf("Postgres non raggiungibile a VAULTY_TEST_POSTGRES_DSN entro %s: %v", pingTimeout, err)
	}
	pool.Close()

	return dsn
}

// uniqueSuffix rende ogni esecuzione del test indipendente dalle precedenti
// quando VAULTY_TEST_POSTGRES_DSN punta a un database persistente (es. un
// Postgres di sviluppo riusato tra una run e l'altra, non uno nuovo di zecca
// per ogni test): issuer/subject univoci per run evitano di scontrarsi col
// vincolo UNIQUE (issuer, subject) lasciato da una run precedente. Il vault
// aziendale resta invece condiviso tra le run (è un singleton per
// definizione, vedi vaults_company_singleton nella migrazione): non è un
// problema, EnsureCompany è pensata apposta per essere idempotente.
func uniqueSuffix() string {
	return fmt.Sprintf("%d", time.Now().UnixNano())
}

// TestIntegration copre, in un'unica run contro un Postgres vero, il ciclo
// di vita completo che i repository di questo package devono supportare:
// provisioning utente, identità crittografica, i due vault speciali,
// membership logica, inizializzazione e rotazione della chiave di vault,
// CRUD degli elementi, e l'audit log. È volutamente UN test grande invece
// di tanti piccoli: lo stato costruito da un passo (es. lo user_id creato)
// è l'input del passo successivo, esattamente come accadrebbe nell'uso
// reale da parte di internal/auth e internal/vault — separarli in subtest
// indipendenti richiederebbe ricostruire lo stato da capo in ognuno, con
// più codice e nessun beneficio (nessuno di questi passi ha senso isolato).
func TestIntegration(t *testing.T) {
	dsn := testDSN(t)
	suffix := uniqueSuffix()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := pg.Migrate(ctx, dsn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	// goose deve essere idempotente: applicare le stesse migrazioni una
	// seconda volta non deve fare nulla (e non deve fallire).
	if err := pg.Migrate(ctx, dsn); err != nil {
		t.Fatalf("Migrate (seconda applicazione, deve essere un no-op): %v", err)
	}

	pool, err := pg.NewPool(ctx, dsn)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	defer pool.Close()

	users := pg.NewUsers(pool)
	vaults := pg.NewVaults(pool)
	members := pg.NewMembers(pool)
	keys := pg.NewKeys(pool)
	items := pg.NewItems(pool)
	userKeys := pg.NewUserKeys(pool)
	audit := pg.NewAudit(pool)

	issuer := "kc-test-" + suffix

	// --- auth.UserRepo ---
	u1, err := users.Create(ctx, auth.NewUser{Issuer: issuer, Subject: "sub-1", Email: "a@example.com", DisplayName: "Alice"})
	if err != nil {
		t.Fatalf("Create u1: %v", err)
	}
	if _, err := users.Create(ctx, auth.NewUser{Issuer: issuer, Subject: "sub-1"}); err != store.ErrExists {
		t.Fatalf("Create duplicato (issuer,subject): atteso store.ErrExists, ottenuto %v", err)
	}
	found, err := users.FindByIdentity(ctx, issuer, "sub-1")
	if err != nil {
		t.Fatalf("FindByIdentity: %v", err)
	}
	if found.ID != u1.ID || found.Email != "a@example.com" || found.DisplayName != "Alice" {
		t.Fatalf("FindByIdentity: dati inattesi %+v", found)
	}
	if _, err := users.FindByIdentity(ctx, issuer, "sub-assente"); err != store.ErrNotFound {
		t.Fatalf("FindByIdentity assente: atteso store.ErrNotFound, ottenuto %v", err)
	}
	if err := users.UpdateLoginState(ctx, u1.ID, true, time.Now()); err != nil {
		t.Fatalf("UpdateLoginState: %v", err)
	}
	if err := users.UpdateLoginState(ctx, "00000000-0000-0000-0000-000000000000", true, time.Now()); err != store.ErrNotFound {
		t.Fatalf("UpdateLoginState su id inesistente: atteso store.ErrNotFound, ottenuto %v", err)
	}

	u2, err := users.Create(ctx, auth.NewUser{Issuer: issuer, Subject: "sub-2"})
	if err != nil {
		t.Fatalf("Create u2: %v", err)
	}

	if n, err := users.Count(ctx); err != nil || n < 2 {
		t.Fatalf("Count: %v %d", err, n)
	}

	// --- vault.UserKeyRepo ---
	if err := userKeys.SetIdentity(ctx, u1.ID, "pk1.pub-u1", "pk1.enc-priv-u1"); err != nil {
		t.Fatalf("SetIdentity u1: %v", err)
	}
	if err := userKeys.SetIdentity(ctx, u1.ID, "pk1.altra-chiave", "pk1.altra-privata"); err != store.ErrExists {
		t.Fatalf("SetIdentity due volte: atteso store.ErrExists, ottenuto %v", err)
	}
	if err := userKeys.SetIdentity(ctx, "00000000-0000-0000-0000-000000000000", "pk1.x", "pk1.y"); err != store.ErrNotFound {
		t.Fatalf("SetIdentity su utente inesistente: atteso store.ErrNotFound, ottenuto %v", err)
	}
	if _, _, err := userKeys.GetIdentity(ctx, u2.ID); err != store.ErrNotFound {
		t.Fatalf("GetIdentity senza identità impostata: atteso store.ErrNotFound, ottenuto %v", err)
	}
	pub, priv, err := userKeys.GetIdentity(ctx, u1.ID)
	if err != nil || pub != "pk1.pub-u1" || priv != "pk1.enc-priv-u1" {
		t.Fatalf("GetIdentity u1: err=%v pub=%q priv=%q", err, pub, priv)
	}
	if pk, err := userKeys.GetPublicKey(ctx, u1.ID); err != nil || pk != "pk1.pub-u1" {
		t.Fatalf("GetPublicKey u1: err=%v pk=%q", err, pk)
	}

	// UpdatePrivateKey: cambio passphrase, sostituisce SOLO la privata.
	if err := userKeys.UpdatePrivateKey(ctx, u1.ID, "pk1.enc-priv-u1-nuova"); err != nil {
		t.Fatalf("UpdatePrivateKey u1: %v", err)
	}
	pub2, priv2, err := userKeys.GetIdentity(ctx, u1.ID)
	if err != nil || pub2 != "pk1.pub-u1" || priv2 != "pk1.enc-priv-u1-nuova" {
		t.Fatalf("GetIdentity dopo UpdatePrivateKey: err=%v pub=%q priv=%q (pub deve restare invariata)", err, pub2, priv2)
	}
	if err := userKeys.UpdatePrivateKey(ctx, u2.ID, "pk1.x"); err != store.ErrNotFound {
		t.Fatalf("UpdatePrivateKey su utente senza identità: atteso store.ErrNotFound, ottenuto %v", err)
	}
	if err := userKeys.UpdatePrivateKey(ctx, "00000000-0000-0000-0000-000000000000", "pk1.x"); err != store.ErrNotFound {
		t.Fatalf("UpdatePrivateKey su utente inesistente: atteso store.ErrNotFound, ottenuto %v", err)
	}

	// --- vault.VaultRepo ---
	if _, err := vaults.GetPersonal(ctx, u1.ID); err != store.ErrNotFound {
		t.Fatalf("GetPersonal prima della creazione: atteso store.ErrNotFound, ottenuto %v", err)
	}
	personal, err := vaults.CreatePersonal(ctx, u1.ID)
	if err != nil || personal.Kind != "personal" {
		t.Fatalf("CreatePersonal: err=%v vault=%+v", err, personal)
	}
	if _, err := vaults.CreatePersonal(ctx, u1.ID); err != store.ErrExists {
		t.Fatalf("CreatePersonal due volte per lo stesso utente: atteso store.ErrExists, ottenuto %v", err)
	}
	company, err := vaults.EnsureCompany(ctx)
	if err != nil || company.Kind != "company" {
		t.Fatalf("EnsureCompany: err=%v vault=%+v", err, company)
	}
	again, err := vaults.EnsureCompany(ctx)
	if err != nil || again.ID != company.ID {
		t.Fatalf("EnsureCompany non idempotente: prima=%+v dopo=%+v err=%v", company, again, err)
	}
	fromGet, err := vaults.GetCompany(ctx)
	if err != nil || fromGet.ID != company.ID {
		t.Fatalf("GetCompany: err=%v vault=%+v", err, fromGet)
	}

	// --- vault.MembershipRepo ---
	if err := members.AddLogicalMember(ctx, company.ID, u1.ID, ""); err != nil {
		t.Fatalf("AddLogicalMember u1: %v", err)
	}
	if err := members.AddLogicalMember(ctx, company.ID, u1.ID, ""); err != nil {
		t.Fatalf("AddLogicalMember u1 di nuovo (deve essere un no-op): %v", err)
	}
	if err := members.AddLogicalMember(ctx, company.ID, u2.ID, u1.ID); err != nil {
		t.Fatalf("AddLogicalMember u2: %v", err)
	}
	if ok, err := members.IsLogicalMember(ctx, company.ID, u1.ID); err != nil || !ok {
		t.Fatalf("IsLogicalMember u1: err=%v ok=%v", err, ok)
	}
	if ok, err := members.IsLogicalMember(ctx, company.ID, "00000000-0000-0000-0000-000000000000"); err != nil || ok {
		t.Fatalf("IsLogicalMember su utente inesistente: err=%v ok=%v", err, ok)
	}
	if err := members.RemoveLogicalMember(ctx, company.ID, u2.ID); err != nil {
		t.Fatalf("RemoveLogicalMember u2: %v", err)
	}
	if err := members.RemoveLogicalMember(ctx, company.ID, u2.ID); err != nil {
		t.Fatalf("RemoveLogicalMember u2 di nuovo (deve essere un no-op): %v", err)
	}
	if err := members.AddLogicalMember(ctx, company.ID, u2.ID, u1.ID); err != nil {
		t.Fatalf("AddLogicalMember u2 di nuovo: %v", err)
	}

	// --- vault.KeyRepo: inizializzazione (prima rotazione = versione 1) ---
	// Usiamo il vault personale di u1, non quello aziendale, per questa
	// parte: così non interferisce con eventuali versioni di chiave lasciate
	// da run precedenti del test sul vault aziendale persistente (vedi il
	// commento su uniqueSuffix sopra).
	if v, err := keys.CurrentVersion(ctx, personal.ID); err != nil || v != 0 {
		t.Fatalf("CurrentVersion prima dell'inizializzazione: err=%v v=%d", err, v)
	}
	v1, err := keys.StartRotation(ctx, personal.ID, u1.ID)
	if err != nil || v1 != 1 {
		t.Fatalf("StartRotation (inizializzazione): err=%v v=%d", err, v1)
	}
	if err := keys.PutMemberKey(ctx, personal.ID, v1, u1.ID, "vk1.wrap-u1-v1", u1.ID); err != nil {
		t.Fatalf("PutMemberKey: %v", err)
	}
	// Rifare il wrap per lo stesso membro/versione deve aggiornare, non
	// fallire (vedi il commento su PutMemberKey in keys.go).
	if err := keys.PutMemberKey(ctx, personal.ID, v1, u1.ID, "vk1.wrap-u1-v1-ripetuto", u1.ID); err != nil {
		t.Fatalf("PutMemberKey (ripetuto): %v", err)
	}
	if wk, err := keys.GetMemberKey(ctx, personal.ID, v1, u1.ID); err != nil || wk != "vk1.wrap-u1-v1-ripetuto" {
		t.Fatalf("GetMemberKey: err=%v wk=%q", err, wk)
	}
	if _, err := keys.GetMemberKey(ctx, personal.ID, v1, u2.ID); err != store.ErrNotFound {
		t.Fatalf("GetMemberKey per membro senza chiave: atteso store.ErrNotFound, ottenuto %v", err)
	}
	if err := keys.CompleteRotation(ctx, personal.ID, v1); err != nil {
		t.Fatalf("CompleteRotation: %v", err)
	}
	if v, err := keys.CurrentVersion(ctx, personal.ID); err != nil || v != v1 {
		t.Fatalf("CurrentVersion dopo l'inizializzazione: err=%v v=%d", err, v)
	}
	if err := keys.CompleteRotation(ctx, personal.ID, 999); err != store.ErrNotFound {
		t.Fatalf("CompleteRotation su versione inesistente: atteso store.ErrNotFound, ottenuto %v", err)
	}

	// --- vault.ItemRepo ---
	it1, err := items.Create(ctx, personal.ID, v1, "vi1.ciphertext-1", u1.ID)
	if err != nil || it1.KeyVersion != v1 {
		t.Fatalf("Create item1: err=%v item=%+v", err, it1)
	}
	it2, err := items.Create(ctx, personal.ID, v1, "vi1.ciphertext-2", u1.ID)
	if err != nil {
		t.Fatalf("Create item2: %v", err)
	}
	if list, err := items.List(ctx, personal.ID); err != nil || len(list) != 2 {
		t.Fatalf("List: err=%v list=%v", err, list)
	}
	got, err := items.Get(ctx, personal.ID, it1.ID)
	if err != nil || got.Ciphertext != "vi1.ciphertext-1" {
		t.Fatalf("Get: err=%v item=%+v", err, got)
	}
	// Richiedere lo stesso itemID ma con un vaultID sbagliato (es. il vault
	// aziendale invece di quello personale) deve comportarsi come "non
	// trovato": è il controllo di autorizzazione implicito descritto nel
	// commento di Get in items.go.
	if _, err := items.Get(ctx, company.ID, it1.ID); err != store.ErrNotFound {
		t.Fatalf("Get con vaultID sbagliato: atteso store.ErrNotFound, ottenuto %v", err)
	}

	// --- rotazione vera e propria: versione 2 ---
	v2, err := keys.StartRotation(ctx, personal.ID, u1.ID)
	if err != nil || v2 != 2 {
		t.Fatalf("StartRotation (v2): err=%v v=%d", err, v2)
	}
	// Durante la rotazione, CurrentVersion deve restare quella vecchia:
	// i nuovi elementi continuano a usarla finché la rotazione non si
	// completa (vedi il commento su CurrentVersion in keys.go).
	if v, err := keys.CurrentVersion(ctx, personal.ID); err != nil || v != v1 {
		t.Fatalf("CurrentVersion durante la rotazione: err=%v v=%d (atteso %d)", err, v, v1)
	}
	// RotatingVersion, al contrario, deve riportare la NUOVA versione:
	// è la fonte di verità su cui internal/vault/rotation.go si basa per
	// decidere se una rotazione è in corso (vedi il bug corretto nel
	// commento di startOrContinueRotation).
	if v, err := keys.RotatingVersion(ctx, personal.ID); err != nil || v != v2 {
		t.Fatalf("RotatingVersion durante la rotazione: err=%v v=%d (atteso %d)", err, v, v2)
	}
	// Un secondo StartRotation mentre v2 è ancora 'rotating' deve fallire
	// con store.ErrExists, mai creare silenziosamente una TERZA versione:
	// è l'indice unico parziale (vedi la migrazione) che rende impossibile
	// la corsa a livello di database — regressione diretta di un bug
	// confermato con un test di concorrenza reale (D22, .plan/DECISIONS.md)
	// in cui due chiamate concorrenti, entrambe convinte che nessuna
	// rotazione fosse in corso, producevano due versioni 'rotating'
	// simultanee per lo stesso vault.
	if _, err := keys.StartRotation(ctx, personal.ID, u1.ID); !errors.Is(err, store.ErrExists) {
		t.Fatalf("StartRotation con una rotazione già in corso: err=%v (atteso store.ErrExists)", err)
	}
	pending, err := items.ListByKeyVersion(ctx, personal.ID, v1)
	if err != nil || len(pending) != 2 {
		t.Fatalf("ListByKeyVersion (prima della migrazione): err=%v pending=%v", err, pending)
	}
	if err := items.Update(ctx, personal.ID, it1.ID, v2, "vi1.ciphertext-1-v2"); err != nil {
		t.Fatalf("Update it1 (migrazione a v2): %v", err)
	}
	if err := items.Update(ctx, personal.ID, it2.ID, v2, "vi1.ciphertext-2-v2"); err != nil {
		t.Fatalf("Update it2 (migrazione a v2): %v", err)
	}
	if pending, err := items.ListByKeyVersion(ctx, personal.ID, v1); err != nil || len(pending) != 0 {
		t.Fatalf("ListByKeyVersion (dopo la migrazione): err=%v pending=%v", err, pending)
	}
	if err := keys.PutMemberKey(ctx, personal.ID, v2, u1.ID, "vk1.wrap-u1-v2", u1.ID); err != nil {
		t.Fatalf("PutMemberKey v2: %v", err)
	}
	missing, err := keys.ListMembersMissingKey(ctx, personal.ID, v2)
	if err != nil || len(missing) != 0 {
		t.Fatalf("ListMembersMissingKey v2 (il vault personale ha un solo membro): err=%v missing=%v", err, missing)
	}
	if err := keys.CompleteRotation(ctx, personal.ID, v2); err != nil {
		t.Fatalf("CompleteRotation v2: %v", err)
	}
	if v, err := keys.CurrentVersion(ctx, personal.ID); err != nil || v != v2 {
		t.Fatalf("CurrentVersion dopo la rotazione v2: err=%v v=%d (atteso %d)", err, v, v2)
	}
	if v, err := keys.RotatingVersion(ctx, personal.ID); err != nil || v != 0 {
		t.Fatalf("RotatingVersion dopo il completamento: err=%v v=%d (atteso 0)", err, v)
	}

	if err := items.Update(ctx, personal.ID, "00000000-0000-0000-0000-000000000000", v2, "x"); err != store.ErrNotFound {
		t.Fatalf("Update su item inesistente: atteso store.ErrNotFound, ottenuto %v", err)
	}
	if err := items.Delete(ctx, personal.ID, it2.ID); err != nil {
		t.Fatalf("Delete it2: %v", err)
	}
	if err := items.Delete(ctx, personal.ID, it2.ID); err != store.ErrNotFound {
		t.Fatalf("Delete it2 di nuovo: atteso store.ErrNotFound, ottenuto %v", err)
	}

	// --- vault.AuditRepo ---
	vaultID := personal.ID
	itemID := it1.ID
	if err := audit.Record(ctx, vault.AuditEvent{
		ActorUserID: u1.ID,
		Action:      "item.update",
		VaultID:     &vaultID,
		ItemID:      &itemID,
		Metadata:    map[string]any{"key_version": v2},
	}); err != nil {
		t.Fatalf("Record (evento completo): %v", err)
	}
	// Un evento "di sistema" senza attore né contesto: ActorUserID vuoto e
	// i tre puntatori nil devono diventare NULL senza errori (vedi il
	// commento su Record in audit.go).
	if err := audit.Record(ctx, vault.AuditEvent{Action: "system.noop"}); err != nil {
		t.Fatalf("Record (evento minimale): %v", err)
	}

	// --- StartRotation sotto concorrenza reale ---
	// Verifica DUE garanzie insieme, entrambe imposte a livello di database
	// (vedi i due indici unici in keys.go/nella migrazione), su più
	// chiamate concorrenti sullo stesso vault partendo da una tabella VUOTA
	// per questo vaultID (il caso "FOR UPDATE su un insieme vuoto non
	// blocca nulla" che il retry su violazione della chiave primaria deve
	// gestire): (1) la stessa versione non viene MAI assegnata due volte;
	// (2) al più UNA chiamata vince ESATTAMENTE (ottiene la versione 1), e
	// TUTTE le altre devono fallire con store.ErrExists — non assegnarsi
	// silenziosamente versioni successive (2, 3, …), comportamento che
	// invece permetteva il bug corretto in D22 (due chiamate concorrenti,
	// entrambe convinte che nessuna rotazione fosse in corso, producevano
	// due versioni 'rotating' simultanee per lo stesso vault). Usiamo il
	// vault personale di u2 (non ancora toccato) per partire da zero.
	personal2, err := vaults.CreatePersonal(ctx, u2.ID)
	if err != nil {
		t.Fatalf("CreatePersonal u2: %v", err)
	}

	const concurrency = 6
	results := make(chan struct {
		v   int
		err error
	}, concurrency)
	for i := 0; i < concurrency; i++ {
		go func() {
			v, err := keys.StartRotation(ctx, personal2.ID, u2.ID)
			results <- struct {
				v   int
				err error
			}{v, err}
		}()
	}
	var wins int
	seen := make(map[int]bool, concurrency)
	for i := 0; i < concurrency; i++ {
		r := <-results
		switch {
		case errors.Is(r.err, store.ErrExists):
			// Atteso per chi perde la corsa: una rotazione (quella del
			// vincitore) è già in corso.
		case r.err != nil:
			t.Fatalf("StartRotation concorrente: errore inatteso %v", r.err)
		default:
			wins++
			if seen[r.v] {
				t.Fatalf("StartRotation concorrente: versione %d assegnata più di una volta", r.v)
			}
			seen[r.v] = true
		}
	}
	if wins != 1 {
		t.Fatalf("StartRotation concorrente: attesa ESATTAMENTE 1 chiamata vincente su %d, ottenute %d (versioni viste: %v)", concurrency, wins, seen)
	}
	if !seen[1] {
		t.Fatalf("StartRotation concorrente: la chiamata vincente doveva ottenere la versione 1 (prima in assoluto per questo vault), viste: %v", seen)
	}
}

// TestMembersSetRole_ConcurrentDemoteLastAdmin è la regressione diretta
// della finestra di corsa che SetRole chiude con il lock "FOR UPDATE" su
// tutte le righe vault_members del vault (vedi il commento su SetRole in
// members.go, D38 in .plan/DECISIONS.md): due Amministratori che si
// retrocedono a vicenda nello stesso istante non devono MAI poter azzerare
// entrambi gli admin. Stesso stile del test di concorrenza già esistente
// per StartRotation sopra (goroutine + canale di risultati, non la fortuna
// dello scheduler).
func TestMembersSetRole_ConcurrentDemoteLastAdmin(t *testing.T) {
	dsn := testDSN(t)
	suffix := uniqueSuffix()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := pg.Migrate(ctx, dsn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	pool, err := pg.NewPool(ctx, dsn)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	defer pool.Close()

	users := pg.NewUsers(pool)
	vaults := pg.NewVaults(pool)
	members := pg.NewMembers(pool)

	issuer := "kc-test-roles-" + suffix
	uA, err := users.Create(ctx, auth.NewUser{Issuer: issuer, Subject: "sub-a"})
	if err != nil {
		t.Fatalf("Create uA: %v", err)
	}
	uB, err := users.Create(ctx, auth.NewUser{Issuer: issuer, Subject: "sub-b"})
	if err != nil {
		t.Fatalf("Create uB: %v", err)
	}

	company, err := vaults.EnsureCompany(ctx)
	if err != nil {
		t.Fatalf("EnsureCompany: %v", err)
	}

	if err := members.AddLogicalMember(ctx, company.ID, uA.ID, ""); err != nil {
		t.Fatalf("AddLogicalMember uA: %v", err)
	}
	if err := members.SetRole(ctx, company.ID, uA.ID, vault.RoleAdmin); err != nil {
		t.Fatalf("promuovi uA ad admin: %v", err)
	}

	// Il vault aziendale è un singleton condiviso fra le run di questo
	// pacchetto di test (vedi il commento su uniqueSuffix sopra): run
	// precedenti possono aver lasciato altri admin. Li retrocediamo per
	// garantire che, da questo punto in poi, GLI UNICI due admin siano uA
	// e uB — altrimenti la corsa sotto non azzererebbe mai gli admin e il
	// test non eserciterebbe davvero la guardia che vogliamo verificare.
	// uA resta admin per tutta questa fase di pulizia, quindi nessuna di
	// queste retrocessioni può mai incontrare store.ErrLastAdmin.
	existing, err := members.ListLogicalMembersWithRoles(ctx, company.ID)
	if err != nil {
		t.Fatalf("ListLogicalMembersWithRoles (pulizia admin di run precedenti): %v", err)
	}
	for _, mem := range existing {
		if mem.Role == vault.RoleAdmin && mem.UserID != uA.ID {
			if err := members.SetRole(ctx, company.ID, mem.UserID, vault.RoleCollaborator); err != nil {
				t.Fatalf("retrocessione admin residuo %s: %v", mem.UserID, err)
			}
		}
	}

	if err := members.AddLogicalMember(ctx, company.ID, uB.ID, uA.ID); err != nil {
		t.Fatalf("AddLogicalMember uB: %v", err)
	}
	if err := members.SetRole(ctx, company.ID, uB.ID, vault.RoleAdmin); err != nil {
		t.Fatalf("promuovi uB ad admin: %v", err)
	}

	// Ora uA e uB sono gli UNICI due admin. Li retrocediamo entrambi a
	// RoleReader CONCORRENTEMENTE: esattamente UNA delle due chiamate deve
	// riuscire, l'ALTRA deve fallire con store.ErrLastAdmin — mai entrambe
	// con successo (azzererebbe gli admin) né entrambe con errore (il lock
	// FOR UPDATE serializza le due transazioni, non le blocca per sempre).
	type result struct {
		who string
		err error
	}
	results := make(chan result, 2)
	go func() {
		err := members.SetRole(ctx, company.ID, uA.ID, vault.RoleReader)
		results <- result{"uA", err}
	}()
	go func() {
		err := members.SetRole(ctx, company.ID, uB.ID, vault.RoleReader)
		results <- result{"uB", err}
	}()

	var oks, lastAdminErrs int
	for i := 0; i < 2; i++ {
		r := <-results
		switch {
		case r.err == nil:
			oks++
		case errors.Is(r.err, store.ErrLastAdmin):
			lastAdminErrs++
		default:
			t.Fatalf("SetRole concorrente (%s): errore inatteso %v", r.who, r.err)
		}
	}
	if oks != 1 || lastAdminErrs != 1 {
		t.Fatalf("SetRole concorrente su due admin che si retrocedono a vicenda: attese esattamente 1 vittoria e 1 store.ErrLastAdmin, ottenute oks=%d lastAdminErrs=%d", oks, lastAdminErrs)
	}

	// Verifica finale: resta esattamente un admin fra uA/uB.
	roleA, err := members.GetRole(ctx, company.ID, uA.ID)
	if err != nil {
		t.Fatalf("GetRole uA: %v", err)
	}
	roleB, err := members.GetRole(ctx, company.ID, uB.ID)
	if err != nil {
		t.Fatalf("GetRole uB: %v", err)
	}
	adminsLeft := 0
	if roleA == vault.RoleAdmin {
		adminsLeft++
	}
	if roleB == vault.RoleAdmin {
		adminsLeft++
	}
	if adminsLeft != 1 {
		t.Fatalf("dopo la corsa deve restare esattamente un admin fra uA/uB: roleA=%q roleB=%q", roleA, roleB)
	}
}
