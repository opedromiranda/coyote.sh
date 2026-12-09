package account

import (
	"errors"
	"strings"
	"testing"

	"coyote.sh/protocol"
)

func TestValidSubdomain(t *testing.T) {
	tests := []struct {
		in   string
		want string // empty means the name must be rejected
	}{
		{in: "myapp", want: "myapp"},
		{in: " MyApp ", want: "myapp"},
		{in: "my-app-2", want: "my-app-2"},
		{in: "abc", want: "abc"},
		{in: strings.Repeat("a", 63), want: strings.Repeat("a", 63)},

		{in: "ab"},
		{in: ""},
		{in: strings.Repeat("a", 64)},
		{in: "-app"},
		{in: "app-"},
		{in: "my_app"},
		{in: "my.app"},
		{in: "café"},
		{in: "xn--pple-43d"},
		{in: "ab--cd"},
		{in: "www"},
		{in: "WWW"},
		{in: "coyote"},
	}

	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := ValidSubdomain(tt.in)
			if tt.want != "" {
				if err != nil || got != tt.want {
					t.Fatalf("ValidSubdomain(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
				}
				return
			}

			var pe *protocol.Error
			if !errors.As(err, &pe) || pe.Code != protocol.CodeSubdomainInvalid {
				t.Fatalf("ValidSubdomain(%q) = %q, %v; want a %s error", tt.in, got, err, protocol.CodeSubdomainInvalid)
			}
			if pe.Message == "" {
				t.Errorf("ValidSubdomain(%q): error has no message for the user", tt.in)
			}
		})
	}
}
