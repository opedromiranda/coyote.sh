// Package storetest gives tests a real, throwaway Postgres-backed store.
package storetest

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"coyote.sh/server/internal/store"
)

// New gives the test its own freshly migrated database, created on the
// server in COYOTE_DB_DSN and dropped afterwards. The test is skipped when
// the variable is unset; `mise run test` sets it and starts Postgres.
func New(t *testing.T) *store.Store {
	t.Helper()
	dsn := os.Getenv("COYOTE_DB_DSN")
	if dsn == "" {
		t.Skip("COYOTE_DB_DSN not set")
	}
	ctx := t.Context()

	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	name := "coyote_test_" + strings.ToLower(rand.Text()[:12])
	if _, err := admin.Exec(ctx, "create database "+name); err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		if _, err := admin.Exec(ctx, "drop database "+name+" with (force)"); err != nil {
			t.Errorf("drop database: %v", err)
		}
		admin.Close(ctx)
	})

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close) // runs before the drop: cleanups are last-in, first-out

	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return store.New(pool)
}
