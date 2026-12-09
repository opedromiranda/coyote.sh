package engine

import (
	"time"

	"coyote.sh/protocol"
)

// Status is where a tunnel is in its life.
type Status string

const (
	StatusConnecting   Status = "connecting"
	StatusLive         Status = "live"
	StatusReconnecting Status = "reconnecting" // waiting RetryMS before trying again
	StatusFailed       Status = "failed"       // gave up; Error says why
	StatusStopped      Status = "stopped"      // stopped on request
)

// Event types.
const (
	EventStatus       = "status"
	EventRequestStart = "request_start"
	EventRequestEnd   = "request_end"
)

// Event is everything the app hears from the engine. It is JSON-encoded for
// the C bridge, so field names are the wire format.
type Event struct {
	Type   string `json:"type"`
	Tunnel string `json:"tunnel"`

	// Status events.
	Status  Status          `json:"status,omitempty"`
	URL     string          `json:"url,omitempty"`
	Error   *protocol.Error `json:"error,omitempty"`
	RetryMS int64           `json:"retry_ms,omitempty"`

	// Request events. HTTPStatus is absent when the local app didn't reply.
	Request    int64  `json:"request,omitempty"`
	Method     string `json:"method,omitempty"`
	Path       string `json:"path,omitempty"`
	HTTPStatus int    `json:"http_status,omitempty"`
	ElapsedMS  int64  `json:"elapsed_ms,omitempty"`

	At time.Time `json:"at"`
}
