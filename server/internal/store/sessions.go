package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"time"
)

// CreateSession issues a session token for the account. The token is
// returned once; only its hash is stored.
func (s *Store) CreateSession(ctx context.Context, accountID int64, expiresAt time.Time) (string, error) {
	token := rand.Text() // 128 random bits
	hash := sha256.Sum256([]byte(token))
	_, err := s.db.Exec(ctx,
		`insert into sessions (token_hash, account_id, expires_at) values ($1, $2, $3)`,
		hash[:], accountID, expiresAt)
	if err != nil {
		return "", err
	}
	return token, nil
}

// SessionAccount returns the account a token belongs to, or ErrNotFound if
// the token is unknown or expired at now. It does not check for bans.
func (s *Store) SessionAccount(ctx context.Context, token string, now time.Time) (Account, error) {
	hash := sha256.Sum256([]byte(token))
	return scanAccount(s.db.QueryRow(ctx, `
		select `+accountCols+`
		from sessions s
		join accounts a on a.id = s.account_id
		where s.token_hash = $1 and s.expires_at > $2`,
		hash[:], now))
}

// DeleteExpiredSessions removes sessions that expired before now and
// returns how many it removed.
func (s *Store) DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error) {
	tag, err := s.db.Exec(ctx, `delete from sessions where expires_at <= $1`, now)
	return tag.RowsAffected(), err
}
