package store_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"coyote.sh/server/internal/store"
	"coyote.sh/server/internal/storetest"
)

func newAccount(t *testing.T, s *store.Store, appTxID string) store.Account {
	t.Helper()
	a, err := s.UpsertAccount(t.Context(), "Sandbox", appTxID)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestUpsertAccount(t *testing.T) {
	s := storetest.New(t)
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

	if err := s.Ban(ctx, first.ID, "phishing"); err != nil {
		t.Fatal(err)
	}
	banned := newAccount(t, s, "705-1")
	if banned.BannedAt == nil || banned.BanReason != "phishing" {
		t.Errorf("after Ban: BannedAt %v, reason %q", banned.BannedAt, banned.BanReason)
	}
	if err := s.Ban(ctx, 999999, "x"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown account: want ErrNotFound, got %v", err)
	}
}

func TestSessions(t *testing.T) {
	s := storetest.New(t)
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
	if _, err := s.SessionAccount(ctx, "not-a-token", now); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown token: want store.ErrNotFound, got %v", err)
	}
	if _, err := s.SessionAccount(ctx, token, now.Add(2*time.Hour)); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("expired token: want store.ErrNotFound, got %v", err)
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
	s := storetest.New(t)
	ctx := t.Context()
	a := newAccount(t, s, "705-1")
	now := time.Now().Truncate(time.Microsecond) // Postgres keeps microseconds

	if _, err := s.ActiveSubscription(ctx, a.ID, now); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("no subscription yet: want store.ErrNotFound, got %v", err)
	}

	sub := store.Subscription{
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

	if _, err := s.ActiveSubscription(ctx, a.ID, sub.ExpiresAt); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("at expiry: want store.ErrNotFound, got %v", err)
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
	if _, err := s.ActiveSubscription(ctx, a.ID, now); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("revoked: want store.ErrNotFound, got %v", err)
	}
}

func TestReservations(t *testing.T) {
	s := storetest.New(t)
	ctx := t.Context()
	a := newAccount(t, s, "705-1")
	b := newAccount(t, s, "705-2")

	for _, sub := range []string{"alpha", "beta"} {
		if _, err := s.Reserve(ctx, a.ID, sub, 2); err != nil {
			t.Fatalf("reserve %s: %v", sub, err)
		}
	}
	if _, err := s.Reserve(ctx, a.ID, "gamma", 2); !errors.Is(err, store.ErrLimit) {
		t.Errorf("over limit: want store.ErrLimit, got %v", err)
	}
	if _, err := s.Reserve(ctx, b.ID, "alpha", 2); !errors.Is(err, store.ErrTaken) {
		t.Errorf("someone else's: want store.ErrTaken, got %v", err)
	}

	list, err := s.Reservations(ctx, a.ID)
	if err != nil || len(list) != 2 || list[0].Subdomain != "alpha" {
		t.Errorf("Reservations = %+v, %v", list, err)
	}
	if owner, err := s.ReservationOwner(ctx, "beta"); err != nil || owner != a.ID {
		t.Errorf("ReservationOwner(beta) = %d, %v", owner, err)
	}

	if err := s.Release(ctx, b.ID, "alpha"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("releasing someone else's: want store.ErrNotFound, got %v", err)
	}
	if err := s.Release(ctx, a.ID, "alpha"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReservationOwner(ctx, "alpha"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("released: want store.ErrNotFound, got %v", err)
	}
	if _, err := s.Reserve(ctx, b.ID, "alpha", 2); err != nil {
		t.Errorf("released subdomain not reservable: %v", err)
	}

	if _, err := s.Reserve(ctx, b.ID, "Not-Lowercase", 5); err == nil {
		t.Error("database accepted an invalid subdomain")
	}
}

func TestReserveConcurrentRespectsLimit(t *testing.T) {
	s := storetest.New(t)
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
		case !errors.Is(err, store.ErrLimit):
			t.Errorf("unexpected error: %v", err)
		}
	}
	if ok != limit {
		t.Errorf("%d reservations succeeded, want exactly %d", ok, limit)
	}
}
