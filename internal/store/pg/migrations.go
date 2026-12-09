package pg

import (
	"context"
	"embed"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

// migrationsFS incorpora i file .sql direttamente nel binario compilato
// (go:embed), così il server non dipende da file esterni presenti a runtime
// nell'immagine Docker: le migrazioni viaggiano DENTRO l'eseguibile, nello
// stesso artefatto che viene deployato.
//
//go:embed migrations/*.sql
var migrationsFS embed.FS

// Migrate applica tutte le migrazioni pendenti in migrations/ al database
// puntato da dsn. Va chiamata una sola volta all'avvio del processo, PRIMA di
// costruire il pool "vero" con NewPool e di accettare traffico HTTP: un
// server che accettasse richieste contro uno schema non ancora aggiornato
// fallirebbe le query in modo confuso invece che bloccarsi subito con un
// errore chiaro all'avvio (stesso principio di NewPool sopra).
//
// goose qui è usato come LIBRERIA, non come CLI esterno: non c'è nessun
// binario "goose" da installare nell'immagine né da invocare come comando
// separato nell'entrypoint. goose lavora però sull'interfaccia standard
// *sql.DB (database/sql), non su *pgxpool.Pool: pgx fornisce un "ponte" nel
// sotto-package stdlib, un driver database/sql completo implementato sopra
// pgx. Lo apriamo SOLO per la durata di questa funzione e lo chiudiamo alla
// fine: il resto dell'applicazione userà sempre pgxpool.Pool nativo
// (NewPool), che ha un'API pensata per Postgres (ed è più efficiente per un
// uso applicativo continuo) — qui invece ci serve solo database/sql perché è
// l'unica cosa che goose sa usare.
func Migrate(ctx context.Context, dsn string) error {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("pg: dsn non valido: %w", err)
	}

	db := stdlib.OpenDB(*cfg)
	defer db.Close()

	// SetBaseFS/SetDialect sono stato globale del package goose (non legato
	// a una connessione specifica): lo reimpostiamo a ogni chiamata invece
	// di assumere che sia già configurato correttamente da qualcun altro, e
	// resettiamo baseFS a nil (= filesystem del sistema operativo, il
	// comportamento di default di goose) alla fine, così questa funzione non
	// lascia uno stato globale "sporco" che potrebbe confondere un eventuale
	// altro uso di goose nello stesso processo (es. in test).
	goose.SetBaseFS(migrationsFS)
	defer goose.SetBaseFS(nil)

	if err := goose.SetDialect("postgres"); err != nil {
		return fmt.Errorf("pg: impostazione dialetto goose fallita: %w", err)
	}

	if err := goose.UpContext(ctx, db, "migrations"); err != nil {
		return fmt.Errorf("pg: applicazione delle migrazioni fallita: %w", err)
	}

	return nil
}
