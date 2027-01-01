package slopp

import (
	"fmt"
	"sort"
	"strings"
)

// FrameView is one call frame as @meta and @debug see it. Index 0 is the
// current frame; the last is the top level ("<top>"). Line/Col is the
// position currently executing in that frame (P19).
type FrameView struct {
	Func      string
	Line, Col int
	Env       *Env
}

// frameViews lists the frames, innermost first, for code running at pos
// in env. Only user functions and lambdas have frames (not builtins).
func (it *Interp) frameViews(pos At, env *Env) []FrameView {
	n := len(it.stack)
	out := make([]FrameView, 0, n+1)
	for d := 0; d <= n; d++ {
		fv := FrameView{Func: "<top>"}
		if d < n {
			fv.Func = it.stack[n-1-d].Func
			if fv.Func == "" {
				fv.Func = "<function>"
			}
		}
		if d == 0 {
			fv.Line, fv.Col, fv.Env = pos.Line, pos.Col, env
		} else {
			s := it.stack[n-d]
			fv.Line, fv.Col, fv.Env = s.Line, s.Col, s.CallerEnv
		}
		out = append(out, fv)
	}
	return out
}

// Pause is what the host's pause handler gets: the frames at the pause
// point and a way to evaluate expressions in one of them.
type Pause struct {
	It     *Interp
	Kind   string // "pause" or "breakpoint"
	Frames []FrameView
}

// Eval evaluates src in frame depth, without capabilities. Bindings are
// refused. Failures come back as values; syntax and static errors as err.
func (p *Pause) Eval(src string, depth int) (Value, error) {
	if depth < 0 || depth >= len(p.Frames) {
		return NewFailure("no frame %d (frames 0 to %d)", depth, len(p.Frames)-1), nil
	}
	stmts, err := Parse(src)
	if err != nil {
		return nil, err
	}
	for _, st := range stmts {
		switch st.(type) {
		case *Binding, *Destructure:
			return NewFailure("the debug prompt can't bind names; write an expression"), nil
		}
	}
	frame := p.Frames[depth].Env
	env := NewEnv(frame)
	env.root = &rootInfo{caps: map[string]Value{}, file: frame.rootInfo().file}
	if err := p.It.CheckREPL(stmts, env); err != nil {
		return nil, err
	}
	v, failed, err := p.It.evalStmts(stmts, env)
	if err != nil {
		return nil, err
	}
	if failed != nil {
		return failed, nil
	}
	return v, nil
}

// pauseAt hands control to the host's pause handler.
func (it *Interp) pauseAt(pos At, env *Env, kind string) {
	if it.OnPause == nil || it.inPause {
		return
	}
	it.inPause = true
	defer func() { it.inPause = false }()
	it.OnPause(&Pause{It: it, Kind: kind, Frames: it.frameViews(pos, env)})
}

// frameArg picks the frame for @debug's optional depth argument.
func (it *Interp) frameArg(c *Ctx, cname string, a []Value, i int) (FrameView, *VFailure) {
	frames := it.frameViews(c.At, c.Env)
	depth := 0
	if len(a) > i {
		var fl *VFailure
		if depth, fl = wantInt(cname, a[i]); fl != nil {
			return FrameView{}, fl
		}
	}
	if depth < 0 || depth >= len(frames) {
		return FrameView{}, NewFailure("%s: no frame %d (frames 0 to %d)", cname[1:], depth, len(frames)-1)
	}
	return frames[depth], nil
}

// bindingNames lists the names in scope at env (lexical; builtins left
// out), including names declared later in the same scope. Sorted.
func (it *Interp) bindingNames(env *Env) []Value {
	seen := map[string]bool{}
	var names []string
	for s := env; s != nil && s != it.Globals; s = s.parent {
		for _, n := range s.Names() {
			if !seen[n] && !strings.HasPrefix(n, "<") {
				seen[n] = true
				names = append(names, n)
			}
		}
	}
	sort.Strings(names)
	out := make([]Value, len(names))
	for i, n := range names {
		out[i] = VString(n)
	}
	return out
}

func lookupValue(cname string, env *Env, name string) Value {
	v, ok := env.lookup(name)
	if !ok {
		return NewFailure("%s: unknown name %s", cname, name)
	}
	if _, undef := v.(vUndef); undef {
		return NewFailure("%s is used before defined", name)
	}
	return v
}

func lookupSource(env *Env, name string) Value {
	for s := env; s != nil; s = s.parent {
		if _, src, ok := s.local(name); ok {
			if src != "" {
				return VString(src)
			}
			return NewFailure("no source for %s", name)
		}
	}
	return NewFailure("no source for %s", name)
}

