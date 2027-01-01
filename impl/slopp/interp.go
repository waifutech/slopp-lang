package slopp

import (
	"bufio"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// TraceEvent is passed to Interp.Trace on every evaluation and application.
type TraceEvent struct {
	Kind      string // "eval" or "apply"
	Line, Col int
	Env       *Env
	Name      string // function name for "apply"
}

// Interp holds the global scope, budgets and host hooks.
type Interp struct {
	Globals  *Env
	Out      func(string)
	RawOut   func(string) // exact write for @print(x, {newline: false}); nil falls back to Out
	ErrOut   func(string) // stderr writer for @print(x, {stderr: true}); nil writes to os.Stderr
	RawErr   func(string) // exact stderr write for @print(x, {newline: false, stderr: true})
	In       *bufio.Reader
	Args     []string
	MaxSteps int
	MaxDepth int

	// Debugging seams. OnPause is called by @debug.pause() and by
	// breakpoints; the CLI opens the debug prompt there.
	Trace   func(TraceEvent)
	Step    func() error
	OnPause func(p *Pause)

	// AllowPrivateHTTP disables @http's private-address block (tests only).
	AllowPrivateHTTP bool
	// Test seams for the shared network policy (tests only).
	TestNetResolver func(ctx context.Context, host string) ([]net.IP, error)
	TestNetDial     func(ctx context.Context, addr string) (net.Conn, error)
	TestTLSRoots    *x509.CertPool

	// ScriptPath is the file given to RunSource ("" for -e or the REPL); @script() reads it.
	ScriptPath string

	// ImportRoot is the folder bare import names load from ("" = none).
	// ImportCaps is what @import(path) passes by default: "all" (or ""),
	// "safe" or "none".
	ImportRoot string
	ImportCaps string

	// Done, when closed, ends a running @sleep (host cancellation).
	// SleepInterrupt makes Ctrl-C end a @sleep with exit code 130 (CLI).
	Done           <-chan struct{}
	SleepInterrupt bool

	// Serving. ServeRequests is a requests file for fixture mode (no port
	// is opened; see RunServeRequests). PlainLog drops the [r12] request
	// prefixes; AccessLog logs one line per request. Log writes a line to
	// the log (stderr when nil).
	ServeRequests string
	PlainLog      bool
	AccessLog     bool
	Log           func(string)

	// shared is the state every task of this interpreter shares (the
	// import cache, breakpoints, handle numbering); see Fork.
	shared *interpShared
	ops    map[string]*VFunc // operator functions, read-only after setup

	// Per-task state: a fork gets its own.
	ctx          context.Context // cancellation (host, @timeout)
	reqID        string          // the request this task serves ("r12"), for output
	pool         *atomic.Int64   // steps left, shared with @parallel items (nil: use MaxSteps)
	flushed      int             // steps already taken from pool
	steps, depth int
	lineHits     map[int]int
	stack        []Frame
	importing    map[string]bool
	failedVia    string
	inPause      bool
	lastLine     int
	lastFile     string
}

// interpShared is the part of an interpreter its tasks share. mu guards
// everything except the import cache, which has its own lock.
type interpShared struct {
	mu           sync.Mutex
	handleSeq    map[string]int
	handleFns    map[string]*VFunc
	stdImport    *VFunc                  // import limited to std:, for ImportCaps "safe"
	defaultStore *VHandle                // @store.default()
	breakpoints  map[string]map[int]bool // file -> lines
	hasBreaks    atomic.Bool

	importMu    sync.Mutex
	importCache map[string]importEntry
	importRuns  map[string]*importRun // in progress: other tasks wait

	// Remote packages: slopp.lock next to the entry script and the git
	// fetch/unpack cache. pkgMu guards the lock state and git work.
	entryDir string
	locked   bool
	pkgMu    sync.Mutex
	lockSt   *lockState

	outMu sync.Mutex // one @print line at a time

	servers []*VHandle
	procs   []*VHandle
	streams map[*VHandle]*streamMeta
	reqSeq  atomic.Int64

	// One pooled HTTP transport per kind (plain, and no-gzip for byte-exact
	// ops). Shared across calls so keep-alive connections are reused, never
	// leaked; closed at the end of a run.
	httpMu     sync.Mutex
	httpTr     *http.Transport
	httpTrNoGz *http.Transport

	tempMu   sync.Mutex
	tempDirs []tempDirRec
}

func (sh *interpShared) tempScopes() []string {
	sh.tempMu.Lock()
	defer sh.tempMu.Unlock()
	out := make([]string, 0, len(sh.tempDirs))
	for _, d := range sh.tempDirs {
		out = append(out, d.path)
	}
	return out
}

func (it *Interp) cleanupTempDirs() {
	sh := it.shared
	sh.tempMu.Lock()
	dirs := sh.tempDirs
	sh.tempDirs = nil
	sh.tempMu.Unlock()
	for _, d := range dirs {
		if !d.keep {
			_ = os.RemoveAll(d.path)
		}
	}
}

// importRun is a module run in progress; done is closed when v/err are set.
type importRun struct {
	done chan struct{}
	v    Value
	err  error
}

// Fork returns a new task of this interpreter: it shares the globals,
// configuration, import cache, breakpoints and handle numbering, and has
// its own budgets, call stack and cancellation. Values are immutable, so
// a fork may run at the same time as the interpreter it came from.
func (it *Interp) Fork() *Interp {
	return &Interp{
		Globals: it.Globals, Out: it.Out, RawOut: it.RawOut, ErrOut: it.ErrOut, RawErr: it.RawErr, In: it.In, Args: it.Args,
		MaxSteps: it.MaxSteps, MaxDepth: it.MaxDepth,
		Trace: it.Trace, Step: it.Step, OnPause: it.OnPause,
		AllowPrivateHTTP: it.AllowPrivateHTTP, TestNetResolver: it.TestNetResolver, TestNetDial: it.TestNetDial, TestTLSRoots: it.TestTLSRoots,
		ImportRoot: it.ImportRoot, ImportCaps: it.ImportCaps,
		Done: it.Done, SleepInterrupt: it.SleepInterrupt,
		ServeRequests: it.ServeRequests, PlainLog: it.PlainLog, AccessLog: it.AccessLog, Log: it.Log,
		reqID:  it.reqID,
		shared: it.shared, ops: it.ops,
		ctx:       it.taskCtx(),
		lineHits:  map[int]int{},
		importing: map[string]bool{},
	}
}

// WithContext makes ctx this task's cancellation context: when it ends,
// the task stops with "stopped by the host".
func (it *Interp) WithContext(ctx context.Context) *Interp {
	it.ctx = ctx
	return it
}

func (it *Interp) taskCtx() context.Context {
	if it.ctx == nil {
		return context.Background()
	}
	return it.ctx
}

// CallFunction calls fn as a new task under ctx. It is safe to call from
// several goroutines at once. A failure is returned as a value; a host
// stop or budget overrun as an error.
func (it *Interp) CallFunction(ctx context.Context, fn *VFunc, args ...Value) (Value, error) {
	t := it.Fork()
	t.ctx = ctx
	v, err := t.apply(fn, args, nil, At{}, "", it.Globals)
	return v, hostStop(err)
}

// cancelError unwinds a task whose context ended. @timeout turns it into a
// failure; anywhere else it becomes a host stop (hostStop).
type cancelError struct{}

func (*cancelError) Error() string { return "stopped by the host" }

// hostStop turns a cancellation that reached the host into a StopError.
func hostStop(err error) error {
	var ce *cancelError
	if errors.As(err, &ce) {
		return &StopError{F: NewFailure("stopped by the host")}
	}
	return err
}

// charge moves the steps taken since the last charge from the shared
// pool (@parallel items and their caller). Without a pool only the
// per-task MaxSteps check in tick applies.
func (it *Interp) charge(pos At) error {
	n := it.steps - it.flushed
	it.flushed = it.steps
	if it.pool != nil && it.pool.Add(-int64(n)) < 0 {
		return &SloppError{Kind: "runtime", Msg: "step budget exceeded", Line: pos.Line, Col: pos.Col, Detail: it.hottest()}
	}
	return nil
}

// cancelled reports whether the task must stop: the host closed Done or
// the task's context ended.
func (it *Interp) cancelled() error {
	if it.Done != nil {
		select {
		case <-it.Done:
			return &cancelError{}
		default:
		}
	}
	if it.ctx != nil && it.ctx.Err() != nil {
		return &cancelError{}
	}
	return nil
}

// Ctx is a native function's view of its call.
type Ctx struct {
	It   *Interp
	At   At
	Name string
	Env  *Env
}

// Call applies a function value from a native (e.g. map's callback).
func (c *Ctx) Call(fn *VFunc, args ...Value) (Value, error) {
	return c.It.apply(fn, args, nil, c.At, c.Name, c.Env)
}

// NewInterp returns an interpreter with the builtins installed.
func NewInterp(maxSteps, maxDepth int) *Interp {
	it := &Interp{
		Globals:   NewEnv(nil),
		Out:       func(s string) { fmt.Println(s) },
		In:        bufio.NewReader(os.Stdin),
		MaxSteps:  maxSteps,
		MaxDepth:  maxDepth,
		lineHits:  map[int]int{},
		ops:       map[string]*VFunc{},
		importing: map[string]bool{},
		shared: &interpShared{
			handleSeq:   map[string]int{},
			handleFns:   map[string]*VFunc{},
			importCache: map[string]importEntry{},
			importRuns:  map[string]*importRun{},
		},
	}
	installBuiltins(it)
	return it
}

// ResetBudgets zeroes the step counter (the REPL calls it per entry).
func (it *Interp) ResetBudgets() {
	it.steps = 0
	it.lineHits = map[int]int{}
}

// RunSource parses, checks and runs a program with the given capability
// table. file is the script path (for @import), or "".
func (it *Interp) RunSource(src string, caps map[string]Value, file string) (Value, error) {
	it.ScriptPath = file
	defer it.closeHTTPIdle()
	if it.shared.entryDir == "" {
		if file != "" {
			if abs, err := filepath.Abs(file); err == nil {
				it.shared.entryDir = filepath.Dir(abs)
			}
		} else if wd, err := os.Getwd(); err == nil {
			it.shared.entryDir = wd
		}
	}
	stmts, err := Parse(src)
	if err != nil {
		return nil, err
	}
	env := newProgramEnv(it.Globals, caps, file)
	if err := it.Check(stmts, env); err != nil {
		return nil, err
	}
	v, failed, err := it.evalStmts(stmts, env)
	if err != nil {
		it.killAttachedProcs()
		if len(it.shared.servers) == 0 {
			it.finishStreams(false)
		}
		it.cleanupTempDirs()
		return nil, hostStop(err)
	}
	if failed != nil {
		it.killAttachedProcs()
		it.finishStreams(false)
		it.cleanupTempDirs()
		return nil, &StopError{F: failed, Name: it.failedVia}
	}
	if len(it.shared.servers) == 0 {
		it.killAttachedProcs()
		if serr := it.finishStreams(true); serr != nil {
			it.cleanupTempDirs()
			return nil, serr
		}
		if perr := it.procErrors(); perr != nil {
			it.cleanupTempDirs()
			return nil, perr
		}
		it.cleanupTempDirs()
	} else {
		it.killAttachedProcs()
	}
	return v, nil
}

// missingNameMsg is the failure text for a field or key read from a record
// that has no such key: it suggests the closest field when there is one,
// then lists the fields the record does have.
func missingNameMsg(noun, name string, keys []string) string {
	list := "[]"
	if len(keys) > 0 {
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = string(jsonString(k))
		}
		list = "[" + strings.Join(parts, ", ") + "]"
	}
	if best := closestName(name, keys); best != "" {
		return fmt.Sprintf("no %s %q in record; did you mean %q? it has: %s", noun, name, best, list)
	}
	return fmt.Sprintf("no %s %q in record; it has: %s", noun, name, list)
}

