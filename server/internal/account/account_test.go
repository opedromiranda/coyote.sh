package account

import (
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"coyote.sh/protocol"
	"coyote.sh/server/internal/apple"
	"coyote.sh/server/internal/store"
	"coyote.sh/server/internal/storetest"
)

// testNow is a fixed clock, so dates in tests are exact.
var testNow = time.Date(2027, 3, 15, 12, 0, 0, 0, time.UTC)

// fakeVerifier accepts only the records a test registered, keyed by the
// string the test sends in place of a real JWS.
type fakeVerifier struct {
	apps map[string]*apple.AppTransaction
	txs  map[string]*apple.Transaction
}

func (f *fakeVerifier) AppTransaction(jws string) (*apple.AppTransaction, error) {
	if a, ok := f.apps[jws]; ok {
		return a, nil
	}
	return nil, fmt.Errorf("%w: unknown test record %q", apple.ErrInvalid, jws)
}

func (f *fakeVerifier) Transaction(jws string) (*apple.Transaction, error) {
	if t, ok := f.txs[jws]; ok {
		return t, nil
	}
	return nil, fmt.Errorf("%w: unknown test record %q", apple.ErrInvalid, jws)
}

func newService(t *testing.T) (*Service, *fakeVerifier) {
	t.Helper()
	fv := &fakeVerifier{
		apps: map[string]*apple.AppTransaction{},
		txs:  map[string]*apple.Transaction{},
	}
	s := New(storetest.New(t), fv, DefaultConfig(), slog.New(slog.DiscardHandler))
	s.now = func() time.Time { return testNow }
	return s, fv
}

func newAccount(t *testing.T, s *Service, appTxID string) store.Account {
	t.Helper()
	a, err := s.store.UpsertAccount(t.Context(), "Sandbox", appTxID)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// subscribe records a Pro subscription directly in the store.
func subscribe(t *testing.T, s *Service, accountID int64, firstPurchased, expires time.Time) {
	t.Helper()
	err := s.store.SaveSubscription(t.Context(), store.Subscription{
		OriginalTransactionID: fmt.Sprintf("tx-%d", accountID),
		AccountID:             accountID,
		ProductID:             "CoyotePro",
		Environment:           "Sandbox",
		FirstPurchasedAt:      firstPurchased,
		ExpiresAt:             expires,
	})
	if err != nil {
		t.Fatal(err)
	}
}

// wantCode fails the test unless err is a *protocol.Error with that code.
func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var pe *protocol.Error
	if !errors.As(err, &pe) || pe.Code != code {
		t.Fatalf("want %s error, got %v", code, err)
	}
}
