package account

import (
	"context"
	"errors"
	"fmt"

	"coyote.sh/protocol"
	"coyote.sh/server/internal/store"
)

// maxTransactions caps how many records one request may carry. A real user
// has one or two; more is a mistake or an attempt to make us do work.
const maxTransactions = 20

var errBanned = fail(protocol.CodeBanned, "This account is suspended.")

// StartSession verifies who the user is (and what they bought) from Apple's
// signed records and issues a session token.
func (s *Service) StartSession(ctx context.Context, req protocol.SessionRequest) (protocol.SessionResponse, error) {
	var none protocol.SessionResponse

	if req.Version != protocol.Version {
		return none, fail(protocol.CodeClientOutdated, "This version of Coyote is out of date. Update it from the App Store.")
	}
	if len(req.Transactions) > maxTransactions {
		return none, fail(protocol.CodeInvalidRequest, "Too many transactions.")
	}

	app, err := s.verify.AppTransaction(req.AppTransaction)
	if err != nil {
		s.log.Warn("rejected app transaction", "err", err)
		return none, fail(protocol.CodeInvalidProof, "Coyote couldn't confirm this copy of the app with the App Store.")
	}

	acct, err := s.store.UpsertAccount(ctx, string(app.Environment), app.AppTransactionID)
	if err != nil {
		return none, fmt.Errorf("upsert account: %w", err)
	}
	if acct.BannedAt != nil {
		return none, errBanned
	}

	for _, jws := range req.Transactions {
		if err := s.recordTransaction(ctx, acct, jws); err != nil {
			return none, err
		}
	}

	expires := s.now().Add(s.cfg.SessionTTL)
	token, err := s.store.CreateSession(ctx, acct.ID, expires)
	if err != nil {
		return none, fmt.Errorf("create session: %w", err)
	}
	desc, err := s.Describe(ctx, acct.ID)
	if err != nil {
		return none, err
	}
	return protocol.SessionResponse{Token: token, ExpiresAt: expires, Account: desc}, nil
}

// recordTransaction saves a Pro subscription from one signed transaction.
// Records that fail verification, come from another environment or aren't
// Pro products are skipped: one bad record shouldn't block sign-in.
func (s *Service) recordTransaction(ctx context.Context, acct store.Account, jws string) error {
	t, err := s.verify.Transaction(jws)
	if err != nil {
		s.log.Warn("skipped transaction", "account", acct.ID, "err", err)
		return nil
	}
	if string(t.Environment) != acct.Environment {
		s.log.Warn("skipped transaction from another environment",
			"account", acct.ID, "account_env", acct.Environment, "tx_env", t.Environment)
		return nil
	}
	if !s.cfg.ProProducts[t.ProductID] {
		return nil
	}

	sub := store.Subscription{
		OriginalTransactionID: t.OriginalTransactionID,
		AccountID:             acct.ID,
		ProductID:             t.ProductID,
		Environment:           string(t.Environment),
		FirstPurchasedAt:      t.OriginalPurchase.Time,
		ExpiresAt:             t.Expires.Time,
	}
	if !t.Revoked.IsZero() {
		revoked := t.Revoked.Time
		sub.RevokedAt = &revoked
	}
	if err := s.store.SaveSubscription(ctx, sub); err != nil {
		return fmt.Errorf("save subscription: %w", err)
	}
	return nil
}

// Authenticate returns the account a session token belongs to.
func (s *Service) Authenticate(ctx context.Context, token string) (store.Account, error) {
	if token == "" {
		return store.Account{}, fail(protocol.CodeUnauthorized, "Sign in to continue.")
	}
	acct, err := s.store.SessionAccount(ctx, token, s.now())
	if errors.Is(err, store.ErrNotFound) {
		return store.Account{}, fail(protocol.CodeUnauthorized, "Your session expired. Sign in again.")
	}
	if err != nil {
		return store.Account{}, fmt.Errorf("session account: %w", err)
	}
	if acct.BannedAt != nil {
		return store.Account{}, errBanned
	}
	return acct, nil
}
