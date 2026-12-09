package pg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gabriele-annese/vaulty/internal/auth"
	"github.com/gabriele-annese/vaulty/internal/store"
)

// uniqueViolation è il codice SQLSTATE che Postgres usa per una violazione
// di un vincolo UNIQUE (o PRIMARY KEY). È un valore fisso dello standard
// SQL, non specifico di questo schema: lo isoliamo in una costante per non
// scrivere la stringa magica "23505" in più punti del package (qui serve per
// (issuer, subject) su users, ma la stessa costante tornerà utile altrove,
// es. keys.go per la rotazione).
const uniqueViolation = "23505"

// Users implementa auth.UserRepo sopra Postgres.
type Users struct {
	pool *pgxpool.Pool
}

// NewUsers costruisce un Users pronto all'uso. Ritorna auth.UserRepo (non
// *Users) perché il contratto fissato in .plan/CONTRACTS.md vuole che
// internal/auth programmi solo contro l'interfaccia, mai contro il tipo
// concreto di questo package.
func NewUsers(pool *pgxpool.Pool) auth.UserRepo {
	return &Users{pool: pool}
}

// scanUser legge una riga dalle colonne elencate in userColumns (vedi sotto)
// dentro un auth.User. È condivisa da FindByIdentity e Create per non
// duplicare l'elenco dei campi in due posti che dovrebbero sempre restare in
// sincrono tra loro.
//
// email e display_name sono colonne nullable (un utente può non avere ancora
// un'email risolta dal provider OIDC, o nessun nome visualizzato): le
// leggiamo in sql.NullString e le traduciamo a "" se NULL, perché
// auth.User.Email/DisplayName sono semplici string, non puntatori — il
// contratto di Fase 2 non distingue "mai impostato" da "impostato a stringa
// vuota" per questi due campi.
//
// id è uuid lato Postgres ma string lato Go (il contratto usa string per
// tutti gli identificatori, senza un tipo UUID dedicato): per evitare di
// dipendere dai dettagli del codec binario di pgx per il tipo uuid (che
// richiede un target che implementi una delle sue interfacce di scan, non un
// semplice *string), la query seleziona esplicitamente "id::text" — Postgres
// fa il cast, pgx riceve una colonna di tipo text e la scansiona in una
// string senza alcuna ambiguità.
func scanRowIntoUser(row pgx.Row) (auth.User, error) {
	var (
		u                  auth.User
		email, displayName sql.NullString
	)
	err := row.Scan(
		&u.ID, &u.Issuer, &u.Subject,
		&email, &displayName,
		&u.IsCompanyMember,
		&u.CreatedAt, &u.LastLoginAt,
	)
	if err != nil {
		return auth.User{}, err
	}
	u.Email = email.String
	u.DisplayName = displayName.String
	return u, nil
}

const userColumns = `id::text, issuer, subject, email, display_name, is_company_member, created_at, last_login_at`

// FindByIdentity cerca un utente per la sua identità OIDC (issuer+subject è
// univoco per via del vincolo UNIQUE della migrazione 0001). Ritorna
// store.ErrNotFound se non esiste nessun utente con questa identità — MAI un
// *auth.User nil o uno zero-value silenzioso, per lo stesso motivo spiegato
// in internal/store/redisstore.go: chi chiama deve poter distinguere "non
// trovato" da un errore infrastrutturale con un semplice errors.Is.
func (u *Users) FindByIdentity(ctx context.Context, issuer, subject string) (auth.User, error) {
	row := u.pool.QueryRow(ctx,
		`SELECT `+userColumns+` FROM users WHERE issuer = $1 AND subject = $2`,
		issuer, subject,
	)
	user, err := scanRowIntoUser(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.User{}, store.ErrNotFound
		}
		return auth.User{}, fmt.Errorf("pg: FindByIdentity: %w", err)
	}
	return user, nil
}

// Create inserisce un nuovo utente (provisioning al primo login via
// Keycloak). Ritorna store.ErrExists se (issuer, subject) è già presente:
// questo può succedere per una race condition reale (due richieste di
// callback OIDC concorrenti per lo stesso utente, es. due tab del browser
// aperte insieme) — lasciamo che sia il vincolo UNIQUE del database a
// decidere atomicamente chi "vince", invece di fare un SELECT seguito da un
// INSERT separati lato applicazione (che riaprirebbe esattamente la stessa
// finestra di race condition che il vincolo serve a chiudere).
func (u *Users) Create(ctx context.Context, nu auth.NewUser) (auth.User, error) {
	row := u.pool.QueryRow(ctx,
		`INSERT INTO users (issuer, subject, email, display_name, is_company_member)
		 VALUES ($1, $2, $3, $4, $5)
		 RETURNING `+userColumns,
		nu.Issuer, nu.Subject, nullIfEmpty(nu.Email), nullIfEmpty(nu.DisplayName), nu.IsCompanyMember,
	)
	user, err := scanRowIntoUser(row)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
			return auth.User{}, store.ErrExists
		}
		return auth.User{}, fmt.Errorf("pg: Create: %w", err)
	}
	return user, nil
}

// UpdateLoginState aggiorna lo stato che può cambiare a ogni login (il
// gruppo /azienda su Keycloak può cambiare nel tempo, quindi is_company_member
// non è immutabile dopo il provisioning) e il timestamp dell'ultimo accesso.
//
// Se nessuna riga viene toccata, l'id non corrisponde a nessun utente
// esistente: lo segnaliamo con store.ErrNotFound invece di ritornare nil
// silenziosamente, perché un id sbagliato qui (es. una sessione che
// sopravvive alla cancellazione dell'utente) è un bug da far emergere, non
// da nascondere come "aggiornamento riuscito di zero righe".
func (u *Users) UpdateLoginState(ctx context.Context, id string, isCompanyMember bool, lastLoginAt time.Time) error {
	tag, err := u.pool.Exec(ctx,
		`UPDATE users SET is_company_member = $2, last_login_at = $3 WHERE id = $1`,
		id, isCompanyMember, lastLoginAt,
	)
	if err != nil {
		return fmt.Errorf("pg: UpdateLoginState: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

// Count ritorna il numero totale di utenti registrati, usato da
// internal/auth per far rispettare VAULTY_MAX_USERS durante il provisioning
// (D11): un controllo fatto PRIMA di un'eventuale Create, quindi
// intrinsecamente soggetto a una race condition a grana fine se due
// provisioning concorrenti leggono lo stesso conteggio prima che l'altro
// scriva — un compromesso accettato esplicitamente altrove (il progetto è per
// un team di massimo 20 persone invitate dall'admin, non un sistema ad alta
// concorrenza di registrazioni), non qualcosa che questo repository debba
// risolvere con un lock.
func (u *Users) Count(ctx context.Context) (int, error) {
	var n int
	if err := u.pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
		return 0, fmt.Errorf("pg: Count: %w", err)
	}
	return n, nil
}

// nullIfEmpty traduce una stringa vuota in NULL per le colonne nullable
// (email, display_name): un provider OIDC che non fornisce ancora questi
// campi dà una stringa vuota, e preferiamo salvare NULL ("non lo sappiamo")
// piuttosto che una stringa vuota ("sappiamo che è vuoto") — sono concetti
// diversi, e NULL è quello corretto qui.
func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
