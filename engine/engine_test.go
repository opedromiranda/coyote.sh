package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"coyote.sh/protocol"
)

// fakeServer speaks Coyote's protocol: sessions, reservations and the
// tunnel endpoint. Tests control who is signed in and how tunnels register.
type fakeServer struct {
	srv *httptest.Server

	mu           sync.Mutex
	sessionCalls int
	valid        map[string]bool // live session tokens
	refuse       func(protocol.RegisterRequest) *protocol.Error

	tunnels chan *yamux.Session // each registered tunnel, for the test to drive
}

func newFakeServer(t *testing.T) *fakeServer {
	t.Helper()
	f := &fakeServer{valid: map[string]bool{}, tunnels: make(chan *yamux.Session, 16)}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+protocol.PathSession, f.session)
	mux.HandleFunc("GET "+protocol.PathReservations, f.authed(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, protocol.ReservationsResponse{Reservations: []protocol.Reservation{{Subdomain: "myapp"}}, Allowance: 3})
	}))
	mux.HandleFunc("POST "+protocol.PathReservations, f.authed(func(w http.ResponseWriter, r *http.Request) {
		var req protocol.CreateReservationRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		writeJSON(w, 201, protocol.Reservation{Subdomain: req.Subdomain})
	}))
	mux.HandleFunc("DELETE "+protocol.PathReservations+"/{name}", f.authed(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(204)
	}))
	mux.HandleFunc(protocol.PathTunnel, f.tunnel)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeServer) session(w http.ResponseWriter, r *http.Request) {
	var req protocol.SessionRequest
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.AppTransaction != "good-app" {
		writeJSON(w, 401, protocol.Error{Code: protocol.CodeInvalidProof, Message: "Coyote couldn't confirm this copy."})
		return
	}
	f.mu.Lock()
	f.sessionCalls++
	tok := fmt.Sprintf("tok-%d", f.sessionCalls)
	f.valid[tok] = true
	f.mu.Unlock()

	plan := protocol.PlanFree
	if len(req.Transactions) > 0 {
		plan = protocol.PlanPro
	}
	writeJSON(w, 200, protocol.SessionResponse{
		Token: tok, ExpiresAt: time.Now().Add(time.Hour),
		Account: protocol.Account{Plan: plan, Limits: protocol.Limits{Tunnels: 2}},
	})
}

func (f *fakeServer) isValid(tok string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.valid[tok]
}

// expireAll makes every issued token invalid, like a server-side expiry.
func (f *fakeServer) expireAll() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.valid = map[string]bool{}
}

func (f *fakeServer) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sessionCalls
}

func (f *fakeServer) setRefuse(fn func(protocol.RegisterRequest) *protocol.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refuse = fn
}

func (f *fakeServer) authed(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !f.isValid(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")) {
			writeJSON(w, 401, protocol.Error{Code: protocol.CodeUnauthorized, Message: "Your session expired."})
			return
		}
		next(w, r)
	}
}

func (f *fakeServer) tunnel(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	ws.SetReadLimit(-1)
	sess, err := yamux.Server(websocket.NetConn(context.Background(), ws, websocket.MessageBinary), yamuxConfig())
	if err != nil {
		return
	}
	defer sess.Close()
	ctrl, err := sess.AcceptStream()
	if err != nil {
		return
	}
	var req protocol.RegisterRequest
	if json.NewDecoder(ctrl).Decode(&req) != nil {
		return
	}

	f.mu.Lock()
	refuse := f.refuse
	f.mu.Unlock()
	var perr *protocol.Error
	switch {
	case !f.isValid(req.Session):
		perr = &protocol.Error{Code: protocol.CodeUnauthorized, Message: "Your session expired."}
	case refuse != nil:
		perr = refuse(req)
	}
	if perr != nil {
		_ = json.NewEncoder(ctrl).Encode(protocol.RegisterResponse{Error: perr})
		select {
		case <-sess.CloseChan():
		case <-time.After(time.Second):
		}
		return
	}

	name := req.Subdomain
	if name == "" {
		name = "swift-otter-1a2b"
	}
	_ = json.NewEncoder(ctrl).Encode(protocol.RegisterResponse{URL: "http://" + name + ".test", Subdomain: name})
	f.tunnels <- sess
	<-sess.CloseChan()
}

// events collects what the engine reports.
type events chan Event