// closestName returns the key closest to name by edit distance, if it is
// close enough to be a plausible typo (distance <= 2).
func closestName(name string, keys []string) string {
	if len(name) < 3 {
		return "" // too short to tell a typo from a different field
	}
	best, bestD := "", 3
	for _, k := range keys {
		d := editDistance(name, k)
		if d >= bestD {
			continue
		}
		// one edit is always a plausible typo; two edits only on longer names
		if d == 1 || (d == 2 && len(name) >= 5) {
			best, bestD = k, d
		}
	}
	return best
}

// failedThrough finds a name in e bound to the failure f.
func failedThrough(e Expr, env *Env, f *VFailure) string {
	switch x := e.(type) {
	case *Ident:
		if v, ok := env.Lookup(x.Name); ok && v == Value(f) {
			return x.Name
		}
	case *Call:
		for _, a := range append([]Expr{x.Fn}, x.Args...) {
			if n := failedThrough(a, env, f); n != "" {
				return n
			}
		}
	case *Field:
		return failedThrough(x.Obj, env, f)
	case *Index:
		if n := failedThrough(x.Obj, env, f); n != "" {
			return n
		}
		return failedThrough(x.Key, env, f)
	case *InterpStr:
		for _, p := range x.Parts {
			if n := failedThrough(p, env, f); n != "" {
				return n
			}
		}
	case *Return:
		return failedThrough(x.Value, env, f)
	}
	return ""
}

