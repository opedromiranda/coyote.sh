// Command coyote-server runs the Coyote tunnel server and account API.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"coyote.sh/protocol"
)

func main() {
	dsn := flag.String("db", os.Getenv("COYOTE_DB_DSN"), "Postgres connection string (default $COYOTE_DB_DSN)")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	if *dsn == "" {
		log.Error("no database configured: set COYOTE_DB_DSN or pass -db")
		os.Exit(2)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, *dsn)
	if err != nil {
		log.Error("database config", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := pool.Ping(ctx); err != nil {
		log.Error("database unreachable", "err", err)
		os.Exit(1)
	}

	log.Info("ready", "protocol", protocol.Version)
}
