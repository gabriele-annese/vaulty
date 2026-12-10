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

// maxStartRotationAttempts limita i tentativi di StartRotation (vedi sotto
// il perché serve un ciclo di retry) a un numero piccolo: con al massimo 20
// utenti e un'unica rotazione sensata in corso per vault alla volta, una
// collisione reale è già rara; più di qualche tentativo vorrebbe dire che
// qualcosa d'altro non va (es. il database è irraggiungibile), e in quel
// caso è meglio propagare l'errore che continuare a riprovare all'infinito.
const maxStartRotationAttempts = 5

// oneRotatingPerVaultConstraint è il nome dell'indice unico parziale (vedi
// la migrazione 0001_initial.sql) che garantisce al più una versione
// 'rotating' per vault: usato per distinguere QUESTA violazione 23505 da
// quella, diversa, sulla chiave primaria (vault_id, version) — le due
// richiedono reazioni opposte (store.ErrExists, mai un retry, per questa;
// retry per l'altra, vedi il commento su StartRotation).
const oneRotatingPerVaultConstraint = "vault_key_versions_one_rotating_per_vault"

// Keys implementa vault.KeyRepo sopra Postgres, sulle tabelle
// vault_key_versions (le "epoche" della chiave simmetrica di un vault) e
// vault_member_keys (la chiave di una data epoca, wrappata per un membro).
type Keys struct {
	pool *pgxpool.Pool
}

// NewKeys costruisce un Keys pronto all'uso.
func NewKeys(pool *pgxpool.Pool) vault.KeyRepo {
	return &Keys{pool: pool}
}

// CurrentVersion ritorna la versione della chiave di vault attualmente
// "active" (quella con cui si cifrano i nuovi elementi). Se il vault non ha
// ancora nessuna versione attiva (non è mai stata completata una prima
// inizializzazione tramite StartRotation+CompleteRotation), ritorna 0 senza
// errore: è il contratto esplicito di vault.KeyRepo ("0 = non ancora
// inizializzato"), non un caso d'errore.
//
// Nota: una versione "rotating" (una rotazione in corso ma non ancora
// completata) non conta come "current": i nuovi elementi durante una
// rotazione continuano a usare la vecchia versione ancora "active" finché
// la rotazione non si completa (vedi "Rotazione della chiave di vault" in
// docs/VAULT_FORMAT.md) — verranno semplicemente messi in coda insieme agli
// altri elementi da migrare.
func (k *Keys) CurrentVersion(ctx context.Context, vaultID string) (int, error) {
	var version int
	err := k.pool.QueryRow(ctx,
		`SELECT version FROM vault_key_versions WHERE vault_id = $1 AND status = 'active'`,
		vaultID,
	).Scan(&version)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, fmt.Errorf("pg: CurrentVersion: %w", err)
	}
	return version, nil
}

// RotatingVersion ritorna la versione con status='rotating' per vaultID, se
// una rotazione (o la primissima inizializzazione) è in corso; 0 se
// nessuna. Vedi il commento su questo metodo in vault.KeyRepo per perché
// serve accanto a CurrentVersion, non al suo posto.
func (k *Keys) RotatingVersion(ctx context.Context, vaultID string) (int, error) {
	var version int
	err := k.pool.QueryRow(ctx,
		`SELECT version FROM vault_key_versions WHERE vault_id = $1 AND status = 'rotating'`,
		vaultID,
	).Scan(&version)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, fmt.Errorf("pg: RotatingVersion: %w", err)
	}
	return version, nil
}