func (it *Interp) failAt(pos At, format string, args ...interface{}) *VFailure {
	return &VFailure{Msg: fmt.Sprintf(format, args...), Line: pos.Line, Col: pos.Col, Stack: it.stackCopy()}
}

func (it *Interp) stackCopy() []Frame {
	return append([]Frame(nil), it.stack...)
}

func (it *Interp) caller() string {
	if len(it.stack) == 0 {
		return ""
	}
	if n := it.stack[len(it.stack)-1].Func; n != "" {
		return n
	}
	return "a function"
}

func (it *Interp) tick(e Expr, env *Env) error {
	it.steps++
	pos := e.Pos()
	it.lineHits[pos.Line]++
	if it.MaxSteps > 0 && it.steps > it.MaxSteps {
		return &SloppError{Kind: "runtime", Msg: "step budget exceeded", Line: pos.Line, Col: pos.Col, Detail: it.hottest()}
	}
	if it.steps-it.flushed >= 64 {
		if err := it.charge(pos); err != nil {
			return err
		}
		if err := it.cancelled(); err != nil {
			return err
		}
	}
	if it.Step != nil {
		if err := it.Step(); err != nil {
			return err
		}
	}
	if it.Trace != nil {
		it.Trace(TraceEvent{Kind: "eval", Line: pos.Line, Col: pos.Col, Env: env})
	}
	if it.shared.hasBreaks.Load() && !it.inPause {
		// A breakpoint pauses on each arrival at its line.
		file := env.rootInfo().file
		if (pos.Line != it.lastLine || file != it.lastFile) && it.shared.isBreakpoint(file, pos.Line) {
			it.lastLine, it.lastFile = pos.Line, file
			it.pauseAt(pos, env, "breakpoint")
		}
		it.lastLine, it.lastFile = pos.Line, file
	}
	return nil
}

