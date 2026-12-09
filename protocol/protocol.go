// Package protocol holds the wire types shared by the server and the engine.
package protocol

// Version is the protocol version. The server rejects clients that send a
// different one, with a message telling them to update.
const Version = 2

// Paths on the server.
const (
	PathSession      = "/v1/session"
	PathReservations = "/v1/reservations" // GET, POST; DELETE /v1/reservations/{subdomain}
	PathTunnel       = "/v1/tunnel"       // WebSocket upgrade, then yamux
	PathAppleNotify  = "/v1/apple/notifications"
)

// Plan is what an account can do.
type Plan string

const (
	PlanFree Plan = "free"
	PlanPro  Plan = "pro"
)
