package edge

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"coyote.sh/server/internal/account"
)

// openTunnel registers a tunnel whose "local app" is local, and returns the
// public server plus the Host visitors use to reach the tunnel.
func openTunnel(t *testing.T, local http.Handler) (*httptest.Server, string) {
	t.Helper()
	fa := &fakeAuth{grants: map[string]account.Grant{"tok": {AccountID: 1, MaxTunnels: 5}}}
	e, url := newEdge(t, fa)
	public := httptest.NewServer(e.PublicHandler())
	t.Cleanup(public.Close)

	sess, resp := connect(t, url, reg("tok"))
	if resp.Error != nil {
		t.Fatalf("register: %+v", resp.Error)
	}
	// The yamux session is a listener: each stream the edge opens is one
	// request, served here as the app would forward it to the local port.
	go http.Serve(sess, local) //nolint:errcheck // ends when the session closes
	return public, resp.Subdomain + ".localhost:8081"
}

var noRedirects = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Timeout:       5 * time.Second,
}

// visit sends a request to the public server as if to host.
func visit(t *testing.T, public *httptest.Server, host, method, path string, header http.Header, body string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, public.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	for k, vs := range header {
		req.Header[k] = vs
	}
	res, err := noRedirects.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, string(b)
}

// echo is a local app that reports what it received.
var echo = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"method": r.Method,
		"uri":    r.URL.RequestURI(),
		"host":   r.Host,
		"body":   string(body),
		"xfh":    r.Header.Get("X-Forwarded-Host"),
		"xfp":    r.Header.Get("X-Forwarded-Proto"),
		"xff":    r.Header.Get("X-Forwarded-For"),
	})
})

func TestProxyRequest(t *testing.T) {
	public, host := openTunnel(t, echo)

	res, body := visit(t, public, host, http.MethodPost, "/api/items?x=1", nil, `{"name":"coyote"}`)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d; body %s", res.StatusCode, body)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	want := map[string]string{
		"method": "POST",
		"uri":    "/api/items?x=1",
		"host":   host,
		"body":   `{"name":"coyote"}`,
		"xfh":    host,
		"xfp":    "http",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("app saw %s = %q, want %q", k, got[k], v)
		}
	}
	if !strings.Contains(got["xff"], "127.0.0.1") {
		t.Errorf("X-Forwarded-For = %q, want the visitor's address", got["xff"])
	}
}

func TestNotice(t *testing.T) {
	public, host := openTunnel(t, echo)
	browser := http.Header{"Accept": {"text/html,application/xhtml+xml"}}

	res, body := visit(t, public, host, http.MethodGet, "/dashboard?tab=1", browser, "")
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "Continue to site") {
		t.Fatalf("browser page: status %d, notice shown = %v", res.StatusCode, strings.Contains(body, "Continue to site"))
	}
	if !strings.Contains(body, host) || !strings.Contains(body, continuePath+"?next=%2Fdashboard%3Ftab%3D1") {
		t.Error("notice lacks the host or the continue link")
	}
	if res.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", res.Header.Get("Cache-Control"))
	}

	proxied := []struct {
		name   string
		method string
		header http.Header
	}{
		{"after continuing", http.MethodGet, http.Header{"Accept": {"text/html"}, "Cookie": {noticeCookie + "=1"}}},
		{"skip header", http.MethodGet, http.Header{"Accept": {"text/html"}, SkipNoticeHeader: {"1"}}},
		{"image in a page", http.MethodGet, http.Header{"Accept": {"text/html"}, "Sec-Fetch-Dest": {"image"}}},
		{"API client", http.MethodGet, http.Header{"Accept": {"application/json"}}},
		{"curl", http.MethodGet, nil},
		{"form post", http.MethodPost, browser},
	}
	for _, tt := range proxied {
		t.Run(tt.name, func(t *testing.T) {
			res, body := visit(t, public, host, tt.method, "/", tt.header, "")
			if res.StatusCode != http.StatusCreated {
				t.Errorf("status = %d, want the app's 201; body %.80s", res.StatusCode, body)
			}
		})
	}
}

