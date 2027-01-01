package slopp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// WebSockets. A connection is a handle (<ws n>), from @ws.connect (the
// client side: the script sends and receives) or from a server route (the
// runtime reads and calls message for each one). Rooms are handles too
// (<room n>): sets of connections to broadcast to.

const wsWriteTimeout = 5 * time.Second

type wsConn struct {
	c        *websocket.Conn
	server   bool       // read by the runtime, not @ws.receive
	writeMu  sync.Mutex // one frame at a time
	readMu   sync.Mutex // one @ws.receive at a time
	mu       sync.Mutex // guards closed, rooms
	closed   bool
	rooms    map[*wsRoom]bool
	closeErr string
}

type wsRoom struct {
	mu    sync.Mutex
	conns map[*VHandle]bool
}

// wsRoute is a server route: {open, message, close}.
type wsRoute struct {
	open, message, close *VFunc
}

func (w *wsConn) isClosed() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.closed
}

// markClosed records the close and leaves every room; true the first time.
func (w *wsConn) markClosed(h *VHandle) bool {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return false
	}
	w.closed = true
	rooms := w.rooms
	w.rooms = nil
	w.mu.Unlock()
	for r := range rooms {
		r.mu.Lock()
		delete(r.conns, h)
		r.mu.Unlock()
	}
	return true
}

func (w *wsConn) send(ctx context.Context, h *VHandle, text string) error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	wctx, cancel := context.WithTimeout(ctx, wsWriteTimeout)
	defer cancel()
	if err := w.c.Write(wctx, websocket.MessageText, []byte(text)); err != nil {
		w.markClosed(h)
		w.c.CloseNow()
		return err
	}
	return nil
}

func (w *wsConn) shut(h *VHandle, code websocket.StatusCode, reason string) {
	if w.markClosed(h) {
		w.c.Close(code, reason)
	}
}

func wsArg(op string, v Value) (*VHandle, *wsConn, *VFailure) {
	h, fl := wantHandle(op, "ws", "@ws.connect or a WebSocket route", v)
	if fl != nil {
		return nil, nil, fl
	}
	return h, h.State.(*wsConn), nil
}

func roomArg(op string, v Value) (*wsRoom, *VFailure) {
	h, fl := wantHandle(op, "room", "@ws.room()", v)
	if fl != nil {
		return nil, fl
	}
	return h.State.(*wsRoom), nil
}

// wsConnect is @ws.connect(url, {headers}).
func (it *Interp) wsConnect(c *Ctx, scopes []string, a []Value) (Value, error) {
	raw, fl := wantStr("@ws.connect", a[0])
	if fl != nil {
		return fl, nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") || u.Host == "" {
		return NewFailure("ws.connect: %q is not a ws:// or wss:// URL", redactURLText(raw)), nil
	}
	hu := *u
	hu.Scheme = map[string]string{"ws": "http", "wss": "https"}[u.Scheme]
	if !hostAllowed(&hu, scopes) {
		return NewFailure("ws.connect: %s is not an allowed host", u.Host), nil
	}
	header := http.Header{}
	if len(a) == 2 {
		opts, fl := wantRec("@ws.connect", a[1])
		if fl != nil {
			return fl, nil
		}
		var bad *VFailure
		opts.each(func(k string, v Value) {
			if bad != nil {
				return
			}
			if k != "headers" {
				bad = NewFailure("ws.connect: unknown option %s (use headers)", k)
				return
			}
			hr, ok := v.(*VRecord)
			if !ok {
				bad = needs("ws.connect", "headers as a record of text", v)
				return
			}
			hr.each(func(hk string, hv Value) {
				s, ok := hv.(VString)
				if !ok && bad == nil {
					bad = needs("ws.connect", "header "+hk+" as text", hv)
				}
				header.Set(hk, string(s))
			})
		})
		if bad != nil {
			return bad, nil
		}
	}
	ctx, cancel := context.WithTimeout(c.It.taskCtx(), 30*time.Second)
	defer cancel()
	ctx = withHTTPScopes(ctx, scopes)
	conn, _, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{
		HTTPClient: it.httpClient(scopes), HTTPHeader: header})
	if err != nil {
		if c.It.taskCtx().Err() != nil {
			return nil, &cancelError{}
		}
		return NewFailure("ws.connect: %s", redactURLInMessage(err.Error(), raw)), nil
	}
	conn.SetReadLimit(DefaultMaxBody)
	return it.newHandle("ws", &wsConn{c: conn}), nil
}

