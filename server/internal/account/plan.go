package account

import (
	"context"
	"errors"
	"fmt"
	"time"

	"coyote.sh/protocol"
	"coyote.sh/server/internal/store"
)

// Describe works out the account's plan and limits from its subscriptions.
// Plans are never stored: an expired subscription simply stops counting.
func (s *Service) Describe(ctx context.Context, accountID int64) (protocol.Account, error) {
	now := s.now()
	sub, err := s.store.ActiveSubscription(ctx, accountID, now.Add(-s.cfg.Grace))
	if errors.Is(err, store.ErrNotFound) {
		return protocol.Account{
			Plan:   protocol.PlanFree,
			Limits: protocol.Limits{Tunnels: s.cfg.FreeTunnels},
		}, nil
	}
	if err != nil {
		return protocol.Account{}, fmt.Errorf("active subscription: %w", err)
	}

	until := sub.ExpiresAt
	return protocol.Account{
		Plan: protocol.PlanPro,
		Limits: protocol.Limits{
			Tunnels:      s.cfg.ProTunnels,
			Reservations: s.cfg.ProBaseReservations + fullYears(sub.FirstPurchasedAt, now),
		},
		ProUntil: &until,
	}, nil
}

// fullYears counts the whole years from since to now; 0 if since is later.
func fullYears(since, now time.Time) int {
	y := now.Year() - since.Year()
	if now.Before(since.AddDate(y, 0, 0)) {
		y--
	}
	return max(y, 0)
}
