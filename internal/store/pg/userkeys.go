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

// UserKeys implementa vault.UserKeyRepo sopra Postgres, operando sulle
// colonne users.public_key/users.encrypted_private_key (non su una tabella
// separata: l'identità crittografica di un utente, formato pk1.… di
// docs/VAULT_FORMAT.md, è un attributo 1-a-1 dell'utente, non una relazione
// a cardinalità variabile — non c'è motivo di normalizzarla in una tabella
// propria).
type UserKeys struct {
	pool *pgxpool.Pool
}

// NewUserKeys costruisce un UserKeys pronto all'uso.
func NewUserKeys(pool *pgxpool.Pool) vault.UserKeyRepo {
	return &UserKeys{pool: pool}
}

// SetIdentity salva la coppia (public_key, encrypted_private_key) generata
// dal browser alla prima apertura del vault. L'onboarding è pensato per
// avvenire UNA sola volta per utente (vedi la rotta PUT /api/me/identity in
// .plan/CONTRACTS.md: "idempotente una sola volta" — idempotente nel senso
// che chiamarla due volte con lo stesso contenuto non fa danni, non nel
// senso che sovrascrive silenziosamente una seconda identità diversa):
// l'UPDATE è condizionato a "public_key IS NULL" per non permettere a una
// seconda chiamata di sostituire silenziosamente una chiave privata già
// esistente (farlo renderebbe illeggibili tutti i blob già wrappati per la
// vecchia chiave pubblica di questo utente, senza nessun avviso).
//
// Se RowsAffected è 0, questo può voler dire due cose diverse: l'utente non
// esiste, oppure esiste ma ha già un'identità impostata (il WHERE
// public_key IS NULL non ha trovato corrispondenza). Il contratto richiede
// di distinguerle: store.ErrExists nel secondo caso. Per distinguerli
// facciamo una SELECT separata, ma SOLO in questo percorso di errore — il
// percorso felice (nessun conflitto) resta una singola query, perché un
// singolo comando UPDATE non può di per sé riportare "la riga esisteva ma
// non è stata toccata per via della condizione" in un modo diverso da "la
// riga non esisteva": sono indistinguibili dal solo RowsAffected.
func (uk *UserKeys) SetIdentity(ctx context.Context, userID, publicKey, encryptedPrivateKey string) error {
	tag, err := uk.pool.Exec(ctx,
		`UPDATE users SET public_key = $2, encrypted_private_key = $3
		 WHERE id = $1 AND public_key IS NULL`,
		userID, publicKey, encryptedPrivateKey,
	)
	if err != nil {
		return fmt.Errorf("pg: SetIdentity: %w", err)
	}
	if tag.RowsAffected() > 0 {
		return nil
	}

	var exists bool
	if err := uk.pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM users WHERE id = $1)`, userID,
	).Scan(&exists); err != nil {
		return fmt.Errorf("pg: SetIdentity: verifica esistenza utente fallita: %w", err)
	}
	if !exists {
		return store.ErrNotFound
	}
	return store.ErrExists
}

// GetIdentity legge l'identità crittografica di userID. store.ErrNotFound
// sia se l'utente non esiste, sia se esiste ma non ha ancora generato la
// propria coppia di chiavi (public_key IS NULL): dal punto di vista di chi
// chiama (GET /api/me/identity, che risponde 404 "se non ancora fatto" per
// entrambi i casi secondo .plan/CONTRACTS.md) sono la stessa situazione,
// "non c'è nessuna identità da restituire".
func (uk *UserKeys) GetIdentity(ctx context.Context, userID string) (publicKey, encryptedPrivateKey string, err error) {
	var pub, priv sql.NullString
	row := uk.pool.QueryRow(ctx,
		`SELECT public_key, encrypted_private_key FROM users WHERE id = $1`,
		userID,
	)
	if err := row.Scan(&pub, &priv); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", store.ErrNotFound
		}
		return "", "", fmt.Errorf("pg: GetIdentity: %w", err)
	}
	if !pub.Valid {
		return "", "", store.ErrNotFound
	}
	return pub.String, priv.String, nil
}

// UpdatePrivateKey sostituisce SOLO encrypted_private_key (mai public_key,
// vedi il commento su vault.UserKeyRepo.UpdatePrivateKey): il cambio della
// passphrase di sblocco. A differenza di SetIdentity, qui la condizione è
// "public_key IS NOT NULL" (deve esistere già un'identità da cambiare, non
// stiamo creandone una) e non c'è nessun vincolo "una sola volta" — questo
// metodo è pensato per essere chiamato quante volte serve.
func (uk *UserKeys) UpdatePrivateKey(ctx context.Context, userID, newEncryptedPrivateKey string) error {
	tag, err := uk.pool.Exec(ctx,
		`UPDATE users SET encrypted_private_key = $2
		 WHERE id = $1 AND public_key IS NOT NULL`,
		userID, newEncryptedPrivateKey,
	)
	if err != nil {
		return fmt.Errorf("pg: UpdatePrivateKey: %w", err)
	}
	if tag.RowsAffected() == 0 {
		// Utente inesistente o senza identità ancora impostata: in entrambi
		// i casi "non c'è nulla da cambiare" (stessa semantica di
		// GetIdentity/SetIdentity sopra).
		return store.ErrNotFound
	}
	return nil
}

// GetDisplayInfo risolve email/display_name per un insieme di userID in una
// sola query batch (vedi vault.UserKeyRepo.GetDisplayInfo). Uno slice vuoto
// in input non esegue alcuna query: ANY('{}') sarebbe comunque corretto, ma
// evitarlo del tutto evita una query a vuoto nel caso comune "vault senza
// membri aggiuntivi".
func (uk *UserKeys) GetDisplayInfo(ctx context.Context, userIDs []string) (map[string]vault.UserDisplayInfo, error) {
	out := map[string]vault.UserDisplayInfo{}
	if len(userIDs) == 0 {
		return out, nil
	}

	rows, err := uk.pool.Query(ctx,
		`SELECT id::text, email, display_name FROM users WHERE id = ANY($1)`,
		userIDs,
	)
	if err != nil {
		return nil, fmt.Errorf("pg: GetDisplayInfo: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id string
		var email, displayName sql.NullString
		if err := rows.Scan(&id, &email, &displayName); err != nil {
			return nil, fmt.Errorf("pg: GetDisplayInfo: scan: %w", err)
		}
		out[id] = vault.UserDisplayInfo{Email: email.String, DisplayName: displayName.String}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pg: GetDisplayInfo: %w", err)
	}
	return out, nil
}

// GetPublicKey legge solo la chiave pubblica di userID: usata da altri
// membri per wrappare una chiave di vault per lui (schema vk1.… di
// docs/VAULT_FORMAT.md). Stessa semantica di ErrNotFound di GetIdentity
// (utente inesistente o senza identità ancora generata sono lo stesso
// "non posso wrappare nulla per questo utente, non ha ancora una chiave
// pubblica").
func (uk *UserKeys) GetPublicKey(ctx context.Context, userID string) (string, error) {
	var pub sql.NullString
	err := uk.pool.QueryRow(ctx,
		`SELECT public_key FROM users WHERE id = $1`, userID,
	).Scan(&pub)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", store.ErrNotFound
		}
		return "", fmt.Errorf("pg: GetPublicKey: %w", err)
	}
	if !pub.Valid {
		return "", store.ErrNotFound
	}
	return pub.String, nil
}
