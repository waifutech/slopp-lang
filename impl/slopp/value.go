package slopp

import (
	"bytes"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Value is any Slopp runtime value.
type Value interface {
	valueNode()
}

// VNumber is a Slopp number (a float64).
type VNumber float64

// VString is a Slopp string.
type VString string

// VBytes is a Slopp bytes value: immutable binary data (internal bytes are
// never mutated; see bytes.go).
type VBytes struct {
	b []byte
}

// VBool is a Slopp boolean.
type VBool bool

// VNil is nil.
type VNil struct{}

// VFunc is a user function (Params/Body/Env) or a native one (Native != nil).
// The fixed parts live in a FuncInfo shared by every closure of the same
// lambda, so a closure is two pointers.
type VFunc struct {
	*FuncInfo
	Env *Env
}

// FuncInfo is what all closures of one lambda (or one native) share.
type FuncInfo struct {
	Name   string
	Params []string
	Body   Expr
	// Native functions take a call context and their arguments.
	Native func(c *Ctx, args []Value) (Value, error)
	// Min/Max is the native arity range (user functions use len(Params)).
	Min, Max int
	// Bang marks a !-handler: it receives failed arguments.
	Bang bool
	// Receives marks a type predicate: it also receives failed arguments.
	Receives bool
	// Defaults holds each parameter's default (nil: none; trailing only).
	Defaults []Expr
	// Scopes are a capability function's granted scopes.
	Scopes []string
}

// VFailure is the failure value. Scripts see only Msg (via message!);
// Line, Col and Stack are for rendering.
type VFailure struct {
	Msg       string
	Line, Col int
	Stack     []Frame
}

// Frame is one call-stack entry: the function called and the call site.
type Frame struct {
	Func      string
	Line, Col int
	CallerEnv *Env // the scope the call was made from (for @meta/@debug)
}

func (VNumber) valueNode()   {}
func (VInt) valueNode()      {}
func (VString) valueNode()   {}
func (VBytes) valueNode()    {}
func (VBool) valueNode()     {}
func (VNil) valueNode()      {}
func (*VList) valueNode()    {}
func (*VRecord) valueNode()  {}
func (*VFunc) valueNode()    {}
func (*VFailure) valueNode() {}

// Arity returns the accepted argument-count range.
func (f *VFunc) Arity() (int, int) {
	if f.Native != nil {
		return f.Min, f.Max
	}
	return requiredParams(f.Defaults, len(f.Params)), len(f.Params)
}

// NewFailure builds a failure value without a location.
func NewFailure(format string, args ...interface{}) *VFailure {
	return &VFailure{Msg: fmt.Sprintf(format, args...)}
}

// NativeFunc builds a native function of fixed arity from a plain Go
// function (no call context). Used by hosts (see package host).
func NativeFunc(name string, arity int, fn func([]Value) (Value, error)) *VFunc {
	return &VFunc{FuncInfo: &FuncInfo{Name: name, Min: arity, Max: arity,
		Native: func(_ *Ctx, a []Value) (Value, error) { return fn(a) }}}
}

// ---------------------------------------------------------------------------
// Lists: a slice view over shared backing storage. Appending to the newest
// view of a backing array extends it in place (amortized O(1)); appending to
// an older view copies. rest/take/drop are O(1) views.

type listData struct{ data []Value }

// VList is an immutable list.
type VList struct {
	sh     *listData
	off, n int
}

// NewList builds a list that owns elems.
func NewList(elems []Value) *VList {
	return &VList{sh: &listData{data: elems}, n: len(elems)}
}

// Len is the number of elements.
func (l *VList) Len() int { return l.n }

// At returns element i (0-based, unchecked).
func (l *VList) At(i int) Value { return l.sh.data[l.off+i] }

// Elems returns the elements; callers must not modify the slice.
func (l *VList) Elems() []Value { return l.sh.data[l.off : l.off+l.n : l.off+l.n] }

// Append returns a new list with v added at the end.
func (l *VList) Append(v Value) *VList {
	if l.off+l.n == len(l.sh.data) {
		l.sh.data = append(l.sh.data, v)
		return &VList{sh: l.sh, off: l.off, n: l.n + 1}
	}
	cp := make([]Value, l.n, l.n*2+1)
	copy(cp, l.Elems())
	return NewList(append(cp, v))
}

// Slice returns the view [from, to).
func (l *VList) Slice(from, to int) *VList {
	return &VList{sh: l.sh, off: l.off + from, n: to - from}
}

// ---------------------------------------------------------------------------
// Equality and display.

// Equal is Slopp's structural equality (failures compare by message; the
// language never compares failures because they short-circuit ==).
func Equal(a, b Value) bool {
	switch x := a.(type) {
	case VNumber:
		if ok, handled := equalNumbers(a, b); handled {
			return ok
		}
		return false
	case VInt:
		if ok, handled := equalNumbers(a, b); handled {
			return ok
		}
		return false
	case VString:
		y, ok := b.(VString)
		return ok && x == y
	case VBytes:
		y, ok := b.(VBytes)
		return ok && bytes.Equal(x.b, y.b)
	case VBool:
		y, ok := b.(VBool)
		return ok && x == y
	case VNil:
		_, ok := b.(VNil)
		return ok
	case *VFailure:
		y, ok := b.(*VFailure)
		return ok && x.Msg == y.Msg
	case *VFunc:
		y, ok := b.(*VFunc)
		return ok && x == y
	case *VHandle:
		y, ok := b.(*VHandle)
		return ok && x == y
	case *VList:
		y, ok := b.(*VList)
		if !ok || x.Len() != y.Len() {
			return false
		}
		for i := 0; i < x.Len(); i++ {
			if !Equal(x.At(i), y.At(i)) {
				return false
			}
		}
		return true
	case *VRecord:
		y, ok := b.(*VRecord)
		if !ok || x.Len() != y.Len() {
			return false
		}
		eq := true
		x.each(func(k string, v Value) {
			if !eq {
				return
			}
			yv, ok := y.Get(k)
			eq = ok && Equal(v, yv)
		})
		return eq
	}
	return false
}

// ToString renders a value the way print and str show it: strings raw at
// the top level, quoted inside lists and records. Bytes show only their
// size (content never leaks into logs by accident).
func ToString(v Value) string { return FormatValue(v, "") }

// PreviewString is ToString with a short hex preview for bytes values: used
// by the REPL and the debugger, where the person asked to look.
func PreviewString(v Value) string { return FormatValue(v, "preview") }

// FormatValue renders v; bytesMode is "" (hidden, <bytes N>), "preview" or
// "hex" (<bytes N hex 68656c…>, first 8 bytes) or "base64".
func FormatValue(v Value, bytesMode string) string {
	if s, ok := v.(VString); ok {
		return string(s)
	}
	var b strings.Builder
	writeValueMode(&b, v, bytesMode)
	return b.String()
}

var identRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*[?!]?$`)

func writeValue(b *strings.Builder, v Value) { writeValueMode(b, v, "") }

func writeValueMode(b *strings.Builder, v Value, bytesMode string) {
	switch x := v.(type) {
	case VNumber:
		b.WriteString(formatNumber(float64(x)))
	case VInt:
		b.WriteString(x.String())
	case VString:
		b.WriteString(quote(string(x)))
	case VBytes:
		b.WriteString(bytesDisplay(x, bytesMode))
	case VBool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case VNil:
		b.WriteString("nil")
	case *VFailure:
		b.WriteString("Error(" + x.Msg + ")")
	case *VHandle:
		b.WriteString(handleString(x))
	case *VFunc:
		if strings.HasPrefix(x.Name, "@") {
			b.WriteString("<capability " + x.Name[1:] + ">")
		} else if x.Name == "" {
			b.WriteString("<function>")
		} else {
			b.WriteString("<function " + x.Name + ">")
		}
	case *VList:
		b.WriteString("[")
		for i, e := range x.Elems() {
			if i > 0 {
				b.WriteString(", ")
			}
			writeValueMode(b, e, bytesMode)
		}
		b.WriteString("]")
	case *VRecord:
		b.WriteString("{")
		for i, k := range x.Keys() {
			if i > 0 {
				b.WriteString(", ")
			}
			if identRe.MatchString(k) && !reserved[k] {
				b.WriteString(k)
			} else {
				b.WriteString(quote(k))
			}
			b.WriteString(": ")
			val, _ := x.Get(k)
			writeValueMode(b, val, bytesMode)
		}
		b.WriteString("}")
	default:
		fmt.Fprintf(b, "<%T>", v)
	}
}

func quote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`)
	return `"` + r.Replace(s) + `"`
}

