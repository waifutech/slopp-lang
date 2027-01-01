package slopp

import (
	"strconv"
	"strings"
	"sync/atomic"
)

// At is a source location (1-based).
type At struct{ Line, Col int }

// Pos returns the location.
func (a At) Pos() At { return a }

// Expr is any AST node. Statements (Binding, Destructure) are Exprs too.
type Expr interface{ Pos() At }

type (
	NumberLit struct {
		At
		Val   float64
		IsInt bool
		Int   VInt
	}
	StringLit struct {
		At
		Val string
		Tag string // inert info tag from triple strings; not part of Val
	}
	// InterpStr is a double-quoted string with {expr} parts; it means
	// literal + str(part) + ...
	InterpStr struct {
		At
		Parts []Expr
		Tag   string // inert info tag; not part of the value
	}
	BoolLit struct {
		At
		Val bool
	}
	NilLit struct{ At }
	Ident  struct {
		At
		Name string
	}
	// OpRef is an operator used as a function (prefix form or infix
	// desugaring); it always means the builtin, never a user binding.
	OpRef struct {
		At
		Op string
	}
	// Cap is @name.
	Cap struct {
		At
		Name string
	}
	ListLit struct {
		At
		Elems []Expr // may hold *Spread
	}
	// RecordLit's Vals[i] may be a *Spread, with Keys[i] == "".
	RecordLit struct {
		At
		Keys      []string
		Vals      []Expr
		Shorthand []bool // parallel to Keys: true for `{name}` shorthand fields
	}
	Block struct {
		At
		Stmts []Expr
	}
	Lambda struct {
		At
		Params   []string
		Defaults []Expr // per parameter; nil when it has no default (defaults are trailing)
		Body     Expr
		Name     string // binding name when bound directly by =
		Bang     bool   // bound directly to a !-name
		// Patterns[i] is the pattern of a [list] or {record} parameter
		// (Params[i] is then a hidden "<arg n>" name and Body starts by
		// destructuring it); nil for plain parameters, or nil when none.
		Patterns []*Destructure
		info     atomic.Pointer[FuncInfo] // shared by its closures; see funcInfo
	}
	Call struct {
		At
		Fn       Expr
		Args     []Expr // may hold *Spread (splat)
		Infix    bool
		ArgSrc   []string // source text of each argument (for messages)
		Holes    int
		BindName string // binding name when a partial is bound directly by =
	}
	// Spread is `...expr` inside a list or record literal, or a call's
	// argument list (splat).
	Spread struct {
		At
		X Expr
	}
	Hole  struct{ At }
	Field struct {
		At
		Obj  Expr
		Name string
	}
	// Index is xs[i] or r[k]: read-only lookup (Obj and "[" touch).
	Index struct {
		At
		Obj, Key Expr
	}
	If struct {
		At
		C, A, B   Expr
		noDefault bool // written with no default; the value must be discarded
		postfix   bool // written as return(v) if c / fail(m) if c (unexported: ignored by fmt AST equality)
	}
	AndOr struct {
		At
		Op    string // "and" / "or"
		A, B  Expr
		Infix bool
	}
	// Return is return(v): ends the nearest enclosing function with v.
	// Only a statement (or a branch of a statement-position if).
	Return struct {
		At
		Value Expr
	}
	Binding struct {
		At
		Name  string
		Value Expr
		Src   string // source text of Value (for @meta.source)
	}
	DField struct {
		At
		Key, Name string
		Default   Expr // `{email = nil}`: used when the key is absent
	}
	Destructure struct {
		At
		Fields []DField
		Rest   string // `...rest` name, or ""
		All    bool   // `{ ... } = @import("path")` (bind-all)
		List   bool   // `[a, _, ...rest] = xs`: Fields by position, Name "_" skips
		Value  Expr
		// Bind-all, filled in by the pre-run check: the names this
		// statement binds (names written in the file are left out).
		AllNames []string
		AllPath  string            // the literal path, for messages
		AllSrc   map[string]string // each name's source in the module
	}
)

func numLitText(n *NumberLit) string {
	if n.IsInt {
		return n.Int.String()
	}
	return formatNumber(n.Val)
}

// describe renders simple expressions back to source for messages.
func describe(e Expr) string {
	switch x := e.(type) {
	case *Ident:
		return x.Name
	case *Field:
		if s := describe(x.Obj); s != "" {
			return s + "." + x.Name
		}
	case *Cap:
		return "@" + x.Name
	case *Index:
		if s := describe(x.Obj); s != "" {
			switch k := x.Key.(type) {
			case *NumberLit:
				return s + "[" + numLitText(k) + "]"
			case *StringLit:
				return s + "[" + strconv.Quote(k.Val) + "]"
			case *Ident:
				return s + "[" + k.Name + "]"
			case *Call:
				if op, ok := k.Fn.(*OpRef); ok && op.Op == "-" && len(k.Args) == 1 {
					if n, ok := k.Args[0].(*NumberLit); ok {
						return s + "[-" + numLitText(n) + "]"
					}
				}
			}
		}
	case *OpRef:
		return x.Op
	case *Call:
		if x.Holes > 0 && !x.Infix && len(x.ArgSrc) == len(x.Args) {
			if f := describe(x.Fn); f != "" {
				return f + "(" + strings.Join(x.ArgSrc, ", ") + ")"
			}
		}
	}
	return ""
}

// funcInfo is the FuncInfo shared by every closure of l, built on first
// use (after parsing and checking have settled Name and Bang).
func (l *Lambda) funcInfo() *FuncInfo {
	if fi := l.info.Load(); fi != nil {
		return fi
	}
	fi := &FuncInfo{Name: l.Name, Params: l.Params, Defaults: l.Defaults, Body: l.Body, Bang: l.Bang}
	if l.info.CompareAndSwap(nil, fi) {
		return fi
	}
	return l.info.Load()
}
