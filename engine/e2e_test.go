package engine

import (
	"io"
	"net/http"
	"os"
	"testing"
	"time"
)

// TestRealServer runs a tunnel against a real coyote-server. It is skipped
// unless COYOTE_E2E_SERVER (e.g. http://localhost:8080) and COYOTE_E2E_TOKEN
// (a session token valid on that server) are set. Real sign-in needs Apple's
// records, so the test hands the engine a token directly.
func TestRealServer(t *testing.T) {
	server, token := os.Getenv("COYOTE_E2E_SERVER"), os.Getenv("COYOTE_E2E_TOKEN")
	if server == "" || token == "" {
		t.Skip("set COYOTE_E2E_SERVER and COYOTE_E2E_TOKEN to run against a real server")
	}

	ch := make(events, 1024)
	e := New(Config{Server: server, Client: "engine-e2e"}, func(ev Event) { ch <- ev })
	t.Cleanup(e.Close)
	e.sess = session{token: token, expires: time.Now().Add(time.Hour), appTransaction: "unused"}

	if err := e.StartTunnel("e2e", localApp(t), ""); err != nil {
		t.Fatal(err)
	}
	live := ch.next(t, func(ev Event) bool {
		return ev.Type == EventStatus && (ev.Status == StatusLive || ev.Status == StatusFailed)
	})
	if live.Status != StatusLive {
		t.Fatalf("tunnel didn't open: %+v (error %+v)", live, live.Error)
	}
	t.Logf("tunnel at %s", live.URL)

	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, live.URL+"/through/the/edge", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusCreated || string(body) != "hello from /through/the/edge" {
		t.Errorf("through the real edge: %d %q", res.StatusCode, body)
	}

	end := ch.next(t, func(ev Event) bool { return ev.Type == EventRequestEnd })
	if end.HTTPStatus != http.StatusCreated || end.Path != "/through/the/edge" {
		t.Errorf("request_end = %+v", end)
	}
}
