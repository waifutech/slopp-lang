package slopp

import (
	"fmt"
	"sort"
	"strings"
)

// The static pre-pass: unknown names, known-arity mismatches on direct
// calls, duplicate bindings in one scope, and the ! binding rule.

type sinfo struct {
	used     bool // this binding was read somewhere in its scope
	fn       bool // a function with known arity / ! property
	min, max int
	bang     bool
	line     int
	// Bind-all: where the name came from. More than one source (another
	// bind-all, or a builtin) makes the name ambiguous where it's used.
	from     []string
	fromPath string // the first module's literal path, for the fix
}

type sscope struct {
	names  map[string]*sinfo
	parent *sscope
}

type checker struct {
	it          *Interp
	env         *Env // runtime scope the program runs in (fallback for names)
	allowUnused bool // REPL/debug prompt: a binding may be used by a later line
}

// Check runs the static pre-pass over a program that will run in env.
func (it *Interp) Check(stmts []Expr, env *Env) error {
	return it.check(stmts, env, false)
}

// CheckREPL is Check for the REPL and debug prompt, where a binding on one
// line may be read by a later line; unused-call bindings are not rejected.
func (it *Interp) CheckREPL(stmts []Expr, env *Env) error {
	return it.check(stmts, env, true)
}

func (it *Interp) check(stmts []Expr, env *Env, allowUnused bool) error {
	c := &checker{it: it, env: env, allowUnused: allowUnused}
	return c.stmts(stmts, &sscope{names: map[string]*sinfo{}})
}

// renamedNames are former builtins, with what to write now.
var renamedNames = map[string]string{
	"print":  "print is a capability: write @print(...)",
	"args":   "args is a capability: write @args()",
	"assert": "assert is now called check: write check(cond, message)",
}

func staticErr(pos At, format string, args ...interface{}) error {
	return &SloppError{Kind: "static", Msg: fmt.Sprintf(format, args...), Line: pos.Line, Col: pos.Col}
}

func infoOf(v Value) *sinfo {
	if f, ok := v.(*VFunc); ok {
		min, max := f.Arity()
		return &sinfo{fn: true, min: min, max: max, bang: f.Bang}
	}
	return &sinfo{}
}

// resolve finds a name statically, then in the runtime scope.
func (c *checker) resolve(name string, sc *sscope) (*sinfo, bool) {
	for s := sc; s != nil; s = s.parent {
		if i, ok := s.names[name]; ok {
			i.used = true
			return i, true
		}
	}
	if v, ok := c.env.lookup(name); ok {
		if _, undef := v.(vUndef); undef {
			return &sinfo{}, true
		}
		return infoOf(v), true
	}
	return nil, false
}

// valueInfo is what a binding's right-hand side is known to be.
func (c *checker) valueInfo(e Expr, name string, sc *sscope) *sinfo {
	switch x := e.(type) {
	case *Lambda:
		return &sinfo{fn: true, min: requiredParams(x.Defaults, len(x.Params)), max: len(x.Params), bang: isBang(name)}
	case *Ident:
		if i, ok := c.resolve(x.Name, sc); ok {
			return i
		}
	case *Call:
		if x.Holes > 0 {
			var callee *sinfo
			switch f := x.Fn.(type) {
			case *Ident:
				callee, _ = c.resolve(f.Name, sc)
			case *OpRef:
				callee = infoOf(c.it.ops[f.Op])
			}
			if callee != nil && callee.fn {
				return &sinfo{fn: true, min: x.Holes, max: x.Holes, bang: callee.bang}
			}
		}
	}
	return &sinfo{}
}

