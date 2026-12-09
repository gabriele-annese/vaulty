package pg

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gabriele-annese/vaulty/internal/vault"
)

// Members implementa vault.MembershipRepo sopra Postgres, operando sulla
// tabella vault_members: l'appartenenza LOGICA a un vault (chi ha il
// permesso di farne parte), distinta dall'abilitazione crittografica (chi
// possiede già una copia della chiave wrappata — quella vive in
// vault_member_keys, gestita da Keys in keys.go, non qui). Vedi il commento
// sulla tabella in migrations/0001_initial.sql per il perché di questa
// distinzione.
type Members struct {
	pool *pgxpool.Pool
}

// NewMembers costruisce un Members pronto all'uso.
func NewMembers(pool *pgxpool.Pool) vault.MembershipRepo {
	return &Members{pool: pool}
}

// ListLogicalMembers elenca gli user_id dei membri logici di un vault, dal
// più "anziano" (added_at crescente): un ordine stabile e prevedibile per
// chi mostra la lista (es. GET /api/vault/company/members).
func (m *Members) ListLogicalMembers(ctx context.Context, vaultID string) ([]string, error) {
	rows, err := m.pool.Query(ctx,
		`SELECT user_id::text FROM vault_members WHERE vault_id = $1 ORDER BY added_at`,
		vaultID,
	)
	if err != nil {
		return nil, fmt.Errorf("pg: ListLogicalMembers: %w", err)
	}
	// pgx non libera la connessione sottostante del pool finché rows non
	// viene chiuso (esplicitamente o leggendo fino in fondo con Next() che
	// ritorna false): un defer qui evita di perdere una connessione del
	// pool a ogni return anticipato per errore di scan.
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("pg: ListLogicalMembers: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pg: ListLogicalMembers: %w", err)
	}
	return ids, nil
}

// AddLogicalMember aggiunge userID ai membri logici di vaultID. Usa
// ON CONFLICT DO NOTHING sulla primary key (vault_id, user_id) per essere
// idempotente: "aggiungi questo membro" chiamata due volte (es. un doppio
// click sul pulsante "invita", o un retry di rete) deve avere lo stesso
// risultato di chiamarla una volta sola, non fallire con un errore di
// vincolo violato che l'HTTP layer dovrebbe poi interpretare come "va bene
// così" — più semplice renderla già così a livello di repository.
func (m *Members) AddLogicalMember(ctx context.Context, vaultID, userID, addedByUserID string) error {
	_, err := m.pool.Exec(ctx,
		`INSERT INTO vault_members (vault_id, user_id, added_by)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (vault_id, user_id) DO NOTHING`,
		vaultID, userID, nullIfEmpty(addedByUserID),
	)
	if err != nil {
		return fmt.Errorf("pg: AddLogicalMember: %w", err)
	}
	return nil
}

// RemoveLogicalMember rimuove userID dai membri logici di vaultID. Come
// AddLogicalMember, è pensata come idempotente ("assicurati che non sia più
// membro"): rimuovere un membro già assente non è un errore, è esattamente
// lo stato finale desiderato.
func (m *Members) RemoveLogicalMember(ctx context.Context, vaultID, userID string) error {
	_, err := m.pool.Exec(ctx,
		`DELETE FROM vault_members WHERE vault_id = $1 AND user_id = $2`,
		vaultID, userID,
	)
	if err != nil {
		return fmt.Errorf("pg: RemoveLogicalMember: %w", err)
	}
	return nil
}

// IsLogicalMember controlla l'appartenenza logica. Usiamo
// "SELECT EXISTS(...)" invece di "SELECT 1 ... LIMIT 1" seguito da un
// controllo su pgx.ErrNoRows: EXISTS ritorna sempre esattamente una riga
// (un bool), quindi non c'è nessun caso di errore "atteso" da distinguere
// da un errore reale — più semplice da leggere.
func (m *Members) IsLogicalMember(ctx context.Context, vaultID, userID string) (bool, error) {
	var exists bool
	err := m.pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM vault_members WHERE vault_id = $1 AND user_id = $2)`,
		vaultID, userID,
	).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("pg: IsLogicalMember: %w", err)
	}
	return exists, nil
}
