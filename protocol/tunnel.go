package protocol

// RegisterRequest is the first message on the tunnel's control stream,
// JSON-encoded, after the WebSocket upgrade and yamux handshake.
type RegisterRequest struct {
	Version   int    `json:"version"`
	Session   string `json:"session"`             // token from SessionResponse
	Subdomain string `json:"subdomain,omitempty"` // a reserved one; empty for random
	Client    string `json:"client,omitempty"`    // e.g. "Coyote/1.0 (macOS 27.2)", for logs
}

// RegisterResponse answers a RegisterRequest. Exactly one of URL or Error is set.
type RegisterResponse struct {
	URL       string `json:"url,omitempty"`
	Subdomain string `json:"subdomain,omitempty"`
	Error     *Error `json:"error,omitempty"`
}
