module coyote.sh/engine

go 1.27.5

require (
	coyote.sh/protocol v0.0.0
	github.com/coder/websocket v1.8.16
	github.com/hashicorp/yamux v0.1.2
)

replace coyote.sh/protocol => ../protocol
