package engine

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

// NormalizeLocal turns what a user types for "local address" into
// host:port. "3000", ":3000", "localhost:3000" and "http://localhost:3000/"
// all work; a bare port means 127.0.0.1.
func NormalizeLocal(s string) (string, error) {
	s = strings.TrimSpace(s)
	for _, prefix := range []string{"http://", "https://"} {
		if rest, ok := strings.CutPrefix(strings.ToLower(s), prefix); ok {
			s = s[len(s)-len(rest):]
		}
	}
	s = strings.TrimRight(s, "/")
	if s == "" {
		return "", fmt.Errorf("enter a port, like 3000")
	}

	host, port := "127.0.0.1", s
	if strings.Contains(s, ":") {
		h, p, err := net.SplitHostPort(s)
		if err != nil {
			return "", fmt.Errorf("%q isn't a port or host:port", s)
		}
		port = p
		if h != "" {
			host = h
		}
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("%q isn't a port between 1 and 65535", port)
	}
	return net.JoinHostPort(host, strconv.Itoa(n)), nil
}
