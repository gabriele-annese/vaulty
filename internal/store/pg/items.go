package pg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gabriele-annese/vaulty/internal/store"
	"github.com/gabriele-annese/vaulty/internal/vault"
)

// itemColumns è l'elenco di colonne condiviso da tutte le query che leggono
// una riga intera di vault_items, per non farlo disallineare tra List, Get e
// ListByKeyVersion. ciphertext è un blob opaco (formato vi1.… di
// docs/VAULT_FORMAT.md): questo file non lo guarda mai, lo tratta come
// qualunque altra colonna text.
const itemColumns = `id::text, vault_id::text, key_version, ciphertext, created_by::text, created_at, updated_at`

// Items implementa vault.ItemRepo sopra Postgres, sulla tabella vault_items.
type Items struct {
	pool *pgxpool.Pool
}

// NewItems costruisce un Items pronto all'uso.
func NewItems(pool *pgxpool.Pool) vault.ItemRepo {
	return &Items{pool: pool}
}

// scanItem legge una riga nelle colonne di itemColumns dentro un
// vault.Item. created_by è nullable lato schema (REFERENCES users(id) senza
// NOT NULL): lo leggiamo in sql.NullString e lo traduciamo a "" se NULL,
// perché vault.Item.CreatedBy è una semplice string, non un puntatore (il
// contratto, a differenza di vault.AuditEvent che usa *string apposta per
// poter rappresentare "sconosciuto", qui non distingue i due casi).
func scanItem(row pgx.Row) (vault.Item, error) {
	var (
		it        vault.Item
		createdBy sql.NullString
	)
	err := row.Scan(
		&it.ID, &it.VaultID, &it.KeyVersion, &it.Ciphertext,
		&createdBy, &it.CreatedAt, &it.UpdatedAt,
	)
	if err != nil {
		return vault.Item{}, err
	}
	it.CreatedBy = createdBy.String
	return it, nil
}

func scanItemRows(rows pgx.Rows) ([]vault.Item, error) {
	defer rows.Close()

	var items []vault.Item
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

// List elenca tutti gli elementi di un vault, dal più vecchio al più
// recente (created_at crescente): un ordine stabile, indipendente da quando
// un elemento è stato aggiornato l'ultima volta (updated_at cambierebbe
// l'ordine a ogni modifica, rendendo la lista "instabile" agli occhi di chi
// la sta guardando — non quello che vuole un vault di credenziali).
func (i *Items) List(ctx context.Context, vaultID string) ([]vault.Item, error) {
	rows, err := i.pool.Query(ctx,
		`SELECT `+itemColumns+` FROM vault_items WHERE vault_id = $1 ORDER BY created_at`,
		vaultID,
	)
	if err != nil {
		return nil, fmt.Errorf("pg: List: %w", err)
	}
	items, err := scanItemRows(rows)
	if err != nil {
		return nil, fmt.Errorf("pg: List: %w", err)
	}
	return items, nil
}

// Get legge un singolo elemento. Filtriamo sia per vaultID sia per itemID
// (non solo per itemID, benché id sia già una primary key globale): così
// una richiesta per l'item di un vault che specifica per errore (o per
// tentativo di attacco) l'id di un item appartenente a un ALTRO vault
// ritorna store.ErrNotFound, non l'elemento sbagliato — un controllo di
// autorizzazione implicito nella query stessa, non lasciato solo al layer
// HTTP sopra.
func (i *Items) Get(ctx context.Context, vaultID, itemID string) (vault.Item, error) {
	row := i.pool.QueryRow(ctx,
		`SELECT `+itemColumns+` FROM vault_items WHERE vault_id = $1 AND id = $2`,
		vaultID, itemID,
	)
	it, err := scanItem(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return vault.Item{}, store.ErrNotFound
		}
		return vault.Item{}, fmt.Errorf("pg: Get: %w", err)
	}
	return it, nil
}

