package slopp

import (
	"sort"
	"sync"
	"sync/atomic"
)

// vUndef marks a name that is declared in its scope but not bound yet.
type vUndef struct{}

func (vUndef) valueNode() {}

// rootInfo is per-program state: the capability table and the source file
// (for @import's relative paths).
type rootInfo struct {
	caps map[string]Value
	file string
}

// Env is a lexical scope. Its names are a slice in binding order, scanned
// linearly; a scope that grows past envScanMax names (the program's top
// level, the builtins) also gets a map index. Most scopes are a function
// call's parameters or a block's few names, so this is one allocation
// instead of two maps and a slice.
type Env struct {
	bs     []envBinding
	idx    map[string]int // nil until len(bs) > envScanMax
	parent *Env
	root   *rootInfo

	// shared is set once tasks on other goroutines (server handlers) can
	// read this scope while its own task still binds names; from then on
	// mu guards bs and idx.
	shared atomic.Bool
	mu     sync.RWMutex
}

type envBinding struct {
	name string
	v    Value  // vUndef{} while declared but not bound yet
	src  string // source text of an `=` binding's value (for @meta.source)
}

const envScanMax = 8

// find is the index of name in this scope, or -1. Callers hold mu when shared.
func (e *Env) find(name string) int {
	if e.idx != nil {
		if i, ok := e.idx[name]; ok {
			return i
		}
		return -1
	}
	for i := range e.bs {
		if e.bs[i].name == name {
			return i
		}
	}
	return -1
}

// add appends a binding. Callers hold mu when shared.
func (e *Env) add(name string, v Value) {
	e.bs = append(e.bs, envBinding{name: name, v: v})
	switch {
	case e.idx != nil:
		e.idx[name] = len(e.bs) - 1
	case len(e.bs) > envScanMax:
		e.idx = make(map[string]int, 2*len(e.bs))
		for i, b := range e.bs {
			e.idx[b.name] = i
		}
	}
}

// share marks e and every enclosing scope as read by other goroutines.
func (e *Env) share() {
	for s := e; s != nil && !s.shared.Load(); s = s.parent {
		s.mu.Lock() // wait out a write that started before the flag
		s.shared.Store(true)
		s.mu.Unlock()
	}
}

func (e *Env) setSource(name, src string) {
	if src == "" {
		return
	}
	if e.shared.Load() {
		e.mu.Lock()
		defer e.mu.Unlock()
	}
	if i := e.find(name); i >= 0 {
		e.bs[i].src = src
	}
}

// local is name's value and source in this scope only.
func (e *Env) local(name string) (v Value, src string, ok bool) {
	if e.shared.Load() {
		e.mu.RLock()
		defer e.mu.RUnlock()
	}
	if i := e.find(name); i >= 0 {
		return e.bs[i].v, e.bs[i].src, true
	}
	return nil, "", false
}

// NewEnv creates a scope nested in parent (nil for a root scope).
func NewEnv(parent *Env) *Env {
	return &Env{parent: parent}
}

// newProgramEnv creates a program's root scope under globals.
func newProgramEnv(globals *Env, caps map[string]Value, file string) *Env {
	if caps == nil {
		caps = map[string]Value{}
	}
	e := NewEnv(globals)
	e.root = &rootInfo{caps: caps, file: file}
	return e
}

// Lookup finds a name in this scope or any enclosing one. A declared but
// not-yet-bound name is not found; use lookup for that distinction.
func (e *Env) Lookup(name string) (Value, bool) {
	v, ok := e.lookup(name)
	if _, undef := v.(vUndef); undef {
		return nil, false
	}
	return v, ok
}

func (e *Env) lookup(name string) (Value, bool) {
	for s := e; s != nil; s = s.parent {
		if s.shared.Load() {
			s.mu.RLock()
			i := s.find(name)
			var v Value
			if i >= 0 {
				v = s.bs[i].v
			}
			s.mu.RUnlock()
			if i >= 0 {
				return v, true
			}
			continue
		}
		if i := s.find(name); i >= 0 {
			return s.bs[i].v, true
		}
	}
	return nil, false
}

// Names lists the names bound in this scope (not parents), in binding order.
func (e *Env) Names() []string {
	if e.shared.Load() {
		e.mu.RLock()
		defer e.mu.RUnlock()
	}
	out := make([]string, len(e.bs))
	for i, b := range e.bs {
		out[i] = b.name
	}
	return out
}

// Parent returns the enclosing scope, or nil.
func (e *Env) Parent() *Env { return e.parent }

func (e *Env) declare(name string) {
	if e.shared.Load() {
		e.mu.Lock()
		defer e.mu.Unlock()
	}
	if e.find(name) < 0 {
		e.add(name, vUndef{})
	}
}

// Set binds name in this scope.
func (e *Env) Set(name string, v Value) {
	if e.shared.Load() {
		e.mu.Lock()
		defer e.mu.Unlock()
	}
	if i := e.find(name); i >= 0 {
		e.bs[i].v = v
		return
	}
	e.add(name, v)
}

func (e *Env) rootInfo() *rootInfo {
	for s := e; s != nil; s = s.parent {
		if s.root != nil {
			return s.root
		}
	}
	return &rootInfo{caps: map[string]Value{}}
}

// capNames lists the capability names visible from e, sorted.
func (e *Env) capNames() []string {
	var out []string
	for n := range e.rootInfo().caps {
		if derivedCapNames[n] {
			continue // grantable names only; derived ops ride on these
		}
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// visible lists every name visible from e (innermost first wins).
func (e *Env) visible() map[string]Value {
	out := map[string]Value{}
	for s := e; s != nil; s = s.parent {
		if s.shared.Load() {
			s.mu.RLock()
		}
		for _, b := range s.bs {
			if _, ok := out[b.name]; !ok {
				out[b.name] = b.v
			}
		}
		if s.shared.Load() {
			s.mu.RUnlock()
		}
	}
	return out
}