func (c *checker) stmts(stmts []Expr, sc *sscope) error {
	declare := func(name string, pos At) error {
		if prev, ok := sc.names[name]; ok {
			return staticErr(pos, "%s is already defined on line %d; bindings can't change, so use a new name", name, prev.line)
		}
		sc.names[name] = &sinfo{line: pos.Line}
		return nil
	}
	for _, st := range stmts {
		switch s := st.(type) {
		case *Binding:
			if err := declare(s.Name, s.At); err != nil {
				return err
			}
		case *Destructure:
			for _, f := range s.Fields {
				if f.Name == "_" {
					continue // a skipped item in a list pattern
				}
				if err := declare(f.Name, f.At); err != nil {
					return err
				}
			}
			if s.List {
				if l, ok := s.Value.(*ListLit); ok {
					if n, known := staticArgCount(l.Elems); known && n < len(s.Fields) {
						return staticErr(s.At, "%s", listShortMsg(len(s.Fields), n))
					}
				}
			}
			if s.Rest != "" {
				if err := declare(s.Rest, s.At); err != nil {
					return err
				}
			}
		}
	}
	// Bind-all names: names written in the file win; a name from two
	// bind-alls, or a bind-all and a builtin, is ambiguous where used.
	for _, st := range stmts {
		s, ok := st.(*Destructure)
		if !ok || !s.All {
			continue
		}
		names, path, err := c.bindAllNames(s)
		if err != nil {
			return err
		}
		s.AllPath = path
		s.AllNames = nil
		for _, n := range names {
			if prev, ok := sc.names[n]; ok {
				if prev.from != nil {
					prev.from = append(prev.from, filepathBase(path))
				}
				continue // written in the file: it wins
			}
			info := &sinfo{line: s.Line, from: []string{filepathBase(path)}, fromPath: path}
			if _, _, builtin := c.it.Globals.local(n); builtin {
				info.from = append(info.from, "the built-in "+n)
			}
			sc.names[n] = info
			s.AllNames = append(s.AllNames, n)
		}
	}
	// Fill in what each binding is known to be, in order.
	for _, st := range stmts {
		if b, ok := st.(*Binding); ok {
			if sc.names[b.Name].from != nil {
				continue
			}
			vi := c.valueInfo(b.Value, b.Name, sc)
			line := sc.names[b.Name].line
			*sc.names[b.Name] = *vi
			sc.names[b.Name].line = line
			if err := bindingRule(b, vi); err != nil {
				return err
			}
		}
	}
	for _, st := range stmts {
		if err := c.expr(st, sc); err != nil {
			return err
		}
	}
	if err := c.checkNonFinalStatements(stmts); err != nil {
		return err
	}
	if err := c.checkUnusedCallBindings(stmts, sc); err != nil {
		return err
	}
	for _, st := range stmts {
		b, ok := st.(*Binding)
		if !ok || !isUpperCamelCase(b.Name) {
			continue
		}
		if strings.HasSuffix(b.Name, "?") || strings.HasSuffix(b.Name, "!") {
			return staticErr(b.At, "constructor %s can't end in ? or !; use UpperCamelCase without a suffix", b.Name)
		}
		if info := sc.names[b.Name]; info == nil || !info.fn {
			return staticErr(b.At, "UpperCamelCase name %s is reserved for behavior-object constructors (functions returning a record of functions); use snake_case for other values", b.Name)
		}
	}
	return nil
}

// checkNonFinalStatements rejects a non-final expression statement that is
// not a call, an if, or a return/fail guard: its value is simply discarded.
// The final expression of a block/module/function is the block's value and
// stays exempt; REPL/debug prompt entries are exempt in CheckREPL.
func (c *checker) checkNonFinalStatements(stmts []Expr) error {
	if c.allowUnused || len(stmts) < 2 {
		return nil
	}
	for _, st := range stmts[:len(stmts)-1] {
		switch x := st.(type) {
		case *Binding, *Destructure, *If, *Return:
			continue
		case *Call:
			if !x.Infix && x.Holes == 0 {
				continue
			}
			if op, ok := x.Fn.(*OpRef); ok && x.Infix {
				switch op.Op {
				case "==", "!=", "<", ">", "<=", ">=":
					return staticErr(x.At, "this comparison's value is discarded; use check(condition, \"message\") or fail(\"message\") if not(condition)")
				}
			}
			return staticErr(x.At, "this expression's value is discarded; call a function, bind it, or make it the last expression")
		case *AndOr:
			return staticErr(x.At, "%s computes a value and discards it; write if(left ?> right) when the right side is an effect", x.Op)
		case *Field:
			return staticErr(x.At, "this field access is discarded; to assert a field exists use fail(\"no %s\") if not(has_keys?(record, [\"%s\"]))", x.Name, x.Name)
		default:
			return staticErr(st.Pos(), "this expression's value is discarded; call a function, bind it, or make it the last expression")
		}
	}
	return nil
}

