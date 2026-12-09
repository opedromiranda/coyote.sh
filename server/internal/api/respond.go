package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"coyote.sh/protocol"
)

// maxBody bounds a request. Several JWS strings fit easily; anything bigger
// is a mistake or abuse.
const maxBody = 256 << 10

// decode reads a JSON body into dst, answering 400 itself if it can't.
func (s *server) decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		msg := "The request body isn't valid JSON."
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			msg = "The request is too large."
		}
		writeJSON(w, http.StatusBadRequest, protocol.Error{Code: protocol.CodeInvalidRequest, Message: msg})
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // the client may have gone; nothing to do
}

// fail answers with err. A *protocol.Error goes to the client as is; any
// other error is logged and hidden behind "unavailable".
func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var pe *protocol.Error
	if errors.As(err, &pe) {
		if pe.Code == protocol.CodeUnauthorized {
			w.Header().Set("WWW-Authenticate", "Bearer")
		}
		writeJSON(w, statusFor(pe.Code), pe)
		return
	}
	s.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	writeJSON(w, http.StatusServiceUnavailable, protocol.Error{
		Code:    protocol.CodeUnavailable,
		Message: "Something went wrong on our side. Try again shortly.",
	})
}

func statusFor(code string) int {
	switch code {
	case protocol.CodeUnauthorized, protocol.CodeInvalidProof:
		return http.StatusUnauthorized
	case protocol.CodeBanned, protocol.CodePlanRequired:
		return http.StatusForbidden
	case protocol.CodeSubdomainTaken, protocol.CodeLimitReached:
		return http.StatusConflict
	case protocol.CodeClientOutdated:
		return http.StatusUpgradeRequired
	case protocol.CodeUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusBadRequest
	}
}
