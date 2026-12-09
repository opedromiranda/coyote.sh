package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"coyote.sh/protocol"
	"coyote.sh/server/internal/account"
	"coyote.sh/server/internal/apple"
	"coyote.sh/server/internal/storetest"
)

// fakeVerifier accepts only the records a test registered, keyed by the
// string sent in place of a real JWS.
type fakeVerifier struct {
	apps map[string]*apple.AppTransaction
	txs  map[string]*apple.Transaction
}

func (f *fakeVerifier) AppTransaction(jws string) (*apple.AppTransaction, error) {
	if a, ok := f.apps[jws]; ok {
		return a, nil
	}
	return nil, fmt.Errorf("%w: unknown test record", apple.ErrInvalid)
}

func (f *fakeVerifier) Transaction(jws string) (*apple.Transaction, error) {
	if t, ok := f.txs[jws]; ok {
		return t, nil
	}
	return nil, fmt.Errorf("%w: unknown test record", apple.ErrInvalid)
}

func newAPI(t *testing.T) (http.Handler, *fakeVerifier) {
	t.Helper()
	fv := &fakeVerifier{
		apps: map[string]*apple.AppTransaction{},
		txs:  map[string]*apple.Transaction{},
	}
	log := slog.New(slog.DiscardHandler)
	acct := account.New(storetest.New(t), fv, account.DefaultConfig(), log)
	return New(acct, log), fv
}

// do sends one request. body is JSON-encoded unless it is nil or a string,
// which is sent as is.
func do(t *testing.T, h http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	return doCtx(t, t.Context(), h, method, path, token, body)
}

func doCtx(t *testing.T, ctx context.Context, h http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	switch b := body.(type) {
	case nil:
	case string:
		buf.WriteString(b)
	default:
		if err := json.NewEncoder(&buf).Encode(b); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequestWithContext(ctx, method, path, &buf)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// wantError checks the status and the error code in the body.
func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) protocol.Error {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body %s", rec.Code, status, rec.Body)
	}
	var e protocol.Error
	if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil {
		t.Fatalf("error body isn't JSON: %v; body %s", err, rec.Body)
	}
	if e.Code != code || e.Message == "" {
		t.Fatalf("error = %+v, want code %s with a message", e, code)
	}
	return e
}

func decodeBody[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode body: %v; body %s", err, rec.Body)
	}
	return v
}

func signIn(t *testing.T, h http.Handler, fv *fakeVerifier, id string, pro bool) string {
	t.Helper()
	fv.apps["app-"+id] = &apple.AppTransaction{AppTransactionID: id, Environment: apple.Sandbox}
	req := protocol.SessionRequest{Version: protocol.Version, AppTransaction: "app-" + id}
	if pro {
		fv.txs["tx-"+id] = &apple.Transaction{
			Environment:           apple.Sandbox,
			ProductID:             "CoyotePro",
			TransactionID:         "t-" + id,
			OriginalTransactionID: "o-" + id,
			OriginalPurchase:      apple.Millis{Time: time.Now().AddDate(0, 0, -1)},
			Expires:               apple.Millis{Time: time.Now().AddDate(0, 1, 0)},
		}
		req.Transactions = []string{"tx-" + id}
	}

	rec := do(t, h, http.MethodPost, protocol.PathSession, "", req)
	if rec.Code != http.StatusOK {
		t.Fatalf("sign in: status %d; body %s", rec.Code, rec.Body)
	}
	resp := decodeBody[protocol.SessionResponse](t, rec)
	if resp.Token == "" {
		t.Fatal("sign in: no token")
	}
	return resp.Token
}

func TestHealth(t *testing.T) {
	h, _ := newAPI(t)
	if rec := do(t, h, http.MethodGet, "/healthz", "", nil); rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204", rec.Code)
	}
}

func TestProReservationFlow(t *testing.T) {
	h, fv := newAPI(t)
	token := signIn(t, h, fv, "705-1", true)

	rec := do(t, h, http.MethodPost, protocol.PathReservations, token, protocol.CreateReservationRequest{Subdomain: "MyApp"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("reserve: status %d; body %s", rec.Code, rec.Body)
	}
	if got := decodeBody[protocol.Reservation](t, rec); got.Subdomain != "myapp" {
		t.Errorf("reserved %q, want myapp", got.Subdomain)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}

	rec = do(t, h, http.MethodGet, protocol.PathReservations, token, nil)
	list := decodeBody[protocol.ReservationsResponse](t, rec)
	if rec.Code != http.StatusOK || len(list.Reservations) != 1 || list.Allowance != 3 {
		t.Fatalf("list: status %d, %+v", rec.Code, list)
	}

	rec = do(t, h, http.MethodDelete, protocol.PathReservations+"/myapp", token, nil)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("delete: status %d; body %s", rec.Code, rec.Body)
	}

	rec = do(t, h, http.MethodGet, protocol.PathReservations, token, nil)
	if !strings.Contains(rec.Body.String(), `"reservations":[]`) {
		t.Errorf("empty list should be [], got %s", rec.Body)
	}

	rec = do(t, h, http.MethodDelete, protocol.PathReservations+"/myapp", token, nil)
	wantError(t, rec, http.StatusBadRequest, protocol.CodeInvalidRequest)
}

