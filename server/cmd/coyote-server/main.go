// Command coyote-server runs the Coyote tunnel server and account API.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"coyote.sh/protocol"
	"coyote.sh/server/internal/account"
	"coyote.sh/server/internal/api"
	"coyote.sh/server/internal/apple"
	"coyote.sh/server/internal/edge"
	"coyote.sh/server/internal/store"
)

// bundleID is the Mac app's, as registered with Apple.
const bundleID = "eu.freakcloud.Coyote"

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	dsn := flag.String("db", os.Getenv("COYOTE_DB_DSN"), "Postgres connection string (env COYOTE_DB_DSN)")
	listen := flag.String("listen", envOr("COYOTE_LISTEN", ":8080"),
		"address for the API and the apps' tunnel connections (env COYOTE_LISTEN)")
	publicListen := flag.String("public-listen", envOr("COYOTE_PUBLIC_LISTEN", ":8081"),
		"address for visitors to tunnels (env COYOTE_PUBLIC_LISTEN)")
	baseDomain := flag.String("base-domain", envOr("COYOTE_BASE_DOMAIN", "localhost"),
		"tunnels are <name>.<base-domain> (env COYOTE_BASE_DOMAIN)")
	publicScheme := flag.String("public-scheme", envOr("COYOTE_PUBLIC_SCHEME", "http"),
		"scheme of tunnel URLs (env COYOTE_PUBLIC_SCHEME)")
	publicPort := flag.String("public-port", envOr("COYOTE_PUBLIC_PORT", "8081"),
		`port in tunnel URLs; "" for the scheme's default (env COYOTE_PUBLIC_PORT)`)
	appleEnvs := flag.String("apple-envs", envOr("COYOTE_APPLE_ENVS", "Production,Sandbox"),
		"App Store environments to accept, comma-separated (env COYOTE_APPLE_ENVS)")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	slog.SetDefault(log)

	if *dsn == "" {
		return errors.New("no database configured: set COYOTE_DB_DSN or pass -db")
	}
	envs, err := parseEnvs(*appleEnvs)
	if err != nil {
		return err
	}

	// Ctrl-C and `docker stop` cancel ctx, which starts a clean shutdown.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, *dsn)
	if err != nil {
		return fmt.Errorf("database config: %w", err)
	}
	defer pool.Close()

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = pool.Ping(pingCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("database unreachable: %w", err)
	}
	if err := store.Migrate(ctx, pool); err != nil {
		return err
	}
	st := store.New(pool)

	verifier, err := apple.NewVerifier(bundleID, envs...)
	if err != nil {
		return err
	}
	acct := account.New(st, verifier, account.DefaultConfig(), log)
	tunnels := edge.New(edge.Config{
		BaseDomain:   *baseDomain,
		PublicScheme: *publicScheme,
		PublicPort:   *publicPort,
	}, acct, log)

	// The API server also takes the apps' tunnel connections, so an app
	// needs only one address.
	apiMux := http.NewServeMux()
	apiMux.Handle(protocol.PathTunnel, tunnels.ControlHandler())
	apiMux.Handle("/", api.New(acct, log))

	servers := []*namedServer{
		{name: "api", addr: *listen, srv: newServer(apiMux, log)},
		{name: "public", addr: *publicListen, srv: newServer(tunnels.PublicHandler(), log)},
	}
	// Listen on both before serving either, so a taken port fails here.
	for _, s := range servers {
		if s.ln, err = net.Listen("tcp", s.addr); err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
	}

	go cleanSessions(ctx, st, log)

	errc := make(chan error, len(servers))
	for _, s := range servers {
		go func() { errc <- fmt.Errorf("%s: %w", s.name, s.srv.Serve(s.ln)) }()
		log.Info("listening", "server", s.name, "addr", s.ln.Addr().String())
	}
	log.Info("ready", "protocol", protocol.Version, "apple_envs", envs,
		"tunnel_url", tunnels.URL("<name>"))

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// Let in-flight requests finish, then drop the tunnels, which
	// Shutdown can't reach: their connections belong to the WebSocket.
	var wg sync.WaitGroup
	for _, s := range servers {
		wg.Go(func() {
			if err := s.srv.Shutdown(shutdownCtx); err != nil {
				log.Warn("shutdown", "server", s.name, "err", err)
			}
		})
	}
	wg.Wait()
	tunnels.Close()
	log.Info("stopped")
	return nil
}

type namedServer struct {
	name string
	addr string
	srv  *http.Server
	ln   net.Listener
}

func newServer(h http.Handler, log *slog.Logger) *http.Server {
	return &http.Server{
		Handler: h,
		// Bodies are size-limited by the API. No ReadTimeout/WriteTimeout:
		// tunnel connections and proxied requests can be long-lived.
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
}

// cleanSessions deletes expired sessions every hour until ctx ends.
func cleanSessions(ctx context.Context, st *store.Store, log *slog.Logger) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		n, err := st.DeleteExpiredSessions(ctx, time.Now())
		if err != nil {
			log.Warn("clean sessions", "err", err)
			continue
		}
		if n > 0 {
			log.Info("removed expired sessions", "count", n)
		}
	}
}

func parseEnvs(s string) ([]apple.Environment, error) {
	var envs []apple.Environment
	for part := range strings.SplitSeq(s, ",") {
		switch e := apple.Environment(strings.TrimSpace(part)); e {
		case apple.Production, apple.Sandbox, apple.Xcode:
			envs = append(envs, e)
		default:
			return nil, fmt.Errorf("unknown App Store environment %q (want Production, Sandbox or Xcode)", part)
		}
	}
	return envs, nil
}

// envOr returns the variable's value if it is set, even to "", so that
// COYOTE_PUBLIC_PORT= can clear the default port in production.
func envOr(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return fallback
}
