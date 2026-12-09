package account

import (
	"fmt"
	"testing"
	"time"

	"coyote.sh/protocol"
	"coyote.sh/server/internal/apple"
)

// addApp registers an AppTransaction with the fake verifier under key.
func addApp(fv *fakeVerifier, key, appTxID string, env apple.Environment) {
	fv.apps[key] = &apple.AppTransaction{AppTransactionID: appTxID, Environment: env}
}

// addTx registers a subscription transaction with the fake verifier under key.
func addTx(fv *fakeVerifier, key string, env apple.Environment, product string, expires, revoked time.Time) {
	fv.txs[key] = &apple.Transaction{
		Environment:           env,
		ProductID:             product,
		TransactionID:         key + "-t",
		OriginalTransactionID: key + "-o",
		OriginalPurchase:      apple.Millis{Time: testNow.AddDate(0, -1, 0)},
		Expires:               apple.Millis{Time: expires},
		Revoked:               apple.Millis{Time: revoked},
	}
}

func session(appKey string, txs ...string) protocol.SessionRequest {
	return protocol.SessionRequest{Version: protocol.Version, AppTransaction: appKey, Transactions: txs}
}

func TestStartSessionNewUser(t *testing.T) {
	s, fv := newService(t)
	ctx := t.Context()
	addApp(fv, "app-1", "705-1", apple.Sandbox)

	resp, err := s.StartSession(ctx, session("app-1"))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Account.Plan != protocol.PlanFree {
		t.Errorf("Plan = %q, want free", resp.Account.Plan)
	}
	if want := testNow.Add(DefaultConfig().SessionTTL); !resp.ExpiresAt.Equal(want) {
		t.Errorf("ExpiresAt = %v, want %v", resp.ExpiresAt, want)
	}

	acct, err := s.Authenticate(ctx, resp.Token)
	if err != nil {
		t.Fatal(err)
	}
	if acct.AppTransactionID != "705-1" {
		t.Errorf("token belongs to %q, want 705-1", acct.AppTransactionID)
	}

	// Signing in again reaches the same account with a new token.
	again, err := s.StartSession(ctx, session("app-1"))
	if err != nil {
		t.Fatal(err)
	}
	if again.Token == resp.Token {
		t.Error("second sign-in reused the token")
	}
	acct2, err := s.Authenticate(ctx, again.Token)
	if err != nil || acct2.ID != acct.ID {
		t.Errorf("second sign-in: account %d, err %v; want account %d", acct2.ID, err, acct.ID)
	}
}

func TestStartSessionTransactions(t *testing.T) {
	future := testNow.AddDate(0, 0, 20)
	tests := []struct {
		name    string
		appEnv  apple.Environment
		txEnv   apple.Environment
		product string
		revoked time.Time
		send    string // what the app sends; "" means the registered record
		want    protocol.Plan
	}{
		{name: "pro subscription", appEnv: apple.Sandbox, txEnv: apple.Sandbox, product: "CoyotePro", want: protocol.PlanPro},
		{name: "yearly subscription", appEnv: apple.Sandbox, txEnv: apple.Sandbox, product: "CoyotePro_Yearly", want: protocol.PlanPro},
		{name: "sandbox purchase, production account", appEnv: apple.Production, txEnv: apple.Sandbox, product: "CoyotePro", want: protocol.PlanFree},
		{name: "unknown product", appEnv: apple.Sandbox, txEnv: apple.Sandbox, product: "SomethingElse", want: protocol.PlanFree},
		{name: "revoked", appEnv: apple.Sandbox, txEnv: apple.Sandbox, product: "CoyotePro", revoked: testNow.AddDate(0, 0, -1), want: protocol.PlanFree},
		{name: "record that fails verification", appEnv: apple.Sandbox, txEnv: apple.Sandbox, product: "CoyotePro", send: "forged", want: protocol.PlanFree},
	}

	s, fv := newService(t)
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			appKey, txKey := fmt.Sprintf("app-%d", i), fmt.Sprintf("tx-%d", i)
			addApp(fv, appKey, fmt.Sprintf("705-%d", i), tt.appEnv)
			addTx(fv, txKey, tt.txEnv, tt.product, future, tt.revoked)
			send := txKey
			if tt.send != "" {
				send = tt.send
			}

			resp, err := s.StartSession(t.Context(), session(appKey, send))
			if err != nil {
				t.Fatalf("sign-in failed: %v", err)
			}
			if resp.Account.Plan != tt.want {
				t.Errorf("Plan = %q, want %q", resp.Account.Plan, tt.want)
			}
		})
	}
}

func TestStartSessionRejects(t *testing.T) {
	s, fv := newService(t)
	addApp(fv, "app-1", "705-1", apple.Sandbox)

	tooMany := make([]string, maxTransactions+1)
	for i := range tooMany {
		tooMany[i] = "tx"
	}

	tests := []struct {
		name string
		req  protocol.SessionRequest
		code string
	}{
		{name: "old app", req: protocol.SessionRequest{Version: 1, AppTransaction: "app-1"}, code: protocol.CodeClientOutdated},
		{name: "newer app", req: protocol.SessionRequest{Version: protocol.Version + 1, AppTransaction: "app-1"}, code: protocol.CodeClientOutdated},
		{name: "unverifiable app record", req: session("forged"), code: protocol.CodeInvalidProof},
		{name: "no app record", req: session(""), code: protocol.CodeInvalidProof},
		{name: "too many transactions", req: session("app-1", tooMany...), code: protocol.CodeInvalidRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := s.StartSession(t.Context(), tt.req)
			wantCode(t, err, tt.code)
		})
	}
}

func TestBanned(t *testing.T) {
	s, fv := newService(t)
	ctx := t.Context()
	addApp(fv, "app-1", "705-1", apple.Sandbox)

	resp, err := s.StartSession(ctx, session("app-1"))
	if err != nil {
		t.Fatal(err)
	}
	acct, err := s.Authenticate(ctx, resp.Token)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.Ban(ctx, acct.ID, "phishing"); err != nil {
		t.Fatal(err)
	}

	_, err = s.Authenticate(ctx, resp.Token)
	wantCode(t, err, protocol.CodeBanned)

	_, err = s.StartSession(ctx, session("app-1"))
	wantCode(t, err, protocol.CodeBanned)
}

func TestAuthenticate(t *testing.T) {
	s, fv := newService(t)
	ctx := t.Context()
	addApp(fv, "app-1", "705-1", apple.Sandbox)

	resp, err := s.StartSession(ctx, session("app-1"))
	if err != nil {
		t.Fatal(err)
	}

	_, err = s.Authenticate(ctx, "")
	wantCode(t, err, protocol.CodeUnauthorized)

	_, err = s.Authenticate(ctx, "not-a-token")
	wantCode(t, err, protocol.CodeUnauthorized)

	s.now = func() time.Time { return testNow.Add(DefaultConfig().SessionTTL + time.Hour) }
	_, err = s.Authenticate(ctx, resp.Token)
	wantCode(t, err, protocol.CodeUnauthorized)
}
