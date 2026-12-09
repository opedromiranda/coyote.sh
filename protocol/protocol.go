// Package protocol holds the wire types shared by the server and the engine.
package protocol

// Version is the protocol version. The server rejects clients that send a
// different one, with a message telling them to update.
const Version = 2