// checkUnusedCallBindings rejects a binding whose right-hand side evaluates
// a call and whose name is never read: binding a call result that is ignored
// silently hides its failure. Lambdas, pure partials and destructuring are
// exempt; meta/debug introspection by literal name counts as a read.
func (c *checker) checkUnusedCallBindings(stmts []Expr, sc *sscope) error {
	if c.allowUnused {
		return nil
	}
	for _, st := range stmts {
		b, ok := st.(*Binding)
		if !ok {
			continue
		}
		info := sc.names[b.Name]
		if info == nil || info.used {
			continue
		}
		if hasEvaluatedCall(b.Value) {
			return staticErr(b.At, "%s holds the result of a call but is never read, so a failure there would go unnoticed. Write the call as its own statement, or use %s.", b.Name, b.Name)
		}
	}
	return nil
}

// hasEvaluatedCall reports whether evaluating e performs a call. Lambda
// bodies do not run at definition; a partial with holes is a function
// definition too, unless a non-hole part evaluated now performs a call.
func hasEvaluatedCall(e Expr) bool {
	switch x := e.(type) {
	case *Call:
		if x.Holes > 0 {
			if hasEvaluatedCall(x.Fn) {
				return true
			}
			for _, a := range x.Args {
				if _, hole := a.(*Hole); hole {
					continue
				}
				if hasEvaluatedCall(a) {
					return true
				}
			}
			return false
		}
		return true
	case *Lambda:
		return false
	case *Block:
		for _, st := range x.Stmts {
			if hasEvaluatedCall(st) {
				return true
			}
		}
	case *Binding:
		return hasEvaluatedCall(x.Value)
	case *Destructure:
		if hasEvaluatedCall(x.Value) {
			return true
		}
		for _, f := range x.Fields {
			if f.Default != nil && hasEvaluatedCall(f.Default) {
				return true
			}
		}
	case *InterpStr:
		for _, p := range x.Parts {
			if hasEvaluatedCall(p) {
				return true
			}
		}
	case *ListLit:
		for _, p := range x.Elems {
			if hasEvaluatedCall(p) {
				return true
			}
		}
	case *RecordLit:
		for _, p := range x.Vals {
			if hasEvaluatedCall(p) {
				return true
			}
		}
	case *Spread:
		return hasEvaluatedCall(x.X)
	case *Field:
		return hasEvaluatedCall(x.Obj)
	case *Index:
		return hasEvaluatedCall(x.Obj) || hasEvaluatedCall(x.Key)
	case *If:
		return hasEvaluatedCall(x.C) || hasEvaluatedCall(x.A) || hasEvaluatedCall(x.B)
	case *AndOr:
		return hasEvaluatedCall(x.A) || hasEvaluatedCall(x.B)
	case *Return:
		return hasEvaluatedCall(x.Value)
	}
	return false
}

// isUpperCamelCase reports a capitalized name with at least one lowercase
// letter; UPPER_SNAKE constants and lowercase names are not in this case.
func isUpperCamelCase(name string) bool {
	if name == "" || name[0] < 'A' || name[0] > 'Z' {
		return false
	}
	for i := 0; i < len(name); i++ {
		if name[i] >= 'a' && name[i] <= 'z' {
			return true
		}
	}
	return false
}

