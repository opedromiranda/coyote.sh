package account

import (
	"regexp"
	"strings"

	"coyote.sh/protocol"
)

// A DNS label: lowercase letters, digits and hyphens, not starting or
// ending with a hyphen. Must match the check in the reservations table.
var labelRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// Names nobody may reserve: our own services, and words that make
// phishing look official.
var blocked = map[string]bool{
	"www": true, "api": true, "app": true, "admin": true, "mail": true,
	"status": true, "docs": true, "help": true, "support": true,
	"dashboard": true, "coyote": true, "billing": true, "login": true, "auth": true,
}

// ValidSubdomain lowercases s and checks it is a name a user may reserve.
// It returns the normalised name, or a subdomain_invalid error saying why.
func ValidSubdomain(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch {
	case len(s) < 3:
		return "", fail(protocol.CodeSubdomainInvalid, "Use at least 3 characters.")
	case len(s) > 63:
		return "", fail(protocol.CodeSubdomainInvalid, "Use at most 63 characters.")
	case !labelRE.MatchString(s):
		return "", fail(protocol.CodeSubdomainInvalid,
			"Use only letters, digits and hyphens, and don't start or end with a hyphen.")
	case len(s) >= 4 && s[2:4] == "--":
		// xn-- names render as other scripts, so they can imitate real brands.
		return "", fail(protocol.CodeSubdomainInvalid, "Names with \"--\" in the third and fourth places aren't allowed.")
	case blocked[s]:
		return "", fail(protocol.CodeSubdomainInvalid, "That name is reserved.")
	}
	return s, nil
}