// StartRotation crea una nuova versione della chiave di vault (version =
// MAX(version esistenti)+1, oppure 1 se non ne esiste ancora nessuna: questa
// stessa funzione è usata sia per iniziare una rotazione vera e propria sia
// per l'inizializzazione iniziale della primissima versione di un vault
// nuovo — sono lo stesso caso, "crea la prossima versione", non c'è bisogno
// di un metodo separato) con status='rotating'. CompleteRotation la
// promuoverà ad 'active' quando la rotazione (o l'inizializzazione) sarà
// finita.
//
// Il calcolo "prossima versione = MAX(esistenti)+1" è intrinsecamente
// soggetto a race condition se due chiamate concorrenti lo fanno per lo
// stesso vaultID: senza nessuna precauzione, entrambe potrebbero leggere lo
// stesso MAX e tentare di inserire la stessa nuova versione. Usiamo due
// meccanismi complementari, non uno solo, perché nessuno dei due da solo
// basta a coprire TUTTI i casi:
//
//  1. "FOR UPDATE" sulla sottoquery che legge le righe esistenti per
//     vaultID: se esiste già almeno una versione, questo prende un lock a
//     livello di riga che blocca una seconda transazione concorrente finché
//     la prima non commit/rollback — la seconda, quando riparte, vede già
//     la nuova riga inserita dalla prima e calcola correttamente MAX+1 sopra
//     di essa. (Nota: l'aggregato MAX non può stare nella stessa SELECT che
//     ha la FOR UPDATE — Postgres non lo permette ["FOR UPDATE is not
//     allowed with aggregate functions"] — perciò il FOR UPDATE è in una
//     sottoquery senza aggregati, e il MAX viene calcolato nella query
//     esterna sopra le righe già bloccate.)
//  2. Un retry su violazione del vincolo UNIQUE (chiave primaria
//     (vault_id, version)): il caso che il punto 1 NON copre è quando per
//     questo vaultID non esiste ancora NESSUNA riga — un FOR UPDATE su un
//     insieme vuoto non blocca nulla, quindi due chiamate concorrenti sulla
//     primissima versione di un vault nuovo potrebbero entrambe calcolare
//     version=1 e tentare di inserirla. In quel caso l'INSERT fallisce con
//     SQLSTATE 23505 per la seconda delle due: la intercettiamo e riproviamo
//     da capo (ormai la prima riga esiste, quindi il retry rientra nel caso
//     1 e procede senza ambiguità).
//
// Un SECONDO vincolo UNIQUE, distinto da quello sopra, esiste apposta per un
// terzo caso che NÉ il FOR UPDATE NÉ il retry-su-chiave-primaria coprono:
// due chiamate concorrenti che vogliono ENTRAMBE avviare una NUOVA
// rotazione mentre NESSUNA è ancora in corso (es. due membri che cliccano
// "rinnova" nello stesso istante). Il chiamante (internal/vault/rotation.go)
// controlla prima RotatingVersion()==0 e POI chiama StartRotation: tra le
// due letture e le due scritture non c'è alcuna atomicità lato applicativo
// (TOCTOU), quindi entrambe le chiamate possono arrivare qui convinte che
// "nessuna rotazione sia in corso" — e CALCOLERANNO versioni DIVERSE (la
// prima MAX+1, la seconda MAX+2, perché il FOR UPDATE le serializza "a
// turno", non le fa fallire a vicenda): senza un vincolo dedicato,
// produrrebbero due righe 'rotating' simultanee per lo stesso vault (bug
// confermato con un test di concorrenza reale prima di questa correzione).
// L'indice parziale `vault_key_versions_one_rotating_per_vault` (vedi la
// migrazione) rende impossibile la SECONDA di queste due INSERT: la
// intercettiamo per nome del vincolo (non per codice SQLSTATE, uguale per
// entrambi i vincoli) e la traduciamo in store.ErrExists — "una rotazione è
// già in corso", non "riprova", perché riprovare qui produrrebbe solo
// un'altra versione anch'essa destinata a violare lo stesso vincolo.
func (k *Keys) StartRotation(ctx context.Context, vaultID, createdBy string) (int, error) {
	var newVersion int

	for attempt := 0; attempt < maxStartRotationAttempts; attempt++ {
		err := k.startRotationOnce(ctx, vaultID, createdBy, &newVersion)
		if err == nil {
			return newVersion, nil
		}

		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
			if pgErr.ConstraintName == oneRotatingPerVaultConstraint {
				return 0, store.ErrExists
			}
			continue // race sulla primissima versione: riprova, vedi commento sopra
		}
		return 0, fmt.Errorf("pg: StartRotation: %w", err)
	}

	return 0, fmt.Errorf("pg: StartRotation: troppi tentativi concorrenti per vault %s", vaultID)
}

