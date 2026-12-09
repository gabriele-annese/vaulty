package auth

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/gabriele-annese/vaulty/internal/store"
)

// fakeUserRepo è l'implementazione in-memory di UserRepo usata per testare
// la logica di provisioning SENZA Postgres: UserRepo è implementato
// davvero da internal/store/pg in un altro task, in parallelo a questo.
// Qui ci basta un fake che soddisfi l'interfaccia e si comporti in modo
// realistico (store.ErrNotFound/store.ErrExists, Count coerente con lo
// stato salvato).
type fakeUserRepo struct {
	mu      sync.Mutex
	byID    map[string]User
	byIdent map[[2]string]string // (issuer, subject) -> id
	nextID  int
}

func newFakeUserRepo() *fakeUserRepo {
	return &fakeUserRepo{
		byID:    make(map[string]User),
		byIdent: make(map[[2]string]string),
	}
}

func (f *fakeUserRepo) FindByIdentity(_ context.Context, issuer, subject string) (User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id, ok := f.byIdent[[2]string{issuer, subject}]
	if !ok {
		return User{}, store.ErrNotFound
	}
	return f.byID[id], nil
}

func (f *fakeUserRepo) Create(_ context.Context, u NewUser) (User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := [2]string{u.Issuer, u.Subject}
	if _, ok := f.byIdent[key]; ok {
		return User{}, store.ErrExists
	}
	f.nextID++
	id := fmt.Sprintf("user-%d", f.nextID)
	now := time.Now()
	created := User{
		ID:              id,
		Issuer:          u.Issuer,
		Subject:         u.Subject,
		Email:           u.Email,
		DisplayName:     u.DisplayName,
		IsCompanyMember: u.IsCompanyMember,
		CreatedAt:       now,
		LastLoginAt:     now,
	}
	f.byID[id] = created
	f.byIdent[key] = id
	return created, nil
}

func (f *fakeUserRepo) UpdateLoginState(_ context.Context, id string, isCompanyMember bool, lastLoginAt time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.byID[id]
	if !ok {
		return store.ErrNotFound
	}
	u.IsCompanyMember = isCompanyMember
	u.LastLoginAt = lastLoginAt
	f.byID[id] = u
	return nil
}

func (f *fakeUserRepo) Count(_ context.Context) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.byID), nil
}

var _ UserRepo = (*fakeUserRepo)(nil)

func TestProvisionUserCreatesNewUserUnderLimit(t *testing.T) {
	repo := newFakeUserRepo()
	ctx := context.Background()

	user, err := provisionUser(ctx, repo, 5, "https://idp", "sub-1", "a@example.com", "Alice", false, time.Now())
	if err != nil {
		t.Fatalf("provisionUser: errore inatteso: %v", err)
	}
	if user.ID == "" {
		t.Fatal("provisionUser: ID utente vuoto")
	}

	count, _ := repo.Count(ctx)
	if count != 1 {
		t.Fatalf("Count dopo la creazione: atteso 1, ottenuto %d", count)
	}
}

// TestProvisionUserRejectsNewUserAtLimit è IL test esplicito richiesto dal
// task: con MaxUsers già raggiunto, un utente NUOVO non deve essere creato
// e deve ricevere ErrUserLimitReached, non un errore generico.
func TestProvisionUserRejectsNewUserAtLimit(t *testing.T) {
	repo := newFakeUserRepo()
	ctx := context.Background()

	const maxUsers = 3
	for i := range maxUsers {
		if _, err := repo.Create(ctx, NewUser{
			Issuer:  "https://idp",
			Subject: fmt.Sprintf("existing-%d", i),
		}); err != nil {
			t.Fatalf("seed utente %d: errore inatteso: %v", i, err)
		}
	}
	countBefore, _ := repo.Count(ctx)
	if countBefore != maxUsers {
		t.Fatalf("precondizione: Count atteso %d, ottenuto %d", maxUsers, countBefore)
	}

	_, err := provisionUser(ctx, repo, maxUsers, "https://idp", "nuovo-utente", "n@example.com", "Nuovo", false, time.Now())
	if !errors.Is(err, ErrUserLimitReached) {
		t.Fatalf("atteso ErrUserLimitReached, ottenuto %v", err)
	}

	// Nessuna riga deve essere stata creata: né il conteggio totale cambia...
	countAfter, _ := repo.Count(ctx)
	if countAfter != maxUsers {
		t.Fatalf("Count dopo il rifiuto: atteso %d (invariato), ottenuto %d", maxUsers, countAfter)
	}
	// ...né l'identità del nuovo utente risulta ora trovabile.
	if _, err := repo.FindByIdentity(ctx, "https://idp", "nuovo-utente"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("l'utente rifiutato per limite risulta comunque creato: FindByIdentity ha ritornato %v", err)
	}
}

