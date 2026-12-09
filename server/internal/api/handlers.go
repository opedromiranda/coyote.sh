package api

import (
	"net/http"
	"strings"

	"coyote.sh/protocol"
	"coyote.sh/server/internal/store"
)

func (s *server) session(w http.ResponseWriter, r *http.Request) {
	var req protocol.SessionRequest
	if !s.decode(w, r, &req) {
		return
	}
	resp, err := s.acct.StartSession(r.Context(), req)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

type authedHandler func(w http.ResponseWriter, r *http.Request, acct store.Account)

// authed runs next only for a valid "Authorization: Bearer <token>".
func (s *server) authed(next authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			token = ""
		}
		acct, err := s.acct.Authenticate(r.Context(), token)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		next(w, r, acct)
	}
}

func (s *server) listReservations(w http.ResponseWriter, r *http.Request, acct store.Account) {
	resp, err := s.acct.Reservations(r.Context(), acct.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *server) createReservation(w http.ResponseWriter, r *http.Request, acct store.Account) {
	var req protocol.CreateReservationRequest
	if !s.decode(w, r, &req) {
		return
	}
	res, err := s.acct.Reserve(r.Context(), acct.ID, req.Subdomain)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *server) deleteReservation(w http.ResponseWriter, r *http.Request, acct store.Account) {
	if err := s.acct.Release(r.Context(), acct.ID, r.PathValue("subdomain")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
