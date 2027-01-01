package slopp

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type nativeFn func(c *Ctx, a []Value) (Value, error)

func (it *Interp) def(name string, min, max int, fn nativeFn) *VFunc {
	f := &VFunc{FuncInfo: &FuncInfo{Name: name, Min: min, Max: max, Native: fn, Bang: isBang(name)}}
	it.Globals.Set(name, f)
	return f
}

// pureFn adapts a function that cannot raise Go errors.
func pureFn(fn func(c *Ctx, a []Value) Value) nativeFn {
	return func(c *Ctx, a []Value) (Value, error) { return fn(c, a), nil }
}

func needs(name, want string, v Value) *VFailure {
	return NewFailure("%s needs %s, got %s", name, want, article(v))
}

func wantNum(name string, v Value) (float64, *VFailure) {
	switch x := v.(type) {
	case VNumber:
		return float64(x), nil
	case VInt:
		f, _ := x.float64()
		return f, nil
	}
	return 0, needs(name, "a number", v)
}

func wantInt(name string, v Value) (int, *VFailure) {
	switch x := v.(type) {
	case VInt:
		n, ok := x.Int64()
		if !ok || int64(int(n)) != n {
			return 0, needs(name, "a whole number", v)
		}
		return int(n), nil
	case VNumber:
		n := float64(x)
		if n != math.Trunc(n) || math.Abs(n) > 1e15 {
			return 0, needs(name, "a whole number", v)
		}
		return int(n), nil
	}
	return 0, needs(name, "a whole number", v)
}

func isNumber(v Value) bool {
	switch v.(type) {
	case VInt, VNumber:
		return true
	}
	return false
}

func wantStr(name string, v Value) (string, *VFailure) {
	if s, ok := v.(VString); ok {
		return string(s), nil
	}
	return "", needs(name, "a string", v)
}

func wantList(name string, v Value) (*VList, *VFailure) {
	if l, ok := v.(*VList); ok {
		return l, nil
	}
	return nil, needs(name, "a list", v)
}

func wantRec(name string, v Value) (*VRecord, *VFailure) {
	if r, ok := v.(*VRecord); ok {
		return r, nil
	}
	return nil, needs(name, "a record", v)
}

func wantFunc(name string, v Value) (*VFunc, *VFailure) {
	if f, ok := v.(*VFunc); ok {
		return f, nil
	}
	return nil, needs(name, "a function", v)
}

func wantBool(name, what string, v Value) (bool, *VFailure) {
	if b, ok := v.(VBool); ok {
		return bool(b), nil
	}
	return false, NewFailure("%s needs %s to return true or false, got %s", name, what, article(v))
}

// isFailure reports whether a callback result is a failure.
func asFailure(v Value) (*VFailure, bool) {
	f, ok := v.(*VFailure)
	return f, ok
}

func installBuiltins(it *Interp) {
	installOps(it)
	installListBuiltins(it)
	installStringBuiltins(it)
	installRecordBuiltins(it)
	installGetOr(it)
	installFailureBuiltins(it)
	installExpect(it)
	installMiscBuiltins(it)
}

// ---------------------------------------------------------------------------
// Operators.