// startRotationOnce esegue un singolo tentativo di StartRotation dentro una
// transazione dedicata: la transazione è il confine naturale del lock FOR
// UPDATE preso dalla sottoquery (il lock vive finché la transazione non
// finisce), ed è anche ciò che rende l'INSERT e il suo eventuale fallimento
// per 23505 un'unità atomica agli occhi di chi legge vault_key_versions da
// un'altra connessione.
func (k *Keys) startRotationOnce(ctx context.Context, vaultID, createdBy string, out *int) error {
	tx, err := k.pool.Begin(ctx)
	if err != nil {
		return err
	}
	// Rollback esplicito se non arriviamo al Commit in fondo (errore,
	// panic, o la violazione 23505 che gestiamo nel chiamante): senza
	// questo defer, una transazione lasciata aperta terrebbe il lock FOR
	// UPDATE finché la connessione non torna al pool, bloccando inutilmente
	// ogni altro tentativo di rotazione sullo stesso vault.
	defer tx.Rollback(ctx)

	err = tx.QueryRow(ctx,
		`INSERT INTO vault_key_versions (vault_id, version, status, created_by)
		 SELECT $1, COALESCE(MAX(locked.version), 0) + 1, 'rotating', $2
		 FROM (
		     SELECT version FROM vault_key_versions WHERE vault_id = $1 FOR UPDATE
		 ) AS locked
		 RETURNING version`,
		vaultID, nullIfEmpty(createdBy),
	).Scan(out)
	if err != nil {
		return err
	}

	return tx.Commit(ctx)
}

// PutMemberKey registra la chiave di vault (alla versione indicata),
// wrappata per userID. Usa un upsert (ON CONFLICT ... DO UPDATE) invece di
// un semplice INSERT: un membro può rifare il wrap per un altro membro più
// di una volta (es. per correggere un errore, o perché una rotazione viene
// ripresa da una persona diversa da chi l'ha iniziata — vedi "Rotazione
// della chiave di vault" in VAULT_FORMAT.md), e vogliamo che l'ultima
// esecuzione sia quella che conta, non un errore di vincolo violato.
// created_at/created_by vengono aggiornati insieme a wrapped_key per questo
// stesso motivo: VAULT_FORMAT.md menziona esplicitamente che un audit log
// deve poter dire "chi ha eseguito l'ULTIMO wrap per ogni membro".
func (k *Keys) PutMemberKey(ctx context.Context, vaultID string, version int, userID, wrappedKey, createdBy string) error {
	_, err := k.pool.Exec(ctx,
		`INSERT INTO vault_member_keys (vault_id, version, user_id, wrapped_key, created_by)
		 VALUES ($1, $2, $3, $4, $5)
		 ON CONFLICT (vault_id, version, user_id) DO UPDATE
		     SET wrapped_key = EXCLUDED.wrapped_key,
		         created_by  = EXCLUDED.created_by,
		         created_at  = now()`,
		vaultID, version, userID, wrappedKey, nullIfEmpty(createdBy),
	)
	if err != nil {
		return fmt.Errorf("pg: PutMemberKey: %w", err)
	}
	return nil
}

