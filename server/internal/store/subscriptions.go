package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type Subscription struct {
	OriginalTransactionID string
	AccountID             int64
	ProductID             string
	Environment           string
	FirstPurchasedAt      time.Time
	ExpiresAt             time.Time
	RevokedAt             *time.Time
}

// SaveSubscription records the latest known state of a subscription chain.
// Records arrive out of order (the app and Apple's notifications race), so
// the expiry only ever moves forward and a revocation is never undone.
func (s *Store) SaveSubscription(ctx context.Context, sub Subscription) error {
	_, err := s.db.Exec(ctx, `
		insert into subscriptions as s
			(original_transaction_id, account_id, product_id, environment,
			 first_purchased_at, expires_at, revoked_at)
		values ($1, $2, $3, $4, $5, $6, $7)
		on conflict (original_transaction_id) do update set
			account_id         = excluded.account_id,
			product_id         = case when excluded.expires_at >= s.expires_at
			                          then excluded.product_id else s.product_id end,
			first_purchased_at = least(s.first_purchased_at, excluded.first_purchased_at),
			expires_at         = greatest(s.expires_at, excluded.expires_at),
			revoked_at         = coalesce(s.revoked_at, excluded.revoked_at),
			updated_at         = now()`,
		sub.OriginalTransactionID, sub.AccountID, sub.ProductID, sub.Environment,
		sub.FirstPurchasedAt, sub.ExpiresAt, sub.RevokedAt)
	return err
}

// ActiveSubscription returns the account's subscription in force at now
// (not revoked, not expired), or ErrNotFound. Pass an earlier time to allow
// a grace period.
func (s *Store) ActiveSubscription(ctx context.Context, accountID int64, now time.Time) (Subscription, error) {
	var sub Subscription
	err := s.db.QueryRow(ctx, `
		select original_transaction_id, account_id, product_id, environment,
		       first_purchased_at, expires_at, revoked_at
		from subscriptions
		where account_id = $1 and revoked_at is null and expires_at > $2
		order by expires_at desc
		limit 1`,
		accountID, now).Scan(
		&sub.OriginalTransactionID, &sub.AccountID, &sub.ProductID, &sub.Environment,
		&sub.FirstPurchasedAt, &sub.ExpiresAt, &sub.RevokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Subscription{}, ErrNotFound
	}
	return sub, err
}
