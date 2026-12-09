package engine

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"coyote.sh/protocol"
)

const (
	dialTimeout     = 15 * time.Second
	registerTimeout = 15 * time.Second
)

type tunnel struct {
	id        string
	local     string // normalised host:port
	subdomain string // reserved name, or "" for random

	cancel context.CancelFunc
	done   chan struct{}
	reqID  atomic.Int64
}

// StartTunnel opens a tunnel from the public internet to local and keeps it
// open, reconnecting as needed, until StopTunnel. id is the app's own name
// for it; starting an id that is already running restarts it with the new
// settings. subdomain is a reserved name, or "" for a random one.
func (e *Engine) StartTunnel(id, local, subdomain string) error {
	addr, err := NormalizeLocal(local)
	if err != nil {
		return &protocol.Error{Code: protocol.CodeInvalidRequest, Message: err.Error()}
	}
	e.StopTunnel(id)

	ctx, cancel := context.WithCancel(context.Background())
	t := &tunnel{
		id:        id,
		local:     addr,
		subdomain: strings.ToLower(strings.TrimSpace(subdomain)),
		cancel:    cancel,
		done:      make(chan struct{}),
	}

	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		cancel()
		return &protocol.Error{Code: protocol.CodeUnavailable, Message: "The engine has shut down."}
	}
	e.tunnels[id] = t
	e.running.Add(1)
	e.mu.Unlock()

	go e.run(ctx, t)
	return nil
}

// StopTunnel closes a tunnel and waits for it to finish. Unknown ids are ignored.
func (e *Engine) StopTunnel(id string) {
	e.mu.Lock()
	t := e.tunnels[id]
	delete(e.tunnels, id)
	e.mu.Unlock()
	if t != nil {
		t.cancel()
		<-t.done
	}
}

// StopAll closes every tunnel.
func (e *Engine) StopAll() {
	e.mu.Lock()
	all := make([]*tunnel, 0, len(e.tunnels))
	for id, t := range e.tunnels {
		all = append(all, t)
		delete(e.tunnels, id)
	}
	e.mu.Unlock()
	for _, t := range all {
		t.cancel()
	}
	for _, t := range all {
		<-t.done
	}
}

// What to do after a failed attempt.
type outcome int

const (
	retry outcome = iota // network trouble, server restart: back off and retry
	soft                 // taken or over the limit: may clear soon, retry for a while
	fatal                // retrying won't help
)

func classify(p *protocol.Error) outcome {
	switch p.Code {
	case protocol.CodeSubdomainTaken, protocol.CodeLimitReached:
		return soft
	case protocol.CodeBanned, protocol.CodeClientOutdated, protocol.CodePlanRequired,
		protocol.CodeSubdomainInvalid, protocol.CodeInvalidRequest, protocol.CodeInvalidProof:
		return fatal
	default:
		return retry
	}
}

func (e *Engine) run(ctx context.Context, t *tunnel) {
	defer e.running.Done()
	defer close(t.done)

	status := func(s Status, url string, p *protocol.Error, retryIn time.Duration) {
		e.emit(Event{Type: EventStatus, Tunnel: t.id, Status: s, URL: url, Error: p, RetryMS: retryIn.Milliseconds()})
	}

	delay := e.minBackoff
	var softSince time.Time
	for {
		status(StatusConnecting, "", nil, 0)
		err := e.connect(ctx, t, func(url string) {
			delay, softSince = e.minBackoff, time.Time{}
			status(StatusLive, url, nil, 0)
		})
		if ctx.Err() != nil {
			status(StatusStopped, "", nil, 0)
			return
		}

		p := Problem(err)
		switch classify(p) {
		case fatal:
			status(StatusFailed, "", p, 0)
			return
		case soft:
			if softSince.IsZero() {
				softSince = time.Now()
			} else if time.Since(softSince) > e.softLimit {
				status(StatusFailed, "", p, 0)
				return
			}
		}
		if p.Code == protocol.CodeUnauthorized {
			if errNotSignedIn == err {
				status(StatusFailed, "", p, 0)
				return
			}
			// Session refused: renew it, and fail only if that's impossible.
			if _, rerr := e.renew(ctx, e.currentToken()); rerr != nil && classify(Problem(rerr)) == fatal {
				status(StatusFailed, "", Problem(rerr), 0)
				return
			}
		}

		wait := jitter(delay)
		status(StatusReconnecting, "", p, wait)
		select {
		case <-ctx.Done():
			status(StatusStopped, "", nil, 0)
			return
		case <-time.After(wait):
		}
		delay = min(delay*2, e.maxBackoff)
	}
}

func (e *Engine) currentToken() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.sess.token
}

// jitter spreads reconnects by ±20% so apps don't all return at once after
// a server restart.
func jitter(d time.Duration) time.Duration {
	return time.Duration(float64(d) * (0.8 + 0.4*rand.Float64()))
}

var (
	errUnreachable = &protocol.Error{Code: protocol.CodeUnavailable, Message: "Can't reach Coyote's server. Check your connection."}
	errDropped     = &protocol.Error{Code: protocol.CodeUnavailable, Message: "The connection to Coyote's server dropped."}
)

// connect makes one attempt: dial, register, then serve visitors until the
// connection ends. live is called once the tunnel has its URL.
func (e *Engine) connect(ctx context.Context, t *tunnel, live func(url string)) error {
	tok, err := e.token(ctx)
	if err != nil {
		return err
	}

	dialCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	header := http.Header{}
	if e.cfg.Client != "" {
		header.Set("User-Agent", e.cfg.Client)
	}
	ws, _, err := websocket.Dial(dialCtx, wsURL(e.cfg.Server)+protocol.PathTunnel,
		&websocket.DialOptions{HTTPClient: e.http, HTTPHeader: header})
	cancel()
	if err != nil {
		return errUnreachable
	}
	ws.SetReadLimit(-1) // yamux frames the stream itself
	conn := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)

	sess, err := yamux.Client(conn, yamuxConfig())
	if err != nil {
		conn.Close()
		return errUnreachable
	}
	defer sess.Close()
	stop := context.AfterFunc(ctx, func() { sess.Close() }) // StopTunnel ends it
	defer stop()

	ctrl, err := sess.Open()
	if err != nil {
		return errDropped
	}
	_ = ctrl.SetDeadline(time.Now().Add(registerTimeout))
	if err := json.NewEncoder(ctrl).Encode(protocol.RegisterRequest{
		Version:   protocol.Version,
		Session:   tok,
		Subdomain: t.subdomain,
		Client:    e.cfg.Client,
	}); err != nil {
		return errDropped
	}
	var resp protocol.RegisterResponse
	if err := json.NewDecoder(ctrl).Decode(&resp); err != nil {
		return errDropped
	}
	_ = ctrl.SetDeadline(time.Time{})
	if resp.Error != nil {
		return resp.Error
	}

	live(resp.URL)
	for {
		stream, err := sess.Accept()
		if err != nil {
			return errDropped
		}
		go e.forward(t, stream)
	}
}

func wsURL(server string) string {
	server = strings.TrimRight(server, "/")
	if rest, ok := strings.CutPrefix(server, "https://"); ok {
		return "wss://" + rest
	}
	if rest, ok := strings.CutPrefix(server, "http://"); ok {
		return "ws://" + rest
	}
	return "wss://" + server
}

func yamuxConfig() *yamux.Config {
	cfg := yamux.DefaultConfig()
	cfg.EnableKeepAlive = true
	cfg.KeepAliveInterval = 15 * time.Second
	cfg.ConnectionWriteTimeout = 10 * time.Second
	cfg.LogOutput = discard{}
	return cfg
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
