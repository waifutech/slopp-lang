package slopp

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Serving defaults (serve options override them).
const (
	DefaultMaxBody     = 1_000_000
	DefaultReqTimeout  = 30 * time.Second
	DefaultMaxRequests = 100
	DrainTimeout       = 10 * time.Second
)

// server is the state behind a <server n> handle.
type server struct {
	root     *Interp // requests run as forks of it
	handler  *VFunc  // nil: only WebSocket routes
	ws       map[string]wsRoute
	connMu   sync.Mutex
	conns    map[*VHandle]bool // live WebSocket connections
	wsWG     sync.WaitGroup
	addr     string // what @http.address reports
	maxBody  int64
	timeout  time.Duration
	sem      chan struct{}
	srv      *http.Server // nil in fixture mode
	base     context.Context
	cancel   context.CancelFunc
	stopping sync.Once
	stopped  atomic.Bool
	done     chan struct{} // closed when stopped and drained
}

// httpServe is @http.serve(port, handler, options).
func (it *Interp) httpServe(c *Ctx, scopes []string, a []Value) (Value, error) {
	port, fl := wantInt("@http.serve", a[0])
	if fl != nil {
		return fl, nil
	}
	addr := ""
	for _, s := range scopes {
		if sa, sp, err := parseBindAddr(s); err == nil && sp == port {
			addr = sa
			break
		}
	}
	if addr == "" {
		return NewFailure("http.serve: port %d is not granted (grant http.serve:%d)", port, port), nil
	}
	h, ws, fl := serveHandler(a[1])
	if fl != nil {
		return fl, nil
	}
	// Handlers run on other goroutines while this task may still bind names.
	c.Env.share()
	if h != nil && h.Env != nil {
		h.Env.share()
	}
	for _, r := range ws {
		for _, f := range []*VFunc{r.open, r.message, r.close} {
			if f != nil && f.Env != nil {
				f.Env.share()
			}
		}
	}
	s := &server{root: it, handler: h, ws: ws, maxBody: DefaultMaxBody, timeout: DefaultReqTimeout, done: make(chan struct{})}
	maxReq := DefaultMaxRequests
	if len(a) == 3 {
		opts, fl := wantRec("@http.serve", a[2])
		if fl != nil {
			return fl, nil
		}
		var bad *VFailure
		opts.each(func(k string, v Value) {
			if bad != nil {
				return
			}
			switch k {
			case "max_body", "max_requests":
				n, ok := asFloat(v)
				if !ok || float64(n) != math.Trunc(float64(n)) || n < 1 || n > 1e15 {
					bad = NewFailure("http.serve needs %s as a positive whole number", k)
				} else if k == "max_body" {
					s.maxBody = int64(n)
				} else {
					maxReq = int(n)
				}
			case "timeout":
				d, fl := optSeconds("http.serve", k, v)
				if fl != nil || d == 0 {
					bad = NewFailure("http.serve needs timeout as a positive number of seconds")
				}
				s.timeout = d
			default:
				bad = NewFailure("http.serve: unknown option %s (use max_body, timeout, max_requests)", k)
			}
		})
		if bad != nil {
			return bad, nil
		}
	}
	s.sem = make(chan struct{}, maxReq)
	s.base, s.cancel = context.WithCancel(context.Background())

	sh := it.shared
	if it.ServeRequests != "" {
		s.addr = addr // fixture mode: no port is opened
	} else {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			s.cancel()
			return NewFailure("http.serve: cannot listen on %s: %v", addr, unwrapNetErr(err)), nil
		}
		s.addr = ln.Addr().String()
		s.srv = &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second,
			IdleTimeout: 60 * time.Second, ErrorLog: nil}
		go s.srv.Serve(ln)
		where := "this computer only; to accept other computers, grant http.serve:0.0.0.0:" + strconv.Itoa(port)
		if host, _, _ := net.SplitHostPort(addr); host != "127.0.0.1" && host != "localhost" && host != "::1" {
			where = "reachable from other computers"
		}
		it.logLine(fmt.Sprintf("serving http://%s (%s); Ctrl-C to stop", s.addr, where))
	}
	hd := it.newHandle("server", s)
	sh.mu.Lock()
	sh.servers = append(sh.servers, hd)
	sh.mu.Unlock()
	return hd, nil
}

func unwrapNetErr(err error) error {
	var op *net.OpError
	if errors.As(err, &op) && op.Err != nil {
		return op.Err
	}
	return err
}

