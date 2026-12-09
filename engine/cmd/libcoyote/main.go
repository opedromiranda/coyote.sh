// Command libcoyote is the engine as a C library for the Mac app, built with
// -buildmode=c-archive (see engine/build-libcoyote.sh).
//
// Calling convention:
//   - Strings in are UTF-8 C strings; the caller keeps ownership.
//   - Every function returning char* returns a JSON object the caller must
//     release with CoyoteFree: either the result, or {"error":{"code","message"}}.
//   - Functions that talk to the server block; call them off the main thread.
//   - Events arrive as JSON through the callback given to CoyoteStart, one at
//     a time, in order, on a thread of the engine's own.
package main

/*
#include <stdlib.h>

typedef void (*coyote_event_cb)(void *ctx, const char *json);

static inline void coyote_call(coyote_event_cb cb, void *ctx, const char *json) {
	cb(ctx, json);
}
*/
import "C"

import (
	"context"
	"encoding/json"
	"sync"
	"time"
	"unsafe"

	"coyote.sh/engine"
	"coyote.sh/protocol"
)

const callTimeout = 30 * time.Second

var (
	mu  sync.Mutex
	eng *engine.Engine
)

func main() {} // required by c-archive; never runs

//export CoyoteStart
func CoyoteStart(server, client *C.char, cb C.coyote_event_cb, ctx unsafe.Pointer) {
	mu.Lock()
	old := eng
	eng = nil
	mu.Unlock()
	if old != nil {
		old.Close()
	}

	handle := func(ev engine.Event) {
		b, err := json.Marshal(ev)
		if err != nil {
			return
		}
		cs := C.CString(string(b))
		C.coyote_call(cb, ctx, cs)
		C.free(unsafe.Pointer(cs))
	}
	e := engine.New(engine.Config{Server: C.GoString(server), Client: C.GoString(client)}, handle)

	mu.Lock()
	eng = e
	mu.Unlock()
}

//export CoyoteStop
func CoyoteStop() {
	mu.Lock()
	e := eng
	eng = nil
	mu.Unlock()
	if e != nil {
		e.Close()
	}
}

//export CoyoteFree
func CoyoteFree(p *C.char) {
	C.free(unsafe.Pointer(p))
}

//export CoyoteProtocolVersion
func CoyoteProtocolVersion() C.int {
	return C.int(protocol.Version)
}

//export CoyoteNormalizeLocal
func CoyoteNormalizeLocal(local *C.char) *C.char {
	addr, err := engine.NormalizeLocal(C.GoString(local))
	if err != nil {
		return reply(nil, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: err.Error()})
	}
	return reply(map[string]string{"address": addr}, nil)
}

//export CoyoteStartSession
func CoyoteStartSession(appTransaction, transactionsJSON *C.char) *C.char {
	var txs []string
	if s := C.GoString(transactionsJSON); s != "" {
		if err := json.Unmarshal([]byte(s), &txs); err != nil {
			return reply(nil, &protocol.Error{Code: protocol.CodeInvalidRequest, Message: "transactions must be a JSON array of strings"})
		}
	}
	return call(func(ctx context.Context, e *engine.Engine) (any, error) {
		acct, err := e.StartSession(ctx, C.GoString(appTransaction), txs)
		return map[string]any{"account": acct}, err
	})
}

//export CoyoteReservations
func CoyoteReservations() *C.char {
	return call(func(ctx context.Context, e *engine.Engine) (any, error) {
		return e.Reservations(ctx)
	})
}

//export CoyoteReserve
func CoyoteReserve(subdomain *C.char) *C.char {
	name := C.GoString(subdomain)
	return call(func(ctx context.Context, e *engine.Engine) (any, error) {
		r, err := e.Reserve(ctx, name)
		return map[string]any{"reservation": r}, err
	})
}

//export CoyoteRelease
func CoyoteRelease(subdomain *C.char) *C.char {
	name := C.GoString(subdomain)
	return call(func(ctx context.Context, e *engine.Engine) (any, error) {
		return struct{}{}, e.Release(ctx, name)
	})
}

//export CoyoteStartTunnel
func CoyoteStartTunnel(id, local, subdomain *C.char) *C.char {
	tid, addr, sub := C.GoString(id), C.GoString(local), C.GoString(subdomain)
	return call(func(_ context.Context, e *engine.Engine) (any, error) {
		return struct{}{}, e.StartTunnel(tid, addr, sub)
	})
}

//export CoyoteStopTunnel
func CoyoteStopTunnel(id *C.char) {
	if e := current(); e != nil {
		e.StopTunnel(C.GoString(id))
	}
}

//export CoyoteStopAll
func CoyoteStopAll() {
	if e := current(); e != nil {
		e.StopAll()
	}
}

func current() *engine.Engine {
	mu.Lock()
	defer mu.Unlock()
	return eng
}

var errNotStarted = &protocol.Error{Code: protocol.CodeUnavailable, Message: "The tunnel engine isn't running."}

func call(fn func(context.Context, *engine.Engine) (any, error)) *C.char {
	e := current()
	if e == nil {
		return reply(nil, errNotStarted)
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	v, err := fn(ctx, e)
	if err != nil {
		return reply(nil, engine.Problem(err))
	}
	return reply(v, nil)
}

// reply encodes v, or {"error": p}, as a C string for the caller to free.
func reply(v any, p *protocol.Error) *C.char {
	if p != nil {
		v = map[string]any{"error": p}
	}
	b, err := json.Marshal(v)
	if err != nil {
		b = []byte(`{"error":{"code":"unavailable","message":"internal error"}}`)
	}
	return C.CString(string(b))
}