func (it *Interp) hottest() string {
	type lc struct{ line, n int }
	var all []lc
	for l, n := range it.lineHits {
		all = append(all, lc{l, n})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].n > all[j].n || (all[i].n == all[j].n && all[i].line < all[j].line) })
	if len(all) > 3 {
		all = all[:3]
	}
	var parts []string
	for _, x := range all {
		parts = append(parts, fmt.Sprintf("line %d (%d steps)", x.line, x.n))
	}
	return "most-run lines: " + strings.Join(parts, ", ")
}

// evalStmts runs a statement list in env. A failed expression statement or
// destructure stops it and is returned as failed.
func (it *Interp) evalStmts(stmts []Expr, env *Env) (last Value, failed *VFailure, err error) {
	for _, st := range stmts {
		switch s := st.(type) {
		case *Binding:
			env.declare(s.Name)
		case *Destructure:
			for _, f := range s.Fields {
				if f.Name != "_" {
					env.declare(f.Name)
				}
			}
			if s.Rest != "" {
				env.declare(s.Rest)
			}
			for _, n := range s.AllNames {
				env.declare(n)
			}
		}
	}
	last = VNil{}
	for _, st := range stmts {
		switch s := st.(type) {
		case *Binding:
			v, err := it.eval(s.Value, env)
			if err != nil {
				return nil, nil, err
			}
			env.setSource(s.Name, s.Src)
			if fn, ok := v.(*VFunc); ok && fn.Bang != isBang(s.Name) {
				what := "doesn't receive failures, so the name can't end in !"
				if fn.Bang {
					what = "receives failures, so the name must end in !"
				}
				return nil, nil, &SloppError{Kind: "runtime", Line: s.Line, Col: s.Col,
					Msg: fmt.Sprintf("%s = ...: the function %s", s.Name, what)}
			}
			env.Set(s.Name, v)
			last = VNil{}
		case *Destructure:
			v, err := it.eval(s.Value, env)
			if err != nil {
				return nil, nil, err
			}
			if f, ok := v.(*VFailure); ok {
				return nil, f, nil
			}
			if s.List {
				l, ok := v.(*VList)
				if !ok {
					return nil, it.failAt(s.At, "destructuring needs a list, got %s", article(v)), nil
				}
				if l.Len() < len(s.Fields) {
					return nil, it.failAt(s.At, "%s", listShortMsg(len(s.Fields), l.Len())), nil
				}
				for i, f := range s.Fields {
					if f.Name != "_" {
						env.Set(f.Name, l.At(i))
					}
				}
				if s.Rest != "" {
					env.Set(s.Rest, l.Slice(len(s.Fields), l.Len()))
				}
				last = VNil{}
				continue
			}
			rec, ok := v.(*VRecord)
			if !ok {
				return nil, it.failAt(s.At, "destructuring needs a record, got %s", article(v)), nil
			}
			for _, f := range s.Fields {
				fv, ok := rec.Get(f.Key)
				if !ok {
					if f.Default == nil {
						return nil, it.failAt(f.At, "%s", missingNameMsg("field", f.Key, rec.Keys())), nil
					}
					dv, derr := it.eval(f.Default, env)
					if derr != nil {
						return nil, nil, derr
					}
					if df, isF := dv.(*VFailure); isF {
						return nil, df, nil
					}
					fv = dv
				}
				env.Set(f.Name, fv)
			}
			for _, n := range s.AllNames {
				fv, ok := rec.Get(n)
				if !ok {
					fv = VNil{}
				}
				env.Set(n, fv)
				env.setSource(n, s.AllSrc[n])
			}
			if s.Rest != "" {
				rest := rec
				for _, f := range s.Fields {
					rest = rest.Without(f.Key)
				}
				env.Set(s.Rest, rest)
			}
			last = VNil{}
		default:
			v, err := it.eval(st, env)
			if err != nil {
				return nil, nil, err
			}
			if f, ok := v.(*VFailure); ok {
				it.failedVia = failedThrough(st, env, f)
				return nil, f, nil
			}
			last = v
		}
	}
	return last, nil, nil
}

