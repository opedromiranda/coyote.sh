package edge

import (
	"context"
	"log/slog"
	"net"
	"time"

	"github.com/hashicorp/yamux"

	"coyote.sh/protocol"
	"coyote.sh/server/internal/account"
)

// Config says how tunnel URLs look.
type Config struct {
	BaseDomain   string // "coyote.sh": tunnels are <name>.coyote.sh
	PublicScheme string // "https" in production, "http" locally
	PublicPort   string // "" in production; "8081" locally
}

// Authorizer makes the account decisions. *account.Service satisfies it;
// tests use a fake, so the edge can be tested without a database.
type Authorizer interface {
	OpenTunnel(ctx context.Context, req protocol.RegisterRequest) (account.Grant, error)
	IsReserved(ctx context.Context, name string) (bool, error)
}

var _ Authorizer = (*account.Service)(nil)

type Edge struct {
	cfg  Config
	auth Authorizer
	reg  *Registry
	log  *slog.Logger

	handshakeTimeout time.Duration // tests shorten it
}

func New(cfg Config, auth Authorizer, log *slog.Logger) *Edge {
	return &Edge{
		cfg:              cfg,
		auth:             auth,
		reg:              NewRegistry(),
		log:              log,
		handshakeTimeout: 10 * time.Second,
	}
}

// URL is the public address of a tunnel.
func (e *Edge) URL(subdomain string) string {
	host := subdomain + "." + e.cfg.BaseDomain
	if e.cfg.PublicPort != "" {
		host = net.JoinHostPort(host, e.cfg.PublicPort)
	}
	return e.cfg.PublicScheme + "://" + host
}

// Close disconnects every live tunnel. http.Server.Shutdown doesn't reach
// them: their connections were taken over by the WebSocket.
func (e *Edge) Close() {
	for _, t := range e.reg.All() {
		_ = t.Session.Close()
	}
}

func (e *Edge) yamuxConfig() *yamux.Config {
	cfg := yamux.DefaultConfig()
	cfg.EnableKeepAlive = true
	cfg.KeepAliveInterval = 15 * time.Second // dead apps are noticed within ~25s
	cfg.ConnectionWriteTimeout = 10 * time.Second
	cfg.AcceptBacklog = 4 // the app opens one stream: the control stream
	cfg.LogOutput = nil
	cfg.Logger = slog.NewLogLogger(e.log.Handler(), slog.LevelDebug)
	return cfg
}
