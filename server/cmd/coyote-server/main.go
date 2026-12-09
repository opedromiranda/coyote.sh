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
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"coyote.sh/protocol"
	"coyote.sh/server/internal/account"
	"coyote.sh/server/internal/api"
	"coyote.sh/server/internal/apple"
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
	listen := flag.String("listen", envOr("COYOTE_LISTEN", ":8080"), "address for the HTTP API (env COYOTE_LISTEN)")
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

	// Listen before serving so a taken port fails here, not in a goroutine.
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler: api.New(acct, log),
		// Bodies are size-limited by the API. No ReadTimeout/WriteTimeout:
		// the tunnel endpoint will hold long-lived connections on this server.
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}

	go cleanSessions(ctx, st, log)

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	log.Info("listening", "addr", ln.Addr().String(), "protocol", protocol.Version, "apple_envs", envs)

	select {
	case err := <-errc:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	log.Info("stopped")
	return nil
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

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
