// Package account holds Coyote's account rules: who the user is (from
// Apple's signed records), what plan they're on, and what they may do.
// It knows nothing about HTTP; the api package translates for it.
package account

import (
	"log/slog"
	"time"

	"coyote.sh/protocol"
	"coyote.sh/server/internal/apple"
	"coyote.sh/server/internal/store"
)

// Config holds the plan rules. main sets the real values; tests set their own.
type Config struct {
	ProProducts map[string]bool // product IDs that grant Pro
	SessionTTL  time.Duration   // how long a session token lasts
	Grace       time.Duration   // Pro stays on this long after expiry

	FreeTunnels         int // tunnels open at once on Free
	ProTunnels          int // tunnels open at once on Pro
	ProBaseReservations int // reserved subdomains on Pro, plus 1 per full year
}

// DefaultConfig is what the server runs with unless told otherwise.
func DefaultConfig() Config {
	return Config{
		ProProducts:         map[string]bool{"CoyotePro": true, "CoyotePro_Yearly": true},
		SessionTTL:          24 * time.Hour,
		Grace:               24 * time.Hour,
		FreeTunnels:         2,
		ProTunnels:          10,
		ProBaseReservations: 3,
	}
}

// Verifier checks Apple's signed records. *apple.Verifier satisfies it;
// tests use a fake.
type Verifier interface {
	AppTransaction(jws string) (*apple.AppTransaction, error)
	Transaction(jws string) (*apple.Transaction, error)
}

type Service struct {
	store  *store.Store
	verify Verifier
	cfg    Config
	log    *slog.Logger
	now    func() time.Time
}

func New(st *store.Store, v Verifier, cfg Config, log *slog.Logger) *Service {
	return &Service{store: st, verify: v, cfg: cfg, log: log, now: time.Now}
}

// fail makes an error the user may see. Any other error a method returns
// is internal: the api package logs it and answers "unavailable".
func fail(code, msg string) error {
	return &protocol.Error{Code: code, Message: msg}
}
