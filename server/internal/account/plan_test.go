package account

import (
	"testing"
	"time"

	"coyote.sh/protocol"
)

func TestFullYears(t *testing.T) {
	day := func(s string) time.Time {
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	tests := []struct {
		since, now string
		want       int
	}{
		{"2025-03-15", "2025-03-15", 0},
		{"2025-03-15", "2026-03-14", 0}, // one day short
		{"2025-03-15", "2026-03-15", 1}, // the anniversary itself
		{"2025-03-14", "2027-03-15", 2},
		{"2028-01-01", "2027-03-15", 0}, // since is in the future
		{"2024-02-29", "2025-02-28", 0},
		{"2024-02-29", "2025-03-01", 1}, // 29 Feb plus a year is 1 March
	}
	for _, tt := range tests {
		if got := fullYears(day(tt.since), day(tt.now)); got != tt.want {
			t.Errorf("fullYears(%s, %s) = %d, want %d", tt.since, tt.now, got, tt.want)
		}
	}
}

func TestDescribe(t *testing.T) {
	s, _ := newService(t)
	cfg := DefaultConfig()

	tests := []struct {
		name           string
		firstPurchased time.Time // zero means no subscription
		expires        time.Time
		wantPlan       protocol.Plan
		wantRes        int
	}{
		{name: "no subscription", wantPlan: protocol.PlanFree},
		{
			name:           "new subscriber",
			firstPurchased: testNow.AddDate(0, 0, -10),
			expires:        testNow.AddDate(0, 0, 20),
			wantPlan:       protocol.PlanPro,
			wantRes:        cfg.ProBaseReservations,
		},
		{
			name:           "two years and a day",
			firstPurchased: testNow.AddDate(-2, 0, -1),
			expires:        testNow.AddDate(0, 0, 20),
			wantPlan:       protocol.PlanPro,
			wantRes:        cfg.ProBaseReservations + 2,
		},
		{
			name:           "a day short of two years",
			firstPurchased: testNow.AddDate(-2, 0, 1),
			expires:        testNow.AddDate(0, 0, 20),
			wantPlan:       protocol.PlanPro,
			wantRes:        cfg.ProBaseReservations + 1,
		},
		{
			name:           "expired an hour ago, in grace",
			firstPurchased: testNow.AddDate(0, -1, 0),
			expires:        testNow.Add(-time.Hour),
			wantPlan:       protocol.PlanPro,
			wantRes:        cfg.ProBaseReservations,
		},
		{
			name:           "expired two days ago",
			firstPurchased: testNow.AddDate(0, -1, 0),
			expires:        testNow.AddDate(0, 0, -2),
			wantPlan:       protocol.PlanFree,
		},
	}

	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newAccount(t, s, "705-"+string(rune('a'+i)))
			if !tt.firstPurchased.IsZero() {
				subscribe(t, s, a.ID, tt.firstPurchased, tt.expires)
			}

			got, err := s.Describe(t.Context(), a.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Plan != tt.wantPlan {
				t.Errorf("Plan = %q, want %q", got.Plan, tt.wantPlan)
			}
			if got.Limits.Reservations != tt.wantRes {
				t.Errorf("Reservations = %d, want %d", got.Limits.Reservations, tt.wantRes)
			}

			switch tt.wantPlan {
			case protocol.PlanFree:
				if got.Limits.Tunnels != cfg.FreeTunnels || got.ProUntil != nil {
					t.Errorf("Free: Tunnels = %d, ProUntil = %v", got.Limits.Tunnels, got.ProUntil)
				}
			case protocol.PlanPro:
				if got.Limits.Tunnels != cfg.ProTunnels {
					t.Errorf("Tunnels = %d, want %d", got.Limits.Tunnels, cfg.ProTunnels)
				}
				if got.ProUntil == nil || !got.ProUntil.Equal(tt.expires) {
					t.Errorf("ProUntil = %v, want %v", got.ProUntil, tt.expires)
				}
			}
		})
	}
}
