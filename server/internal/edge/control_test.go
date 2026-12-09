package edge

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"coyote.sh/protocol"
	"coyote.sh/server/internal/account"
)

// fakeAuth stands in for the account rules: sessions map to grants.
type fakeAuth struct {
	grants       map[string]account.Grant
	err          error // when set, OpenTunnel fails with it
	reserveFirst int   // IsReserved answers yes this many times, then no

	mu            sync.Mutex
	reservedCalls int
}

func (f *fakeAuth) OpenTunnel(_ context.Context, req protocol.RegisterRequest) (account.Grant, error) {
	if f.err != nil {
		return account.Grant{}, f.err
	}
	g, ok := f.grants[req.Session]
	if !ok {
		return account.Grant{}, &protocol.Error{Code: protocol.CodeUnauthorized, Message: "Sign in to continue."}
	}
	return g, nil
}

func (f *fakeAuth) IsReserved(context.Context, string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reservedCalls++
	return f.reservedCalls <= f.reserveFirst, nil
}

// newEdge starts an edge with its control endpoint on a test server and
// returns the WebSocket URL to dial. setup runs before the server starts.
func newEdge(t *testing.T, fa *fakeAuth, setup ...func(*Edge)) (*Edge, string) {
	t.Helper()
	e := New(Config{BaseDomain: "localhost", PublicScheme: "http", PublicPort: "8081"}, fa, slog.New(slog.DiscardHandler))
	for _, f := range setup {
		f(e)
	}
	srv := httptest.NewServer(e.ControlHandler())
	t.Cleanup(func() {
		e.Close()
		srv.Close()
	})
	return e, "ws" + strings.TrimPrefix(srv.URL, "http")
}

