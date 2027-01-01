package slopp

import (
	"fmt"
	"sync"
)

// VHandle is a reference to something the runtime owns (a seeded random
// sequence; later stores, connections, blobs). It compares by identity and
// isn't data. State is owned by the handle's kind; Mu guards it, since
// several tasks may hold one handle.
type VHandle struct {
	Kind  string
	N     int
	Mu    sync.Mutex
	State any
}

func (*VHandle) valueNode() {}

// handleKinds names each kind for messages ("a random sequence").
var handleKinds = map[string]string{
	"random":      "random sequence",
	"store":       "store",
	"server":      "server",
	"db":          "database",
	"transaction": "transaction",
	"ws":          "WebSocket connection",
	"room":        "room",
	"proc":        "process",
	"stream":      "stream",
}

// newHandle numbers handles per kind, per interpreter (shared by its tasks).
func (it *Interp) newHandle(kind string, state any) *VHandle {
	sh := it.shared
	sh.mu.Lock()
	sh.handleSeq[kind]++
	n := sh.handleSeq[kind]
	sh.mu.Unlock()
	return &VHandle{Kind: kind, N: n, State: state}
}

// handleOps are the operations on handles. They are capabilities by
// spelling (@random.next) but never in a table: holding the handle is the
// permission, so they resolve whatever the table holds.
type handleOpDef struct {
	min, max int
	fn       nativeFn
}

var handleOps = map[string]handleOpDef{
	"random.next": {1, 1, pureFn(func(_ *Ctx, a []Value) Value { return randomNext(a[0]) })},
}

func init() {
	for _, ops := range []map[string]handleOpDef{storeOps, serverOps, dbOps, wsOps, procOps, streamOps} {
		for name, op := range ops {
			handleOps[name] = op
		}
	}
}

// handleOpExample is shown when a script reads a field of a handle.
var handleOpExample = map[string]string{"random": "@random.next(s)", "store": `@store.get(s, "key")`, "server": "@http.address(server)", "db": `@db.query(db, "select 1")`, "transaction": `@db.query(tx, "select 1")`, "ws": `@ws.send(conn, "hi")`, "room": `@ws.broadcast(room, "hi")`, "proc": "@proc.wait(p)", "stream": "@stream.read(s)"}

// IsHandleOp reports whether name is a handle operation (no grant).
func IsHandleOp(name string) bool { _, ok := handleOps[name]; return ok }

// handleOp returns the function for a handle operation, built once per
// interpreter.
func (it *Interp) handleOp(name string) (*VFunc, bool) {
	op, ok := handleOps[name]
	if !ok {
		return nil, false
	}
	sh := it.shared
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if f, ok := sh.handleFns[name]; ok {
		return f, true
	}
	f := &VFunc{FuncInfo: &FuncInfo{Name: "@" + name, Min: op.min, Max: op.max, Native: op.fn}}
	sh.handleFns[name] = f
	return f, true
}

// wantHandle checks that v is a handle of the kind an operation needs.
func wantHandle(op, kind, from string, v Value) (*VHandle, *VFailure) {
	h, ok := v.(*VHandle)
	if ok && h.Kind == kind {
		return h, nil
	}
	got := article(v)
	if ok {
		got = "a " + handleKinds[h.Kind]
	}
	return nil, NewFailure("@%s needs a %s from %s, got %s", op, handleKindWord(kind), from, got)
}

// handleKindWord is the short word used in "needs a sequence from ...".
func handleKindWord(kind string) string {
	if kind == "random" {
		return "sequence"
	}
	if kind == "store" || kind == "server" {
		return kind
	}
	if kind == "db" {
		return "database"
	}
	if kind == "ws" {
		return "connection"
	}
	if kind == "proc" {
		return "process"
	}
	if kind == "stream" {
		return "stream"
	}
	return kind
}

func handleString(h *VHandle) string { return fmt.Sprintf("<%s %d>", h.Kind, h.N) }
