package protocol

// Error is the body of every non-2xx API response, and the Error field of a
// failed tunnel registration.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"` // human-readable; the app may show it as is
}

func (e *Error) Error() string {
	return e.Code + ": " + e.Message
}

// Error codes. The app switches on these; never rename one.
const (
	CodeInvalidRequest   = "invalid_request" // malformed body or parameters
	CodeUnauthorized     = "unauthorized"    // missing, bad or expired session; get a new one
	CodeInvalidProof     = "invalid_proof"   // Apple's signed record failed verification
	CodeBanned           = "banned"          // account suspended
	CodeClientOutdated   = "client_outdated" // protocol version too old; update the app
	CodePlanRequired     = "plan_required"   // needs Pro
	CodeLimitReached     = "limit_reached"   // too many tunnels or reservations
	CodeSubdomainTaken   = "subdomain_taken" // reserved by someone else, or in use
	CodeSubdomainInvalid = "subdomain_invalid"
	CodeUnavailable      = "unavailable" // server-side problem; retry later
)

// Retryable reports whether trying again later, unchanged, might succeed.
func (e *Error) Retryable() bool { return e.Code == CodeUnavailable }
