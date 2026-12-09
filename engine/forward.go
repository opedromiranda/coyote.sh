package engine

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

const localDialTimeout = 5 * time.Second

// forward carries one visitor request (one yamux stream) to the local
// address and the answer back. It copies bytes rather than parsing HTTP, so
// anything works, WebSocket upgrades included; it reads only the request
// line and the status line, for the app's request list.
func (e *Engine) forward(t *tunnel, stream net.Conn) {
	defer stream.Close()
	id := t.reqID.Add(1)

	fromVisitor := bufio.NewReader(stream)
	reqLine, err := fromVisitor.ReadString('\n')
	if err != nil {
		return
	}
	method, path := parseRequestLine(reqLine)
	e.emit(Event{Type: EventRequestStart, Tunnel: t.id, Request: id, Method: method, Path: path})
	start := time.Now()
	end := func(status int) {
		e.emit(Event{Type: EventRequestEnd, Tunnel: t.id, Request: id, Method: method, Path: path,
			HTTPStatus: status, ElapsedMS: time.Since(start).Milliseconds()})
	}

	local, err := net.DialTimeout("tcp", t.local, localDialTimeout)
	if err != nil {
		end(0)
		writeBadGateway(stream, t.local)
		return
	}
	defer local.Close()

	// Visitor to local app, in the background: it ends when either side
	// closes, which returning below does.
	go func() {
		_, _ = io.WriteString(local, reqLine)
		_, _ = io.Copy(local, fromVisitor)
	}()

	// Local app to visitor: the request is over when the app's answer is.
	fromLocal := bufio.NewReader(local)
	statusLine, err := fromLocal.ReadString('\n')
	end(parseStatus(statusLine))
	if err == nil {
		_, _ = io.WriteString(stream, statusLine)
		_, _ = io.Copy(stream, fromLocal)
	}
}

// writeBadGateway tells the visitor nothing is listening, in place of the
// edge's generic "tunnel didn't answer".
func writeBadGateway(w io.Writer, addr string) {
	body := fmt.Sprintf("coyote: nothing is answering on %s on the developer's Mac.\n", addr)
	fmt.Fprintf(w, "HTTP/1.1 502 Bad Gateway\r\nContent-Type: text/plain; charset=utf-8\r\n"+
		"Content-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
}

// parseRequestLine reads "GET /path HTTP/1.1".
func parseRequestLine(line string) (method, path string) {
	parts := strings.Fields(line)
	if len(parts) < 2 {
		return "", ""
	}
	return parts[0], parts[1]
}

// parseStatus reads the code from "HTTP/1.1 200 OK"; 0 if there is none.
func parseStatus(line string) int {
	parts := strings.Fields(line)
	if len(parts) < 2 || !strings.HasPrefix(parts[0], "HTTP/") {
		return 0
	}
	n, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0
	}
	return n
}