func newEngine(t *testing.T, f *fakeServer) (*Engine, events) {
	t.Helper()
	ch := make(events, 1024)
	e := New(Config{Server: f.srv.URL, Client: "engine-test"}, func(ev Event) { ch <- ev })
	e.minBackoff, e.maxBackoff = 10*time.Millisecond, 50*time.Millisecond
	t.Cleanup(e.Close)
	return e, ch
}

func signIn(t *testing.T, e *Engine) {
	t.Helper()
	if _, err := e.StartSession(t.Context(), "good-app", nil); err != nil {
		t.Fatal(err)
	}
}

// next returns the next event matching keep, failing after a timeout.
func (ch events) next(t *testing.T, keep func(Event) bool) Event {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case ev := <-ch:
			if keep(ev) {
				return ev
			}
		case <-timeout:
			t.Fatal("timed out waiting for an event")
			return Event{}
		}
	}
}

func (ch events) status(t *testing.T, s Status) Event {
	t.Helper()
	return ch.next(t, func(ev Event) bool { return ev.Type == EventStatus && ev.Status == s })
}

func (f *fakeServer) nextTunnel(t *testing.T) *yamux.Session {
	t.Helper()
	select {
	case s := <-f.tunnels:
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("no tunnel registered")
		return nil
	}
}