// Eval evaluates one expression in env (host/debugger use).
func (it *Interp) Eval(e Expr, env *Env) (Value, error) { return it.eval(e, env) }

func (it *Interp) eval(e Expr, env *Env) (Value, error) {
	if err := it.tick(e, env); err != nil {
		return nil, err
	}
	switch x := e.(type) {
	case *NumberLit:
		if x.IsInt {
			return x.Int, nil
		}
		return VNumber(x.Val), nil
	case *StringLit:
		return VString(x.Val), nil
	case *BoolLit:
		return VBool(x.Val), nil
	case *NilLit:
		return VNil{}, nil
	case *InterpStr:
		var b strings.Builder
		for _, p := range x.Parts {
			v, err := it.eval(p, env)
			if err != nil {
				return nil, err
			}
			if f, ok := v.(*VFailure); ok {
				return f, nil
			}
			if _, isB := v.(VBytes); isB {
				return NewFailure("bytes can't go into text; use bytes.to_text or bytes.to_base64"), nil
			}
			b.WriteString(ToString(v))
		}
		return VString(b.String()), nil
	case *Ident:
		v, ok := env.lookup(x.Name)
		if !ok {
			return nil, &SloppError{Kind: "runtime", Msg: "unknown name " + x.Name, Line: x.Line, Col: x.Col}
		}
		if _, undef := v.(vUndef); undef {
			return nil, &SloppError{Kind: "runtime", Msg: x.Name + " is used before defined; move its definition above this line", Line: x.Line, Col: x.Col}
		}
		return v, nil
	case *OpRef:
		return it.ops[x.Op], nil
	case *Cap:
		if v, ok := env.rootInfo().caps[x.Name]; ok {
			return v, nil
		}
		if f, ok := it.handleOp(x.Name); ok {
			return f, nil // holding the handle is the permission
		}
		if reservedNetName(x.Name) {
			return it.failAt(x.At, "capability @%s is reserved and not implemented yet", x.Name), nil
		}
		return it.failAt(x.At, "unknown capability: %s", x.Name), nil
	case *ListLit:
		elems := make([]Value, 0, len(x.Elems))
		for _, el := range x.Elems {
			if sp, ok := el.(*Spread); ok {
				v, err := it.eval(sp.X, env)
				if err != nil {
					return nil, err
				}
				switch l := v.(type) {
				case *VFailure:
					elems = append(elems, l) // stays as an element (P4)
				case *VList:
					elems = append(elems, l.Elems()...)
				default:
					return it.failAt(sp.At, "cannot spread %s into a list", article(v)), nil
				}
				continue
			}
			v, err := it.eval(el, env)
			if err != nil {
				return nil, err
			}
			elems = append(elems, v)
		}
		return NewList(elems), nil
	case *RecordLit:
		// Fast path for the common immutable-update shape `{...base, field: v}`:
		// when the first entry is the only spread, start from the base record
		// and Set overrides in order instead of rebuilding and sorting a
		// record. Semantics match the general builder (later keys win, an
		// existing key keeps its place, new keys append).
		if len(x.Vals) > 0 {
			if sp, ok := x.Vals[0].(*Spread); ok {
				onlySpread := true
				for _, v := range x.Vals[1:] {
					if _, ok := v.(*Spread); ok {
						onlySpread = false
						break
					}
				}
				if onlySpread {
					v, err := it.eval(sp.X, env)
					if err != nil {
						return nil, err
					}
					switch o := v.(type) {
					case *VFailure:
						return o, nil
					case *VRecord:
						out := o
						for i := 1; i < len(x.Vals); i++ {
							ov, err := it.eval(x.Vals[i], env)
							if err != nil {
								return nil, err
							}
							out = out.Set(x.Keys[i], ov)
						}
						return out, nil
					default:
						return it.failAt(sp.At, "cannot spread %s into a record", article(v)), nil
					}
				}
			}
		}
		r := newRecordBuilder(len(x.Keys))
		for i, k := range x.Keys {
			if sp, ok := x.Vals[i].(*Spread); ok {
				v, err := it.eval(sp.X, env)
				if err != nil {
					return nil, err
				}
				switch o := v.(type) {
				case *VFailure:
					return o, nil
				case *VRecord:
					o.each(r.set)
				default:
					return it.failAt(sp.At, "cannot spread %s into a record", article(v)), nil
				}
				continue
			}
			v, err := it.eval(x.Vals[i], env)
			if err != nil {
				return nil, err
			}
			r.set(k, v)
		}
		return r.record(), nil
	case *Block:
		v, failed, err := it.evalStmts(x.Stmts, NewEnv(env))
		if err != nil {
			return nil, err
		}
		if failed != nil {
			return failed, nil
		}
		return v, nil
	case *Lambda:
		return &VFunc{FuncInfo: x.funcInfo(), Env: env}, nil
	case *Call:
		return it.evalCall(x, env)
	case *Index:
		return it.evalIndex(x, env)
	case *Field:
		obj, err := it.eval(x.Obj, env)
		if err != nil {
			return nil, err
		}
		switch o := obj.(type) {
		case *VFailure:
			return o, nil
		case *VRecord:
			if v, ok := o.Get(x.Name); ok {
				return v, nil
			}
			return it.failAt(x.At, "%s", missingNameMsg("field", x.Name, o.Keys())), nil
		}
		what := describe(x)
		if what == "" {
			what = "." + x.Name
		}
		msg := fmt.Sprintf("%s: expected a record with %s, got %s", what, x.Name, article(obj))
		if h, ok := obj.(*VHandle); ok {
			msg = fmt.Sprintf("%s: a handle has no fields; call its operations as capabilities, e.g. %s", what, handleOpExample[h.Kind])
		}
		return it.failAt(x.At, "%s", msg), nil
	case *If:
		c, err := it.eval(x.C, env)
		if err != nil {
			return nil, err
		}
		if f, ok := c.(*VFailure); ok {
			return f, nil
		}
		b, ok := c.(VBool)
		if !ok {
			return it.failAt(x.At, "if needs true or false as its condition, got %s", article(c)), nil
		}
		if b {
			return it.eval(x.A, env)
		}
		return it.eval(x.B, env)
	case *Return:
		v, err := it.eval(x.Value, env)
		if err != nil {
			return nil, err
		}
		if _, isFail := v.(*VFailure); isFail {
			return v, nil
		}
		return nil, &returnFlow{v: v}
	case *AndOr:
		a, err := it.eval(x.A, env)
		if err != nil {
			return nil, err
		}
		if f, ok := a.(*VFailure); ok {
			return f, nil
		}
		ab, ok := a.(VBool)
		if !ok {
			return it.failAt(x.At, "%s needs true or false on both sides, got %s", x.Op, article(a)), nil
		}
		if (x.Op == "and" && !bool(ab)) || (x.Op == "or" && bool(ab)) {
			return ab, nil
		}
		b, err := it.eval(x.B, env)
		if err != nil {
			return nil, err
		}
		if f, ok := b.(*VFailure); ok {
			return f, nil
		}
		bb, ok := b.(VBool)
		if !ok {
			return it.failAt(x.At, "%s needs true or false on both sides, got %s", x.Op, article(b)), nil
		}
		return bb, nil
	case *Hole:
		return nil, &SloppError{Kind: "runtime", Msg: "_ outside a call", Line: x.Line, Col: x.Col}
	case *Binding, *Destructure:
		_, failed, err := it.evalStmts([]Expr{e}, env)
		if err != nil {
			return nil, err
		}
		if failed != nil {
			return failed, nil
		}
		return VNil{}, nil
	}
	return nil, fmt.Errorf("internal: cannot evaluate %T", e)
}

