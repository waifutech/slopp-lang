package slopp

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// VInt is an exact Slopp integer. Small values use int64; values outside
// int64 use big.Int. Integers and floats are both the "number" type.
type VInt struct {
	n int64
	b *big.Int
}

const maxIntDigits = 4300 // text<->integer conversion cap (DoS guard)

func NewInt(n int64) VInt { return VInt{n: n} }

func NewUint(u uint64) VInt {
	if u <= math.MaxInt64 {
		return VInt{n: int64(u)}
	}
	return newBigInt(new(big.Int).SetUint64(u))
}

func newBigInt(b *big.Int) VInt {
	if b == nil {
		return VInt{}
	}
	if b.IsInt64() {
		return VInt{n: b.Int64()}
	}
	return VInt{b: new(big.Int).Set(b)}
}

func parseVInt(s string) (VInt, bool) {
	if len(strings.TrimPrefix(strings.TrimPrefix(s, "-"), "+")) > maxIntDigits {
		return VInt{}, false
	}
	i, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return VInt{}, false
	}
	return newBigInt(i), true
}

func (v VInt) Big() *big.Int {
	if v.b != nil {
		return v.b
	}
	return big.NewInt(v.n)
}

func (v VInt) Int64() (int64, bool) {
	if v.b != nil {
		return 0, false
	}
	return v.n, true
}

func (v VInt) Float64Value() (float64, bool) { return v.float64() }

func (v VInt) Uint64() (uint64, bool) {
	if v.Sign() < 0 {
		return 0, false
	}
	b := v.Big()
	if !b.IsUint64() {
		return 0, false
	}
	return b.Uint64(), true
}

func (v VInt) String() string {
	if v.b != nil {
		return v.b.String()
	}
	return strconv.FormatInt(v.n, 10)
}

// float64 returns the float value and whether it is exact.
func (v VInt) float64() (float64, bool) {
	if v.b == nil {
		if v.n >= -(1<<53) && v.n <= (1<<53) {
			return float64(v.n), true
		}
	}
	bi := v.Big()
	f, _ := new(big.Float).SetInt(bi).Float64()
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return f, false
	}
	rf := new(big.Rat).SetFloat64(f)
	if rf == nil {
		return f, false
	}
	return f, new(big.Rat).SetInt(bi).Cmp(rf) == 0
}

func toFloatAny(v Value) (float64, bool) {
	switch x := v.(type) {
	case VNumber:
		return float64(x), true
	case VInt:
		f, _ := x.float64()
		return f, true
	}
	return 0, false
}

// numFloat converts a numeric value to float64 for mixed arithmetic; an
// integer that cannot be represented exactly fails.
func numFloat(name string, v Value) (float64, *VFailure) {
	switch x := v.(type) {
	case VNumber:
		return float64(x), nil
	case VInt:
		f, exact := x.float64()
		if !exact {
			return 0, NewFailure("%s: integer %s can't be represented exactly as a float", name, x.String())
		}
		return f, nil
	}
	return 0, needs(name, "a number", v)
}

func numFloatPair(name string, a, b Value) (float64, float64, *VFailure) {
	x, fl := numFloat(name, a)
	if fl != nil {
		return 0, 0, fl
	}
	y, fl := numFloat(name, b)
	if fl != nil {
		return 0, 0, fl
	}
	return x, y, nil
}

// floorDivMod computes floored division and its matching remainder for int64.
func floorDivMod(a, b int64) (int64, int64) {
	q, r := a/b, a%b
	if r != 0 && (r < 0) != (b < 0) {
		q--
		r += b
	}
	return q, r
}

func bigFloorDivMod(a, b *big.Int) (*big.Int, *big.Int) {
	q := new(big.Int)
	r := new(big.Int)
	q.QuoRem(a, b, r)
	if r.Sign() != 0 && r.Sign() != b.Sign() {
		q.Sub(q, big.NewInt(1))
		r.Add(r, b)
	}
	return q, r
}

func intAdd(a, b VInt) VInt {
	if a.b == nil && b.b == nil {
		r := a.n + b.n
		if (b.n > 0 && r < a.n) || (b.n < 0 && r > a.n) {
			return newBigInt(new(big.Int).Add(a.Big(), b.Big()))
		}
		return NewInt(r)
	}
	return newBigInt(new(big.Int).Add(a.Big(), b.Big()))
}

func intSub(a, b VInt) VInt {
	if a.b == nil && b.b == nil {
		r := a.n - b.n
		if (b.n > 0 && r > a.n) || (b.n < 0 && r < a.n) {
			return newBigInt(new(big.Int).Sub(a.Big(), b.Big()))
		}
		return NewInt(r)
	}
	return newBigInt(new(big.Int).Sub(a.Big(), b.Big()))
}

func intMul(a, b VInt) VInt {
	if a.b == nil && b.b == nil {
		if a.n == 0 || b.n == 0 {
			return NewInt(0)
		}
		if a.n != math.MinInt64 && b.n != math.MinInt64 {
			aa, bb := a.n, b.n
			if aa < 0 {
				aa = -aa
			}
			if bb < 0 {
				bb = -bb
			}
			if aa <= math.MaxInt64/bb {
				return NewInt(a.n * b.n)
			}
		}
	}
	return newBigInt(new(big.Int).Mul(a.Big(), b.Big()))
}

