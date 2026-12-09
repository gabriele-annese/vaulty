package auth

import (
	"context"
	"errors"
	"time"

	"github.com/gabriele-annese/vaulty/internal/store"
)

// ErrUserLimitReached è l'errore ritornato da provisionUser quando un
// utente NUOVO (mai visto con questa coppia issuer/subject) tenterebbe di
// essere creato ma Config.MaxUsers è già stato raggiunto. Un errore
// sentinella dedicato (invece di un errore generico) permette a chi chiama
// di distinguere questo caso e rispondere con un messaggio chiaro invece
// del solito "errore interno" — vedi handleCallback in server.go.
var ErrUserLimitReached = errors.New("limite di utenti raggiunto, contatta l'amministratore")

// provisionUser implementa la logica "trova o crea" dell'utente al login,
// isolata in una funzione pura (a parte le chiamate a UserRepo) e separata
// dall'handler HTTP apposta per poter essere testata senza un Keycloak
// reale: basta un fake UserRepo in memoria (vedi provisioning_test.go).
//
// Comportamento:
//   - Se (issuer, subject) esiste già, aggiorniamo SOLO lo stato dinamico
//     (IsCompanyMember, LastLoginAt): il gruppo aziendale su Keycloak può
//     cambiare tra un login e l'altro (es. un amministratore rimuove
//     l'utente dal gruppo /azienda), e questa è l'unica occasione in cui lo
//     veniamo a sapere.
//   - Se non esiste, controlliamo Config.MaxUsers PRIMA di creare: un
//     controllo fatto DOPO la creazione non avrebbe senso (l'utente
//     sarebbe già stato creato) e un controllo "soft" (log ma crea comunque)
//     vanificherebbe lo scopo del limite. Se il limite è già raggiunto,
//     ritorniamo ErrUserLimitReached SENZA creare nessuna riga.
func provisionUser(
	ctx context.Context,
	users UserRepo,
	maxUsers int,
	issuer, subject, email, displayName string,
	isCompanyMember bool,
	now time.Time,
) (User, error) {
	existing, err := users.FindByIdentity(ctx, issuer, subject)
	if err == nil {
		if err := users.UpdateLoginState(ctx, existing.ID, isCompanyMember, now); err != nil {
			return User{}, err
		}
		existing.IsCompanyMember = isCompanyMember
		existing.LastLoginAt = now
		return existing, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		// Un errore diverso da "non trovato" (es. il repository Postgres
		// irraggiungibile) non è "utente nuovo": è un guasto, e va propagato
		// come tale, non interpretato come "quindi proviamo a crearlo".
		return User{}, err
	}

	count, err := users.Count(ctx)
	if err != nil {
		return User{}, err
	}
	if count >= maxUsers {
		return User{}, ErrUserLimitReached
	}

	return users.Create(ctx, NewUser{
		Issuer:          issuer,
		Subject:         subject,
		Email:           email,
		DisplayName:     displayName,
		IsCompanyMember: isCompanyMember,
	})
}

// isCompanyGroup determina IsCompanyMember dal claim "groups" del token ID:
// Keycloak lo popola con i path dei gruppi dell'utente (es. "/azienda",
// "/azienda/reparto-x", "/esterni"...). Consideriamo membro dell'azienda chi
// appartiene esattamente al gruppo "/azienda" — i sottogruppi non sono
// trattati come automaticamente inclusi in questa fase: se servirà in
// futuro (es. "/azienda/*"), è una decisione di prodotto da passare
// dall'orchestratore, non qualcosa da indovinare qui.
func isCompanyGroup(groups []string) bool {
	for _, g := range groups {
		if g == "/azienda" {
			return true
		}
	}
	return false
}
