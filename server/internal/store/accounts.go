package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type Account struct {
	ID               int64
	AppTransactionID string
	Environment      string
	CreatedAt        time.Time
	BannedAt         *time.Time
	BanReason        string
}

// Columns of accounts aliased as "a", in scanAccount's order.
const accountCols = `a.id, a.app_transaction_id, a.environment, a.created_at, a.banned_at, coalesce(a.ban_reason, '')`

func scanAccount(row pgx.Row) (Account, error) {
	var a Account
	err := row.Scan(&a.ID, &a.AppTransactionID, &a.Environment, &a.CreatedAt, &a.BannedAt, &a.BanReason)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	return a, err
}

// UpsertAccount returns the account for an Apple identity, creating it the
// first time, and marks it as seen now.
func (s *Store) UpsertAccount(ctx context.Context, environment, appTransactionID string) (Account, error) {
	return scanAccount(s.db.QueryRow(ctx, `
		insert into accounts as a (environment, app_transaction_id)
		values ($1, $2)
		on conflict (environment, app_transaction_id) do update set last_seen_at = now()
		returning `+accountCols,
		environment, appTransactionID))
}

// Ban suspends the account. Its sessions stop working and it can't start
// new ones. It returns ErrNotFound if there is no such account.
func (s *Store) Ban(ctx context.Context, accountID int64, reason string) error {
	tag, err := s.db.Exec(ctx,
		`update accounts set banned_at = now(), ban_reason = $2 where id = $1`,
		accountID, reason)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
