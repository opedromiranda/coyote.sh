package account

import (
	"testing"
	"time"

	"coyote.sh/protocol"
	"coyote.sh/server/internal/store"
)

// newProAccount makes an account with a subscription running for 20 more days.
func newProAccount(t *testing.T, s *Service, appTxID string) store.Account {
	t.Helper()
	a := newAccount(t, s, appTxID)
	subscribe(t, s, a.ID, testNow.AddDate(0, 0, -10), testNow.AddDate(0, 0, 20))
	return a
}

func subdomains(rs []protocol.Reservation) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.Subdomain
	}
	return out
}

func TestReserveFree(t *testing.T) {
	s, _ := newService(t)
	ctx := t.Context()
	free := newAccount(t, s, "705-free")

	_, err := s.Reserve(ctx, free.ID, "myapp")
	wantCode(t, err, protocol.CodePlanRequired)

	// An invalid name is reported as such, whatever the plan.
	_, err = s.Reserve(ctx, free.ID, "ab")
	wantCode(t, err, protocol.CodeSubdomainInvalid)

	list, err := s.Reservations(ctx, free.ID)
	if err != nil {
		t.Fatal(err)
	}
	if list.Reservations == nil || len(list.Reservations) != 0 || list.Allowance != 0 {
		t.Errorf("Free list = %+v; want empty, non-nil, allowance 0", list)
	}
}

func TestReservePro(t *testing.T) {
	s, _ := newService(t)
	ctx := t.Context()
	pro := newProAccount(t, s, "705-pro")
	other := newProAccount(t, s, "705-other")

	r, err := s.Reserve(ctx, pro.ID, " MyApp ")
	if err != nil {
		t.Fatal(err)
	}
	if r.Subdomain != "myapp" || r.CreatedAt.IsZero() {
		t.Errorf("Reserve = %+v; want myapp with a creation time", r)
	}
	for _, name := range []string{"second", "third"} {
		if _, err := s.Reserve(ctx, pro.ID, name); err != nil {
			t.Fatalf("reserve %s: %v", name, err)
		}
	}

	_, err = s.Reserve(ctx, pro.ID, "fourth")
	wantCode(t, err, protocol.CodeLimitReached)

	_, err = s.Reserve(ctx, other.ID, "myapp")
	wantCode(t, err, protocol.CodeSubdomainTaken)

	_, err = s.Reserve(ctx, other.ID, "www")
	wantCode(t, err, protocol.CodeSubdomainInvalid)

	list, err := s.Reservations(ctx, pro.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := subdomains(list.Reservations); len(got) != 3 || got[0] != "myapp" {
		t.Errorf("Reservations = %v; want myapp, second, third", got)
	}
	if list.Allowance != DefaultConfig().ProBaseReservations {
		t.Errorf("Allowance = %d, want %d", list.Allowance, DefaultConfig().ProBaseReservations)
	}
}

func TestRelease(t *testing.T) {
	s, _ := newService(t)
	ctx := t.Context()
	pro := newProAccount(t, s, "705-pro")
	other := newProAccount(t, s, "705-other")

	if _, err := s.Reserve(ctx, pro.ID, "myapp"); err != nil {
		t.Fatal(err)
	}

	err := s.Release(ctx, other.ID, "myapp")
	wantCode(t, err, protocol.CodeInvalidRequest)

	if err := s.Release(ctx, pro.ID, " MyApp "); err != nil {
		t.Fatalf("release own reservation: %v", err)
	}
	err = s.Release(ctx, pro.ID, "myapp")
	wantCode(t, err, protocol.CodeInvalidRequest)

	if _, err := s.Reserve(ctx, other.ID, "myapp"); err != nil {
		t.Errorf("released name not reservable by someone else: %v", err)
	}
}

func TestReservationsAfterProLapses(t *testing.T) {
	s, _ := newService(t)
	ctx := t.Context()
	pro := newProAccount(t, s, "705-pro")

	for _, name := range []string{"alpha", "beta"} {
		if _, err := s.Reserve(ctx, pro.ID, name); err != nil {
			t.Fatal(err)
		}
	}

	// Two months later the subscription has run out, grace included.
	s.now = func() time.Time { return testNow.AddDate(0, 2, 0) }

	list, err := s.Reservations(ctx, pro.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Reservations) != 2 || list.Allowance != 0 {
		t.Errorf("after lapse: %d reservations, allowance %d; want 2 and 0", len(list.Reservations), list.Allowance)
	}

	_, err = s.Reserve(ctx, pro.ID, "gamma")
	wantCode(t, err, protocol.CodePlanRequired)

	if err := s.Release(ctx, pro.ID, "alpha"); err != nil {
		t.Errorf("release after lapse: %v", err)
	}
}