// dial connects like the app does: WebSocket, then yamux as the client.
func dial(t *testing.T, url string) *yamux.Session {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	ws.SetReadLimit(-1)
	conn := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
	cfg := yamux.DefaultConfig()
	cfg.LogOutput = nil
	cfg.Logger = slog.NewLogLogger(slog.DiscardHandler, slog.LevelDebug)
	sess, err := yamux.Client(conn, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	return sess
}

// connect dials and registers, returning the session and the server's answer.
func connect(t *testing.T, url string, req protocol.RegisterRequest) (*yamux.Session, protocol.RegisterResponse) {
	t.Helper()
	sess := dial(t, url)
	ctrl, err := sess.Open()
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(ctrl).Encode(req); err != nil {
		t.Fatal(err)
	}
	_ = ctrl.SetReadDeadline(time.Now().Add(5 * time.Second))
	var resp protocol.RegisterResponse
	if err := json.NewDecoder(ctrl).Decode(&resp); err != nil {
		t.Fatalf("read register response: %v", err)
	}
	return sess, resp
}

func reg(session string) protocol.RegisterRequest {
	return protocol.RegisterRequest{Version: protocol.Version, Session: session, Client: "test"}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitClosed(t *testing.T, sess *yamux.Session) {
	t.Helper()
	select {
	case <-sess.CloseChan():
	case <-time.After(3 * time.Second):
		t.Fatal("server didn't close the session")
	}
}

func wantRefused(t *testing.T, resp protocol.RegisterResponse, code string) *protocol.Error {
	t.Helper()
	if resp.Error == nil || resp.Error.Code != code || resp.URL != "" {
		t.Fatalf("response = %+v (error %+v), want %s and no URL", resp, resp.Error, code)
	}
	if resp.Error.Message == "" {
		t.Errorf("%s error has no message for the user", code)
	}
	return resp.Error
}

var randomNameRE = regexp.MustCompile(`^[a-z]+-[a-z]+-[0-9a-f]{4}$`)

func TestRegisterRandomName(t *testing.T) {
	fa := &fakeAuth{grants: map[string]account.Grant{"tok": {AccountID: 1, MaxTunnels: 2}}}
	e, url := newEdge(t, fa)

	_, resp := connect(t, url, reg("tok"))
	if resp.Error != nil {
		t.Fatalf("refused: %+v", resp.Error)
	}
	if !randomNameRE.MatchString(resp.Subdomain) {
		t.Errorf("Subdomain = %q, want a random name", resp.Subdomain)
	}
	if want := "http://" + resp.Subdomain + ".localhost:8081"; resp.URL != want {
		t.Errorf("URL = %q, want %q", resp.URL, want)
	}
	if got := e.reg.Get(resp.Subdomain); got == nil || got.AccountID != 1 {
		t.Errorf("registry has %+v for %s", got, resp.Subdomain)
	}
}

func TestRegisterReservedName(t *testing.T) {
	fa := &fakeAuth{grants: map[string]account.Grant{"tok": {AccountID: 1, Subdomain: "myapp", MaxTunnels: 10}}}
	_, url := newEdge(t, fa)

	_, resp := connect(t, url, reg("tok"))
	if resp.Error != nil || resp.Subdomain != "myapp" || resp.URL != "http://myapp.localhost:8081" {
		t.Errorf("response = %+v (error %+v), want myapp", resp, resp.Error)
	}
}

func TestRegisterRefused(t *testing.T) {
	fa := &fakeAuth{grants: map[string]account.Grant{}}
	_, url := newEdge(t, fa)

	sess, resp := connect(t, url, reg("not-a-session"))
	wantRefused(t, resp, protocol.CodeUnauthorized)
	waitClosed(t, sess)
}

func TestRegisterInternalErrorIsHidden(t *testing.T) {
	fa := &fakeAuth{err: errors.New("database is down")}
	_, url := newEdge(t, fa)

	_, resp := connect(t, url, reg("tok"))
	e := wantRefused(t, resp, protocol.CodeUnavailable)
	if strings.Contains(e.Message, "database") {
		t.Errorf("internal detail leaked: %q", e.Message)
	}
}

func TestTunnelLimit(t *testing.T) {
	fa := &fakeAuth{grants: map[string]account.Grant{"tok": {AccountID: 1, MaxTunnels: 1}}}
	e, url := newEdge(t, fa)

	first, resp := connect(t, url, reg("tok"))
	if resp.Error != nil {
		t.Fatalf("first tunnel refused: %+v", resp.Error)
	}
	_, resp = connect(t, url, reg("tok"))
	wantRefused(t, resp, protocol.CodeLimitReached)

	first.Close()
	waitFor(t, "the first tunnel to unregister", func() bool { return e.reg.Count(1) == 0 })
	if _, resp = connect(t, url, reg("tok")); resp.Error != nil {
		t.Errorf("after closing one: refused %+v", resp.Error)
	}
}

func TestReservedNameAlreadyOpen(t *testing.T) {
	fa := &fakeAuth{grants: map[string]account.Grant{"tok": {AccountID: 1, Subdomain: "myapp", MaxTunnels: 10}}}
	_, url := newEdge(t, fa)

	if _, resp := connect(t, url, reg("tok")); resp.Error != nil {
		t.Fatalf("first refused: %+v", resp.Error)
	}
	_, resp := connect(t, url, reg("tok"))
	wantRefused(t, resp, protocol.CodeSubdomainTaken)
}

func TestRandomNamesSkipReserved(t *testing.T) {
	fa := &fakeAuth{
		grants:       map[string]account.Grant{"tok": {AccountID: 1, MaxTunnels: 2}},
		reserveFirst: 3,
	}
	_, url := newEdge(t, fa)

	if _, resp := connect(t, url, reg("tok")); resp.Error != nil {
		t.Fatalf("refused: %+v", resp.Error)
	}
	fa.mu.Lock()
	defer fa.mu.Unlock()
	if fa.reservedCalls != 4 {
		t.Errorf("IsReserved called %d times, want 4 (3 reserved names skipped)", fa.reservedCalls)
	}
}

func TestDisconnectUnregisters(t *testing.T) {
	fa := &fakeAuth{grants: map[string]account.Grant{"tok": {AccountID: 1, MaxTunnels: 2}}}
	e, url := newEdge(t, fa)

	sess, resp := connect(t, url, reg("tok"))
	if resp.Error != nil {
		t.Fatalf("refused: %+v", resp.Error)
	}
	sess.Close()
	waitFor(t, "the tunnel to unregister", func() bool {
		return e.reg.Get(resp.Subdomain) == nil && e.reg.Count(1) == 0
	})
}

func TestHandshakeTimeout(t *testing.T) {
	fa := &fakeAuth{grants: map[string]account.Grant{}}
	_, url := newEdge(t, fa, func(e *Edge) { e.handshakeTimeout = 200 * time.Millisecond })

	t.Run("no control stream", func(t *testing.T) {
		waitClosed(t, dial(t, url))
	})
	t.Run("stream but no request", func(t *testing.T) {
		sess := dial(t, url)
		if _, err := sess.Open(); err != nil {
			t.Fatal(err)
		}
		waitClosed(t, sess)
	})
}

func TestCloseDisconnectsTunnels(t *testing.T) {
	fa := &fakeAuth{grants: map[string]account.Grant{"tok": {AccountID: 1, MaxTunnels: 2}}}
	e, url := newEdge(t, fa)

	sess, resp := connect(t, url, reg("tok"))
	if resp.Error != nil {
		t.Fatalf("refused: %+v", resp.Error)
	}
	e.Close()
	waitClosed(t, sess)
}