func (it *Interp) evalCall(c *Call, env *Env) (Value, error) {
	fv, err := it.eval(c.Fn, env)
	if err != nil {
		return nil, err
	}
	if f, ok := fv.(*VFailure); ok {
		return f, nil
	}
	fn, isFn := fv.(*VFunc)
	// Holes stay nil in args; splats are unpacked in place.
	args := make([]Value, 0, len(c.Args))
	splat := false
	for _, a := range c.Args {
		if _, hole := a.(*Hole); hole {
			args = append(args, nil)
			continue
		}
		if sp, ok := a.(*Spread); ok {
			splat = true
			v, err := it.eval(sp.X, env)
			if err != nil {
				return nil, err
			}
			switch l := v.(type) {
			case *VFailure:
				return l, nil
			case *VList:
				args = append(args, l.Elems()...)
			default:
				return it.failAt(sp.At, "cannot splat a non-list"), nil
			}
			continue
		}
		v, err := it.eval(a, env)
		if err != nil {
			return nil, err
		}
		args = append(args, v)
	}
	if !isFn {
		return it.failAt(c.At, "cannot call non-function"), nil
	}
	if c.Holes > 0 {
		return it.partial(fn, c, args), nil
	}
	site := c
	if splat {
		site = nil // argument positions no longer match the source
	}
	return it.apply(fn, args, site, c.At, it.caller(), env)
}