func bindingRule(b *Binding, vi *sinfo) error {
	if !vi.fn {
		return nil
	}
	src := describe(b.Value)
	if src == "" {
		src = "this function"
	}
	if vi.bang && !isBang(b.Name) {
		return staticErr(b.At, "%s = %s: %s receives failures, so the name must end in ! too: %s! = ... "+
			"(a lambda wrapper like %s = x -> ... doesn't receive failures)", b.Name, src, src, b.Name, b.Name)
	}
	if !vi.bang && isBang(b.Name) {
		return staticErr(b.At, "%s = %s: %s doesn't receive failures, so the name can't end in !; "+
			"drop the !, or write a lambda, which becomes a handler: %s = x -> ...", b.Name, src, src, b.Name)
	}
	return nil
}

func (c *checker) expr(e Expr, sc *sscope) error {
	switch x := e.(type) {
	case *Binding:
		return c.expr(x.Value, sc)
	case *Destructure:
		for _, f := range x.Fields {
			if f.Default != nil {
				if err := c.expr(f.Default, sc); err != nil {
					return err
				}
			}
		}
		return c.expr(x.Value, sc)
	case *Spread:
		return c.expr(x.X, sc)
	case *Ident:
		if i, ok := c.resolve(x.Name, sc); ok && len(i.from) > 1 {
			return staticErr(x.At, "%s is ambiguous: it comes from %s; pick one with { %s } = @import(%s)",
				x.Name, joinAnd(i.from), x.Name, quote(i.fromPath))
		}
		if _, ok := c.resolve(x.Name, sc); !ok {
			msg := "unknown name " + x.Name
			if hint, ok := renamedNames[x.Name]; ok {
				msg += "; " + hint
			} else if s := c.suggest(x.Name, sc); s != "" {
				msg += "; did you mean " + s + "?"
			}
			return staticErr(x.At, "%s", msg)
		}
	case *InterpStr:
		return c.list(x.Parts, sc)
	case *ListLit:
		return c.list(x.Elems, sc)
	case *RecordLit:
		return c.list(x.Vals, sc)
	case *Block:
		return c.stmts(x.Stmts, &sscope{names: map[string]*sinfo{}, parent: sc})
	case *Lambda:
		if x.Bang {
			for _, d := range x.Patterns {
				if d != nil {
					return staticErr(d.At, "a ! function receives failures, so its parameters can't be patterns; destructure in the body after handling the failure")
				}
			}
		}
		if r, ok := x.Body.(*RecordLit); ok && len(r.Keys) == 1 && len(r.Shorthand) == 1 && r.Shorthand[0] {
			return staticErr(r.At, "a lambda body `{ %s }` is a record shorthand, not a block; write the value directly (-> %s) to return it, or `{%s: %s}` to return a record", r.Keys[0], r.Keys[0], r.Keys[0], r.Keys[0])
		}
		inner := &sscope{names: map[string]*sinfo{}, parent: sc}
		for i, p := range x.Params {
			if x.Defaults != nil && x.Defaults[i] != nil {
				// A default sees the parameters before it.
				if pos, bad := bangCall(x.Defaults[i]); bad {
					return staticErr(pos, "a default may not call a ! function; write the call in the body instead")
				}
				if err := c.expr(x.Defaults[i], inner); err != nil {
					return err
				}
			}
			inner.names[p] = &sinfo{line: x.Line}
		}
		return c.expr(x.Body, inner)
	case *Call:
		if err := c.expr(x.Fn, sc); err != nil {
			return err
		}
		if fn, ok := x.Fn.(*Cap); ok && len(x.Args) > 0 {
			switch fn.Name {
			case "meta.value", "meta.source", "meta.defined?", "debug.value", "debug.source":
				if s, ok := x.Args[0].(*StringLit); ok {
					c.resolve(s.Val, sc)
				}
			}
		}
		for _, a := range x.Args {
			if _, hole := a.(*Hole); hole {
				continue
			}
			if err := c.expr(a, sc); err != nil {
				return err
			}
		}
		var info *sinfo
		name := ""
		switch f := x.Fn.(type) {
		case *Ident:
			info, _ = c.resolve(f.Name, sc)
			name = f.Name
		case *OpRef:
			info = infoOf(c.it.ops[f.Op])
			name = f.Op
		}
		if info != nil && info.fn {
			n, known := staticArgCount(x.Args)
			if known && (n < info.min || n > info.max) {
				site := x
				if n != len(x.Args) {
					site = nil
				}
				return staticErr(x.At, "%s", arityMsg(name, info.min, info.max, n, "", site))
			}
		}
	case *Field:
		return c.expr(x.Obj, sc)
	case *Index:
		return c.list([]Expr{x.Obj, x.Key}, sc)
	case *If:
		return c.list([]Expr{x.C, x.A, x.B}, sc)
	case *AndOr:
		return c.list([]Expr{x.A, x.B}, sc)
	case *Return:
		return c.expr(x.Value, sc)
	}
	return nil
}

