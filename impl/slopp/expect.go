package slopp

import (
	"fmt"
	"strings"
)

func installExpect(it *Interp) {
	it.def("expect", 2, 2, func(c *Ctx, a []Value) (Value, error) {
		msg, differ, err := expectDiff(c, "", a[0], a[1])
		if err != nil {
			return nil, err
		}
		if differ {
			return NewFailure("%s", msg), nil
		}
		return VNil{}, nil
	})
}

// repr shows a value as it is written, strings quoted.
func repr(v Value) string {
	var b strings.Builder
	writeValue(&b, v)
	return b.String()
}

// expectDiff describes the first place where got differs from want:
// "expected 2, got 3", or with a path into records and lists,
// "items[1].total: expected 2, got 3".
//
// A function anywhere in want is a matcher: it is called with the actual
// value there and returns nil or true (a match), or false or a failure
// (a mismatch; the failure's message says why).
func expectDiff(c *Ctx, path string, got, want Value) (string, bool, error) {
	at := func(msg string) string {
		if path == "" {
			return msg
		}
		return strings.TrimPrefix(path, ".") + ": " + msg
	}
	switch w := want.(type) {
	case *VFunc:
		r, err := c.Call(w, got)
		if err != nil {
			return "", false, err
		}
		switch x := r.(type) {
		case VNil:
			return "", false, nil
		case VBool:
			if x {
				return "", false, nil
			}
			return at(fmt.Sprintf("got %s, which doesn't match", repr(got))), true, nil
		case *VFailure:
			if strings.HasPrefix(x.Msg, ".") || strings.HasPrefix(x.Msg, "[") {
				// the matcher's message starts with its own path: join them
				return strings.TrimPrefix(path+x.Msg, "."), true, nil
			}
			return at(x.Msg), true, nil
		}
		return at(fmt.Sprintf("a matcher returns nil, true, false or a failure, got %s", article(r))), true, nil
	case *VRecord:
		g, ok := got.(*VRecord)
		if !ok {
			break
		}
		for _, k := range w.Keys() {
			wv, _ := w.Get(k)
			gv, found := g.Get(k)
			if !found {
				return strings.TrimPrefix(path+fieldPath(k), ".") + ": missing, expected " + repr(wv), true, nil
			}
			if msg, differ, err := expectDiff(c, path+fieldPath(k), gv, wv); differ || err != nil {
				return msg, differ, err
			}
		}
		for _, k := range g.Keys() {
			if _, found := w.Get(k); !found {
				gv, _ := g.Get(k)
				return strings.TrimPrefix(path+fieldPath(k), ".") + ": not expected, got " + repr(gv), true, nil
			}
		}
		return "", false, nil
	case *VList:
		g, ok := got.(*VList)
		if !ok {
			break
		}
		n := min(w.Len(), g.Len())
		for i := 0; i < n; i++ {
			if msg, differ, err := expectDiff(c, fmt.Sprintf("%s[%d]", path, i), g.At(i), w.At(i)); differ || err != nil {
				return msg, differ, err
			}
		}
		if w.Len() != g.Len() {
			extra := ""
			if g.Len() > w.Len() {
				extra = fmt.Sprintf("; the first extra one is %s", repr(g.At(w.Len())))
			} else {
				extra = fmt.Sprintf("; the first missing one is %s", repr(w.At(g.Len())))
			}
			return at(fmt.Sprintf("expected %s, got %d%s", plural(w.Len(), "item"), g.Len(), extra)), true, nil
		}
		return "", false, nil
	}
	if Equal(got, want) {
		return "", false, nil
	}
	return at(fmt.Sprintf("expected %s, got %s", repr(want), repr(got))), true, nil
}

func fieldPath(k string) string {
	if identRe.MatchString(k) {
		return "." + k
	}
	return "[" + quote(k) + "]"
}