// serveHandler accepts a function, or {http: f, ws: {"/path": {open, message, close}}}
// (either part may be missing).
func serveHandler(v Value) (*VFunc, map[string]wsRoute, *VFailure) {
	var ws map[string]wsRoute
	if r, ok := v.(*VRecord); ok {
		for _, k := range r.Keys() {
			if k != "http" && k != "ws" {
				return nil, nil, NewFailure("http.serve: unknown handler part %s (use http, ws)", k)
			}
		}
		if wv, ok := r.Get("ws"); ok {
			var fl *VFailure
			if ws, fl = wsRoutes(wv); fl != nil {
				return nil, nil, fl
			}
		}
		hv, ok := r.Get("http")
		if !ok {
			if ws == nil {
				return nil, nil, NewFailure("http.serve needs a handler: a function, or {http, ws}")
			}
			return nil, ws, nil
		}
		v = hv
	}
	f, ok := v.(*VFunc)
	if !ok {
		return nil, nil, NewFailure("http.serve needs a handler: a function that takes the request, got %s", article(v))
	}
	if min, max := f.Arity(); min > 1 || max < 1 {
		return nil, nil, NewFailure("http.serve needs a handler that takes one argument, the request")
	}
	return f, ws, nil
}

// stop stops accepting requests, lets those in flight finish for up to
// DrainTimeout, then cancels them. It returns at once.
func (s *server) stop() {
	s.stopping.Do(func() {
		s.stopped.Store(true)
		go func() {
			deadline := time.Now().Add(DrainTimeout)
			s.closeConns() // WebSocket clients get "going away"; their close functions still run
			if s.srv != nil {
				ctx, cancel := context.WithDeadline(context.Background(), deadline)
				s.srv.Shutdown(ctx)
				cancel()
			}
			wsDone := make(chan struct{})
			go func() { s.wsWG.Wait(); close(wsDone) }()
			select {
			case <-wsDone:
			case <-time.After(time.Until(deadline)):
			}
			s.cancel()
			close(s.done)
		}()
	})
}

func serverArg(op string, v Value) (*server, *VFailure) {
	h, fl := wantHandle(op, "server", "@http.serve", v)
	if fl != nil {
		return nil, fl
	}
	return h.State.(*server), nil
}

var serverOps = map[string]handleOpDef{
	"http.stop": {1, 1, pureFn(func(_ *Ctx, a []Value) Value {
		s, fl := serverArg("http.stop", a[0])
		if fl != nil {
			return fl
		}
		s.stop()
		return VNil{}
	})},
	"http.address": {1, 1, pureFn(func(_ *Ctx, a []Value) Value {
		s, fl := serverArg("http.address", a[0])
		if fl != nil {
			return fl
		}
		if s.stopped.Load() {
			return NewFailure("server %d is stopped", a[0].(*VHandle).N)
		}
		return VString(s.addr)
	})},
}

// ServeHTTP runs one request as its own task.
func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	root := s.root
	id := root.nextRequestID()
	status := s.handle(w, r, id)
	if root.AccessLog {
		root.logLine(root.prefixed(id, fmt.Sprintf("%s %s %d %dms", r.Method, r.URL.RequestURI(), status, time.Since(start).Milliseconds())))
	}
}

func (s *server) handle(w http.ResponseWriter, r *http.Request, id string) int {
	root := s.root
	plain := func(status int, msg string) int {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(status)
		io.WriteString(w, msg)
		return status
	}
	if route, ok := s.ws[r.URL.Path]; ok {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			return plain(426, "websocket upgrade required")
		}
		if s.stopped.Load() {
			return plain(503, "server stopping")
		}
		s.wsWG.Add(1)
		defer s.wsWG.Done()
		return s.serveWS(w, r, id, route)
	}
	if s.handler == nil {
		return plain(404, "not found")
	}
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	default:
		return plain(503, "server busy")
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.maxBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return plain(413, "request body too large")
		}
		return plain(400, "cannot read the request body")
	}
	if !utf8.Valid(body) {
		return plain(400, "the request body is not valid UTF-8 text")
	}
	req := requestRecord(r, id, body)

	ctx, cancel := context.WithTimeout(s.base, s.timeout)
	defer cancel()
	t := root.Fork()
	t.ctx, t.reqID = ctx, id
	t.OnPause, t.Step, t.Trace = nil, nil, nil
	v, err := t.apply(s.handler, []Value{req}, nil, At{}, "", root.Globals)
	fail := func(msg string) int {
		root.logLine(root.prefixed(id, fmt.Sprintf("500 %s %s: %s", r.Method, r.URL.Path, msg)))
		return plain(500, "internal server error")
	}
	if err != nil {
		var ce *cancelError
		var ex *ExitError
		switch {
		case errors.As(err, &ce) && ctx.Err() == context.DeadlineExceeded && s.base.Err() == nil:
			root.logLine(root.prefixed(id, fmt.Sprintf("503 %s %s: timed out after %s", r.Method, r.URL.Path, s.timeout)))
			return plain(503, "request timed out")
		case errors.As(err, &ce):
			return plain(503, "server stopping")
		case errors.As(err, &ex):
			return fail("@exit can't end the program from a request; use @http.stop(server)")
		}
		return fail(err.Error())
	}
	if f, ok := v.(*VFailure); ok {
		msg := f.Msg
		if f.Line > 0 {
			msg += fmt.Sprintf(" (at line %d, col %d)", f.Line, f.Col)
		}
		return fail(msg)
	}
	status, headers, text, fl := responseParts(v)
	if fl != nil {
		return fail(fl.Msg)
	}
	for k, val := range headers {
		w.Header().Set(k, val)
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	w.WriteHeader(status)
	io.WriteString(w, text)
	return status
}

