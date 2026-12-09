package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"coyote.sh/protocol"
)

// session is what the engine remembers about signing in. It keeps the
// App Store records so it can renew the session on its own.
type session struct {
	token          string
	expires        time.Time
	appTransaction string
	transactions   []string
	account        protocol.Account
}

var errNotSignedIn = &protocol.Error{Code: protocol.CodeUnauthorized, Message: "Not signed in yet."}

// StartSession signs in with the app's App Store records: the JWS from
// AppTransaction.shared and those from Transaction.currentEntitlements.
// Call it at launch and whenever StoreKit reports a change.
func (e *Engine) StartSession(ctx context.Context, appTransaction string, transactions []string) (protocol.Account, error) {
	resp, err := e.postSession(ctx, appTransaction, transactions)
	if err != nil {
		return protocol.Account{}, err
	}
	return resp.Account, nil
}

// Account is the plan and limits from the last sign-in or renewal.
func (e *Engine) Account() protocol.Account {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.sess.account
}

func (e *Engine) postSession(ctx context.Context, appTransaction string, transactions []string) (protocol.SessionResponse, error) {
	var resp protocol.SessionResponse
	err := e.do(ctx, http.MethodPost, protocol.PathSession, "", protocol.SessionRequest{
		Version:        protocol.Version,
		AppTransaction: appTransaction,
		Transactions:   transactions,
	}, &resp)
	if err != nil {
		return resp, err
	}
	e.mu.Lock()
	e.sess = session{
		token:          resp.Token,
		expires:        resp.ExpiresAt,
		appTransaction: appTransaction,
		transactions:   transactions,
		account:        resp.Account,
	}
	e.mu.Unlock()
	return resp, nil
}

// token returns a session token good for at least another minute,
// renewing it from the stored records when it's about to expire.
func (e *Engine) token(ctx context.Context) (string, error) {
	e.mu.Lock()
	s := e.sess
	e.mu.Unlock()
	if s.appTransaction == "" {
		return "", errNotSignedIn
	}
	if time.Until(s.expires) > time.Minute {
		return s.token, nil
	}
	return e.renew(ctx, s.token)
}

// renew gets a new session because stale was refused or is expiring. If
// another caller already replaced stale, their token is used instead.
func (e *Engine) renew(ctx context.Context, stale string) (string, error) {
	e.renewMu.Lock()
	defer e.renewMu.Unlock()

	e.mu.Lock()
	s := e.sess
	e.mu.Unlock()
	if s.appTransaction == "" {
		return "", errNotSignedIn
	}
	if s.token != stale && time.Until(s.expires) > time.Minute {
		return s.token, nil
	}
	resp, err := e.postSession(ctx, s.appTransaction, s.transactions)
	if err != nil {
		return "", err
	}
	return resp.Token, nil
}

// authed calls the API with the session, renewing it once if refused.
func (e *Engine) authed(ctx context.Context, method, path string, body, out any) error {
	tok, err := e.token(ctx)
	if err != nil {
		return err
	}
	err = e.do(ctx, method, path, tok, body, out)
	if isCode(err, protocol.CodeUnauthorized) {
		if tok, err = e.renew(ctx, tok); err != nil {
			return err
		}
		err = e.do(ctx, method, path, tok, body, out)
	}
	return err
}

// Reservations lists the account's reserved subdomains.
func (e *Engine) Reservations(ctx context.Context) (protocol.ReservationsResponse, error) {
	var resp protocol.ReservationsResponse
	err := e.authed(ctx, http.MethodGet, protocol.PathReservations, nil, &resp)
	return resp, err
}

// Reserve keeps a subdomain for this account (Pro only).
func (e *Engine) Reserve(ctx context.Context, subdomain string) (protocol.Reservation, error) {
	var r protocol.Reservation
	err := e.authed(ctx, http.MethodPost, protocol.PathReservations,
		protocol.CreateReservationRequest{Subdomain: subdomain}, &r)
	return r, err
}

// Release gives up a reserved subdomain.
func (e *Engine) Release(ctx context.Context, subdomain string) error {
	return e.authed(ctx, http.MethodDelete, protocol.PathReservations+"/"+url.PathEscape(subdomain), nil, nil)
}

// do sends one JSON request. Error replies come back as *protocol.Error;
// failing to reach the server comes back as a plain error.
func (e *Engine) do(ctx context.Context, method, path, token string, body, out any) error {
	var rd *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(e.cfg.Server, "/")+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if e.cfg.Client != "" {
		req.Header.Set("User-Agent", e.cfg.Client)
	}

	res, err := e.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer res.Body.Close()

	if res.StatusCode >= 400 {
		var perr protocol.Error
		if json.NewDecoder(res.Body).Decode(&perr) != nil || perr.Code == "" {
			return &protocol.Error{
				Code:    protocol.CodeUnavailable,
				Message: fmt.Sprintf("Coyote's server answered with an error (HTTP %d).", res.StatusCode),
			}
		}
		return &perr
	}
	if out != nil {
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			return fmt.Errorf("%s %s: decode reply: %w", method, path, err)
		}
	}
	return nil
}

func isCode(err error, code string) bool {
	var p *protocol.Error
	return errors.As(err, &p) && p.Code == code
}