func TestReserveErrors(t *testing.T) {
	h, fv := newAPI(t)
	free := signIn(t, h, fv, "705-free", false)
	pro := signIn(t, h, fv, "705-pro", true)
	other := signIn(t, h, fv, "705-other", true)

	reserve := func(token, name string) *httptest.ResponseRecorder {
		return do(t, h, http.MethodPost, protocol.PathReservations, token, protocol.CreateReservationRequest{Subdomain: name})
	}

	wantError(t, reserve(free, "myapp"), http.StatusForbidden, protocol.CodePlanRequired)
	wantError(t, reserve(pro, "ab"), http.StatusBadRequest, protocol.CodeSubdomainInvalid)

	if rec := reserve(pro, "myapp"); rec.Code != http.StatusCreated {
		t.Fatalf("reserve: status %d", rec.Code)
	}
	wantError(t, reserve(other, "myapp"), http.StatusConflict, protocol.CodeSubdomainTaken)

	reserve(pro, "second")
	reserve(pro, "third")
	wantError(t, reserve(pro, "fourth"), http.StatusConflict, protocol.CodeLimitReached)
}

func TestUnauthorized(t *testing.T) {
	h, _ := newAPI(t)
	tests := []struct {
		name   string
		header string
	}{
		{"no header", ""},
		{"unknown token", "Bearer not-a-token"},
		{"empty bearer", "Bearer "},
		{"other scheme", "Basic dXNlcjpwYXNz"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, protocol.PathReservations, nil)
			if tt.header != "" {
				req.Header.Set("Authorization", tt.header)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			wantError(t, rec, http.StatusUnauthorized, protocol.CodeUnauthorized)
			if rec.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Errorf("WWW-Authenticate = %q", rec.Header().Get("WWW-Authenticate"))
			}
		})
	}
}

func TestSessionErrors(t *testing.T) {
	h, fv := newAPI(t)
	fv.apps["app-1"] = &apple.AppTransaction{AppTransactionID: "705-1", Environment: apple.Sandbox}

	rec := do(t, h, http.MethodPost, protocol.PathSession, "", "{nope")
	wantError(t, rec, http.StatusBadRequest, protocol.CodeInvalidRequest)

	huge := `{"app_transaction":"` + strings.Repeat("a", maxBody) + `"}`
	rec = do(t, h, http.MethodPost, protocol.PathSession, "", huge)
	if e := wantError(t, rec, http.StatusBadRequest, protocol.CodeInvalidRequest); !strings.Contains(e.Message, "too large") {
		t.Errorf("message = %q, want it to say too large", e.Message)
	}

	rec = do(t, h, http.MethodPost, protocol.PathSession, "", protocol.SessionRequest{Version: 1, AppTransaction: "app-1"})
	wantError(t, rec, http.StatusUpgradeRequired, protocol.CodeClientOutdated)

	rec = do(t, h, http.MethodPost, protocol.PathSession, "", protocol.SessionRequest{Version: protocol.Version, AppTransaction: "forged"})
	wantError(t, rec, http.StatusUnauthorized, protocol.CodeInvalidProof)
}

func TestInternalErrorIsHidden(t *testing.T) {
	h, fv := newAPI(t)
	fv.apps["app-1"] = &apple.AppTransaction{AppTransactionID: "705-1", Environment: apple.Sandbox}

	// A cancelled context makes the database call fail with an error that
	// isn't meant for the client.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	rec := doCtx(t, ctx, h, http.MethodPost, protocol.PathSession, "",
		protocol.SessionRequest{Version: protocol.Version, AppTransaction: "app-1"})

	wantError(t, rec, http.StatusServiceUnavailable, protocol.CodeUnavailable)
	if body := rec.Body.String(); strings.Contains(body, "context") || strings.Contains(body, "account") {
		t.Errorf("internal detail leaked: %s", body)
	}
}
