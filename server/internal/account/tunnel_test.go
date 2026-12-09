package account

import (
	"testing"
	"time"

	"coyote.sh/protocol"
)

// tokenFor issues a session for the account directly in the store.
func tokenFor(t *testing.T, s *Service, accountID int64) string {
	t.Helper()
	token, err := s.store.CreateSession(t.Context(), accountID, testNow.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func register(token, subdomain string) protocol.RegisterRequest {
	return protocol.RegisterRequest{Version: protocol.Version, Session: token, Subdomain: subdomain}
}

func TestOpenTunnel(t *testing.T) {
	s, _ := newService(t)
	ctx := t.Context()
	cfg := DefaultConfig()

	free := newAccount(t, s, "705-free")
	pro := newProAccount(t, s, "705-pro")
	other := newProAccount(t, s, "705-other")
	freeToken, proToken, otherToken := tokenFor(t, s, free.ID), tokenFor(t, s, pro.ID), tokenFor(t, s, other.ID)

	if _, err := s.Reserve(ctx, pro.ID, "myapp"); err != nil {
		t.Fatal(err)
	}

	t.Run("free, random name", func(t *testing.T) {
		g, err := s.OpenTunnel(ctx, register(freeToken, ""))
		if err != nil {
			t.Fatal(err)
		}
		if g.AccountID != free.ID || g.Subdomain != "" || g.MaxTunnels != cfg.FreeTunnels {
			t.Errorf("grant = %+v; want account %d, random name, %d tunnels", g, free.ID, cfg.FreeTunnels)
		}
	})

	t.Run("pro, own reservation", func(t *testing.T) {
		g, err := s.OpenTunnel(ctx, register(proToken, " MyApp "))
		if err != nil {
			t.Fatal(err)
		}
		if g.AccountID != pro.ID || g.Subdomain != "myapp" || g.MaxTunnels != cfg.ProTunnels {
			t.Errorf("grant = %+v; want account %d, myapp, %d tunnels", g, pro.ID, cfg.ProTunnels)
		}
	})

	t.Run("pro, random name", func(t *testing.T) {
		g, err := s.OpenTunnel(ctx, register(proToken, ""))
		if err != nil || g.Subdomain != "" {
			t.Errorf("grant = %+v, err %v; want a random name", g, err)
		}
	})

	rejects := []struct {
		name string
		req  protocol.RegisterRequest
		code string
	}{
		{"old app", protocol.RegisterRequest{Version: 1, Session: proToken}, protocol.CodeClientOutdated},
		{"no session", register("", ""), protocol.CodeUnauthorized},
		{"unknown session", register("not-a-token", ""), protocol.CodeUnauthorized},
		{"free asks for a name", register(freeToken, "myapp"), protocol.CodePlanRequired},
		{"pro asks for an unreserved name", register(proToken, "unreserved"), protocol.CodeSubdomainInvalid},
		{"pro asks for someone else's name", register(otherToken, "myapp"), protocol.CodeSubdomainTaken},
	}
	for _, tt := range rejects {
		t.Run(tt.name, func(t *testing.T) {
			_, err := s.OpenTunnel(ctx, tt.req)
			wantCode(t, err, tt.code)
		})
	}

	t.Run("banned", func(t *testing.T) {
		if err := s.store.Ban(ctx, free.ID, "phishing"); err != nil {
			t.Fatal(err)
		}
		_, err := s.OpenTunnel(ctx, register(freeToken, ""))
		wantCode(t, err, protocol.CodeBanned)
	})
}

func TestOpenTunnelAfterProLapses(t *testing.T) {
	s, _ := newService(t)
	ctx := t.Context()
	pro := newProAccount(t, s, "705-pro") // subscription ends 20 days after testNow
	if _, err := s.Reserve(ctx, pro.ID, "myapp"); err != nil {
		t.Fatal(err)
	}
	token, err := s.store.CreateSession(ctx, pro.ID, testNow.AddDate(0, 1, 0))
	if err != nil {
		t.Fatal(err)
	}

	// Two days after it ended: past the grace period, session still valid.
	s.now = func() time.Time { return testNow.AddDate(0, 0, 22) }

	_, err = s.OpenTunnel(ctx, register(token, "myapp"))
	wantCode(t, err, protocol.CodePlanRequired)

	g, err := s.OpenTunnel(ctx, register(token, ""))
	if err != nil || g.MaxTunnels != DefaultConfig().FreeTunnels {
		t.Errorf("after lapse: grant %+v, err %v; want Free limits", g, err)
	}
}

func TestIsReserved(t *testing.T) {
	s, _ := newService(t)
	ctx := t.Context()
	pro := newProAccount(t, s, "705-pro")
	if _, err := s.Reserve(ctx, pro.ID, "myapp"); err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]bool{"myapp": true, "brave-otter-1a2b": false} {
		got, err := s.IsReserved(ctx, name)
		if err != nil || got != want {
			t.Errorf("IsReserved(%q) = %v, %v; want %v", name, got, err, want)
		}
	}
}
