// Package host is the Go-side bridge for registering native Go functions as
// Slopp capabilities. It is a host convenience, not part of the language.
package host

import (
	"errors"
	"fmt"
	"reflect"
	"sort"

	"github.com/waifutech/slopp-lang/impl/slopp"
)

var errorType = reflect.TypeOf((*error)(nil)).Elem()

// RegisterGo registers fn (any Go func) as capability `name` in caps.
// Arguments are converted with sloppToGo, results with goToSlopp; a returned
// non-nil error and a panic both become Error values.
func RegisterGo(caps map[string]slopp.Value, name string, fn interface{}) {
	fv := reflect.ValueOf(fn)
	if fv.Kind() != reflect.Func {
		caps[name] = slopp.NativeFunc(name, 0, func([]slopp.Value) (slopp.Value, error) {
			return slopp.NewFailure("%s: registered value is not a function (%T)", name, fn), nil
		})
		return
	}
	ft := fv.Type()
	nIn := ft.NumIn()
	if ft.IsVariadic() {
		caps[name] = slopp.NativeFunc(name, 0, func([]slopp.Value) (slopp.Value, error) {
			return slopp.NewFailure("%s: variadic Go functions are not supported", name), nil
		})
		return
	}
	caps[name] = slopp.NativeFunc(name, nIn, func(args []slopp.Value) (result slopp.Value, err error) {
		if len(args) != nIn {
			return slopp.NewFailure("%s: expected %d args, got %d", name, nIn, len(args)), nil
		}
		in := make([]reflect.Value, nIn)
		for i, a := range args {
			v, cerr := sloppToGo(a, ft.In(i))
			if cerr != nil {
				return slopp.NewFailure("%s: argument %d: %v", name, i+1, cerr), nil
			}
			in[i] = v
		}
		defer func() {
			if r := recover(); r != nil {
				result, err = slopp.NewFailure("%s: panic: %v", name, r), nil
			}
		}()
		return convertResults(name, fv.Call(in)), nil
	})
}

func convertResults(name string, out []reflect.Value) slopp.Value {
	errOf := func(v reflect.Value) error {
		if v.IsNil() {
			return nil
		}
		return v.Interface().(error)
	}
	switch len(out) {
	case 0:
		return slopp.VNil{}
	case 1:
		if out[0].Type() == errorType {
			if err := errOf(out[0]); err != nil {
				return slopp.NewFailure("%s: %v", name, err)
			}
			return slopp.VNil{}
		}
		return goToSlopp(out[0].Interface())
	case 2:
		if out[1].Type() != errorType {
			return slopp.NewFailure("%s: second result must be error, got %s", name, out[1].Type())
		}
		if err := errOf(out[1]); err != nil {
			return slopp.NewFailure("%s: %v", name, err)
		}
		return goToSlopp(out[0].Interface())
	}
	return slopp.NewFailure("%s: Go functions may return at most (value, error)", name)
}

// goToSlopp converts a Go value. Unsupported types become an Error value,
// never a panic or a silent nil.
func goToSlopp(x interface{}) slopp.Value {
	if x == nil {
		return slopp.VNil{}
	}
	switch v := x.(type) {
	case slopp.Value:
		return v
	case bool:
		return slopp.VBool(v)
	case string:
		return slopp.VString(v)
	case []interface{}:
		out := make([]slopp.Value, len(v))
		for i, e := range v {
			out[i] = goToSlopp(e)
		}
		return slopp.NewList(out)
	case map[string]interface{}:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		vals := make([]slopp.Value, len(keys))
		for i, k := range keys {
			vals[i] = goToSlopp(v[k])
		}
		return slopp.NewRecord(keys, vals)
	}
	rv := reflect.ValueOf(x)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return slopp.NewInt(rv.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return slopp.NewUint(rv.Uint())
	case reflect.Float32, reflect.Float64:
		return slopp.VNumber(rv.Float())
	case reflect.Bool:
		return slopp.VBool(rv.Bool())
	case reflect.String:
		return slopp.VString(rv.String())
	case reflect.Slice, reflect.Array:
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			return slopp.NewList(nil)
		}
		out := make([]slopp.Value, rv.Len())
		for i := range out {
			out[i] = goToSlopp(rv.Index(i).Interface())
		}
		return slopp.NewList(out)
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			break
		}
		keys := make([]string, 0, rv.Len())
		for _, k := range rv.MapKeys() {
			keys = append(keys, k.String())
		}
		sort.Strings(keys)
		vals := make([]slopp.Value, len(keys))
		for i, k := range keys {
			vals[i] = goToSlopp(rv.MapIndex(reflect.ValueOf(k).Convert(rv.Type().Key())).Interface())
		}
		return slopp.NewRecord(keys, vals)
	}
	return slopp.NewFailure("cannot convert %T to Slopp", x)
}

