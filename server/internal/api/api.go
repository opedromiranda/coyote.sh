// Package api serves the account API over HTTP. It holds no rules: every
// decision is made by the account package.
package api

import (
	"log/slog"
	"net/http"

	"coyote.sh/protocol"
	"coyote.sh/server/internal/account"
)

type server struct {
	acct *account.Service
	log  *slog.Logger
}

func New(acct *account.Service, log *slog.Logger) http.Handler {
	s := &server{acct: acct, log: log}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+protocol.PathSession, s.session)
	mux.HandleFunc("GET "+protocol.PathReservations, s.authed(s.listReservations))
	mux.HandleFunc("POST "+protocol.PathReservations, s.authed(s.createReservation))
	mux.HandleFunc("DELETE "+protocol.PathReservations+"/{subdomain}", s.authed(s.deleteReservation))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}