// GetMemberKey legge la chiave di vault (wrappata) per userID alla versione
// indicata. store.ErrNotFound se quel membro non ha (ancora) una copia a
// quella versione — il caso normale descritto in "Rischio accettato" di
// VAULT_FORMAT.md, non un'anomalia.
func (k *Keys) GetMemberKey(ctx context.Context, vaultID string, version int, userID string) (string, error) {
	var wrappedKey string
	err := k.pool.QueryRow(ctx,
		`SELECT wrapped_key FROM vault_member_keys WHERE vault_id = $1 AND version = $2 AND user_id = $3`,
		vaultID, version, userID,
	).Scan(&wrappedKey)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", store.ErrNotFound
		}
		return "", fmt.Errorf("pg: GetMemberKey: %w", err)
	}
	return wrappedKey, nil
}

// ListMembersMissingKey elenca i membri LOGICI del vault (vault_members) che
// NON hanno ancora una copia della chiave wrappata per la versione indicata:
// esattamente l'insieme di persone per cui serve ancora un'azione (qualcuno
// deve wrappare la chiave per loro) durante un onboarding o una rotazione.
// NOT EXISTS invece di un LEFT JOIN + IS NULL: stesso risultato, ma NOT
// EXISTS comunica più direttamente l'intento ("per ognuno di questi membri,
// verifica che NON esista una riga corrispondente") a chi legge la query.
func (k *Keys) ListMembersMissingKey(ctx context.Context, vaultID string, version int) ([]string, error) {
	rows, err := k.pool.Query(ctx,
		`SELECT vm.user_id::text
		 FROM vault_members vm
		 WHERE vm.vault_id = $1
		   AND NOT EXISTS (
		       SELECT 1 FROM vault_member_keys vk
		       WHERE vk.vault_id = vm.vault_id AND vk.version = $2 AND vk.user_id = vm.user_id
		   )
		 ORDER BY vm.added_at`,
		vaultID, version,
	)
	if err != nil {
		return nil, fmt.Errorf("pg: ListMembersMissingKey: %w", err)
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("pg: ListMembersMissingKey: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pg: ListMembersMissingKey: %w", err)
	}
	return ids, nil
}

// CompleteRotation promuove version ad 'active' e, se esisteva una diversa
// versione precedentemente 'active', la marca 'retired' (con retired_at =
// now()). Le due UPDATE sono nella stessa transazione per non lasciare mai
// visibile, nemmeno per un istante a un'altra connessione, uno stato in cui
// ci sono zero versioni attive o due versioni attive insieme: entrambi gli
// stati intermedi violerebbero l'invariante "esiste esattamente una
// versione active per vault" su cui si basa CurrentVersion.
//
// Questa funzione NON verifica da sola che tutti gli elementi siano già
// stati migrati alla nuova versione (vedi "Rotazione della chiave di
// vault" in VAULT_FORMAT.md, punto 5): quella è una decisione applicativa
// di internal/vault, che userà ListByKeyVersion/ItemRepo per deciderlo
// prima di chiamare questa funzione — un repository non impone regole di
// business proprie, si limita a eseguire fedelmente l'operazione richiesta.
func (k *Keys) CompleteRotation(ctx context.Context, vaultID string, version int) error {
	tx, err := k.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("pg: CompleteRotation: %w", err)
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx,
		`UPDATE vault_key_versions SET status = 'retired', retired_at = now()
		 WHERE vault_id = $1 AND status = 'active' AND version <> $2`,
		vaultID, version,
	); err != nil {
		return fmt.Errorf("pg: CompleteRotation: ritiro versione precedente fallito: %w", err)
	}

	tag, err := tx.Exec(ctx,
		`UPDATE vault_key_versions SET status = 'active' WHERE vault_id = $1 AND version = $2`,
		vaultID, version,
	)
	if err != nil {
		return fmt.Errorf("pg: CompleteRotation: promozione a active fallita: %w", err)
	}
	if tag.RowsAffected() == 0 {
		// La versione indicata non esiste per questo vault: un id sbagliato
		// (bug nel chiamante) va segnalato, non ignorato in silenzio.
		return store.ErrNotFound
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("pg: CompleteRotation: %w", err)
	}
	return nil
}
