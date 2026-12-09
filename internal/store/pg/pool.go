package pg

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// NewPool crea un pool di connessioni verso Postgres a partire da dsn
// (formato "postgres://utente:password@host:porta/database?..."), e lo
// verifica subito con un Ping prima di restituirlo al chiamante.
//
// Il Ping qui non è ridondante: pgxpool.New è volutamente "pigro" e non apre
// nessuna connessione fisica al momento della chiamata, solo quando arriva la
// prima query reale. Senza un controllo esplicito come questo, un
// VAULTY_POSTGRES_DSN sbagliato (host irraggiungibile, credenziali errate,
// database inesistente...) farebbe apparire il server come partito
// correttamente, e l'errore emergerebbe solo alla prima richiesta HTTP che
// tocca il database — molto più tardi, e molto più confuso da diagnosticare,
// di un avvio fallito con un messaggio chiaro. Stesso principio "fallire
// presto e chiaramente" già seguito in cmd/server/config.go.
func NewPool(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("pg: creazione pool fallita: %w", err)
	}

	if err := pool.Ping(ctx); err != nil {
		// Se il Ping fallisce chiudiamo noi stessi il pool appena creato:
		// altrimenti il chiamante, ricevendo un errore, probabilmente
		// scarterebbe anche il pool senza mai chiamare Close() su di esso,
		// lasciando perdere le risorse (goroutine di gestione connessioni)
		// che pgxpool.New ha già avviato internamente.
		pool.Close()
		return nil, fmt.Errorf("pg: ping a postgres fallito: %w", err)
	}

	return pool, nil
}
