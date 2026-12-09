package account

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"coyote.sh/protocol"
	"coyote.sh/server/internal/store"
)

// Grant is what an account may open, decided by OpenTunnel. The edge
// enforces it: it picks the name and counts the account's live tunnels.
type Grant struct {
	AccountID  int64
	Subdomain  string // a reserved name the account holds; "" means pick a random one
	MaxTunnels int    // how many tunnels the account may have open at once
}

// OpenTunnel decides whether a tunnel registration may go ahead.
// A custom subdomain needs Pro and a reservation held by this account;
// without one the edge assigns a random name.
func (s *Service) OpenTunnel(ctx context.Context, req protocol.RegisterRequest) (Grant, error) {
	if req.Version != protocol.Version {
		return Grant{}, fail(protocol.CodeClientOutdated, "This version of Coyote is out of date. Update it from the App Store.")
	}
	acct, err := s.Authenticate(ctx, req.Session)
	if err != nil {
		return Grant{}, err
	}
	desc, err := s.Describe(ctx, acct.ID)
	if err != nil {
		return Grant{}, err
	}
	g := Grant{AccountID: acct.ID, MaxTunnels: desc.Limits.Tunnels}

	name := strings.ToLower(strings.TrimSpace(req.Subdomain))
	if name == "" {
		return g, nil
	}
	if desc.Plan != protocol.PlanPro {
		return Grant{}, fail(protocol.CodePlanRequired, "Custom subdomains are part of Coyote Pro.")
	}

	owner, err := s.store.ReservationOwner(ctx, name)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return Grant{}, fail(protocol.CodeSubdomainInvalid,
			fmt.Sprintf("Reserve %q in Settings before using it.", name))
	case err != nil:
		return Grant{}, fmt.Errorf("reservation owner: %w", err)
	case owner != acct.ID:
		return Grant{}, fail(protocol.CodeSubdomainTaken, "That subdomain is reserved by someone else.")
	}

	g.Subdomain = name
	return g, nil
}

// IsReserved reports whether anyone holds the subdomain. The edge checks it
// before handing out a random name, so random names never take a reserved one.
func (s *Service) IsReserved(ctx context.Context, name string) (bool, error) {
	_, err := s.store.ReservationOwner(ctx, name)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("reservation owner: %w", err)
	}
	return true, nil
}