// sloppToGo converts a Slopp value to the Go type t.
func sloppToGo(v slopp.Value, t reflect.Type) (reflect.Value, error) {
	if t == errorType {
		switch x := v.(type) {
		case *slopp.VFailure:
			return reflect.ValueOf(errors.New(x.Msg)), nil
		case slopp.VNil:
			return reflect.Zero(t), nil
		}
		return reflect.Value{}, fmt.Errorf("expected error, got %s", slopp.TypeName(v))
	}
	switch v.(type) {
	case *slopp.VFunc:
		return reflect.Value{}, fmt.Errorf("cannot pass a function to Go")
	case *slopp.VFailure:
		return reflect.Value{}, fmt.Errorf("cannot pass an Error to Go")
	case slopp.VNil:
		return reflect.Zero(t), nil
	}
	mismatch := func() (reflect.Value, error) {
		return reflect.Value{}, fmt.Errorf("expected %s, got %s", t, slopp.TypeName(v))
	}
	switch t.Kind() {
	case reflect.Interface:
		if t.NumMethod() != 0 {
			return mismatch()
		}
		g, err := toAny(v)
		if err != nil {
			return reflect.Value{}, err
		}
		if g == nil {
			return reflect.Zero(t), nil
		}
		return reflect.ValueOf(g), nil
	case reflect.String:
		s, ok := v.(slopp.VString)
		if !ok {
			return mismatch()
		}
		return reflect.ValueOf(string(s)).Convert(t), nil
	case reflect.Bool:
		b, ok := v.(slopp.VBool)
		if !ok {
			return mismatch()
		}
		return reflect.ValueOf(bool(b)).Convert(t), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		switch x := v.(type) {
		case slopp.VInt:
			if t.Kind() == reflect.Float32 || t.Kind() == reflect.Float64 {
				f, _ := x.Float64Value()
				return reflect.ValueOf(f).Convert(t), nil
			}
			if t.Kind() == reflect.Uint64 {
				if u, ok := x.Uint64(); ok {
					return reflect.ValueOf(u).Convert(t), nil
				}
				return reflect.Value{}, fmt.Errorf("integer %s is out of range for %s", x.String(), t)
			}
			if n, ok := x.Int64(); ok {
				if n < 0 && t.Kind() >= reflect.Uint && t.Kind() <= reflect.Uint64 {
					return reflect.Value{}, fmt.Errorf("expected a non-negative number for %s, got %v", t, x.String())
				}
				return reflect.ValueOf(n).Convert(t), nil
			}
			return reflect.Value{}, fmt.Errorf("integer %s is out of range for %s", x.String(), t)
		case slopp.VNumber:
			f := float64(x)
			if t.Kind() != reflect.Float32 && t.Kind() != reflect.Float64 && f != float64(int64(f)) {
				return reflect.Value{}, fmt.Errorf("expected a whole number for %s, got %v", t, f)
			}
			if f < 0 && t.Kind() >= reflect.Uint && t.Kind() <= reflect.Uint64 {
				return reflect.Value{}, fmt.Errorf("expected a non-negative number for %s, got %v", t, f)
			}
			return reflect.ValueOf(f).Convert(t), nil
		default:
			return mismatch()
		}
	case reflect.Slice:
		l, ok := v.(*slopp.VList)
		if !ok {
			return mismatch()
		}
		out := reflect.MakeSlice(t, l.Len(), l.Len())
		for i, e := range l.Elems() {
			ev, err := sloppToGo(e, t.Elem())
			if err != nil {
				return reflect.Value{}, fmt.Errorf("item %d: %v", i, err)
			}
			out.Index(i).Set(ev)
		}
		return out, nil
	case reflect.Map:
		r, ok := v.(*slopp.VRecord)
		if !ok || t.Key().Kind() != reflect.String {
			return mismatch()
		}
		out := reflect.MakeMapWithSize(t, r.Len())
		for _, k := range r.Keys() {
			ev, err := sloppToGo(field(r, k), t.Elem())
			if err != nil {
				return reflect.Value{}, fmt.Errorf("field %s: %v", k, err)
			}
			out.SetMapIndex(reflect.ValueOf(k).Convert(t.Key()), ev)
		}
		return out, nil
	}
	return mismatch()
}

// toAny converts to the natural Go representation (for interface{} targets).
func toAny(v slopp.Value) (interface{}, error) {
	switch x := v.(type) {
	case slopp.VNil:
		return nil, nil
	case slopp.VNumber:
		return float64(x), nil
	case slopp.VInt:
		if n, ok := x.Int64(); ok {
			return n, nil
		}
		return x.Big(), nil
	case slopp.VString:
		return string(x), nil
	case slopp.VBool:
		return bool(x), nil
	case *slopp.VList:
		out := make([]interface{}, x.Len())
		for i, e := range x.Elems() {
			g, err := toAny(e)
			if err != nil {
				return nil, err
			}
			out[i] = g
		}
		return out, nil
	case *slopp.VRecord:
		out := make(map[string]interface{}, x.Len())
		for _, k := range x.Keys() {
			g, err := toAny(field(x, k))
			if err != nil {
				return nil, err
			}
			out[k] = g
		}
		return out, nil
	case *slopp.VFunc:
		return nil, fmt.Errorf("cannot pass a function to Go")
	case *slopp.VFailure:
		return nil, fmt.Errorf("cannot pass an Error to Go")
	}
	return nil, fmt.Errorf("cannot convert %s to Go", slopp.TypeName(v))
}

func field(r *slopp.VRecord, k string) slopp.Value {
	v, _ := r.Get(k)
	return v
}
