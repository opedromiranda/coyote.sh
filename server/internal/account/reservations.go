package account

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"coyote.sh/protocol"
	"coyote.sh/server/internal/store"
)

// Reservations lists the account's reserved subdomains and how many it may
// hold. After Pro lapses the list stays visible but the allowance drops.
func (s *Service) Reservations(ctx context.Context, accountID int64) (protocol.ReservationsResponse, error) {
	desc, err := s.Describe(ctx, accountID)
	if err != nil {
		return protocol.ReservationsResponse{}, err
	}
	held, err := s.store.Reservations(ctx, accountID)
	if err != nil {
		return protocol.ReservationsResponse{}, fmt.Errorf("list reservations: %w", err)
	}

	out := make([]protocol.Reservation, 0, len(held)) // [] in JSON, never null
	for _, r := range held {
		out = append(out, protocol.Reservation{Subdomain: r.Subdomain, CreatedAt: r.CreatedAt})
	}
	return protocol.ReservationsResponse{Reservations: out, Allowance: desc.Limits.Reservations}, nil
}

// Reserve keeps a subdomain for a Pro account.
func (s *Service) Reserve(ctx context.Context, accountID int64, subdomain string) (protocol.Reservation, error) {
	name, err := ValidSubdomain(subdomain)
	if err != nil {
		return protocol.Reservation{}, err
	}
	desc, err := s.Describe(ctx, accountID)
	if err != nil {
		return protocol.Reservation{}, err
	}
	if desc.Plan != protocol.PlanPro {
		return protocol.Reservation{}, fail(protocol.CodePlanRequired, "Reserved subdomains are part of Coyote Pro.")
	}

	r, err := s.store.Reserve(ctx, accountID, name, desc.Limits.Reservations)
	switch {
	case errors.Is(err, store.ErrLimit):
		return protocol.Reservation{}, fail(protocol.CodeLimitReached,
			fmt.Sprintf("You can reserve up to %d subdomains. Release one to reserve another.", desc.Limits.Reservations))
	case errors.Is(err, store.ErrTaken):
		return protocol.Reservation{}, fail(protocol.CodeSubdomainTaken, "That subdomain is already taken.")
	case err != nil:
		return protocol.Reservation{}, fmt.Errorf("reserve: %w", err)
	}
	return protocol.Reservation{Subdomain: r.Subdomain, CreatedAt: r.CreatedAt}, nil
}

// Release gives up one of the account's reservations. It works on any plan,
// so someone whose Pro lapsed can still tidy up.
func (s *Service) Release(ctx context.Context, accountID int64, subdomain string) error {
	// Not ValidSubdomain: a name held before the rules changed must still be
	// releasable.
	name := strings.ToLower(strings.TrimSpace(subdomain))
	err := s.store.Release(ctx, accountID, name)
	if errors.Is(err, store.ErrNotFound) {
		return fail(protocol.CodeInvalidRequest, "That isn't one of your reserved subdomains.")
	}
	if err != nil {
		return fmt.Errorf("release: %w", err)
	}
	return nil
}