// responseParts reads a handler's result: text (a 200) or
// {status, headers, body}, each optional.
func responseParts(v Value) (int, map[string]string, string, *VFailure) {
	switch x := v.(type) {
	case VString:
		return 200, nil, string(x), nil
	case *VRecord:
		status, headers, text := 200, map[string]string{}, ""
		var bad *VFailure
		x.each(func(k string, fv Value) {
			if bad != nil {
				return
			}
			switch k {
			case "status":
				n, ok := asFloat(fv)
				if !ok || float64(n) != math.Trunc(float64(n)) || n < 100 || n > 599 {
					bad = NewFailure("the response status must be a whole number from 100 to 599, got %s", ToString(fv))
					return
				}
				status = int(n)
			case "headers":
				hr, ok := fv.(*VRecord)
				if !ok {
					bad = NewFailure("the response headers must be a record of text, got %s", article(fv))
					return
				}
				hr.each(func(hk string, hv Value) {
					s, ok := hv.(VString)
					if !ok && bad == nil {
						bad = NewFailure("the response header %s must be text, got %s", hk, article(hv))
					}
					headers[hk] = string(s)
				})
			case "body":
				s, ok := fv.(VString)
				if !ok {
					bad = NewFailure("the response body must be text (use @json.encode for data), got %s", article(fv))
					return
				}
				text = string(s)
			default:
				bad = NewFailure("the response has an unknown field %s (use status, headers, body)", k)
			}
		})
		return status, headers, text, bad
	}
	return 0, nil, "", NewFailure("a handler must return text or {status, headers, body}, got %s", article(v))
}

// requestRecord builds {id, method, path, query, raw_query, headers, body, remote, params}.
func requestRecord(r *http.Request, id string, body []byte) Value {
	hk := []string{"host"}
	vals := map[string]string{"host": r.Host}
	for k, v := range r.Header {
		lk := strings.ToLower(k)
		if lk == "host" {
			continue
		}
		hk = append(hk, lk)
		vals[lk] = strings.Join(v, ", ")
	}
	sort.Strings(hk)
	headers := &VRecord{}
	for _, k := range hk {
		headers = headers.Set(k, VString(vals[k]))
	}
	return NewRecord(
		[]string{"id", "method", "path", "query", "raw_query", "headers", "body", "remote", "params"},
		[]Value{VString(id), VString(strings.ToUpper(r.Method)), VString(r.URL.Path), parseQuery(r.URL.RawQuery),
			VString(r.URL.RawQuery), headers, VString(body), VString(r.RemoteAddr), &VRecord{}})
}

// parseQuery follows std:query: "+" is a space, %XX escapes are decoded,
// a name without "=" has the value "", a repeated name gives a list.
func parseQuery(raw string) Value {
	out := &VRecord{}
	for _, p := range strings.Split(raw, "&") {
		if p == "" {
			continue
		}
		k, v, _ := strings.Cut(p, "=")
		k, v = unescapeQuery(k), unescapeQuery(v)
		switch old, ok := out.Get(k); {
		case !ok:
			out = out.Set(k, VString(v))
		case isList(old):
			out = out.Set(k, old.(*VList).Append(VString(v)))
		default:
			out = out.Set(k, NewList([]Value{old, VString(v)}))
		}
	}
	return out
}

func isList(v Value) bool { _, ok := v.(*VList); return ok }

func unescapeQuery(s string) string {
	if u, err := url.QueryUnescape(s); err == nil {
		return u
	}
	return s
}

func (it *Interp) nextRequestID() string {
	return "r" + strconv.FormatInt(it.shared.reqSeq.Add(1), 10)
}

// prefixed puts the request id in front of each line, unless --log=plain.
func (it *Interp) prefixed(id, s string) string {
	if id == "" || it.PlainLog {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = "[" + id + "] " + l
	}
	return strings.Join(lines, "\n")
}

// logLine writes one line to the log (stderr), whole.
// errLine writes one whole line to stderr (or ErrOut), like @print but for the error stream.
func (it *Interp) errLine(s string) {
	sh := it.shared
	sh.outMu.Lock()
	defer sh.outMu.Unlock()
	if it.ErrOut != nil {
		it.ErrOut(s)
		return
	}
	fmt.Fprintln(os.Stderr, s)
}