func installOps(it *Interp) {
	bin := func(name string, intFn func(a, b VInt) (Value, *VFailure), floatFn func(a, b float64) (Value, *VFailure), err func(a, b Value) Value) {
		it.ops[name] = &VFunc{FuncInfo: &FuncInfo{Name: name, Min: 2, Max: 2, Native: pureFn(func(_ *Ctx, a []Value) Value {
			if ai, aok := a[0].(VInt); aok {
				if bi, bok := a[1].(VInt); bok {
					v, fl := intFn(ai, bi)
					if fl != nil {
						return fl
					}
					return v
				}
			}
			if isNumber(a[0]) && isNumber(a[1]) {
				x, fl := numFloat(name, a[0])
				if fl != nil {
					return fl
				}
				y, fl := numFloat(name, a[1])
				if fl != nil {
					return fl
				}
				v, fl := floatFn(x, y)
				if fl != nil {
					return fl
				}
				return v
			}
			return err(a[0], a[1])
		})}}
	}
	plusErr := func(a, b Value) Value {
		if _, s1 := a.(VString); s1 {
			if _, s2 := b.(VString); s2 {
				return VString(a.(VString) + b.(VString))
			}
		}
		msg := fmt.Sprintf("+ needs two numbers or two strings, got %s and %s", article(a), article(b))
		_, s1 := a.(VString)
		_, s2 := b.(VString)
		if s1 || s2 {
			msg += `; use str(x) or num(s), or interpolation "{x}"`
		}
		return &VFailure{Msg: msg}
	}
	badNum := func(name string) func(a, b Value) Value {
		return func(a, b Value) Value {
			bad := a
			if isNumber(a) {
				bad = b
			}
			return NewFailure("%s needs numbers, got %s", name, article(bad))
		}
	}
	bin("+", func(a, b VInt) (Value, *VFailure) { return intAdd(a, b), nil }, func(a, b float64) (Value, *VFailure) { return VNumber(a + b), nil }, plusErr)
	bin("-", func(a, b VInt) (Value, *VFailure) { return intSub(a, b), nil }, func(a, b float64) (Value, *VFailure) { return VNumber(a - b), nil }, badNum("-"))
	bin("*", func(a, b VInt) (Value, *VFailure) { return intMul(a, b), nil }, func(a, b float64) (Value, *VFailure) { return VNumber(a * b), nil }, badNum("*"))
	bin("/", func(a, b VInt) (Value, *VFailure) {
		if b.Sign() == 0 {
			return nil, NewFailure("division by zero")
		}
		x, fl := numFloat("/", a)
		if fl != nil {
			return nil, fl
		}
		y, fl := numFloat("/", b)
		if fl != nil {
			return nil, fl
		}
		return VNumber(x / y), nil
	}, func(a, b float64) (Value, *VFailure) {
		if b == 0 {
			return nil, NewFailure("division by zero")
		}
		return VNumber(a / b), nil
	}, badNum("/"))
	bin("mod", func(a, b VInt) (Value, *VFailure) {
		r, ok := intMod(a, b)
		if !ok {
			return nil, NewFailure("division by zero")
		}
		return r, nil
	}, func(a, b float64) (Value, *VFailure) {
		if b == 0 {
			return nil, NewFailure("division by zero")
		}
		return VNumber(a - b*math.Floor(a/b)), nil
	}, badNum("mod"))
	it.ops["-"] = &VFunc{FuncInfo: &FuncInfo{Name: "-", Min: 1, Max: 2, Native: pureFn(func(_ *Ctx, a []Value) Value {
		if len(a) == 1 {
			switch x := a[0].(type) {
			case VInt:
				return intNeg(x)
			case VNumber:
				return VNumber(-float64(x))
			}
			return needs("-", "numbers", a[0])
		}
		if ai, aok := a[0].(VInt); aok {
			if bi, bok := a[1].(VInt); bok {
				return intSub(ai, bi)
			}
		}
		if isNumber(a[0]) && isNumber(a[1]) {
			x, fl := numFloat("-", a[0])
			if fl != nil {
				return fl
			}
			y, fl := numFloat("-", a[1])
			if fl != nil {
				return fl
			}
			return VNumber(x - y)
		}
		bad := a[0]
		if isNumber(a[0]) {
			bad = a[1]
		}
		return NewFailure("- needs numbers, got %s", article(bad))
	})}}
	it.ops["=="] = &VFunc{FuncInfo: &FuncInfo{Name: "==", Min: 2, Max: 2, Native: pureFn(func(_ *Ctx, a []Value) Value { return VBool(Equal(a[0], a[1])) })}}
	it.ops["!="] = &VFunc{FuncInfo: &FuncInfo{Name: "!=", Min: 2, Max: 2, Native: pureFn(func(_ *Ctx, a []Value) Value { return VBool(!Equal(a[0], a[1])) })}}
	cmp := func(op string, f func(c int) bool) {
		it.ops[op] = &VFunc{FuncInfo: &FuncInfo{Name: op, Min: 2, Max: 2, Native: pureFn(func(_ *Ctx, a []Value) Value {
			c, fl := compare(op, a[0], a[1])
			if fl != nil {
				return fl
			}
			return VBool(f(c))
		})}}
	}
	cmp("<", func(c int) bool { return c < 0 })
	cmp(">", func(c int) bool { return c > 0 })
	cmp("<=", func(c int) bool { return c <= 0 })
	cmp(">=", func(c int) bool { return c >= 0 })
	for op, f := range it.ops {
		if op == "mod" {
			it.Globals.Set("mod", f)
		}
	}
	it.def("not", 1, 1, pureFn(func(_ *Ctx, a []Value) Value {
		b, ok := a[0].(VBool)
		if !ok {
			return needs("not", "true or false", a[0])
		}
		return !b
	}))
}

// compare orders two numbers or two strings.
func compare(name string, a, b Value) (int, *VFailure) {
	if isNumber(a) && isNumber(b) {
		c, _ := numericCmp(a, b)
		return c, nil
	}
	if x, ok := a.(VString); ok {
		if y, ok := b.(VString); ok {
			return strings.Compare(string(x), string(y)), nil
		}
	}
	return 0, NewFailure("%s needs two numbers or two strings, got %s and %s", name, article(a), article(b))
}

// ---------------------------------------------------------------------------
// Lists.