// TestProvisionUserExistingUserUpdatesDynamicState: un utente GIÀ
// provisionato non passa dal controllo MaxUsers (non sta creando una riga
// nuova): il suo IsCompanyMember/LastLoginAt viene semplicemente
// aggiornato, anche se riflette un cambiamento avvenuto lato Keycloak tra
// un login e l'altro (es. rimosso dal gruppo /azienda).
func TestProvisionUserExistingUserUpdatesDynamicState(t *testing.T) {
	repo := newFakeUserRepo()
	ctx := context.Background()

	created, err := repo.Create(ctx, NewUser{
		Issuer: "https://idp", Subject: "sub-1", Email: "a@example.com", IsCompanyMember: false,
	})
	if err != nil {
		t.Fatalf("seed: errore inatteso: %v", err)
	}

	later := time.Now().Add(time.Hour)
	got, err := provisionUser(ctx, repo, 1, "https://idp", "sub-1", "a@example.com", "Alice", true, later)
	if err != nil {
		t.Fatalf("provisionUser: errore inatteso: %v", err)
	}
	if got.ID != created.ID {
		t.Fatalf("provisionUser ha ritornato un ID diverso: atteso %q, ottenuto %q", created.ID, got.ID)
	}
	if !got.IsCompanyMember {
		t.Fatal("IsCompanyMember non aggiornato a true")
	}

	count, _ := repo.Count(ctx)
	if count != 1 {
		t.Fatalf("Count: atteso 1 (nessuna nuova riga), ottenuto %d", count)
	}
}

// TestProvisionUserExistingUserBypassesLimitEvenAtCapacity: un login di un
// utente GIÀ esistente deve continuare a funzionare anche quando MaxUsers è
// già saturo — il limite riguarda solo la creazione di utenti NUOVI, non
// deve bloccare chi è già dentro.
func TestProvisionUserExistingUserBypassesLimitEvenAtCapacity(t *testing.T) {
	repo := newFakeUserRepo()
	ctx := context.Background()

	const maxUsers = 1
	created, err := repo.Create(ctx, NewUser{Issuer: "https://idp", Subject: "sub-1"})
	if err != nil {
		t.Fatalf("seed: errore inatteso: %v", err)
	}

	got, err := provisionUser(ctx, repo, maxUsers, "https://idp", "sub-1", "a@example.com", "Alice", true, time.Now())
	if err != nil {
		t.Fatalf("provisionUser su utente esistente al limite: errore inatteso: %v", err)
	}
	if got.ID != created.ID {
		t.Fatalf("ID inatteso: %q", got.ID)
	}
}

func TestIsCompanyGroup(t *testing.T) {
	cases := []struct {
		name   string
		groups []string
		want   bool
	}{
		{"nessun gruppo", nil, false},
		{"gruppo azienda presente", []string{"/esterni", "/azienda"}, true},
		{"solo altri gruppi", []string{"/esterni", "/clienti"}, false},
		{"sottogruppo non basta", []string{"/azienda/reparto-x"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := isCompanyGroup(c.groups); got != c.want {
				t.Fatalf("isCompanyGroup(%v): atteso %v, ottenuto %v", c.groups, c.want, got)
			}
		})
	}
}