// rawWrite writes exact text (no added newline) for @print {newline: false}.
func (it *Interp) rawWrite(s string, stderr bool) {
	sh := it.shared
	sh.outMu.Lock()
	defer sh.outMu.Unlock()
	if stderr {
		if it.RawErr != nil {
			it.RawErr(s)
			return
		}
		if it.ErrOut != nil {
			it.ErrOut(s)
			return
		}
		os.Stderr.WriteString(s)
		return
	}
	if it.RawOut != nil {
		it.RawOut(s)
		return
	}
	it.Out(s)
}

func (it *Interp) logLine(s string) {
	sh := it.shared
	sh.outMu.Lock()
	defer sh.outMu.Unlock()
	if it.Log != nil {
		it.Log(s)
	} else {
		fmt.Fprintln(os.Stderr, s)
	}
}

func (it *Interp) liveServers() []*server {
	sh := it.shared
	sh.mu.Lock()
	defer sh.mu.Unlock()
	var out []*server
	for _, h := range sh.servers {
		s := h.State.(*server)
		select {
		case <-s.done:
		default:
			out = append(out, s)
		}
	}
	return out
}

// WaitServers blocks while any server is running. The first Ctrl-C stops
// them all (draining requests for up to DrainTimeout); a second one
// returns at once. It returns the exit code: 0, or 130 after Ctrl-C.
func (it *Interp) WaitServers() int {
	if len(it.liveServers()) == 0 {
		return 0
	}
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	code := 0
	for {
		live := it.liveServers()
		if len(live) == 0 {
			return code
		}
		select {
		case <-live[0].done:
		case <-sig:
			if code == 130 {
				return 130
			}
			code = 130
			it.logLine("stopping: finishing requests in flight (Ctrl-C again to quit now)")
			for _, s := range live {
				s.stop()
			}
		}
	}
}

// RunServeRequests is fixture mode: after the script ran, it sends each
// request in the file to the first server, one at a time, and prints the
// responses. No port is opened.
func (it *Interp) RunServeRequests(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	live := it.liveServers()
	if len(live) == 0 {
		return fmt.Errorf("%s: no server was started to send the requests to", path)
	}
	s := live[0]
	for _, block := range splitRequests(string(data)) {
		r, err := fixtureRequest(block)
		if err != nil {
			return fmt.Errorf("%s: %v", path, err)
		}
		it.Out("> " + r.Method + " " + r.URL.RequestURI())
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, r)
		res := rec.Result()
		it.Out("< " + strconv.Itoa(res.StatusCode))
		var names []string
		for k := range res.Header {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			it.Out("< " + strings.ToLower(k) + ": " + strings.Join(res.Header[k], ", "))
		}
		if b := rec.Body.String(); b != "" {
			it.Out(strings.TrimSuffix(b, "\n"))
		}
	}
	for _, s := range it.liveServers() {
		s.stop()
		<-s.done
	}
	return nil
}

// splitRequests splits a requests file on lines that are exactly "---".
func splitRequests(src string) []string {
	var blocks []string
	var cur []string
	flush := func() {
		if b := strings.TrimSpace(strings.Join(cur, "\n")); b != "" {
			blocks = append(blocks, strings.Join(cur, "\n"))
		}
		cur = nil
	}
	for _, l := range strings.Split(src, "\n") {
		if strings.TrimRight(l, "\r") == "---" {
			flush()
			continue
		}
		cur = append(cur, l)
	}
	flush()
	return blocks
}

// fixtureRequest parses "METHOD /target", header lines, a blank line and
// the body (its final newline dropped).
func fixtureRequest(block string) (*http.Request, error) {
	sc := bufio.NewScanner(strings.NewReader(strings.TrimLeft(block, "\n")))
	sc.Buffer(make([]byte, 64*1024), 16<<20)
	if !sc.Scan() {
		return nil, errors.New("empty request")
	}
	method, target, ok := strings.Cut(strings.TrimSpace(sc.Text()), " ")
	if !ok || !strings.HasPrefix(target, "/") {
		return nil, fmt.Errorf("a request starts with \"METHOD /path\", got %q", sc.Text())
	}
	headers := http.Header{}
	for sc.Scan() {
		l := sc.Text()
		if strings.TrimSpace(l) == "" {
			break
		}
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			return nil, fmt.Errorf("a header line is \"name: value\", got %q", l)
		}
		headers.Add(strings.TrimSpace(k), strings.TrimSpace(v))
	}
	var body []string
	for sc.Scan() {
		body = append(body, sc.Text())
	}
	r := httptest.NewRequest(method, target, strings.NewReader(strings.Join(body, "\n")))
	for k, v := range headers {
		r.Header[k] = v
	}
	r.RemoteAddr = "127.0.0.1:40000"
	r.Host = "localhost"
	return r, nil
}