func installListBuiltins(it *Interp) {
	listFn := func(name string, fn func(c *Ctx, xs *VList, a []Value) (Value, error), arity int) {
		it.def(name, arity, arity, func(c *Ctx, a []Value) (Value, error) {
			xs, fl := wantList(name, a[0])
			if fl != nil {
				return fl, nil
			}
			return fn(c, xs, a)
		})
	}
	pick := func(name string, idx func(n int) int, what string) {
		listFn(name, func(_ *Ctx, xs *VList, _ []Value) (Value, error) {
			i := idx(xs.Len())
			if i < 0 || i >= xs.Len() {
				return NewFailure("%s needs a list with %s, got %s", name, what, plural(xs.Len(), "item")), nil
			}
			return xs.At(i), nil
		}, 1)
	}
	pick("first", func(int) int { return 0 }, "at least 1 item")
	pick("second", func(int) int { return 1 }, "at least 2 items")
	pick("third", func(int) int { return 2 }, "at least 3 items")
	pick("last", func(n int) int { return n - 1 }, "at least 1 item")
	listFn("rest", func(_ *Ctx, xs *VList, _ []Value) (Value, error) {
		if xs.Len() == 0 {
			return NewList(nil), nil
		}
		return xs.Slice(1, xs.Len()), nil
	}, 1)
	listFn("nth", func(_ *Ctx, xs *VList, a []Value) (Value, error) {
		i, fl := wantInt("nth", a[1])
		if fl != nil {
			return fl, nil
		}
		if i < 0 || i >= xs.Len() {
			return NewFailure("nth: index %d is out of range for a list of %s", i, plural(xs.Len(), "item")), nil
		}
		return xs.At(i), nil
	}, 2)
	listFn("insert", func(_ *Ctx, xs *VList, a []Value) (Value, error) {
		i, fl := listIndex("insert", xs, a[1], xs.Len())
		if fl != nil {
			return fl, nil
		}
		out := make([]Value, 0, xs.Len()+1)
		out = append(out, xs.Elems()[:i]...)
		out = append(out, a[2])
		out = append(out, xs.Elems()[i:]...)
		return NewList(out), nil
	}, 3)
	listFn("remove_at", func(_ *Ctx, xs *VList, a []Value) (Value, error) {
		i, fl := listIndex("remove_at", xs, a[1], xs.Len()-1)
		if fl != nil {
			return fl, nil
		}
		out := make([]Value, 0, xs.Len()-1)
		out = append(out, xs.Elems()[:i]...)
		out = append(out, xs.Elems()[i+1:]...)
		return NewList(out), nil
	}, 2)
	takeDrop := func(name string, take bool) {
		listFn(name, func(_ *Ctx, xs *VList, a []Value) (Value, error) {
			n, fl := wantInt(name, a[1])
			if fl != nil {
				return fl, nil
			}
			if n < 0 {
				return NewFailure("%s needs a count of 0 or more, got %d", name, n), nil
			}
			if n > xs.Len() {
				n = xs.Len()
			}
			if take {
				return xs.Slice(0, n), nil
			}
			return xs.Slice(n, xs.Len()), nil
		}, 2)
	}
	takeDrop("take", true)
	takeDrop("drop", false)
	it.def("length", 1, 1, pureFn(func(_ *Ctx, a []Value) Value {
		switch x := a[0].(type) {
		case *VList:
			return NewInt(int64(x.Len()))
		case VString:
			return NewInt(int64(len([]rune(string(x)))))
		case VBytes:
			return NewInt(int64(len(x.b)))
		case *VRecord:
			return NewInt(int64(x.Len()))
		}
		return needs("length", "a list, string, bytes or record", a[0])
	}))
	it.def("empty?", 1, 1, pureFn(func(_ *Ctx, a []Value) Value {
		switch x := a[0].(type) {
		case VNil:
			return VBool(true)
		case *VList:
			return VBool(x.Len() == 0)
		case VString:
			return VBool(len([]rune(string(x))) == 0)
		case VBytes:
			return VBool(len(x.b) == 0)
		case *VRecord:
			return VBool(x.Len() == 0)
		}
		return needs("empty?", "a list, string, record, bytes or nil", a[0])
	}))
	it.def("range", 2, 2, pureFn(func(_ *Ctx, a []Value) Value {
		lo, fl := wantInt("range", a[0])
		if fl != nil {
			return fl
		}
		hi, fl := wantInt("range", a[1])
		if fl != nil {
			return fl
		}
		if hi-lo > 10_000_000 {
			return NewFailure("range: %d items is too many", hi-lo)
		}
		var out []Value
		for i := lo; i < hi; i++ {
			out = append(out, NewInt(int64(i)))
		}
		return NewList(out)
	}))
	listFn("append", func(_ *Ctx, xs *VList, a []Value) (Value, error) { return xs.Append(a[1]), nil }, 2)
	listFn("concat", func(_ *Ctx, xs *VList, a []Value) (Value, error) {
		ys, fl := wantList("concat", a[1])
		if fl != nil {
			return fl, nil
		}
		out := xs
		for _, y := range ys.Elems() {
			out = out.Append(y)
		}
		return out, nil
	}, 2)

	// withFn wraps builtins taking (xs, f).
	withFn := func(name string, fn func(c *Ctx, xs *VList, f *VFunc) (Value, error)) {
		listFn(name, func(c *Ctx, xs *VList, a []Value) (Value, error) {
			f, fl := wantFunc(name, a[1])
			if fl != nil {
				return fl, nil
			}
			return fn(c, xs, f)
		}, 2)
	}
	// test calls a predicate; ok=false means res is a failure to return.
	test := func(c *Ctx, name string, f *VFunc, x Value) (bool, Value, error) {
		r, err := c.Call(f, x)
		if err != nil {
			return false, nil, err
		}
		if fl, ok := asFailure(r); ok {
			return false, fl, nil
		}
		b, fl := wantBool(name, "its test", r)
		if fl != nil {
			return false, fl, nil
		}
		return b, nil, nil
	}
	withFn("map", func(c *Ctx, xs *VList, f *VFunc) (Value, error) {
		if fl := c.arityCheck(f, 1); fl != nil {
			return fl, nil
		}
		out := make([]Value, xs.Len())
		for i, x := range xs.Elems() {
			r, err := c.Call(f, x)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return NewList(out), nil
	})
	filterLike := func(name string, keep bool, stopAtFirstFalse bool) {
		withFn(name, func(c *Ctx, xs *VList, f *VFunc) (Value, error) {
			var out []Value
			for _, x := range xs.Elems() {
				b, fl, err := test(c, name, f, x)
				if err != nil || fl != nil {
					return fl, err
				}
				if stopAtFirstFalse && !b {
					break
				}
				if b == keep {
					out = append(out, x)
				}
			}
			return NewList(out), nil
		})
	}
	filterLike("filter", true, false)
	filterLike("take_while", true, true)
	withFn("count", func(c *Ctx, xs *VList, f *VFunc) (Value, error) {
		n := 0
		for _, x := range xs.Elems() {
			b, fl, err := test(c, "count", f, x)
			if err != nil || fl != nil {
				return fl, err
			}
			if b {
				n++
			}
		}
		return NewInt(int64(n)), nil
	})
	withFn("find", func(c *Ctx, xs *VList, f *VFunc) (Value, error) {
		for _, x := range xs.Elems() {
			b, fl, err := test(c, "find", f, x)
			if err != nil || fl != nil {
				return fl, err
			}
			if b {
				return x, nil
			}
		}
		return VNil{}, nil
	})
	anyAll := func(name string, want bool) {
		withFn(name, func(c *Ctx, xs *VList, f *VFunc) (Value, error) {
			for _, x := range xs.Elems() {
				b, fl, err := test(c, name, f, x)
				if err != nil || fl != nil {
					return fl, err
				}
				if b == want {
					return VBool(want), nil
				}
			}
			return VBool(!want), nil
		})
	}
	anyAll("any?", true)
	anyAll("all?", false)
	it.def("reduce", 3, 3, func(c *Ctx, a []Value) (Value, error) {
		xs, fl := wantList("reduce", a[0])
		if fl != nil {
			return fl, nil
		}
		f, fl := wantFunc("reduce", a[2])
		if fl != nil {
			return fl, nil
		}
		acc := a[1]
		for _, x := range xs.Elems() {
			r, err := c.Call(f, acc, x)
			if err != nil {
				return nil, err
			}
			if fl, ok := asFailure(r); ok && !f.Bang {
				return fl, nil
			}
			acc = r
		}
		return acc, nil
	})
	withFn("sort", func(c *Ctx, xs *VList, f *VFunc) (Value, error) {
		out := append([]Value(nil), xs.Elems()...)
		var bad Value
		var gerr error
		sort.SliceStable(out, func(i, j int) bool {
			if bad != nil || gerr != nil {
				return false
			}
			r, err := c.Call(f, out[i], out[j])
			if err != nil {
				gerr = err
				return false
			}
			if fl, ok := asFailure(r); ok {
				bad = fl
				return false
			}
			bv, fl2 := wantBool("sort", "its comparator", r)
			if fl2 != nil {
				bad = fl2
				return false
			}
			return bv
		})
		if gerr != nil {
			return nil, gerr
		}
		if bad != nil {
			return bad, nil
		}
		return NewList(out), nil
	})
	// keyed computes key_fn for every element.
	keyed := func(c *Ctx, name string, xs *VList, f *VFunc) ([]Value, Value, error) {
		keys := make([]Value, xs.Len())
		for i, x := range xs.Elems() {
			k, err := c.Call(f, x)
			if err != nil {
				return nil, nil, err
			}
			if fl, ok := asFailure(k); ok {
				return nil, fl, nil
			}
			keys[i] = k
		}
		return keys, nil, nil
	}
	withFn("sort_by", func(c *Ctx, xs *VList, f *VFunc) (Value, error) {
		keys, fl, err := keyed(c, "sort_by", xs, f)
		if err != nil || fl != nil {
			return fl, err
		}
		idx := make([]int, xs.Len())
		for i := range idx {
			idx[i] = i
		}
		var bad *VFailure
		sort.SliceStable(idx, func(i, j int) bool {
			r, fl := compare("sort_by", keys[idx[i]], keys[idx[j]])
			if fl != nil && bad == nil {
				bad = fl
			}
			return r < 0
		})
		if bad != nil {
			return bad, nil
		}
		out := make([]Value, len(idx))
		for i, k := range idx {
			out[i] = xs.At(k)
		}
		return NewList(out), nil
	})
	extremeBy := func(name string, wantMax bool) {
		withFn(name, func(c *Ctx, xs *VList, f *VFunc) (Value, error) {
			if xs.Len() == 0 {
				return NewFailure("%s needs a non-empty list", name), nil
			}
			keys, fl, err := keyed(c, name, xs, f)
			if err != nil || fl != nil {
				return fl, err
			}
			best := 0
			for i := 1; i < len(keys); i++ {
				r, fl := compare(name, keys[i], keys[best])
				if fl != nil {
					return fl, nil
				}
				if (wantMax && r > 0) || (!wantMax && r < 0) {
					best = i
				}
			}
			return xs.At(best), nil
		})
	}
	extremeBy("min_by", false)
	extremeBy("max_by", true)
	withFn("find_index", func(c *Ctx, xs *VList, f *VFunc) (Value, error) {
		for i, x := range xs.Elems() {
			b, fl, err := test(c, "find_index", f, x)
			if err != nil || fl != nil {
				return fl, err
			}
			if b {
				return NewInt(int64(i)), nil
			}
		}
		return VNil{}, nil
	})
	// apply(xs, f) = f(...xs), data-first for pipes.
	withFn("apply", func(c *Ctx, xs *VList, f *VFunc) (Value, error) {
		return c.Call(f, xs.Elems()...)
	})
	extreme := func(name string, wantMax bool) {
		defExtreme := func(name string, fn func(c *Ctx, xs *VList, a []Value) (Value, error), _ int) {
			// min(xs) / max(xs), or the binary form min(a, b) / max(a, b).
			it.def(name, 1, 2, func(c *Ctx, a []Value) (Value, error) {
				if len(a) == 2 {
					r, fl := compare(name, a[1], a[0])
					if fl != nil {
						return fl, nil
					}
					if (wantMax && r > 0) || (!wantMax && r < 0) {
						return a[1], nil
					}
					return a[0], nil
				}
				xs, fl := wantList(name, a[0])
				if fl != nil {
					return fl, nil
				}
				return fn(c, xs, a)
			})
		}
		defExtreme(name, func(_ *Ctx, xs *VList, _ []Value) (Value, error) {
			if xs.Len() == 0 {
				return NewFailure("%s needs a non-empty list", name), nil
			}
			if f := firstFailure(xs); f != nil {
				return f, nil
			}
			best := xs.At(0)
			for _, x := range xs.Elems()[1:] {
				r, fl := compare(name, x, best)
				if fl != nil {
					return fl, nil
				}
				if (wantMax && r > 0) || (!wantMax && r < 0) {
					best = x
				}
			}
			return best, nil
		}, 1)
	}
	extreme("min", false)
	extreme("max", true)
	listFn("sum", func(_ *Ctx, xs *VList, _ []Value) (Value, error) {
		if f := firstFailure(xs); f != nil {
			return f, nil
		}
		var si VInt
		allInt := true
		total := 0.0
		for _, x := range xs.Elems() {
			if !isNumber(x) {
				return NewFailure("sum needs a list of numbers, found %s", article(x)), nil
			}
			if allInt {
				if iv, ok := x.(VInt); ok {
					si = intAdd(si, iv)
					continue
				}
				allInt = false
				f, fl := numFloat("sum", si)
				if fl != nil {
					return fl, nil
				}
				total = f
			}
			n, fl := numFloat("sum", x)
			if fl != nil {
				return fl, nil
			}
			total += n
		}
		if allInt {
			return si, nil
		}
		return VNumber(total), nil
	}, 1)
	listFn("zip", func(_ *Ctx, xs *VList, a []Value) (Value, error) {
		ys, fl := wantList("zip", a[1])
		if fl != nil {
			return fl, nil
		}
		n := xs.Len()
		if ys.Len() < n {
			n = ys.Len()
		}
		out := make([]Value, n)
		for i := 0; i < n; i++ {
			out[i] = NewList([]Value{xs.At(i), ys.At(i)})
		}
		return NewList(out), nil
	}, 2)
	withFn("group_by", func(c *Ctx, xs *VList, f *VFunc) (Value, error) {
		keys, fl, err := keyed(c, "group_by", xs, f)
		if err != nil || fl != nil {
			return fl, err
		}
		r := &VRecord{}
		for i, k := range keys {
			ks := ToString(k)
			cur, ok := r.Get(ks)
			if !ok {
				cur = NewList(nil)
			}
			r = r.Set(ks, cur.(*VList).Append(xs.At(i)))
		}
		return r, nil
	})
}

// arityCheck returns the runtime arity failure if fn can't take n
// arguments. map uses it up front: it keeps per-element failures (like a
// list literal) but fails as a whole when the callback can't be called.
func (c *Ctx) arityCheck(fn *VFunc, n int) *VFailure {
	min, max := fn.Arity()
	if n < min || n > max {
		return NewFailure("%s", arityMsg(fn.Name, min, max, n, c.Name, nil))
	}
	return nil
}

// ---------------------------------------------------------------------------
// Strings.

var numRe = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

func installStringBuiltins(it *Interp) {
	it.def("str", 1, 1, pureFn(func(_ *Ctx, a []Value) Value { return VString(ToString(a[0])) }))
	it.def("num", 1, 1, pureFn(func(_ *Ctx, a []Value) Value {
		switch n := a[0].(type) {
		case VNumber:
			return n
		case VInt:
			return n
		}
		s, fl := wantStr("num", a[0])
		if fl != nil {
			return fl
		}
		t := strings.TrimSpace(s)
		if !numRe.MatchString(t) {
			return NewFailure("num: %q is not a number", s)
		}
		if !strings.ContainsAny(t, ".eE") {
			v, ok := parseVInt(t)
			if !ok {
				return NewFailure("num: %q has too many digits", s)
			}
			return v
		}
		f, err := strconv.ParseFloat(t, 64)
		if err != nil {
			return NewFailure("num: %q is not a number", s)
		}
		return VNumber(f)
	}))
	str1 := func(name string, f func(s string) Value) {
		it.def(name, 1, 1, pureFn(func(_ *Ctx, a []Value) Value {
			s, fl := wantStr(name, a[0])
			if fl != nil {
				return fl
			}
			return f(s)
		}))
	}
	str2 := func(name string, f func(s, t string) Value) {
		it.def(name, 2, 2, pureFn(func(_ *Ctx, a []Value) Value {
			s, fl := wantStr(name, a[0])
			if fl != nil {
				return fl
			}
			t, fl := wantStr(name, a[1])
			if fl != nil {
				return fl
			}
			return f(s, t)
		}))
	}
	strList := func(ss []string) Value {
		out := make([]Value, len(ss))
		for i, s := range ss {
			out[i] = VString(s)
		}
		return NewList(out)
	}
	str2("split", func(s, sep string) Value {
		return strList(strings.Split(s, sep)) // an empty sep gives the characters
	})
	it.def("replace", 3, 3, pureFn(func(_ *Ctx, a []Value) Value {
		var ss [3]string
		for i := range ss {
			s, fl := wantStr("replace", a[i])
			if fl != nil {
				return fl
			}
			ss[i] = s
		}
		if ss[1] == "" {
			return NewFailure("replace needs a non-empty text to replace")
		}
		return VString(strings.ReplaceAll(ss[0], ss[1], ss[2]))
	}))
	it.def("slice", 2, 3, pureFn(func(_ *Ctx, a []Value) Value {
		s, fl := wantStr("slice", a[0])
		if fl != nil {
			return fl
		}
		from, fl := wantInt("slice", a[1])
		if fl != nil {
			return fl
		}
		to := len([]rune(s)) // end = length(s)
		if len(a) == 3 {
			if to, fl = wantInt("slice", a[2]); fl != nil {
				return fl
			}
		}
		if from < 0 || to < 0 {
			return NewFailure("slice needs positions of 0 or more, got %d and %d", from, to)
		}
		rs := []rune(s)
		if to > len(rs) {
			to = len(rs)
		}
		if from > to {
			from = to
		}
		return VString(rs[from:to])
	}))
	it.def("join", 1, 2, pureFn(func(_ *Ctx, a []Value) Value {
		xs, fl := wantList("join", a[0])
		if fl != nil {
			return fl
		}
		sep := "" // sep = ""
		if len(a) == 2 {
			if sep, fl = wantStr("join", a[1]); fl != nil {
				return fl
			}
		}
		if f := firstFailure(xs); f != nil {
			return f
		}
		parts := make([]string, xs.Len())
		for i, x := range xs.Elems() {
			parts[i] = ToString(x)
		}
		return VString(strings.Join(parts, sep))
	}))
	str2("contains?", func(s, t string) Value { return VBool(strings.Contains(s, t)) })
	str2("starts_with?", func(s, t string) Value { return VBool(strings.HasPrefix(s, t)) })
	str2("ends_with?", func(s, t string) Value { return VBool(strings.HasSuffix(s, t)) })
	str1("trim", func(s string) Value { return VString(strings.TrimSpace(s)) })
	str1("upper", func(s string) Value { return VString(strings.ToUpper(s)) })
	str1("lower", func(s string) Value { return VString(strings.ToLower(s)) })
	str1("lines", func(s string) Value {
		if s == "" {
			return NewList(nil)
		}
		ls := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
		for i := range ls {
			ls[i] = strings.TrimSuffix(ls[i], "\r")
		}
		return strList(ls)
	})
}

// ---------------------------------------------------------------------------
// Records.

func installRecordBuiltins(it *Interp) {
	recFn := func(name string, arity int, fn func(r *VRecord, a []Value) Value) {
		it.def(name, arity, arity, pureFn(func(_ *Ctx, a []Value) Value {
			r, fl := wantRec(name, a[0])
			if fl != nil {
				return fl
			}
			return fn(r, a)
		}))
	}
	keyArg := func(name string, v Value) (string, *VFailure) {
		s, ok := v.(VString)
		if !ok {
			return "", NewFailure("%s needs a string key, got %s", name, article(v))
		}
		return string(s), nil
	}
	it.def("has_keys?", 2, 2, pureFn(func(_ *Ctx, a []Value) Value {
		r, ok := a[0].(*VRecord)
		if !ok {
			return VBool(false)
		}
		ks, fl := wantList("has_keys?", a[1])
		if fl != nil {
			return fl
		}
		for _, k := range ks.Elems() {
			s, ok := k.(VString)
			if !ok {
				return VBool(false)
			}
			if _, ok := r.Get(string(s)); !ok {
				return VBool(false)
			}
		}
		return VBool(true)
	}))
	recFn("keys", 1, func(r *VRecord, _ []Value) Value {
		ks := r.Keys()
		out := make([]Value, len(ks))
		for i, k := range ks {
			out[i] = VString(k)
		}
		return NewList(out)
	})
	recFn("values", 1, func(r *VRecord, _ []Value) Value {
		var out []Value
		r.each(func(_ string, v Value) { out = append(out, v) })
		return NewList(out)
	})
	it.def("set", 3, 3, pureFn(func(_ *Ctx, a []Value) Value {
		switch x := a[0].(type) {
		case *VFailure:
			return x
		case *VList:
			if _, isText := a[1].(VString); isText {
				return NewFailure("set: this is a list; its index needs a whole number, got %s", article(a[1]))
			}
			i, fl := listIndex("set", x, a[1], x.Len()-1)
			if fl != nil {
				return fl
			}
			out := append([]Value(nil), x.Elems()...)
			out[i] = a[2]
			return NewList(out)
		case *VRecord:
			k, fl := keyArg("set", a[1])
			if fl != nil {
				return fl
			}
			return x.Set(k, a[2])
		}
		return needs("set", "a record or a list", a[0])
	}))
	recFn("merge", 2, func(r *VRecord, a []Value) Value {
		r2, fl := wantRec("merge", a[1])
		if fl != nil {
			return fl
		}
		if r2.Len() == 0 {
			return r
		}
		if r.Len() == 0 {
			return r2
		}
		b := newRecordBuilder(r.Len() + r2.Len())
		r.each(b.set)
		r2.each(b.set)
		return b.record()
	})
	recFn("pairs", 1, func(r *VRecord, _ []Value) Value {
		var out []Value
		r.each(func(k string, v Value) { out = append(out, NewList([]Value{VString(k), v})) })
		return NewList(out)
	})
	it.def("from_pairs", 1, 1, pureFn(func(_ *Ctx, a []Value) Value {
		xs, fl := wantList("from_pairs", a[0])
		if fl != nil {
			return fl
		}
		b := newRecordBuilder(xs.Len())
		for i, x := range xs.Elems() {
			if f, ok := x.(*VFailure); ok {
				return f
			}
			p, ok := x.(*VList)
			if ok && p.Len() == 2 {
				if f, isF := p.At(0).(*VFailure); isF {
					return f
				}
			}
			if !ok || p.Len() != 2 {
				return NewFailure("from_pairs needs a list of [key, value] pairs; item %d is %s", i, ToString(x))
			}
			k := ToString(p.At(0))
			if b.has(k) {
				return NewFailure("from_pairs: key %s appears twice", k)
			}
			b.set(k, p.At(1))
		}
		return b.record()
	}))
	recFn("without", 2, func(r *VRecord, a []Value) Value {
		if ks, ok := a[1].(*VList); ok {
			for _, kv := range ks.Elems() {
				k, fl := keyArg("without", kv)
				if fl != nil {
					return fl
				}
				r = r.Without(k)
			}
			return r
		}
		k, fl := keyArg("without", a[1])
		if fl != nil {
			return fl
		}
		return r.Without(k)
	})
	recFn("get", 2, func(r *VRecord, a []Value) Value {
		k, fl := keyArg("get", a[1])
		if fl != nil {
			return fl
		}
		if v, ok := r.Get(k); ok {
			return v
		}
		return NewFailure("%s", missingNameMsg("key", k, r.Keys()))
	})
}

// get_or reads a record field by name or a list item by index, returning
// the default when it is missing, nil (records) or out of range (lists).
func installGetOr(it *Interp) {
	it.def("get_or", 3, 3, pureFn(func(_ *Ctx, a []Value) Value {
		switch x := a[0].(type) {
		case *VRecord:
			k, ok := a[1].(VString)
			if !ok {
				return NewFailure("get_or needs a text key for a record, got %s", article(a[1]))
			}
			if v, ok := x.Get(string(k)); ok {
				if _, isNil := v.(VNil); !isNil {
					return v
				}
			}
			return a[2]
		case *VList:
			ii, fl := wantInt("get_or", a[1])
			if fl != nil {
				if fv, ok := asFloat(a[1]); ok {
					return NewFailure("get_or needs a whole-number index for a list, got %s", formatNumber(fv))
				}
				return NewFailure("get_or needs a whole-number index for a list, got %s", article(a[1]))
			}
			if ii < 0 || ii >= x.Len() {
				return a[2]
			}
			return x.Elems()[ii]
		default:
			return NewFailure("get_or needs a record or a list, got %s", article(a[0]))
		}
	}))
}

// ---------------------------------------------------------------------------
// Failures and predicates.

func installFailureBuiltins(it *Interp) {
	pred := func(name string, f func(v Value) bool) {
		fn := it.def(name, 1, 1, pureFn(func(_ *Ctx, a []Value) Value { return VBool(f(a[0])) }))
		fn.Receives = true
	}
	pred("failed?", func(v Value) bool { _, ok := v.(*VFailure); return ok })
	pred("nil?", func(v Value) bool { _, ok := v.(VNil); return ok })
	pred("number?", func(v Value) bool { return isNumber(v) })
	pred("string?", func(v Value) bool { _, ok := v.(VString); return ok })
	pred("bytes?", func(v Value) bool { _, ok := v.(VBytes); return ok })
	pred("bool?", func(v Value) bool { _, ok := v.(VBool); return ok })
	pred("list?", func(v Value) bool { _, ok := v.(*VList); return ok })
	pred("record?", func(v Value) bool { _, ok := v.(*VRecord); return ok })
	pred("function?", func(v Value) bool { _, ok := v.(*VFunc); return ok })
	pred("handle?", func(v Value) bool { _, ok := v.(*VHandle); return ok })

	it.def("fail", 1, 1, pureFn(func(_ *Ctx, a []Value) Value { return &VFailure{Msg: ToString(a[0])} }))
	it.def("otherwise!", 2, 2, pureFn(func(_ *Ctx, a []Value) Value {
		if _, ok := a[0].(*VFailure); ok {
			return a[1]
		}
		return a[0]
	}))
	it.def("message!", 1, 1, pureFn(func(_ *Ctx, a []Value) Value {
		if f, ok := a[0].(*VFailure); ok {
			return VString(f.Msg)
		}
		return needs("message!", "a failure", a[0])
	}))
	split := func(name string, wantFailed bool) {
		it.def(name, 1, 1, pureFn(func(_ *Ctx, a []Value) Value {
			xs, fl := wantList(name, a[0])
			if fl != nil {
				return fl
			}
			var out []Value
			for _, x := range xs.Elems() {
				if _, ok := x.(*VFailure); ok == wantFailed {
					out = append(out, x)
				}
			}
			return NewList(out)
		}))
	}
	split("failures", true)
	split("successes", false)
}

// ---------------------------------------------------------------------------
// Control, math, I/O.

func installMiscBuiltins(it *Interp) {
	it.def("loop", 3, 3, func(c *Ctx, a []Value) (Value, error) {
		step, fl := wantFunc("loop", a[1])
		if fl != nil {
			return fl, nil
		}
		done, fl := wantFunc("loop", a[2])
		if fl != nil {
			return fl, nil
		}
		s := a[0]
		for {
			d, err := c.Call(done, s)
			if err != nil {
				return nil, err
			}
			if fl, ok := asFailure(d); ok {
				return fl, nil
			}
			stop, fl := wantBool("loop", "its done test", d)
			if fl != nil {
				return fl, nil
			}
			if stop {
				return s, nil
			}
			s, err = c.Call(step, s)
			if err != nil {
				return nil, err
			}
			if fl, ok := asFailure(s); ok {
				return fl, nil
			}
		}
	})
	rounder := func(name string, f func(float64) float64) {
		it.def(name, 1, 1, pureFn(func(_ *Ctx, a []Value) Value {
			switch x := a[0].(type) {
			case VInt:
				return x
			case VNumber:
				r := f(float64(x))
				v, fl := floatToVInt(name, r)
				if fl != nil {
					return fl
				}
				return v
			}
			return needs(name, "a number", a[0])
		}))
	}
	rounder("round", math.Round)
	rounder("floor", math.Floor)
	rounder("ceil", math.Ceil)
	it.def("int", 1, 1, pureFn(func(_ *Ctx, a []Value) Value {
		v, fl := wantIntValue("int", a[0])
		if fl != nil {
			return fl
		}
		return v
	}))
	it.def("float", 1, 1, pureFn(func(_ *Ctx, a []Value) Value {
		switch x := a[0].(type) {
		case VNumber:
			return x
		case VInt:
			f, _ := x.float64()
			return VNumber(f)
		}
		return needs("float", "a number", a[0])
	}))
	it.def("div", 2, 2, pureFn(func(_ *Ctx, a []Value) Value {
		x, fl := wantIntValue("div", a[0])
		if fl != nil {
			return fl
		}
		y, fl := wantIntValue("div", a[1])
		if fl != nil {
			return fl
		}
		q, ok := intDiv(x, y)
		if !ok {
			return NewFailure("div: division by zero")
		}
		return q
	}))
	it.def("format", 2, 2, pureFn(func(_ *Ctx, a []Value) Value {
		d, fl := wantInt("format", a[1])
		if fl != nil {
			return fl
		}
		if d < 0 || d > 100 {
			return NewFailure("format needs 0 to 100 digits, got %d", d)
		}
		if iv, ok := a[0].(VInt); ok {
			s := iv.String()
			if d > 0 {
				s += "." + strings.Repeat("0", d)
			}
			return VString(s)
		}
		x, fl := wantNum("format", a[0])
		if fl != nil {
			return fl
		}
		if math.IsInf(x, 0) || math.IsNaN(x) {
			return VString(formatNumber(x))
		}
		return VString(formatFixed(x, d))
	}))
	it.def("check", 2, 2, pureFn(func(_ *Ctx, a []Value) Value {
		b, ok := a[0].(VBool)
		if !ok {
			return needs("check", "true or false", a[0])
		}
		if !b {
			return &VFailure{Msg: ToString(a[1])}
		}
		return VNil{}
	}))
	it.def("abs", 1, 1, pureFn(func(_ *Ctx, a []Value) Value {
		switch x := a[0].(type) {
		case VInt:
			return intAbs(x)
		case VNumber:
			return VNumber(math.Abs(float64(x)))
		}
		return needs("abs", "a number", a[0])
	}))
	it.def("caps", 0, 0, pureFn(func(c *Ctx, _ []Value) Value {
		var out []Value
		for _, n := range c.Env.capNames() {
			out = append(out, VString(n))
		}
		return NewList(out)
	}))
}

// listIndex checks a position argument: a whole number from 0 to max
// (max is length - 1 for an existing item, length where inserting at the
// end is allowed).
func listIndex(name string, xs *VList, v Value, max int) (int, *VFailure) {
	i, fl := wantInt(name, v)
	if fl != nil {
		return 0, fl
	}
	switch {
	case i < 0:
		return 0, NewFailure("%s: negative index %d; Slopp counts from 0", name, i)
	case i > max:
		if max < 0 {
			return 0, NewFailure("%s: index %d is out of range for an empty list", name, i)
		}
		return 0, NewFailure("%s: index %d is out of range for a list of %s (0 to %d)", name, i, plural(xs.Len(), "item"), max)
	}
	return i, nil
}

// firstFailure is the first item of xs that is a failure, or nil. Builtins
// that read items as data (sum, min, max, join, from_pairs) return it as it
// is, so the original message and line reach the user instead of a
// complaint about the list.
func firstFailure(xs *VList) *VFailure {
	for _, x := range xs.Elems() {
		if f, ok := x.(*VFailure); ok {
			return f
		}
	}
	return nil
}
