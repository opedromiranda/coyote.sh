// Package engine is the tunnel client the Mac app embeds. It signs in with
// the app's App Store records, opens and keeps tunnels alive, forwards
// visitors' requests to local ports, and reports what happens as events.
//
// It stores nothing on disk: the app owns settings and storage, and hands
// the engine what it needs.
package engine

import (
	"errors"
	"net/http"
	"sync"
	"time"

	"coyote.sh/protocol"
)

// Config is fixed for the engine's lifetime.
type Config struct {
	Server string // API base URL: "https://api.coyote.sh", or "http://localhost:8080"
	Client string // sent to the server for its logs, e.g. "Coyote/1.0 (macOS 27.2)"

	HTTPClient *http.Client // optional; tests and the app's proxy settings
}

type Engine struct {
	cfg  Config
	http *http.Client

	events chan Event
	done   chan struct{} // closed when the last event has been delivered

	mu      sync.Mutex
	sess    session
	tunnels map[string]*tunnel
	closed  bool
	running sync.WaitGroup // tunnel goroutines

	renewMu sync.Mutex // one session renewal at a time

	// Reconnect delays; tests shorten them.
	minBackoff, maxBackoff time.Duration
	softLimit              time.Duration // how long to keep retrying "taken"/"limit" refusals
}

// New starts an engine. handle receives every event, one at a time and in
// order, on a goroutine of the engine's own: it must not block for long.
func New(cfg Config, handle func(Event)) *Engine {
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	e := &Engine{
		cfg:        cfg,
		http:       hc,
		events:     make(chan Event, 1024),
		done:       make(chan struct{}),
		tunnels:    map[string]*tunnel{},
		minBackoff: time.Second,
		maxBackoff: 30 * time.Second,
		softLimit:  2 * time.Minute,
	}
	go func() {
		defer close(e.done)
		for ev := range e.events {
			handle(ev)
		}
	}()
	return e
}

// Close stops every tunnel and waits until all their events are delivered.
// The engine can't be used afterwards.
func (e *Engine) Close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	e.mu.Unlock()

	e.StopAll()
	e.running.Wait()
	close(e.events)
	<-e.done
}

func (e *Engine) emit(ev Event) {
	ev.At = time.Now()
	e.events <- ev
}

// Problem turns any error from the engine into what the app shows: protocol
// errors as they are, anything else as "unavailable".
func Problem(err error) *protocol.Error {
	if err == nil {
		return nil
	}
	var p *protocol.Error
	if errors.As(err, &p) {
		return p
	}
	return &protocol.Error{Code: protocol.CodeUnavailable, Message: "Can't reach Coyote's server. Check your connection."}
}