// visit sends a visitor request down the tunnel, as the edge does.
func visit(t *testing.T, sess *yamux.Session, path string) (*http.Response, string) {
	t.Helper()
	stream, err := sess.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	_ = stream.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprintf(stream, "GET %s HTTP/1.1\r\nHost: swift-otter-1a2b.test\r\nConnection: close\r\n\r\n", path)
	res, err := http.ReadResponse(bufio.NewReader(stream), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	body, _ := io.ReadAll(res.Body)
	return res, string(body)
}

func localApp(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, "hello from %s", r.URL.Path)
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

func TestNormalizeLocal(t *testing.T) {
	ok := map[string]string{
		"3000":                   "127.0.0.1:3000",
		" 3000 ":                 "127.0.0.1:3000",
		":3000":                  "127.0.0.1:3000",
		"localhost:3000":         "localhost:3000",
		"http://localhost:3000/": "localhost:3000",
		"HTTPS://10.0.0.5:8443":  "10.0.0.5:8443",
		"[::1]:3000":             "[::1]:3000",
	}
	for in, want := range ok {
		if got, err := NormalizeLocal(in); err != nil || got != want {
			t.Errorf("NormalizeLocal(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "abc", "0", "70000", "localhost", "localhost:abc", "http://"} {
		if got, err := NormalizeLocal(in); err == nil {
			t.Errorf("NormalizeLocal(%q) = %q, want an error", in, got)
		}
	}
}

func TestWSURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://api.coyote.sh":  "wss://api.coyote.sh",
		"http://localhost:8080/": "ws://localhost:8080",
		"api.coyote.sh":          "wss://api.coyote.sh",
	} {
		if got := wsURL(in); got != want {
			t.Errorf("wsURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStartSession(t *testing.T) {
	f := newFakeServer(t)
	e, _ := newEngine(t, f)

	_, err := e.StartSession(t.Context(), "forged", nil)
	if p := Problem(err); p == nil || p.Code != protocol.CodeInvalidProof {
		t.Fatalf("forged records: got %v, want invalid_proof", err)
	}

	acct, err := e.StartSession(t.Context(), "good-app", []string{"pro-tx"})
	if err != nil {
		t.Fatal(err)
	}
	if acct.Plan != protocol.PlanPro || e.Account().Plan != protocol.PlanPro {
		t.Errorf("plan = %q (Account() %q), want pro", acct.Plan, e.Account().Plan)
	}
}

func TestReservationsRenewExpiredSession(t *testing.T) {
	f := newFakeServer(t)
	e, _ := newEngine(t, f)
	ctx := t.Context()

	if _, err := e.Reservations(ctx); Problem(err).Code != protocol.CodeUnauthorized {
		t.Errorf("before sign-in: got %v, want unauthorized", err)
	}

	signIn(t, e)
	f.expireAll() // the server forgets the session; the engine doesn't know yet

	list, err := e.Reservations(ctx)
	if err != nil || len(list.Reservations) != 1 {
		t.Fatalf("Reservations = %+v, %v", list, err)
	}
	if f.calls() != 2 {
		t.Errorf("session requests = %d, want 2 (sign-in, then renewal)", f.calls())
	}

	if r, err := e.Reserve(ctx, "myapp"); err != nil || r.Subdomain != "myapp" {
		t.Errorf("Reserve = %+v, %v", r, err)
	}
	if err := e.Release(ctx, "myapp"); err != nil {
		t.Errorf("Release: %v", err)
	}
}

func TestTunnelForwardsRequests(t *testing.T) {
	f := newFakeServer(t)
	e, ev := newEngine(t, f)
	signIn(t, e)

	if err := e.StartTunnel("t1", localApp(t), ""); err != nil {
		t.Fatal(err)
	}
	ev.status(t, StatusConnecting)
	live := ev.status(t, StatusLive)
	if live.URL != "http://swift-otter-1a2b.test" || live.Tunnel != "t1" {
		t.Errorf("live event = %+v", live)
	}

	res, body := visit(t, f.nextTunnel(t), "/hello?x=1")
	if res.StatusCode != http.StatusCreated || body != "hello from /hello" {
		t.Errorf("visitor got %d %q", res.StatusCode, body)
	}

	start := ev.next(t, func(e Event) bool { return e.Type == EventRequestStart })
	end := ev.next(t, func(e Event) bool { return e.Type == EventRequestEnd })
	if start.Method != "GET" || start.Path != "/hello?x=1" || start.Request != end.Request {
		t.Errorf("request_start = %+v", start)
	}
	if end.HTTPStatus != http.StatusCreated || end.Tunnel != "t1" {
		t.Errorf("request_end = %+v", end)
	}
}

func TestNothingListeningLocally(t *testing.T) {
	f := newFakeServer(t)
	e, ev := newEngine(t, f)
	signIn(t, e)

	if err := e.StartTunnel("t1", "127.0.0.1:1", ""); err != nil {
		t.Fatal(err)
	}
	ev.status(t, StatusLive)
	res, body := visit(t, f.nextTunnel(t), "/")
	if res.StatusCode != http.StatusBadGateway || !strings.Contains(body, "nothing is answering on 127.0.0.1:1") {
		t.Errorf("visitor got %d %q", res.StatusCode, body)
	}
	end := ev.next(t, func(e Event) bool { return e.Type == EventRequestEnd })
	if end.HTTPStatus != 0 {
		t.Errorf("request_end status = %d, want 0 (no reply)", end.HTTPStatus)
	}
}

func TestStartTunnelBadAddress(t *testing.T) {
	f := newFakeServer(t)
	e, _ := newEngine(t, f)
	err := e.StartTunnel("t1", "not a port", "")
	if p := Problem(err); p == nil || p.Code != protocol.CodeInvalidRequest {
		t.Errorf("got %v, want invalid_request", err)
	}
}

func TestTunnelBeforeSignIn(t *testing.T) {
	f := newFakeServer(t)
	e, ev := newEngine(t, f)

	if err := e.StartTunnel("t1", localApp(t), ""); err != nil {
		t.Fatal(err)
	}
	failed := ev.status(t, StatusFailed)
	if failed.Error == nil || failed.Error.Code != protocol.CodeUnauthorized {
		t.Errorf("failed event = %+v", failed)
	}
}

func TestFatalRefusalStops(t *testing.T) {
	f := newFakeServer(t)
	e, ev := newEngine(t, f)
	signIn(t, e)
	f.setRefuse(func(protocol.RegisterRequest) *protocol.Error {
		return &protocol.Error{Code: protocol.CodePlanRequired, Message: "Custom subdomains are part of Coyote Pro."}
	})

	if err := e.StartTunnel("t1", localApp(t), "myapp"); err != nil {
		t.Fatal(err)
	}
	failed := ev.status(t, StatusFailed)
	if failed.Error == nil || failed.Error.Code != protocol.CodePlanRequired || !strings.Contains(failed.Error.Message, "Pro") {
		t.Errorf("failed event = %+v", failed)
	}
}

func TestSoftRefusalRetriesThenGivesUp(t *testing.T) {
	f := newFakeServer(t)
	e, ev := newEngine(t, f)
	e.softLimit = 100 * time.Millisecond
	signIn(t, e)
	f.setRefuse(func(protocol.RegisterRequest) *protocol.Error {
		return &protocol.Error{Code: protocol.CodeSubdomainTaken, Message: "myapp is already open."}
	})

	if err := e.StartTunnel("t1", localApp(t), "myapp"); err != nil {
		t.Fatal(err)
	}
	if r := ev.status(t, StatusReconnecting); r.Error.Code != protocol.CodeSubdomainTaken || r.RetryMS <= 0 {
		t.Errorf("reconnecting event = %+v", r)
	}
	if failed := ev.status(t, StatusFailed); failed.Error.Code != protocol.CodeSubdomainTaken {
		t.Errorf("failed event = %+v", failed)
	}
}

func TestSoftRefusalClears(t *testing.T) {
	f := newFakeServer(t)
	e, ev := newEngine(t, f)
	signIn(t, e)
	var mu sync.Mutex
	tries := 0
	f.setRefuse(func(protocol.RegisterRequest) *protocol.Error {
		mu.Lock()
		defer mu.Unlock()
		if tries++; tries < 3 {
			return &protocol.Error{Code: protocol.CodeSubdomainTaken, Message: "myapp is already open."}
		}
		return nil
	})

	if err := e.StartTunnel("t1", localApp(t), "myapp"); err != nil {
		t.Fatal(err)
	}
	if live := ev.status(t, StatusLive); live.URL != "http://myapp.test" {
		t.Errorf("live event = %+v", live)
	}
}

func TestReconnectsAfterDrop(t *testing.T) {
	f := newFakeServer(t)
	e, ev := newEngine(t, f)
	signIn(t, e)

	if err := e.StartTunnel("t1", localApp(t), ""); err != nil {
		t.Fatal(err)
	}
	ev.status(t, StatusLive)
	f.nextTunnel(t).Close() // the server restarts, or the network drops

	r := ev.status(t, StatusReconnecting)
	if r.Error == nil || r.Error.Code != protocol.CodeUnavailable || r.RetryMS <= 0 {
		t.Errorf("reconnecting event = %+v", r)
	}
	ev.status(t, StatusLive)
	res, _ := visit(t, f.nextTunnel(t), "/again")
	if res.StatusCode != http.StatusCreated {
		t.Errorf("after reconnect: status %d", res.StatusCode)
	}
}

func TestRegisterRenewsExpiredSession(t *testing.T) {
	f := newFakeServer(t)
	e, ev := newEngine(t, f)
	signIn(t, e)
	f.expireAll()

	if err := e.StartTunnel("t1", localApp(t), ""); err != nil {
		t.Fatal(err)
	}
	ev.status(t, StatusLive)
	if f.calls() != 2 {
		t.Errorf("session requests = %d, want 2", f.calls())
	}
}

func TestStopAndRestart(t *testing.T) {
	f := newFakeServer(t)
	e, ev := newEngine(t, f)
	signIn(t, e)
	local := localApp(t)

	if err := e.StartTunnel("t1", local, ""); err != nil {
		t.Fatal(err)
	}
	ev.status(t, StatusLive)
	first := f.nextTunnel(t)

	// Starting the same id again replaces the running tunnel.
	if err := e.StartTunnel("t1", local, "myapp"); err != nil {
		t.Fatal(err)
	}
	ev.status(t, StatusStopped)
	if live := ev.status(t, StatusLive); live.URL != "http://myapp.test" {
		t.Errorf("restarted with %q", live.URL)
	}
	select {
	case <-first.CloseChan():
	case <-time.After(3 * time.Second):
		t.Error("the replaced tunnel's connection stayed open")
	}

	second := f.nextTunnel(t)
	e.StopTunnel("t1")
	ev.status(t, StatusStopped)
	select {
	case <-second.CloseChan():
	case <-time.After(3 * time.Second):
		t.Error("StopTunnel left the connection open")
	}
	e.StopTunnel("t1") // already stopped: harmless
}

func TestClose(t *testing.T) {
	f := newFakeServer(t)
	ch := make(events, 1024)
	e := New(Config{Server: f.srv.URL}, func(ev Event) { ch <- ev })
	signIn(t, e)

	if err := e.StartTunnel("t1", localApp(t), ""); err != nil {
		t.Fatal(err)
	}
	ch.status(t, StatusLive)
	e.Close()

	// Close returns only after the stopped event was delivered.
	select {
	case ev := <-ch:
		if ev.Status != StatusStopped {
			t.Errorf("event after Close = %+v", ev)
		}
	default:
		t.Error("no stopped event by the time Close returned")
	}
	if err := e.StartTunnel("t2", "3000", ""); err == nil {
		t.Error("StartTunnel after Close succeeded")
	}
	e.Close() // twice is harmless
}