// formatNumber shows at most 15 significant digits.
func formatNumber(f float64) string {
	if f == 0 {
		return "0"
	}
	if math.IsInf(f, 1) {
		return "infinity"
	}
	if math.IsInf(f, -1) {
		return "-infinity"
	}
	if math.IsNaN(f) {
		return "nan"
	}
	s := strconv.FormatFloat(f, 'g', 15, 64)
	if strings.Contains(s, "e+") && math.Abs(f) < 1e21 {
		// Whole numbers below 1e21 print in full (rounded to 15 digits).
		r, _ := strconv.ParseFloat(s, 64)
		s = strconv.FormatFloat(r, 'f', -1, 64)
	}
	return s
}

// formatFixed renders x with exactly digits decimals, rounding the exact
// binary value half away from zero.
func formatFixed(x float64, digits int) string {
	neg := x < 0
	exact := new(big.Float).SetFloat64(math.Abs(x)).Text('f', 1100)
	intPart, frac, _ := strings.Cut(exact, ".")
	for len(frac) < digits+1 {
		frac += "0"
	}
	keep := []byte(intPart + frac[:digits])
	if frac[digits] >= '5' {
		i := len(keep) - 1
		for ; i >= 0; i-- {
			if keep[i] == '9' {
				keep[i] = '0'
				continue
			}
			keep[i]++
			break
		}
		if i < 0 {
			keep = append([]byte{'1'}, keep...)
		}
	}
	ip := string(keep[:len(keep)-digits])
	fp := string(keep[len(keep)-digits:])
	s := ip
	if digits > 0 {
		s += "." + fp
	}
	if neg && strings.Trim(s, "0.") != "" {
		s = "-" + s
	}
	return s
}

// TypeName is the user-facing name of a value's type.
func TypeName(v Value) string {
	switch v.(type) {
	case VNumber, VInt:
		return "number"
	case VString:
		return "string"
	case VBytes:
		return "bytes"
	case VBool:
		return "boolean"
	case VNil:
		return "nil"
	case *VList:
		return "list"
	case *VRecord:
		return "record"
	case *VFunc:
		return "function"
	case *VFailure:
		return "failure"
	case *VHandle:
		return "handle"
	}
	return fmt.Sprintf("%T", v)
}

// article returns "a list", "an error", ... for messages.
func article(v Value) string {
	n := TypeName(v)
	if _, ok := v.(VNil); ok {
		return "nil"
	}
	if _, ok := v.(VBytes); ok {
		return "bytes"
	}
	return "a " + n
}