var wsOps = map[string]handleOpDef{
	"ws.send": {2, 2, func(c *Ctx, a []Value) (Value, error) {
		h, w, fl := wsArg("ws.send", a[0])
		if fl != nil {
			return fl, nil
		}
		text, ok := a[1].(VString)
		if !ok {
			return NewFailure("ws.send needs text (use @json.encode for data), got %s", article(a[1])), nil
		}
		if w.isClosed() {
			return NewFailure("ws %d is closed", h.N), nil
		}
		if err := w.send(c.It.taskCtx(), h, string(text)); err != nil {
			if c.It.taskCtx().Err() != nil {
				return nil, &cancelError{}
			}
			return NewFailure("ws %d is closed", h.N), nil
		}
		return VNil{}, nil
	}},
	"ws.receive": {1, 1, func(c *Ctx, a []Value) (Value, error) {
		h, w, fl := wsArg("ws.receive", a[0])
		if fl != nil {
			return fl, nil
		}
		if w.server {
			return NewFailure("ws.receive: the server reads this connection; its messages go to the route's message function"), nil
		}
		w.readMu.Lock()
		defer w.readMu.Unlock()
		if w.isClosed() {
			return NewFailure("ws %d is closed", h.N), nil
		}
		typ, data, err := w.c.Read(c.It.taskCtx())
		if err != nil {
			if c.It.taskCtx().Err() != nil {
				return nil, &cancelError{} // the connection is closed by the cancelled read
			}
			w.markClosed(h)
			return NewFailure("ws %d is closed", h.N), nil
		}
		if typ != websocket.MessageText {
			return NewFailure("ws.receive: a binary message arrived, which Slopp can't read yet"), nil
		}
		return VString(data), nil
	}},
	"ws.close": {1, 1, pureFn(func(_ *Ctx, a []Value) Value {
		h, w, fl := wsArg("ws.close", a[0])
		if fl != nil {
			return fl
		}
		w.shut(h, websocket.StatusNormalClosure, "")
		return VNil{}
	})},
	"ws.join": {2, 2, pureFn(func(_ *Ctx, a []Value) Value {
		h, w, fl := wsArg("ws.join", a[0])
		if fl != nil {
			return fl
		}
		r, fl := roomArg("ws.join", a[1])
		if fl != nil {
			return fl
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.closed {
			return NewFailure("ws %d is closed", h.N)
		}
		if w.rooms == nil {
			w.rooms = map[*wsRoom]bool{}
		}
		w.rooms[r] = true
		r.mu.Lock()
		r.conns[h] = true
		r.mu.Unlock()
		return VNil{}
	})},
	"ws.leave": {2, 2, pureFn(func(_ *Ctx, a []Value) Value {
		h, w, fl := wsArg("ws.leave", a[0])
		if fl != nil {
			return fl
		}
		r, fl := roomArg("ws.leave", a[1])
		if fl != nil {
			return fl
		}
		w.mu.Lock()
		delete(w.rooms, r)
		w.mu.Unlock()
		r.mu.Lock()
		delete(r.conns, h)
		r.mu.Unlock()
		return VNil{}
	})},
	"ws.broadcast": {2, 2, func(c *Ctx, a []Value) (Value, error) {
		r, fl := roomArg("ws.broadcast", a[0])
		if fl != nil {
			return fl, nil
		}
		text, ok := a[1].(VString)
		if !ok {
			return NewFailure("ws.broadcast needs text (use @json.encode for data), got %s", article(a[1])), nil
		}
		r.mu.Lock()
		members := make([]*VHandle, 0, len(r.conns))
		for h := range r.conns {
			members = append(members, h)
		}
		r.mu.Unlock()
		var wg sync.WaitGroup
		for _, h := range members {
			wg.Add(1)
			go func() {
				defer wg.Done()
				w := h.State.(*wsConn)
				if !w.isClosed() {
					w.send(context.Background(), h, string(text)) // a failed send closes that connection
				}
			}()
		}
		wg.Wait()
		return VNumber(float64(len(members))), nil
	}},
	"ws.members": {1, 1, pureFn(func(_ *Ctx, a []Value) Value {
		r, fl := roomArg("ws.members", a[0])
		if fl != nil {
			return fl
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		return VNumber(float64(len(r.conns)))
	})},
}

func newRoom(it *Interp) Value {
	return it.newHandle("room", &wsRoom{conns: map[*VHandle]bool{}})
}

// wsRoutes reads serve's {ws: {"/path": {open, message, close}}}.
func wsRoutes(v Value) (map[string]wsRoute, *VFailure) {
	r, ok := v.(*VRecord)
	if !ok {
		return nil, NewFailure("http.serve needs ws as a record from path to {open, message, close}, got %s", article(v))
	}
	out := map[string]wsRoute{}
	var bad *VFailure
	r.each(func(path string, rv Value) {
		if bad != nil {
			return
		}
		if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, ":*") {
			bad = NewFailure("http.serve: WebSocket route %q needs a fixed path starting with /", path)
			return
		}
		rec, ok := rv.(*VRecord)
		if !ok {
			bad = NewFailure("http.serve: WebSocket route %s needs {open, message, close}, got %s", path, article(rv))
			return
		}
		var route wsRoute
		rec.each(func(k string, fv Value) {
			if bad != nil {
				return
			}
			f, ok := fv.(*VFunc)
			want := map[string][2]int{"open": {1, 2}, "message": {3, 3}, "close": {2, 2}}[k]
			if want == [2]int{} {
				bad = NewFailure("http.serve: WebSocket route %s has an unknown field %s (use open, message, close)", path, k)
				return
			}
			if !ok {
				bad = NewFailure("http.serve: %s of WebSocket route %s must be a function, got %s", k, path, article(fv))
				return
			}
			if min, max := f.Arity(); min > want[1] || max < want[0] {
				shape := map[string]string{"open": "conn -> state (or (conn, req) -> state)", "message": "(conn, msg, state) -> state", "close": "(conn, state) -> nil"}[k]
				bad = NewFailure("http.serve: %s of WebSocket route %s must be %s", k, path, shape)
				return
			}
			switch k {
			case "open":
				route.open = f
			case "message":
				route.message = f
			case "close":
				route.close = f
			}
		})
		if bad == nil && route.message == nil {
			bad = NewFailure("http.serve: WebSocket route %s needs a message function", path)
		}
		out[path] = route
	})
	return out, bad
}

// serveWS runs one WebSocket connection: open, then message for each
// message in order, then close. Each call is its own task.
func (s *server) serveWS(w http.ResponseWriter, r *http.Request, id string, route wsRoute) int {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(426)
		fmt.Fprint(w, "this path takes WebSocket connections")
		return 426
	}
	root := s.root
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return 400
	}
	c.SetReadLimit(s.maxBody)
	h := root.newHandle("ws", &wsConn{c: c, server: true})
	wc := h.State.(*wsConn)
	s.track(h, true)
	defer s.track(h, false)

	call := func(f *VFunc, args ...Value) (Value, bool) {
		ctx, cancel := context.WithTimeout(s.base, s.timeout)
		defer cancel()
		t := root.Fork()
		t.ctx, t.reqID = ctx, id
		t.OnPause, t.Step, t.Trace = nil, nil, nil
		v, err := t.apply(f, args, nil, At{}, "", root.Globals)
		if err == nil {
			if f, ok := v.(*VFailure); ok {
				msg := f.Msg
				if f.Line > 0 {
					msg += fmt.Sprintf(" (at line %d, col %d)", f.Line, f.Col)
				}
				err = errors.New(msg)
			}
		}
		if err != nil {
			var ce *cancelError
			if !errors.As(err, &ce) || s.base.Err() == nil {
				root.logLine(root.prefixed(id, fmt.Sprintf("WebSocket %s: %v", r.URL.Path, err)))
			}
			return nil, false
		}
		return v, true
	}

	var state Value = VNil{}
	ok := true
	if route.open != nil {
		args := []Value{h}
		if _, max := route.open.Arity(); max >= 2 {
			args = append(args, requestRecord(r, id, nil))
		}
		state, ok = call(route.open, args...)
		if !ok {
			state = VNil{}
		}
	}
	for ok && !wc.isClosed() {
		typ, data, err := c.Read(s.base)
		if err != nil {
			break
		}
		if typ != websocket.MessageText {
			root.logLine(root.prefixed(id, fmt.Sprintf("WebSocket %s: a binary message arrived, which Slopp can't read yet", r.URL.Path)))
			ok = false
			break
		}
		next, good := call(route.message, h, VString(data), state)
		if !good {
			ok = false
			break
		}
		state = next
	}
	if ok {
		wc.shut(h, websocket.StatusNormalClosure, "")
	} else {
		wc.shut(h, websocket.StatusInternalError, "internal error")
	}
	if route.close != nil {
		call(route.close, h, state)
	}
	return 101
}

// track registers live server connections so stop can close them.
func (s *server) track(h *VHandle, add bool) {
	s.connMu.Lock()
	defer s.connMu.Unlock()
	if add {
		if s.conns == nil {
			s.conns = map[*VHandle]bool{}
		}
		s.conns[h] = true
	} else {
		delete(s.conns, h)
	}
}

// closeConns closes every WebSocket connection (server stopping).
func (s *server) closeConns() {
	s.connMu.Lock()
	conns := make([]*VHandle, 0, len(s.conns))
	for h := range s.conns {
		conns = append(conns, h)
	}
	s.connMu.Unlock()
	for _, h := range conns {
		h.State.(*wsConn).shut(h, websocket.StatusGoingAway, "server stopping")
	}
}