func frameRecord(f FrameView) *VRecord {
	return (&VRecord{}).Set("function", VString(f.Func)).Set("line", VNumber(f.Line)).Set("col", VNumber(f.Col))
}

// newDebugMetaCap builds the @debug.* and @meta.* capabilities.
func (it *Interp) newDebugMetaCap(name, cname string) *VFunc {
	f := func(min, max int, fn func(c *Ctx, a []Value) Value) *VFunc {
		return &VFunc{FuncInfo: &FuncInfo{Name: cname, Min: min, Max: max, Native: pureFn(fn)}}
	}
	nameArg := func(a []Value) (string, *VFailure) { return wantStr(cname, a[0]) }
	switch name {
	case "debug.pause":
		return f(0, 0, func(c *Ctx, _ []Value) Value { c.It.pauseAt(c.At, c.Env, "pause"); return VNil{} })
	case "debug.breakpoint":
		return f(1, 1, func(c *Ctx, a []Value) Value {
			line, fl := wantInt(cname, a[0])
			if fl != nil {
				return fl
			}
			file := c.Env.rootInfo().file
			it.shared.addBreakpoint(file, line)
			return VNil{}
		})
	case "debug.value", "debug.source":
		return f(1, 2, func(c *Ctx, a []Value) Value {
			n, fl := nameArg(a)
			if fl != nil {
				return fl
			}
			fr, fl := c.It.frameArg(c, cname, a, 1)
			if fl != nil {
				return fl
			}
			if name == "debug.source" {
				return lookupSource(fr.Env, n)
			}
			return lookupValue(cname[1:], fr.Env, n)
		})
	case "debug.bindings":
		return f(0, 1, func(c *Ctx, a []Value) Value {
			fr, fl := c.It.frameArg(c, cname, a, 0)
			if fl != nil {
				return fl
			}
			return NewList(c.It.bindingNames(fr.Env))
		})
	case "meta.type":
		v := f(1, 1, func(_ *Ctx, a []Value) Value {
			t := TypeName(a[0])
			if t == "boolean" {
				t = "bool"
			}
			return VString(t)
		})
		v.Receives = true
		return v
	case "meta.number_kind":
		v := f(1, 1, func(_ *Ctx, a []Value) Value {
			switch a[0].(type) {
			case VInt:
				return VString("int")
			case VNumber:
				return VString("float")
			}
			return NewFailure("meta.number_kind needs a number, got %s", article(a[0]))
		})
		v.Receives = true
		return v
	case "meta.frames":
		return f(0, 0, func(c *Ctx, _ []Value) Value {
			var out []Value
			for _, fr := range c.It.frameViews(c.At, c.Env) {
				out = append(out, frameRecord(fr))
			}
			return NewList(out)
		})
	case "meta.current_frame", "meta.caller_frame":
		i := 0
		if name == "meta.caller_frame" {
			i = 1
		}
		return f(0, 0, func(c *Ctx, _ []Value) Value {
			frames := c.It.frameViews(c.At, c.Env)
			if i >= len(frames) {
				return NewFailure("meta.caller_frame: the top level has no caller")
			}
			return frameRecord(frames[i])
		})
	case "meta.bindings":
		return f(0, 0, func(c *Ctx, _ []Value) Value { return NewList(c.It.bindingNames(c.Env)) })
	case "meta.value":
		return f(1, 1, func(c *Ctx, a []Value) Value {
			n, fl := nameArg(a)
			if fl != nil {
				return fl
			}
			return lookupValue("meta.value", c.Env, n)
		})
	case "meta.source":
		return f(1, 1, func(c *Ctx, a []Value) Value {
			n, fl := nameArg(a)
			if fl != nil {
				return fl
			}
			return lookupSource(c.Env, n)
		})
	case "meta.defined?":
		return f(1, 1, func(c *Ctx, a []Value) Value {
			n, fl := nameArg(a)
			if fl != nil {
				return fl
			}
			v, ok := c.Env.Lookup(n)
			return VBool(ok && v != nil)
		})
	}
	return nil
}

// FormatFrame renders a frame for the debug prompt.
func FormatFrame(i int, f FrameView) string {
	return fmt.Sprintf("%d: %s, line %d", i, f.Func, f.Line)
}

func (sh *interpShared) addBreakpoint(file string, line int) {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if sh.breakpoints == nil {
		sh.breakpoints = map[string]map[int]bool{}
	}
	if sh.breakpoints[file] == nil {
		sh.breakpoints[file] = map[int]bool{}
	}
	sh.breakpoints[file][line] = true
	sh.hasBreaks.Store(true)
}

func (sh *interpShared) isBreakpoint(file string, line int) bool {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	return sh.breakpoints[file][line]
}
