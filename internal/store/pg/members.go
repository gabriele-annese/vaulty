package pg

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gabriele-annese/vaulty/internal/store"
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

// GetRole ritorna il ruolo di userID nel vault vaultID. store.ErrNotFound se
// non è (ancora) membro logico: niente riga in vault_members, quindi nessun
// ruolo da leggere (non esiste un ruolo "di default" per un non membro).
func (m *Members) GetRole(ctx context.Context, vaultID, userID string) (vault.Role, error) {
	var role string
	err := m.pool.QueryRow(ctx,
		`SELECT role FROM vault_members WHERE vault_id = $1 AND user_id = $2`,
		vaultID, userID,
	).Scan(&role)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", store.ErrNotFound
		}
		return "", fmt.Errorf("pg: GetRole: %w", err)
	}
	return vault.Role(role), nil
}

// ListLogicalMembersWithRoles è ListLogicalMembers con l'aggiunta della
// colonna role: la usa solo listCompanyMembers, che deve mostrare anche il
// ruolo di ciascun membro (vedi il commento su vault.MembershipRepo in
// internal/vault/vault.go). Stesso ordine (added_at crescente) di
// ListLogicalMembers, per lo stesso motivo.
func (m *Members) ListLogicalMembersWithRoles(ctx context.Context, vaultID string) ([]vault.MemberWithRole, error) {
	rows, err := m.pool.Query(ctx,
		`SELECT user_id::text, role FROM vault_members WHERE vault_id = $1 ORDER BY added_at`,
		vaultID,
	)
	if err != nil {
		return nil, fmt.Errorf("pg: ListLogicalMembersWithRoles: %w", err)
	}
	defer rows.Close()

	var out []vault.MemberWithRole
	for rows.Next() {
		var mwr vault.MemberWithRole
		var role string
		if err := rows.Scan(&mwr.UserID, &role); err != nil {
			return nil, fmt.Errorf("pg: ListLogicalMembersWithRoles: %w", err)
		}
		mwr.Role = vault.Role(role)
		out = append(out, mwr)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pg: ListLogicalMembersWithRoles: %w", err)
	}
	return out, nil
}

// SetRole cambia il ruolo di userID nel vault vaultID a newRole.
// store.ErrNotFound se userID non è membro logico; store.ErrLastAdmin se il
// cambio lascerebbe il vault senza NESSUN Amministratore.
//
// Eseguita in una transazione con "SELECT ... FOR UPDATE" su TUTTE le righe
// vault_members del vault (non solo quella di userID): serve per contare in
// modo affidabile gli admin CORRENTI, con l'effetto del cambio in corso già
// applicato, prima di decidere se procedere — stesso stile concorrenziale di
// Keys.StartRotation in internal/store/pg/keys.go, per chiudere la stessa
// categoria di finestra TOCTOU: due admin che si retrocedono a vicenda nello
// stesso istante non devono poter azzerare gli admin. Senza il lock,
// entrambe le transazioni leggerebbero "esiste almeno un altro admin oltre a
// me" guardando lo stato PRIMA che l'altra scriva il proprio UPDATE, e
// entrambe procederebbero: il FOR UPDATE le serializza, così la seconda
// transazione a eseguire il conteggio vede già applicato (committato) il
// cambio della prima.
func (m *Members) SetRole(ctx context.Context, vaultID, userID string, newRole vault.Role) error {
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("pg: SetRole: %w", err)
	}
	// Rollback esplicito se non arriviamo al Commit in fondo (errore,
	// store.ErrLastAdmin, store.ErrNotFound): senza questo defer, una
	// transazione lasciata aperta terrebbe il lock FOR UPDATE finché la
	// connessione non torna al pool, bloccando inutilmente ogni altro
	// cambio di ruolo sullo stesso vault — stesso principio di
	// startRotationOnce in keys.go.
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx,
		`SELECT user_id::text, role FROM vault_members WHERE vault_id = $1 FOR UPDATE`,
		vaultID,
	)
	if err != nil {
		return fmt.Errorf("pg: SetRole: lettura membri fallita: %w", err)
	}
	adminCount := 0
	found := false
	for rows.Next() {
		var uid, role string
		if err := rows.Scan(&uid, &role); err != nil {
			rows.Close()
			return fmt.Errorf("pg: SetRole: scan membri fallito: %w", err)
		}
		// Per la riga che stiamo per modificare, contiamo il ruolo NUOVO
		// (newRole) che avrà dopo questa operazione, non quello attuale
		// appena letto: è l'unico modo per rispondere alla domanda giusta
		// ("se procedo, resta almeno un admin?"), non a quella sbagliata
		// ("c'è già almeno un admin ora, prima del cambio?").
		if uid == userID {
			found = true
			role = string(newRole)
		}
		if role == string(vault.RoleAdmin) {
			adminCount++
		}
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil {
		return fmt.Errorf("pg: SetRole: %w", rowsErr)
	}
	if !found {
		return store.ErrNotFound
	}
	if adminCount == 0 {
		return store.ErrLastAdmin
	}

	if _, err := tx.Exec(ctx,
		`UPDATE vault_members SET role = $1 WHERE vault_id = $2 AND user_id = $3`,
		string(newRole), vaultID, userID,
	); err != nil {
		return fmt.Errorf("pg: SetRole: update fallito: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("pg: SetRole: %w", err)
	}
	return nil
}
