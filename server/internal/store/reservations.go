package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Reservation fields are in the table's column order, for RowToStructByPos.
type Reservation struct {
	Subdomain string
	AccountID int64
	CreatedAt time.Time
}

const reservationCols = `subdomain, account_id, created_at`

// Reservations lists the account's reserved subdomains, oldest first.
func (s *Store) Reservations(ctx context.Context, accountID int64) ([]Reservation, error) {
	rows, err := s.db.Query(ctx, `
		select `+reservationCols+` from reservations
		where account_id = $1
		order by created_at, subdomain`, accountID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Reservation])
}

// Reserve gives the subdomain to the account if it holds fewer than limit
// reservations. It returns ErrLimit or ErrTaken otherwise. The subdomain
// must already be validated and lowercase.
func (s *Store) Reserve(ctx context.Context, accountID int64, subdomain string, limit int) (Reservation, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Reservation{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit

	// Lock the account so two concurrent requests can't both pass the count.
	if _, err := tx.Exec(ctx, `select 1 from accounts where id = $1 for update`, accountID); err != nil {
		return Reservation{}, err
	}
	var held int
	if err := tx.QueryRow(ctx,
		`select count(*) from reservations where account_id = $1`, accountID).Scan(&held); err != nil {
		return Reservation{}, err
	}
	if held >= limit {
		return Reservation{}, ErrLimit
	}

	rows, err := tx.Query(ctx, `
		insert into reservations (subdomain, account_id) values ($1, $2)
		on conflict (subdomain) do nothing
		returning `+reservationCols, subdomain, accountID)
	if err != nil {
		return Reservation{}, err
	}
	r, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Reservation])
	if errors.Is(err, pgx.ErrNoRows) {
		return Reservation{}, ErrTaken
	}
	if err != nil {
		return Reservation{}, fmt.Errorf("reserve %q: %w", subdomain, err)
	}
	return r, tx.Commit(ctx)
}

// Release gives up the account's reservation, or returns ErrNotFound if the
// account doesn't hold it.
func (s *Store) Release(ctx context.Context, accountID int64, subdomain string) error {
	tag, err := s.db.Exec(ctx,
		`delete from reservations where account_id = $1 and subdomain = $2`, accountID, subdomain)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ReservationOwner returns the account holding the subdomain, or ErrNotFound.
func (s *Store) ReservationOwner(ctx context.Context, subdomain string) (int64, error) {
	var id int64
	err := s.db.QueryRow(ctx,
		`select account_id from reservations where subdomain = $1`, subdomain).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}