// requiredParams is the number of parameters without a default.
func requiredParams(defaults []Expr, n int) int {
	for i, d := range defaults {
		if d != nil {
			return i
		}
	}
	return n
}

// staticArgCount counts a call's arguments, unpacking splats of list
// literals; known is false when a splat's length isn't known before the run.
func staticArgCount(args []Expr) (n int, known bool) {
	for _, a := range args {
		s, ok := a.(*Spread)
		if !ok {
			n++
			continue
		}
		l, ok := s.X.(*ListLit)
		if !ok {
			return 0, false
		}
		m, k := staticArgCount(l.Elems)
		if !k {
			return 0, false
		}
		n += m
	}
	return n, true
}

// bangCall finds a call to a !-named function in e (not inside lambdas,
// which don't run when the default is evaluated). By name only.
func bangCall(e Expr) (At, bool) {
	var found At
	var walk func(Expr) bool
	walk = func(e Expr) bool {
		switch x := e.(type) {
		case *Call:
			if id, ok := x.Fn.(*Ident); ok && isBang(id.Name) {
				found = x.At
				return true
			}
			if walk(x.Fn) {
				return true
			}
			for _, a := range x.Args {
				if walk(a) {
					return true
				}
			}
		case *Spread:
			return walk(x.X)
		case *ListLit:
			for _, a := range x.Elems {
				if walk(a) {
					return true
				}
			}
		case *RecordLit:
			for _, a := range x.Vals {
				if walk(a) {
					return true
				}
			}
		case *InterpStr:
			for _, a := range x.Parts {
				if walk(a) {
					return true
				}
			}
		case *Field:
			return walk(x.Obj)
		case *Index:
			return walk(x.Obj) || walk(x.Key)
		case *If:
			return walk(x.C) || walk(x.A) || walk(x.B)
		case *AndOr:
			return walk(x.A) || walk(x.B)
		case *Return:
			return walk(x.Value)
		case *Block:
			for _, a := range x.Stmts {
				if walk(a) {
					return true
				}
			}
		case *Binding:
			return walk(x.Value)
		case *Destructure:
			return walk(x.Value)
		}
		return false
	}
	return found, walk(e)
}

func joinAnd(xs []string) string {
	if len(xs) <= 1 {
		return strings.Join(xs, "")
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " and " + xs[len(xs)-1]
}

func (c *checker) list(es []Expr, sc *sscope) error {
	for _, e := range es {
		if err := c.expr(e, sc); err != nil {
			return err
		}
	}
	return nil
}

// suggest returns the closest visible name, if any is close.
func (c *checker) suggest(name string, sc *sscope) string {
	cands := map[string]bool{}
	for s := sc; s != nil; s = s.parent {
		for n := range s.names {
			cands[n] = true
		}
	}
	for n := range c.env.visible() {
		cands[n] = true
	}
	var names []string
	for n := range cands {
		names = append(names, n)
	}
	sort.Strings(names)
	limit := len(name) / 4
	if limit < 1 {
		limit = 1
	}
	best, bestD := "", limit+1
	for _, n := range names {
		if d := editDistance(strings.ToLower(name), strings.ToLower(n)); d < bestD {
			best, bestD = n, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = minInt(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

func minInt(xs ...int) int {
	m := xs[0]
	for _, x := range xs[1:] {
		if x < m {
			m = x
		}
	}
	return m
}
