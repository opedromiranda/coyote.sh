package edge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"coyote.sh/protocol"
)

const (
	maxRegisterBytes = 4 << 10
	authTimeout      = 5 * time.Second
	nameAttempts     = 20
)

// ControlHandler accepts an app's tunnel connection at protocol.PathTunnel:
// a WebSocket carrying yamux. The app opens one stream, sends a
// RegisterRequest and gets a RegisterResponse; after that the edge opens a
// stream to the app for every public request.
func (e *Edge) ControlHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The client is the Mac app, not a browser: origin checks don't apply.
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			e.log.Debug("websocket accept", "remote", r.RemoteAddr, "err", err)
			return
		}
		ws.SetReadLimit(-1) // yamux frames the stream itself
		conn := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
		e.serveControl(r.Context(), conn, r.RemoteAddr)
	})
}

func (e *Edge) serveControl(ctx context.Context, conn net.Conn, remote string) {
	defer conn.Close()
	log := e.log.With("remote", remote)

	sess, err := yamux.Server(conn, e.yamuxConfig())
	if err != nil {
		log.Warn("yamux setup", "err", err)
		return
	}
	defer sess.Close()

	// The app has handshakeTimeout to open the control stream and register.
	timer := time.AfterFunc(e.handshakeTimeout, func() { sess.Close() })
	ctrl, err := sess.AcceptStream()
	if err != nil {
		timer.Stop()
		log.Debug("no control stream", "err", err)
		return
	}
	var req protocol.RegisterRequest
	err = json.NewDecoder(io.LimitReader(ctrl, maxRegisterBytes)).Decode(&req)
	if !timer.Stop() {
		log.Info("tunnel handshake timed out")
		return
	}
	if err != nil {
		log.Info("bad register request", "err", err)
		return
	}
	log = log.With("client", req.Client)

	tun, err := e.register(ctx, req, sess)
	if err != nil {
		perr := e.publicError(err, log)
		log.Info("tunnel refused", "code", perr.Code)
		_ = json.NewEncoder(ctrl).Encode(protocol.RegisterResponse{Error: perr})
		// Give the reply time to reach the app; it hangs up when it reads it.
		select {
		case <-sess.CloseChan():
		case <-time.After(time.Second):
		}
		return
	}
	defer e.reg.Remove(tun)

	url := e.URL(tun.Subdomain)
	if err := json.NewEncoder(ctrl).Encode(protocol.RegisterResponse{URL: url, Subdomain: tun.Subdomain}); err != nil {
		log.Info("send register response", "err", err)
		return
	}

	opened := time.Now()
	log.Info("tunnel opened", "url", url, "account", tun.AccountID)
	<-sess.CloseChan() // the app hung up, the network dropped, or keepalives failed
	log.Info("tunnel closed", "url", url, "account", tun.AccountID,
		"duration", time.Since(opened).Round(time.Second))
}

// register asks the account rules for a grant, then claims a name.
func (e *Edge) register(ctx context.Context, req protocol.RegisterRequest, sess *yamux.Session) (*Tunnel, error) {
	authCtx, cancel := context.WithTimeout(ctx, authTimeout)
	defer cancel()

	g, err := e.auth.OpenTunnel(authCtx, req)
	if err != nil {
		return nil, err
	}
	t := &Tunnel{AccountID: g.AccountID, Session: sess}

	if g.Subdomain != "" {
		t.Subdomain = g.Subdomain
		switch err := e.reg.Add(t, g.MaxTunnels); {
		case errors.Is(err, ErrTooMany):
			return nil, tooMany(g.MaxTunnels)
		case errors.Is(err, ErrInUse):
			return nil, &protocol.Error{
				Code: protocol.CodeSubdomainTaken,
				Message: fmt.Sprintf("%s is already open from another connection. "+
					"If that was this Mac, it frees up within a minute.", g.Subdomain),
			}
		case err != nil:
			return nil, err
		}
		return t, nil
	}

	for range nameAttempts {
		name := RandomName()
		reserved, err := e.auth.IsReserved(authCtx, name)
		if err != nil {
			return nil, err
		}
		if reserved {
			continue
		}
		t.Subdomain = name
		switch err := e.reg.Add(t, g.MaxTunnels); {
		case errors.Is(err, ErrInUse):
			continue
		case errors.Is(err, ErrTooMany):
			return nil, tooMany(g.MaxTunnels)
		case err != nil:
			return nil, err
		}
		return t, nil
	}
	return nil, errors.New("no free random name")
}

func tooMany(max int) *protocol.Error {
	return &protocol.Error{
		Code:    protocol.CodeLimitReached,
		Message: fmt.Sprintf("Your plan allows %d tunnels open at once. Stop one to start another.", max),
	}
}

// publicError returns err as the app should see it: protocol errors as
// they are, anything else logged and replaced by "unavailable".
func (e *Edge) publicError(err error, log *slog.Logger) *protocol.Error {
	var perr *protocol.Error
	if errors.As(err, &perr) {
		return perr
	}
	log.Error("tunnel registration failed", "err", err)
	return &protocol.Error{Code: protocol.CodeUnavailable, Message: "Coyote's server had a problem. Retrying shortly."}
}