// partial builds the function for a call with holes.
func (it *Interp) partial(fn *VFunc, c *Call, fixed []Value) *VFunc {
	name := c.BindName
	if name == "" {
		name = fn.Name
	}
	return &VFunc{FuncInfo: &FuncInfo{
		Name: name, Min: c.Holes, Max: c.Holes, Bang: fn.Bang, Receives: fn.Receives,
		Native: func(ctx *Ctx, hargs []Value) (Value, error) {
			full := make([]Value, len(fixed))
			j := 0
			for i, v := range fixed {
				if v == nil { // a hole
					full[i] = hargs[j]
					j++
				} else {
					full[i] = v
				}
			}
			return ctx.It.apply(fn, full, nil, ctx.At, "", ctx.Env)
		},
	}}
}

// listShortMsg is the message for a list pattern with more names than items.
func listShortMsg(need, got int) string {
	return fmt.Sprintf("destructuring needs at least %s, got %d", plural(need, "item"), got)
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func needsText(min, max int) string {
	switch {
	case min == max:
		return fmt.Sprint(min)
	case max == min+1:
		return fmt.Sprintf("%d or %d", min, max)
	}
	return fmt.Sprintf("%d to %d", min, max)
}

// arityMsg builds P9's messages.
func arityMsg(name string, min, max, got int, caller string, site *Call) string {
	if name == "" {
		name = "a function"
	}
	if caller != "" {
		return fmt.Sprintf("%s called %s with %s, but it needs %s", caller, name, plural(got, "argument"), needsText(min, max))
	}
	need := needsText(min, max) + " arguments"
	if min == max && min == 1 {
		need = "1 argument"
	}
	msg := fmt.Sprintf("%s needs %s, got %d", name, need, got)
	if site != nil && got < min && len(site.ArgSrc) == got && !site.Infix {
		parts := append([]string(nil), site.ArgSrc...)
		for i := got; i < min; i++ {
			parts = append(parts, "_")
		}
		msg += fmt.Sprintf("; to make a partial, write %s(%s)", name, strings.Join(parts, ", "))
	}
	return msg
}

func (it *Interp) apply(fn *VFunc, args []Value, site *Call, pos At, caller string, env *Env) (Value, error) {
	min, max := fn.Arity()
	if len(args) < min || len(args) > max {
		return it.failAt(pos, "%s", arityMsg(fn.Name, min, max, len(args), caller, site)), nil
	}
	if !fn.Bang && !fn.Receives {
		for _, a := range args {
			if f, ok := a.(*VFailure); ok {
				return f, nil
			}
		}
	}
	it.depth++
	defer func() { it.depth-- }()
	if it.MaxDepth > 0 && it.depth > it.MaxDepth {
		return nil, &SloppError{Kind: "runtime", Msg: "depth budget exceeded (too much recursion)", Line: pos.Line, Col: pos.Col}
	}
	if it.Trace != nil {
		it.Trace(TraceEvent{Kind: "apply", Line: pos.Line, Col: pos.Col, Env: env, Name: fn.Name})
	}
	if fn.Native != nil {
		it.steps++
		if it.MaxSteps > 0 && it.steps > it.MaxSteps {
			return nil, &SloppError{Kind: "runtime", Msg: "step budget exceeded", Line: pos.Line, Col: pos.Col, Detail: it.hottest()}
		}
		v, err := fn.Native(&Ctx{It: it, At: pos, Name: fn.Name, Env: env}, args)
		if err != nil {
			return nil, err
		}
		if f, ok := v.(*VFailure); ok && f.Line == 0 {
			f.Line, f.Col, f.Stack = pos.Line, pos.Col, it.stackCopy()
		}
		return v, nil
	}
	callEnv := NewEnv(fn.Env)
	it.stack = append(it.stack, Frame{Func: fn.Name, Line: pos.Line, Col: pos.Col, CallerEnv: env})
	defer func() { it.stack = it.stack[:len(it.stack)-1] }()
	for i, p := range fn.Params {
		if i < len(args) {
			callEnv.Set(p, args[i])
			continue
		}
		// A missing argument: its default, evaluated now, seeing the
		// parameters before it. A failing default is a failed argument:
		// it is the call's result, unless fn is a !-handler, which
		// receives it in the parameter like any failed argument.
		dv, err := it.eval(fn.Defaults[i], callEnv)
		if err != nil {
			return nil, err
		}
		if f, ok := dv.(*VFailure); ok && !fn.Bang {
			return f, nil
		}
		callEnv.Set(p, dv)
	}
	v, err := it.eval(fn.Body, callEnv)
	if rf, ok := err.(*returnFlow); ok {
		return rf.v, nil
	}
	return v, err
}

// evalIndex is xs[i] (like nth) and r[k] (like get).
func (it *Interp) evalIndex(x *Index, env *Env) (Value, error) {
	obj, err := it.eval(x.Obj, env)
	if err != nil {
		return nil, err
	}
	key, err := it.eval(x.Key, env)
	if err != nil {
		return nil, err
	}
	if f, ok := obj.(*VFailure); ok {
		return f, nil
	}
	if f, ok := key.(*VFailure); ok {
		return f, nil
	}
	prefix := ""
	if what := describe(x); what != "" {
		prefix = what + ": "
	}
	fail := func(format string, args ...interface{}) (Value, error) {
		f := NewFailure(prefix+format, args...)
		f.Line, f.Col = x.Line, x.Col
		return f, nil
	}
	switch o := obj.(type) {
	case *VList:
		n, ok := key.(VInt)
		if !ok {
			if fv, isFloat := key.(VNumber); isFloat {
				f := float64(fv)
				if f != math.Trunc(f) {
					return fail("a list index is a whole number, got %s", formatNumber(f))
				}
				if f < 0 {
					return fail("negative index %s; Slopp counts from 0, and last(xs) gives the last item", formatNumber(f))
				}
				if f >= float64(o.Len()) {
					return fail("index %s is out of range for a list of %s", formatNumber(f), plural(o.Len(), "item"))
				}
				return o.At(int(f)), nil
			}
			return fail("a list index is a whole number, got %s", article(key))
		}
		if n.Sign() < 0 {
			return fail("negative index %s; Slopp counts from 0, and last(xs) gives the last item", n.String())
		}
		idx, fits := n.Int64()
		if !fits || idx >= int64(o.Len()) {
			return fail("index %s is out of range for a list of %s", n.String(), plural(o.Len(), "item"))
		}
		return o.At(int(idx)), nil
	case *VRecord:
		k, ok := key.(VString)
		if !ok {
			return fail("a record key is text, got %s", article(key))
		}
		if v, ok := o.Get(string(k)); ok {
			return v, nil
		}
		f := NewFailure("%s", missingNameMsg("key", string(k), o.Keys()))
		f.Line, f.Col = x.Line, x.Col
		return f, nil
	case VString:
		return fail("text can't be indexed; use slice(s, i, i + 1) for one character")
	case *VHandle:
		return fail("a handle has no fields; call its operations as capabilities, e.g. %s", handleOpExample[o.Kind])
	}
	msg := fmt.Sprintf("expected a list or record, got %s", article(obj))
	return fail("%s", msg)
}

func (it *Interp) netHooks() *netTestHooks {
	if !it.AllowPrivateHTTP && it.TestNetResolver == nil && it.TestNetDial == nil && it.TestTLSRoots == nil {
		return nil
	}
	return &netTestHooks{allowPrivate: it.AllowPrivateHTTP, resolver: it.TestNetResolver, dial: it.TestNetDial, roots: it.TestTLSRoots}
}
