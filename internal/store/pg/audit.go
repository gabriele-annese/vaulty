package pg

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gabriele-annese/vaulty/internal/vault"
)

// Audit implementa vault.AuditRepo sopra Postgres, sulla tabella audit_log.
type Audit struct {
	pool *pgxpool.Pool
}

// NewAudit costruisce un Audit pronto all'uso.
func NewAudit(pool *pgxpool.Pool) vault.AuditRepo {
	return &Audit{pool: pool}
}

// Record scrive una riga di audit. VaultID/ItemID/TargetUserID sono *string
// nel contratto (vault.AuditEvent) apposta per poter rappresentare "non
// applicabile a questo tipo di evento" (es. un login non riguarda nessun
// vault): li passiamo direttamente come argomenti pgx, che gestisce un
// puntatore nil scrivendo NULL nella colonna corrispondente senza bisogno di
// nessuna conversione manuale da parte nostra (pgx deref-a un puntatore non
// nil, e riconosce un puntatore nil come valore SQL NULL — stesso
// trattamento che riceverebbe un "any(nil)" esplicito).
//
// Metadata è map[string]any e la colonna è jsonb: anche qui nessuna
// serializzazione manuale con encoding/json — pgx/v5 riconosce il tipo
// jsonb della colonna di destinazione (dedotto dalla query durante la fase
// di "describe" del protocollo esteso) e marshalla automaticamente
// qualunque valore Go generico passato per quella colonna; un Metadata nil
// (il caso comune, "nessun contesto aggiuntivo") diventa correttamente NULL
// e non la stringa letterale "null".
//
// Promemoria del contratto (vault.AuditEvent, vedi .plan/CONTRACTS.md):
// Metadata non deve MAI contenere ciphertext o chiavi. Questo file si fida
// di chi costruisce l'evento (internal/vault) per rispettarlo: un
// repository di persistenza non può e non deve provare a "indovinare" se
// una stringa generica dentro una mappa sia o no materiale segreto.
func (a *Audit) Record(ctx context.Context, e vault.AuditEvent) error {
	_, err := a.pool.Exec(ctx,
		`INSERT INTO audit_log (actor_user_id, action, vault_id, item_id, target_user_id, metadata)
		 VALUES ($1, $2, $3, $4, $5, $6)`,
		nullIfEmpty(e.ActorUserID), e.Action, e.VaultID, e.ItemID, e.TargetUserID, e.Metadata,
	)
	if err != nil {
		return fmt.Errorf("pg: Record: %w", err)
	}
	return nil
}