func intMod(a, b VInt) (VInt, bool) {
	if b.b == nil && b.n == 0 {
		return VInt{}, false
	}
	if a.b == nil && b.b == nil {
		_, r := floorDivMod(a.n, b.n)
		return NewInt(r), true
	}
	_, r := bigFloorDivMod(a.Big(), b.Big())
	return newBigInt(r), true
}

func intDiv(a, b VInt) (VInt, bool) {
	if b.b == nil && b.n == 0 {
		return VInt{}, false
	}
	if a.b == nil && b.b == nil {
		if a.n == math.MinInt64 && b.n == -1 {
			return newBigInt(new(big.Int).Div(a.Big(), b.Big())), true
		}
		q, _ := floorDivMod(a.n, b.n)
		return NewInt(q), true
	}
	q, _ := bigFloorDivMod(a.Big(), b.Big())
	return newBigInt(q), true
}

func intNeg(a VInt) VInt {
	if a.b == nil {
		if a.n == math.MinInt64 {
			return newBigInt(new(big.Int).Neg(a.Big()))
		}
		return NewInt(-a.n)
	}
	return newBigInt(new(big.Int).Neg(a.b))
}

func intAbs(a VInt) VInt {
	if a.Sign() < 0 {
		return intNeg(a)
	}
	return a
}

func (v VInt) Sign() int {
	if v.b != nil {
		return v.b.Sign()
	}
	if v.n < 0 {
		return -1
	}
	if v.n > 0 {
		return 1
	}
	return 0
}

func intCmp(a, b VInt) int {
	if a.b == nil && b.b == nil {
		switch {
		case a.n < b.n:
			return -1
		case a.n > b.n:
			return 1
		}
		return 0
	}
	return a.Big().Cmp(b.Big())
}

func numericCmp(a, b Value) (int, bool) {
	switch x := a.(type) {
	case VInt:
		switch y := b.(type) {
		case VInt:
			return intCmp(x, y), true
		case VNumber:
			return cmpIntFloat(x, float64(y))
		}
	case VNumber:
		switch y := b.(type) {
		case VInt:
			c, ok := cmpIntFloat(y, float64(x))
			return -c, ok
		case VNumber:
			fx, fy := float64(x), float64(y)
			if math.IsNaN(fx) || math.IsNaN(fy) {
				return 0, true
			}
			switch {
			case fx < fy:
				return -1, true
			case fx > fy:
				return 1, true
			}
			return 0, true
		}
	}
	return 0, false
}

func cmpIntFloat(i VInt, f float64) (int, bool) {
	if math.IsNaN(f) {
		return 0, true
	}
	if math.IsInf(f, 1) {
		return -1, true
	}
	if math.IsInf(f, -1) {
		return 1, true
	}
	// Exact rational comparison: float64 values have an exact rational value.
	rf := new(big.Rat).SetFloat64(f)
	if rf == nil {
		return 0, false
	}
	return new(big.Rat).SetInt(i.Big()).Cmp(rf), true
}

func equalNumbers(a, b Value) (bool, bool) {
	switch x := a.(type) {
	case VInt:
		if y, ok := b.(VInt); ok {
			return intCmp(x, y) == 0, true
		}
		if y, ok := b.(VNumber); ok {
			f := float64(y)
			if math.IsNaN(f) || math.IsInf(f, 0) {
				return false, true
			}
			c, ok := cmpIntFloat(x, f)
			return c == 0, ok
		}
	case VNumber:
		if y, ok := b.(VNumber); ok {
			return x == y, true
		}
		if y, ok := b.(VInt); ok {
			f := float64(x)
			if math.IsNaN(f) || math.IsInf(f, 0) {
				return false, true
			}
			c, ok := cmpIntFloat(y, f)
			return c == 0, ok
		}
	}
	return false, false
}

func asFloat(v Value) (float64, bool) {
	switch x := v.(type) {
	case VNumber:
		return float64(x), true
	case VInt:
		f, _ := x.float64()
		return f, true
	}
	return 0, false
}

// wantIntValue returns an exact integer value for a whole number.
func wantIntValue(name string, v Value) (VInt, *VFailure) {
	switch x := v.(type) {
	case VInt:
		return x, nil
	case VNumber:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) {
			return VInt{}, needs(name, "a whole number", v)
		}
		return floatToVInt(name, f)
	}
	return VInt{}, needs(name, "a whole number", v)
}

func floatToVInt(name string, f float64) (VInt, *VFailure) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return VInt{}, NewFailure("%s: %s is not a finite integer", name, formatNumber(f))
	}
	if f >= -(1<<53) && f <= (1<<53) {
		return NewInt(int64(f)), nil
	}
	bi, _ := new(big.Float).SetFloat64(f).Int(nil)
	return newBigInt(bi), nil
}

func formatVInt(v VInt) string { return v.String() }

func intError(name string, v VInt) string {
	return fmt.Sprintf("%s: integer %s can't be represented exactly as a float", name, v.String())
}