// Create inserisce un nuovo elemento. keyVersion deve corrispondere a una
// versione già esistente in vault_key_versions per questo vault (vincolo di
// foreign key composta nella migrazione 0001): se il chiamante (internal/
// vault) passa una versione inesistente, l'INSERT fallisce con un errore di
// foreign key che qui propaghiamo tale e quale — è un bug del chiamante
// (ha sbagliato a leggere CurrentVersion prima di scrivere), non un caso
// "normale" da mappare su un sentinel di questo package.
func (i *Items) Create(ctx context.Context, vaultID string, keyVersion int, ciphertext, createdBy string) (vault.Item, error) {
	row := i.pool.QueryRow(ctx,
		`INSERT INTO vault_items (vault_id, key_version, ciphertext, created_by)
		 VALUES ($1, $2, $3, $4)
		 RETURNING `+itemColumns,
		vaultID, keyVersion, ciphertext, nullIfEmpty(createdBy),
	)
	it, err := scanItem(row)
	if err != nil {
		return vault.Item{}, fmt.Errorf("pg: Create: %w", err)
	}
	return it, nil
}

// Update sovrascrive key_version e ciphertext di un elemento esistente
// (usato sia per una normale modifica, sia per salvare il nuovo ciphertext
// durante la migrazione di un elemento a una nuova versione durante una
// rotazione — stessa operazione, vedi PATCH /api/vault/*/rotate/items/{id}
// in .plan/CONTRACTS.md). updated_at = now() viene aggiornato esplicitamente
// qui perché, a differenza di created_at, non ha un trigger di database che
// lo tenga sincronizzato da solo (questo schema non usa trigger, per
// scelta: la logica resta tutta visibile in Go, non sparsa anche nel
// database).
func (i *Items) Update(ctx context.Context, vaultID, itemID string, keyVersion int, ciphertext string) error {
	tag, err := i.pool.Exec(ctx,
		`UPDATE vault_items SET key_version = $3, ciphertext = $4, updated_at = now()
		 WHERE vault_id = $1 AND id = $2`,
		vaultID, itemID, keyVersion, ciphertext,
	)
	if err != nil {
		return fmt.Errorf("pg: Update: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

// Delete elimina un elemento. A differenza di RemoveLogicalMember (pensata
// come "assicurati che non sia più membro", naturalmente idempotente),
// ritorniamo store.ErrNotFound se non c'era nulla da eliminare: chi chiama
// Delete su un item lo fa normalmente dopo averlo già letto/identificato
// tramite Get (es. DELETE /api/vault/*/items/{id}), quindi un "zero righe
// toccate" qui segnala quasi sempre una race (l'elemento è stato eliminato
// da un'altra richiesta nel frattempo) che vale la pena far emergere al
// layer HTTP come 404, non assorbire silenziosamente come se fosse andato
// tutto bene.
func (i *Items) Delete(ctx context.Context, vaultID, itemID string) error {
	tag, err := i.pool.Exec(ctx,
		`DELETE FROM vault_items WHERE vault_id = $1 AND id = $2`,
		vaultID, itemID,
	)
	if err != nil {
		return fmt.Errorf("pg: Delete: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

// ListByKeyVersion elenca gli elementi di un vault ancora cifrati con una
// data versione della chiave: è la query che permette di riprendere una
// rotazione interrotta (vedi "Rotazione della chiave di vault" in
// docs/VAULT_FORMAT.md, punto 4) da QUALUNQUE membro abilitato, non solo da
// chi l'ha iniziata — non serve nessuno stato "chi sta facendo la
// rotazione", basta interrogare questa lista.
func (i *Items) ListByKeyVersion(ctx context.Context, vaultID string, version int) ([]vault.Item, error) {
	rows, err := i.pool.Query(ctx,
		`SELECT `+itemColumns+` FROM vault_items WHERE vault_id = $1 AND key_version = $2 ORDER BY created_at`,
		vaultID, version,
	)
	if err != nil {
		return nil, fmt.Errorf("pg: ListByKeyVersion: %w", err)
	}
	items, err := scanItemRows(rows)
	if err != nil {
		return nil, fmt.Errorf("pg: ListByKeyVersion: %w", err)
	}
	return items, nil
}
