package protocol

import "time"

// SessionRequest is POST /v1/session. The app sends Apple's signed proof of
// who the user is (and what they bought); the server verifies it and returns
// a session token.
type SessionRequest struct {
	Version int `json:"version"`

	// AppTransaction is the JWS from StoreKit's AppTransaction.shared.
	// Every install has one, free users included; it identifies the account.
	AppTransaction string `json:"app_transaction"`

	// Transactions are JWS from Transaction.currentEntitlements: the user's
	// active subscriptions, if any. Empty for free users.
	Transactions []string `json:"transactions,omitempty"`
}

// SessionResponse is the reply to POST /v1/session.
type SessionResponse struct {
	Token     string    `json:"token"`      // send as "Authorization: Bearer <token>"
	ExpiresAt time.Time `json:"expires_at"` // ask for a new one before this
	Account   Account   `json:"account"`
}

// Account is what the app shows and what limits apply.
type Account struct {
	Plan   Plan   `json:"plan"`
	Limits Limits `json:"limits"`

	// ProUntil is when Pro ends or renews; nil on Free.
	ProUntil *time.Time `json:"pro_until,omitempty"`
}

// Limits are enforced by the server; the app uses them only to explain.
type Limits struct {
	Tunnels      int `json:"tunnels"`      // open at the same time
	Reservations int `json:"reservations"` // reserved subdomains allowed now
}