func TestContinue(t *testing.T) {
	public, host := openTunnel(t, echo)

	res, _ := visit(t, public, host, http.MethodGet, continuePath+"?next=%2Fdashboard%3Ftab%3D1", nil, "")
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/dashboard?tab=1" {
		t.Errorf("continue: status %d, Location %q", res.StatusCode, res.Header.Get("Location"))
	}
	cookie := res.Header.Get("Set-Cookie")
	for _, part := range []string{noticeCookie + "=1", "HttpOnly", "SameSite=Lax", "Path=/"} {
		if !strings.Contains(cookie, part) {
			t.Errorf("Set-Cookie = %q, missing %s", cookie, part)
		}
	}

	res, _ = visit(t, public, host, http.MethodGet, continuePath+"?next=%2F%2Fevil.com", nil, "")
	if res.Header.Get("Location") != "/" {
		t.Errorf("open redirect: Location %q", res.Header.Get("Location"))
	}
}

func TestSafeNext(t *testing.T) {
	cases := map[string]string{
		"/dashboard?tab=1":    "/dashboard?tab=1",
		"":                    "/",
		"//evil.com":          "/",
		"/\\evil.com":         "/",
		"/\t/evil.com":        "/",
		"/\n/evil.com":        "/",
		"https://evil.com":    "/",
		"http:/evil.com":      "/",
		"javascript:alert(1)": "/",
		"evil.com":            "/",
	}
	for in, want := range cases {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNotFound(t *testing.T) {
	public, _ := openTunnel(t, echo)

	res, body := visit(t, public, "nothing-here.localhost:8081", http.MethodGet, "/", http.Header{"Accept": {"text/html"}}, "")
	if res.StatusCode != http.StatusNotFound || !strings.Contains(body, "Open Coyote on your Mac") || !strings.Contains(body, "nothing-here") {
		t.Errorf("browser: status %d, page %.120s", res.StatusCode, body)
	}

	res, body = visit(t, public, "nothing-here.localhost", http.MethodGet, "/", nil, "")
	if res.StatusCode != http.StatusNotFound || !strings.Contains(body, "no tunnel at nothing-here") {
		t.Errorf("plain: status %d, body %q", res.StatusCode, body)
	}

	for _, host := range []string{"example.com", "localhost", "a.b.localhost"} {
		res, body := visit(t, public, host, http.MethodGet, "/", nil, "")
		if res.StatusCode != http.StatusNotFound || !strings.Contains(body, "unknown host") {
			t.Errorf("host %q: status %d, body %q", host, res.StatusCode, body)
		}
	}
}

func TestAppNotAnswering(t *testing.T) {
	fa := &fakeAuth{grants: map[string]account.Grant{"tok": {AccountID: 1, MaxTunnels: 5}}}
	e, url := newEdge(t, fa)
	public := httptest.NewServer(e.PublicHandler())
	t.Cleanup(public.Close)

	sess, resp := connect(t, url, reg("tok"))
	if resp.Error != nil {
		t.Fatal(resp.Error)
	}
	// An app that takes each stream and drops it, like one whose local
	// port has nothing listening.
	go func() {
		for {
			s, err := sess.Accept()
			if err != nil {
				return
			}
			s.Close()
		}
	}()

	res, body := visit(t, public, resp.Subdomain+".localhost", http.MethodGet, "/", nil, "")
	if res.StatusCode != http.StatusBadGateway {
		t.Errorf("status = %d, want 502; body %q", res.StatusCode, body)
	}
}

func TestWebSocketThroughTunnel(t *testing.T) {
	// Dev servers use WebSockets for live reload; they must pass through.
	local := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		typ, msg, err := c.Read(r.Context())
		if err != nil {
			return
		}
		_ = c.Write(r.Context(), typ, append([]byte("echo: "), msg...))
	})
	public, host := openTunnel(t, local)

	// Dial the test server while presenting the tunnel's host name.
	addr := strings.TrimPrefix(public.URL, "http://")
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws://"+host+"/live", &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		t.Fatalf("dial through tunnel: %v", err)
	}
	defer c.CloseNow()

	if err := c.Write(ctx, websocket.MessageText, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	_, msg, err := c.Read(ctx)
	if err != nil || string(msg) != "echo: hello" {
		t.Errorf("got %q, %v; want echo: hello", msg, err)
	}
}
