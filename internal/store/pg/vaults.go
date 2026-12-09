package pg

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gabriele-annese/vaulty/internal/store"
	"github.com/gabriele-annese/vaulty/internal/vault"
)

// Vaults implementa vault.VaultRepo sopra Postgres.
type Vaults struct {
	pool *pgxpool.Pool
}

// NewVaults costruisce un Vaults pronto all'uso. Ritorna vault.VaultRepo
// (non *Vaults), come tutti i costruttori di questo package: internal/vault
// programma solo contro l'interfaccia (vedi .plan/CONTRACTS.md).
func NewVaults(pool *pgxpool.Pool) vault.VaultRepo {
	return &Vaults{pool: pool}
}

// scanVault legge id/kind da una riga della tabella vaults. id è "id::text"
// nella query (vedi il commento analogo in users.go: scansioniamo sempre gli
// uuid come testo, mai col codec binario nativo di pgx, per poterli mettere
// in una semplice string senza dipendere dalle interfacce di scan che quel
// codec richiede).
func scanVault(row pgx.Row) (vault.Vault, error) {
	var v vault.Vault
	if err := row.Scan(&v.ID, &v.Kind); err != nil {
		return vault.Vault{}, err
	}
	return v, nil
}

// GetPersonal cerca il vault personale di ownerUserID. L'indice UNIQUE
// parziale vaults_personal_per_owner (migrazione 0001) garantisce che ce ne
// sia al massimo uno: non serve un LIMIT 1 per correttezza, solo per onestà
// verso il lettore che la query non sta assumendo nulla "a caso".
func (v *Vaults) GetPersonal(ctx context.Context, ownerUserID string) (vault.Vault, error) {
	row := v.pool.QueryRow(ctx,
		`SELECT id::text, kind FROM vaults WHERE kind = 'personal' AND owner_user_id = $1 LIMIT 1`,
		ownerUserID,
	)
	vv, err := scanVault(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return vault.Vault{}, store.ErrNotFound
		}
		return vault.Vault{}, fmt.Errorf("pg: GetPersonal: %w", err)
	}
	return vv, nil
}

// CreatePersonal crea il vault personale di ownerUserID. Se ownerUserID ha
// già un vault personale, l'indice UNIQUE parziale vaults_personal_per_owner
// fa fallire l'INSERT con una violazione 23505: la mappiamo su
// store.ErrExists, lo stesso sentinel già usato altrove in questo package
// per "il vincolo UNIQUE del database ha rifiutato un duplicato" (vedi
// Users.Create). Il contratto di .plan/CONTRACTS.md non documenta
// esplicitamente questo errore per CreatePersonal, ma è coerente con tutto
// il resto del package farlo emergere in modo riconoscibile invece di
// propagare un pgconn.PgError generico: chi chiama (internal/vault) può
// scegliere di trattarlo come un no-op (richiamando GetPersonal) senza dover
// decodificare un errore specifico di Postgres.
func (v *Vaults) CreatePersonal(ctx context.Context, ownerUserID string) (vault.Vault, error) {
	row := v.pool.QueryRow(ctx,
		`INSERT INTO vaults (kind, owner_user_id) VALUES ('personal', $1) RETURNING id::text, kind`,
		ownerUserID,
	)
	vv, err := scanVault(row)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
			return vault.Vault{}, store.ErrExists
		}
		return vault.Vault{}, fmt.Errorf("pg: CreatePersonal: %w", err)
	}
	return vv, nil
}

// GetCompany cerca l'unico vault aziendale del sistema (al massimo una riga
// per via di vaults_company_singleton). store.ErrNotFound se non è ancora
// stato creato (prima dell'onboarding iniziale dell'azienda).
func (v *Vaults) GetCompany(ctx context.Context) (vault.Vault, error) {
	row := v.pool.QueryRow(ctx,
		`SELECT id::text, kind FROM vaults WHERE kind = 'company' LIMIT 1`,
	)
	vv, err := scanVault(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return vault.Vault{}, store.ErrNotFound
		}
		return vault.Vault{}, fmt.Errorf("pg: GetCompany: %w", err)
	}
	return vv, nil
}

// EnsureCompany crea il vault aziendale se non esiste già, e ritorna sempre
// quello esistente in caso contrario (idempotente, nessun errore se chiamata
// più volte — a differenza di CreatePersonal, qui non c'è un "proprietario"
// per cui ErrExists avrebbe senso: il vault aziendale è uno e uno solo per
// definizione, quindi "crealo se manca" è l'unica operazione sensata).
//
// ON CONFLICT ((true)) WHERE kind = 'company' fa riferimento esplicitamente
// all'indice parziale vaults_company_singleton (migrazione 0001): è la
// sintassi che Postgres richiede per inferire un indice UNIQUE parziale come
// target di un ON CONFLICT (un normale "ON CONFLICT (colonna)" non basta
// perché l'indice non è su una colonna ma su un'espressione con un WHERE).
// DO NOTHING fa sì che, in caso di conflitto, l'INSERT non fallisca e non
// restituisca nessuna riga da RETURNING: QueryRow in quel caso ritorna
// pgx.ErrNoRows, che distinguiamo qui sotto da un vero errore per capire se
// dobbiamo semplicemente rileggere la riga già esistente con GetCompany.
func (v *Vaults) EnsureCompany(ctx context.Context) (vault.Vault, error) {
	row := v.pool.QueryRow(ctx,
		`INSERT INTO vaults (kind) VALUES ('company')
		 ON CONFLICT ((true)) WHERE kind = 'company' DO NOTHING
		 RETURNING id::text, kind`,
	)
	vv, err := scanVault(row)
	if err == nil {
		return vv, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return vault.Vault{}, fmt.Errorf("pg: EnsureCompany: %w", err)
	}

	// Conflitto: il vault aziendale esiste già (creato da questa stessa
	// chiamata concorrente o da una precedente). Lo rileggiamo.
	existing, err := v.GetCompany(ctx)
	if err != nil {
		return vault.Vault{}, fmt.Errorf("pg: EnsureCompany: rilettura dopo conflitto fallita: %w", err)
	}
	return existing, nil
}
