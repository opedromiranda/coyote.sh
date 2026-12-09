package store

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// testStore gives each test its own freshly migrated database, created on
// the server in COYOTE_DB_DSN and dropped afterwards. Tests skip when the
// variable is unset; `mise run test` sets it and starts Postgres.
func testStore(t *testing.T) *Store {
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

	if err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return New(pool)
}

func newAccount(t *testing.T, s *Store, appTxID string) Account {
	t.Helper()
	a, err := s.UpsertAccount(t.Context(), "Sandbox", appTxID)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestUpsertAccount(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	first := newAccount(t, s, "705-1")
	again := newAccount(t, s, "705-1")
	if again.ID != first.ID {
		t.Errorf("same identity got a new account: %d then %d", first.ID, again.ID)
	}

	prod, err := s.UpsertAccount(ctx, "Production", "705-1")
	if err != nil {
		t.Fatal(err)
	}
	if prod.ID == first.ID {
		t.Error("Production and Sandbox identities share an account")
	}
	if first.BannedAt != nil || first.BanReason != "" {
		t.Errorf("new account is banned: %v %q", first.BannedAt, first.BanReason)
	}
}

func TestSessions(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	a := newAccount(t, s, "705-1")
	now := time.Now()

	token, err := s.CreateSession(ctx, a.ID, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	got, err := s.SessionAccount(ctx, token, now)
	if err != nil || got.ID != a.ID {
		t.Fatalf("valid token: got account %d, err %v", got.ID, err)
	}
	if _, err := s.SessionAccount(ctx, "not-a-token", now); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown token: want ErrNotFound, got %v", err)
	}
	if _, err := s.SessionAccount(ctx, token, now.Add(2*time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Errorf("expired token: want ErrNotFound, got %v", err)
	}

	if _, err := s.CreateSession(ctx, a.ID, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	n, err := s.DeleteExpiredSessions(ctx, now)
	if err != nil || n != 1 {
		t.Errorf("DeleteExpiredSessions = %d, %v; want 1", n, err)
	}
	if _, err := s.SessionAccount(ctx, token, now); err != nil {
		t.Errorf("live session removed by cleanup: %v", err)
	}
}

func TestSubscriptions(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	a := newAccount(t, s, "705-1")
	now := time.Now().Truncate(time.Microsecond) // Postgres keeps microseconds

	if _, err := s.ActiveSubscription(ctx, a.ID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no subscription yet: want ErrNotFound, got %v", err)
	}

	sub := Subscription{
		OriginalTransactionID: "2000-1",
		AccountID:             a.ID,
		ProductID:             "CoyotePro",
		Environment:           "Sandbox",
		FirstPurchasedAt:      now.Add(-60 * 24 * time.Hour),
		ExpiresAt:             now.Add(30 * 24 * time.Hour),
	}
	if err := s.SaveSubscription(ctx, sub); err != nil {
		t.Fatal(err)
	}

	// An older record arriving late must not shorten the subscription.
	stale := sub
	stale.ProductID = "CoyotePro_Yearly"
	stale.ExpiresAt = now.Add(-time.Hour)
	if err := s.SaveSubscription(ctx, stale); err != nil {
		t.Fatal(err)
	}
	got, err := s.ActiveSubscription(ctx, a.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if !got.ExpiresAt.Equal(sub.ExpiresAt) || got.ProductID != "CoyotePro" {
		t.Errorf("stale record changed it: expires %v, product %q", got.ExpiresAt, got.ProductID)
	}

	if _, err := s.ActiveSubscription(ctx, a.ID, sub.ExpiresAt); !errors.Is(err, ErrNotFound) {
		t.Errorf("at expiry: want ErrNotFound, got %v", err)
	}

	revoked := sub
	revokedAt := now
	revoked.RevokedAt = &revokedAt
	if err := s.SaveSubscription(ctx, revoked); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSubscription(ctx, sub); err != nil { // a later record without revocation
		t.Fatal(err)
	}
	if _, err := s.ActiveSubscription(ctx, a.ID, now); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoked: want ErrNotFound, got %v", err)
	}
}

func TestReservations(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	a := newAccount(t, s, "705-1")
	b := newAccount(t, s, "705-2")

	for _, sub := range []string{"alpha", "beta"} {
		if _, err := s.Reserve(ctx, a.ID, sub, 2); err != nil {
			t.Fatalf("reserve %s: %v", sub, err)
		}
	}
	if _, err := s.Reserve(ctx, a.ID, "gamma", 2); !errors.Is(err, ErrLimit) {
		t.Errorf("over limit: want ErrLimit, got %v", err)
	}
	if _, err := s.Reserve(ctx, b.ID, "alpha", 2); !errors.Is(err, ErrTaken) {
		t.Errorf("someone else's: want ErrTaken, got %v", err)
	}

	list, err := s.Reservations(ctx, a.ID)
	if err != nil || len(list) != 2 || list[0].Subdomain != "alpha" {
		t.Errorf("Reservations = %+v, %v", list, err)
	}
	if owner, err := s.ReservationOwner(ctx, "beta"); err != nil || owner != a.ID {
		t.Errorf("ReservationOwner(beta) = %d, %v", owner, err)
	}

	if err := s.Release(ctx, b.ID, "alpha"); !errors.Is(err, ErrNotFound) {
		t.Errorf("releasing someone else's: want ErrNotFound, got %v", err)
	}
	if err := s.Release(ctx, a.ID, "alpha"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReservationOwner(ctx, "alpha"); !errors.Is(err, ErrNotFound) {
		t.Errorf("released: want ErrNotFound, got %v", err)
	}
	if _, err := s.Reserve(ctx, b.ID, "alpha", 2); err != nil {
		t.Errorf("released subdomain not reservable: %v", err)
	}

	if _, err := s.Reserve(ctx, b.ID, "Not-Lowercase", 5); err == nil {
		t.Error("database accepted an invalid subdomain")
	}
}

func TestReserveConcurrentRespectsLimit(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	a := newAccount(t, s, "705-1")

	const tries, limit = 10, 3
	var wg sync.WaitGroup
	errs := make(chan error, tries)
	for i := range tries {
		wg.Go(func() {
			_, err := s.Reserve(ctx, a.ID, "sub"+string(rune('a'+i)), limit)
			errs <- err
		})
	}
	wg.Wait()
	close(errs)

	ok := 0
	for err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, ErrLimit):
			t.Errorf("unexpected error: %v", err)
		}
	}
	if ok != limit {
		t.Errorf("%d reservations succeeded, want exactly %d", ok, limit)
	}
}
