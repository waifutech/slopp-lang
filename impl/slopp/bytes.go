package slopp

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"math"
	bigint "math/big"
	"strings"
	"unicode/utf8"
)

// Bytes. VBytes is an immutable bytes value: binary data for moving around,
// reading numeric fields and tweaking; heavy computation stays in tools.
// Pure helpers are @bytes.* (no grant, every profile; "@ = host-provided,
// effectful ones need grants"). One value is capped at MaxBytes.

// MaxBytes is the size cap for one bytes value (runner flag territory).
var MaxBytes = 64 << 20

func (v VBytes) Len() int { return len(v.b) }

// NewBytes takes ownership of b (the caller must not modify it afterwards).
func NewBytes(b []byte) VBytes { return VBytes{b: b} }

// NewBytesCopy copies b into a new bytes value.
func NewBytesCopy(b []byte) VBytes { return VBytes{b: append([]byte(nil), b...)} }

// bytesCharge adds steps for a bytes value created in the script:
// 1 + ceil(n / 64 KiB), so big values burn the step budget.
func bytesCharge(c *Ctx, n int) { chargeSize(c, n) }

func bytesSizeFail(name string, n int) *VFailure {
	if name == "fs.load" {
		return NewFailure("%s: %d bytes is over the %d MiB limit for one bytes value; use @fs.open with std:lines for large files", name, n, MaxBytes>>20)
	}
	return NewFailure("%s: %d bytes is over the %d MiB limit for one bytes value", name, n, MaxBytes>>20)
}

func wantBytes(name string, v Value) (VBytes, *VFailure) {
	if b, ok := v.(VBytes); ok {
		return b, nil
	}
	return VBytes{}, needs(name, "bytes", v)
}

// textOrBytes accepts text or bytes (for ops that take either).
func textOrBytes(name string, v Value) ([]byte, *VFailure) {
	switch x := v.(type) {
	case VString:
		return []byte(x), nil
	case VBytes:
		return x.b, nil
	}
	return nil, needs(name, "text or bytes", v)
}

func bytesToText(cname string, b VBytes, lossy bool) Value {
	if utf8.Valid(b.b) {
		return VString(b.b)
	}
	if lossy {
		return VString(lossyUTF8(b.b))
	}
	return NewFailure("%s: not valid UTF-8 text; use {lossy: true} to replace bad bytes, or bytes.to_base64 to keep them exact", cname)
}

func bytesDisplay(b VBytes, mode string) string {
	if mode == "preview" {
		mode = "hex"
	}
	if mode == "" {
		return "<bytes " + itoa(len(b.b)) + ">"
	}
	show := len(b.b)
	if show > 8 {
		show = 8
	}
	part := b.b[:show]
	label, enc := "hex", hex.EncodeToString(part)
	if mode == "base64" {
		label, enc = "base64", base64.RawStdEncoding.EncodeToString(part)
	}
	ell := ""
	if len(b.b) > show {
		ell = "…"
	}
	return "<bytes " + itoa(len(b.b)) + " " + label + " " + enc + ell + ">"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// chargeSize adds steps for a big value (> 64 KiB) created in the script.
func chargeSize(c *Ctx, n int) {
	if c != nil && c.It != nil && n > 65536 {
		c.It.steps += 1 + (n+65535)/65536
	}
}

// lossyUTF8 decodes UTF-8 replacing each maximal invalid subpart with one
// U+FFFD (WHATWG encoding rules), not Go's per-run behaviour.
func lossyUTF8(b []byte) string {
	var out strings.Builder
	for i := 0; i < len(b); {
		c := b[i]
		if c < 0x80 {
			out.WriteByte(c)
			i++
			continue
		}
		r, sz := utf8.DecodeRune(b[i:])
		if !(r == utf8.RuneError && sz == 1) {
			out.WriteRune(r)
			i += sz
			continue
		}
		take := 1
		if c >= 0xC2 && c <= 0xF4 && i+1 < len(b) {
			b1 := b[i+1]
			ok1 := false
			switch {
			case c == 0xE0:
				ok1 = b1 >= 0xA0 && b1 <= 0xBF
			case c == 0xED:
				ok1 = b1 >= 0x80 && b1 <= 0x9F
			case c == 0xF0:
				ok1 = b1 >= 0x90 && b1 <= 0xBF
			case c == 0xF4:
				ok1 = b1 >= 0x80 && b1 <= 0x8F
			default:
				ok1 = b1 >= 0x80 && b1 <= 0xBF
			}
			if ok1 {
				take = 2
				need := 2
				if c >= 0xF0 {
					need = 4
				} else if c >= 0xE0 {
					need = 3
				}
				for j := 2; j < need && i+j < len(b); j++ {
					if b[i+j] < 0x80 || b[i+j] > 0xBF {
						break
					}
					take++
				}
			}
		}
		out.WriteRune(utf8.RuneError)
		i += take
	}
	return out.String()
}

// roundIEEE rounds x to an IEEE binary format with ebits exponent bits and
// mbits mantissa bits, nearest-even, directly from float64 (no double
// rounding). overflow is true when a finite x rounds to infinity.
func roundIEEE(x float64, ebits, mbits int) (bits uint64, overflow bool) {
	const f64m = 52
	signBit := uint64(1) << (ebits + mbits)
	allExp := ((uint64(1) << ebits) - 1) << mbits
	sign := uint64(0)
	if math.Signbit(x) {
		sign = signBit
	}
	if math.IsNaN(x) {
		frac := math.Float64bits(x) & ((uint64(1) << f64m) - 1)
		m := frac
		if mbits < f64m {
			m = frac >> (f64m - mbits)
		}
		m |= uint64(1) << (mbits - 1)
		return sign | allExp | m, false
	}
	if math.IsInf(x, 0) {
		return sign | allExp, false
	}
	ax := math.Abs(x)
	if ax == 0 {
		return sign, false
	}
	bias := (1 << (ebits - 1)) - 1
	emin, emax := 1-bias, bias
	fr, e := math.Frexp(ax)
	fr *= 2
	e--
	_ = fr
	quantumExp := e - mbits
	subnormal := false
	if e < emin {
		quantumExp = emin - mbits
		subnormal = true
	}
	q := math.RoundToEven(math.Ldexp(ax, -quantumExp))
	if subnormal {
		if q <= 0 {
			return sign, false
		}
		if q >= float64(uint64(1)<<mbits) {
			return sign | (1 << mbits), false
		}
		return sign | uint64(q), false
	}
	if q >= float64(uint64(1)<<(mbits+1)) {
		q = float64(uint64(1) << mbits)
		e++
	}
	if e > emax {
		return sign | allExp, true
	}
	expField := uint64(e + bias)
	m := uint64(q) - (uint64(1) << mbits)
	return sign | (expField << mbits) | m, false
}

// decodeIEEE turns bits of an ebits/mbits float into float64.
func decodeIEEE(bits uint64, ebits, mbits int) float64 {
	bias := (1 << (ebits - 1)) - 1
	sign := bits >> (ebits + mbits) & 1
	exp := (bits >> mbits) & ((uint64(1) << ebits) - 1)
	mant := bits & ((uint64(1) << mbits) - 1)
	maxExp := uint64((1 << ebits) - 1)
	if exp == maxExp {
		if mant == 0 {
			if sign == 1 {
				return math.Inf(-1)
			}
			return math.Inf(1)
		}
		fb := ((uint64(1) << 11) - 1) << 52
		if mbits < 52 {
			fb |= (mant | (uint64(1) << (mbits - 1))) << (52 - mbits)
		} else {
			fb |= mant
		}
		if sign == 1 {
			fb |= 1 << 63
		}
		return math.Float64frombits(fb)
	}
	var v float64
	if exp == 0 {
		if mant == 0 {
			if sign == 1 {
				return math.Copysign(0, -1)
			}
			return 0
		}
		v = math.Ldexp(float64(mant), 1-bias-mbits)
	} else {
		v = math.Ldexp(float64(mant)+float64(uint64(1)<<mbits), int(exp)-bias-mbits)
	}
	if sign == 1 {
		v = -v
	}
	return v
}

type bytesCapDef struct {
	min, max int
	fn       func(c *Ctx, a []Value) Value
}

var bytesCapDefs = map[string]bytesCapDef{
	"bytes.from_text": {1, 1, func(c *Ctx, a []Value) Value {
		s, fl := wantStr("@bytes.from_text", a[0])
		if fl != nil {
			return fl
		}
		bytesCharge(c, len(s))
		return NewBytesCopy([]byte(s))
	}},
	"bytes.to_text": {1, 2, func(c *Ctx, a []Value) Value {
		b, fl := wantBytes("@bytes.to_text", a[0])
		if fl != nil {
			return fl
		}
		lossy := false
		if len(a) == 2 {
			opts, fl := wantRec("@bytes.to_text", a[1])
			if fl != nil {
				return fl
			}
			var bad *VFailure
			opts.each(func(k string, v Value) {
				if bad != nil {
					return
				}
				if k != "lossy" {
					bad = NewFailure("bytes.to_text: unknown option %s (use lossy)", k)
					return
				}
				x, ok := v.(VBool)
				if !ok {
					bad = needs("@bytes.to_text", "lossy as true or false", v)
					return
				}
				lossy = bool(x)
			})
			if bad != nil {
				return bad
			}
		}
		out := bytesToText("bytes.to_text", b, lossy)
		if sv, ok := out.(VString); ok {
			chargeSize(c, len(sv))
		}
		return out
	}},
	"bytes.from_base64": {1, 2, func(c *Ctx, a []Value) Value {
		s, fl := wantStr("@bytes.from_base64", a[0])
		if fl != nil {
			return fl
		}
		url := false
		if len(a) == 2 {
			opts, fl := wantRec("@bytes.from_base64", a[1])
			if fl != nil {
				return fl
			}
			var bad *VFailure
			opts.each(func(k string, v Value) {
				if bad != nil {
					return
				}
				if k != "url" {
					bad = NewFailure("bytes.from_base64: unknown option %s (use url)", k)
					return
				}
				b, ok := v.(VBool)
				if !ok {
					bad = needs("@bytes.from_base64", "url as true or false", v)
					return
				}
				url = bool(b)
			})
			if bad != nil {
				return bad
			}
		}
		s = strings.NewReplacer("\r", "", "\n", "").Replace(s)
		var out []byte
		var err error
		if url {
			out, err = base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
		} else {
			out, err = base64.StdEncoding.DecodeString(s)
		}
		if err != nil {
			return NewFailure("bytes.from_base64: not valid base64: %v", err)
		}
		if len(out) > MaxBytes {
			return bytesSizeFail("bytes.from_base64", len(out))
		}
		bytesCharge(c, len(out))
		return NewBytes(out)
	}},
	"bytes.to_base64": {1, 2, func(c *Ctx, a []Value) Value {
		b, fl := wantBytes("@bytes.to_base64", a[0])
		if fl != nil {
			return fl
		}
		url := false
		if len(a) == 2 {
			opts, fl := wantRec("@bytes.to_base64", a[1])
			if fl != nil {
				return fl
			}
			var bad *VFailure
			opts.each(func(k string, v Value) {
				if bad != nil {
					return
				}
				if k != "url" {
					bad = NewFailure("bytes.to_base64: unknown option %s (use url)", k)
					return
				}
				bb, ok := v.(VBool)
				if !ok {
					bad = needs("@bytes.to_base64", "url as true or false", v)
					return
				}
				url = bool(bb)
			})
			if bad != nil {
				return bad
			}
		}
		out := base64.StdEncoding.EncodeToString(b.b)
		if url {
			out = base64.RawURLEncoding.EncodeToString(b.b)
		}
		chargeSize(c, len(out))
		return VString(out)
	}},
	"bytes.from_hex": {1, 1, func(c *Ctx, a []Value) Value {
		s, fl := wantStr("@bytes.from_hex", a[0])
		if fl != nil {
			return fl
		}
		out, err := hex.DecodeString(s)
		if err != nil {
			return NewFailure("bytes.from_hex: not valid hex: %v", err)
		}
		bytesCharge(c, len(out))
		return NewBytes(out)
	}},
	"bytes.to_hex": {1, 1, func(c *Ctx, a []Value) Value {
		b, fl := wantBytes("@bytes.to_hex", a[0])
		if fl != nil {
			return fl
		}
		out := hex.EncodeToString(b.b)
		chargeSize(c, len(out))
		return VString(out)
	}},
	"bytes.of": {1, 1, func(c *Ctx, a []Value) Value {
		xs, fl := wantList("@bytes.of", a[0])
		if fl != nil {
			return fl
		}
		elems := xs.Elems()
		if len(elems) > MaxBytes {
			return bytesSizeFail("bytes.of", len(elems))
		}
		out := make([]byte, len(elems))
		for i, e := range elems {
			v, fl := wantIntValue("bytes.of", e)
			if fl != nil {
				return NewFailure("bytes.of: items must be whole numbers 0..255, got %s at %d", article(e), i)
			}
			if v.Sign() < 0 || v.Big().Cmp(bigint.NewInt(255)) > 0 {
				return NewFailure("bytes.of: items must be whole numbers 0..255, got %s at %d", article(e), i)
			}
			out[i] = byte(v.Big().Uint64())
		}
		bytesCharge(c, len(out))
		return NewBytes(out)
	}},
	"bytes.to_list": {1, 1, func(_ *Ctx, a []Value) Value {
		b, fl := wantBytes("@bytes.to_list", a[0])
		if fl != nil {
			return fl
		}
		if len(b.b) > 1<<20 {
			return NewFailure("bytes.to_list: %d bytes is over the 1 MiB limit; use bytes.slice for pieces", len(b.b))
		}
		out := make([]Value, len(b.b))
		for i, x := range b.b {
			out[i] = NewInt(int64(x))
		}
		return NewList(out)
	}},
	"bytes.slice": {3, 3, func(c *Ctx, a []Value) Value {
		b, fl := wantBytes("@bytes.slice", a[0])
		if fl != nil {
			return fl
		}
		from, fl := wantInt("@bytes.slice", a[1])
		if fl != nil {
			return fl
		}
		to, fl := wantInt("@bytes.slice", a[2])
		if fl != nil {
			return fl
		}
		if from < 0 || to < from || to > len(b.b) {
			return NewFailure("bytes.slice: needs 0 <= from <= to <= %d, got %d and %d", len(b.b), from, to)
		}
		part := b.b[from:to]
		n := len(part)
		if n < len(b.b)/4 && len(b.b) > 1<<20 {
			part = append([]byte(nil), part...) // don't pin a big value for a small slice
		}
		bytesCharge(c, n)
		return VBytes{b: part}
	}},
	"bytes.concat": {1, 1, func(c *Ctx, a []Value) Value {
		xs, fl := wantList("@bytes.concat", a[0])
		if fl != nil {
			return fl
		}
		total := 0
		parts := make([][]byte, 0, xs.Len())
		for _, e := range xs.Elems() {
			b, fl := wantBytes("@bytes.concat", e)
			if fl != nil {
				return fl
			}
			total += len(b.b)
			if total > MaxBytes {
				return bytesSizeFail("bytes.concat", total)
			}
			parts = append(parts, b.b)
		}
		out := make([]byte, 0, total)
		for _, p := range parts {
			out = append(out, p...)
		}
		bytesCharge(c, total)
		return NewBytes(out)
	}},
	"bytes.find": {2, 3, func(_ *Ctx, a []Value) Value {
		b, fl := wantBytes("@bytes.find", a[0])
		if fl != nil {
			return fl
		}
		needle, fl := wantBytes("@bytes.find", a[1])
		if fl != nil {
			return fl
		}
		from := 0
		if len(a) == 3 {
			opts, fl := wantRec("@bytes.find", a[2])
			if fl != nil {
				return fl
			}
			var bad *VFailure
			opts.each(func(k string, v Value) {
				if bad != nil {
					return
				}
				if k != "from" {
					bad = NewFailure("bytes.find: unknown option %s (use from)", k)
					return
				}
				n, fl := wantInt("@bytes.find", v)
				if fl != nil {
					bad = NewFailure("bytes.find: from as a whole number")
					return
				}
				from = n
			})
			if bad != nil {
				return bad
			}
		}
		if from < 0 || from > len(b.b) {
			return NewFailure("bytes.find: from must be 0..%d, got %d", len(b.b), from)
		}
		i := bytes.Index(b.b[from:], needle.b)
		if i < 0 {
			return VNil{}
		}
		return NewInt(int64(from + i))
	}},
	"bytes.at": {2, 2, func(_ *Ctx, a []Value) Value {
		b, fl := wantBytes("@bytes.at", a[0])
		if fl != nil {
			return fl
		}
		i, fl := wantInt("@bytes.at", a[1])
		if fl != nil {
			return fl
		}
		if i < 0 || i >= len(b.b) {
			if len(b.b) == 0 {
				return NewFailure("bytes.at: index %d is out of range; the value has 0 bytes", i)
			}
			return NewFailure("bytes.at: index %d is out of range (0..%d)", i, len(b.b)-1)
		}
		return NewInt(int64(b.b[i]))
	}},
	"bytes.starts_with?": {2, 2, func(_ *Ctx, a []Value) Value {
		b, fl := wantBytes("@bytes.starts_with?", a[0])
		if fl != nil {
			return fl
		}
		pre, fl := wantBytes("@bytes.starts_with?", a[1])
		if fl != nil {
			return fl
		}
		return VBool(bytes.HasPrefix(b.b, pre.b))
	}},
	"bytes.read_num":  {2, 3, bytesReadNum},
	"bytes.write_num": {3, 4, bytesWriteNum},
}

var nativeBigEndian = func() bool {
	var b [2]byte
	binary.NativeEndian.PutUint16(b[:], 1)
	return b[1] == 1
}()

var numTypeSize = map[string]int{"u8": 1, "i8": 1, "u16": 2, "i16": 2, "u32": 4, "i32": 4, "u64": 8, "i64": 8, "f16": 2, "bf16": 2, "f32": 4, "f64": 8}

const numTypeList = "u8, u16, u32, u64, i8, i16, i32, i64, f16, bf16, f32 or f64"

func numTypeOpts(cname string, opts *VRecord) (typ string, big bool, fl *VFailure) {
	endianSet := false
	if opts != nil {
		var bad *VFailure
		opts.each(func(k string, v Value) {
			if bad != nil {
				return
			}
			switch k {
			case "type":
				s, ok := v.(VString)
				if !ok {
					bad = needs(cname, "type as text ("+numTypeList+")", v)
					return
				}
				if _, ok := numTypeSize[string(s)]; !ok {
					bad = NewFailure("%s: unknown number type %q (use %s)", cname, string(s), numTypeList)
					return
				}
				typ = string(s)
			case "endian":
				s, ok := v.(VString)
				if !ok || (string(s) != "little" && string(s) != "big" && string(s) != "native") {
					bad = NewFailure("%s: endian must be \"little\", \"big\" or \"native\"", cname)
					return
				}
				switch string(s) {
				case "big":
					big = true
				case "native":
					big = nativeBigEndian
				}
				endianSet = true
			default:
				bad = NewFailure("%s: unknown option %s (use type and endian)", cname, k)
			}
		})
		if bad != nil {
			return "", false, bad
		}
	}
	if typ == "" {
		return "", false, NewFailure("%s: needs type (%s)", cname, numTypeList)
	}
	if numTypeSize[typ] > 1 && !endianSet {
		return "", false, NewFailure("%s: %s needs endian (\"little\", \"big\" or \"native\")", cname, typ)
	}
	return typ, big, nil
}

func bytesReadNum(_ *Ctx, a []Value) Value {
	b, fl := wantBytes("@bytes.read_num", a[0])
	if fl != nil {
		return fl
	}
	off, fl := wantInt("@bytes.read_num", a[1])
	if fl != nil {
		return fl
	}
	var opts *VRecord
	if len(a) == 3 {
		opts, fl = wantRec("@bytes.read_num", a[2])
		if fl != nil {
			return fl
		}
	}
	typ, big, fl := numTypeOpts("bytes.read_num", opts)
	if fl != nil {
		return fl
	}
	n := numTypeSize[typ]
	if off < 0 || off+n > len(b.b) {
		return NewFailure("bytes.read_num: offset %d + %d bytes exceeds length %d", off, n, len(b.b))
	}
	p := b.b[off : off+n]
	var order binary.ByteOrder = binary.LittleEndian
	if big {
		order = binary.BigEndian
	}
	switch typ {
	case "u8":
		return NewInt(int64(p[0]))
	case "i8":
		return NewInt(int64(int8(p[0])))
	case "u16":
		return NewInt(int64(order.Uint16(p)))
	case "i16":
		return NewInt(int64(int16(order.Uint16(p))))
	case "u32":
		return NewInt(int64(order.Uint32(p)))
	case "i32":
		return NewInt(int64(int32(order.Uint32(p))))
	case "u64":
		return newBigInt(new(bigint.Int).SetUint64(order.Uint64(p)))
	case "i64":
		return NewInt(int64(order.Uint64(p)))
	case "f16":
		return VNumber(decodeIEEE(uint64(order.Uint16(p)), 5, 10))
	case "bf16":
		return VNumber(decodeIEEE(uint64(order.Uint16(p)), 8, 7))
	case "f32":
		return VNumber(decodeIEEE(uint64(order.Uint32(p)), 8, 23))
	default: // f64
		return VNumber(decodeIEEE(order.Uint64(p), 11, 52))
	}
}

func bytesWriteNum(c *Ctx, a []Value) Value {
	b, fl := wantBytes("@bytes.write_num", a[0])
	if fl != nil {
		return fl
	}
	off, fl := wantInt("@bytes.write_num", a[1])
	if fl != nil {
		return fl
	}
	var iv VInt
	haveInt := false
	x := 0.0
	switch v := a[2].(type) {
	case VInt:
		iv, haveInt = v, true
		x, _ = v.float64()
	case VNumber:
		x = float64(v)
	default:
		return needs("@bytes.write_num", "a number", a[2])
	}
	var opts *VRecord
	if len(a) == 4 {
		opts, fl = wantRec("@bytes.write_num", a[3])
		if fl != nil {
			return fl
		}
	}
	typ, big, fl := numTypeOpts("bytes.write_num", opts)
	if fl != nil {
		return fl
	}
	n := numTypeSize[typ]
	if off < 0 || off+n > len(b.b) {
		return NewFailure("bytes.write_num: offset %d + %d bytes exceeds length %d", off, n, len(b.b))
	}
	toInt := func() (VInt, *VFailure) {
		if haveInt {
			return iv, nil
		}
		if x != math.Trunc(x) || math.IsNaN(x) || math.IsInf(x, 0) {
			return VInt{}, NewFailure("bytes.write_num: %s needs a whole number, got %s", typ, formatNumber(x))
		}
		return wantIntValue("bytes.write_num", a[2])
	}
	rangeFail := func(lo, hi string) *VFailure {
		return NewFailure("bytes.write_num: %s needs a whole number in %s..%s, got %s", typ, lo, hi, ToString(a[2]))
	}
	intRange := func(lo, hi *bigint.Int) (uint64, *VFailure) {
		v, f := toInt()
		if f != nil {
			return 0, f
		}
		b := v.Big()
		if b.Cmp(lo) < 0 || b.Cmp(hi) > 0 {
			return 0, rangeFail(lo.String(), hi.String())
		}
		if b.Sign() < 0 {
			return uint64(b.Int64()), nil
		}
		return b.Uint64(), nil
	}
	maxU64 := new(bigint.Int).SetUint64(math.MaxUint64)
	minI64 := bigint.NewInt(math.MinInt64)
	maxI64 := bigint.NewInt(math.MaxInt64)
	var bits uint64
	ebits, mbits := 0, 0
	switch typ {
	case "u8":
		v, f := intRange(bigint.NewInt(0), bigint.NewInt(255))
		if f != nil {
			return f
		}
		bits = v
	case "u16":
		v, f := intRange(bigint.NewInt(0), bigint.NewInt(65535))
		if f != nil {
			return f
		}
		bits = v
	case "u32":
		v, f := intRange(bigint.NewInt(0), bigint.NewInt(4294967295))
		if f != nil {
			return f
		}
		bits = v
	case "i8":
		v, f := intRange(bigint.NewInt(-128), bigint.NewInt(127))
		if f != nil {
			return f
		}
		bits = v & 0xff
	case "i16":
		v, f := intRange(bigint.NewInt(-32768), bigint.NewInt(32767))
		if f != nil {
			return f
		}
		bits = v & 0xffff
	case "i32":
		v, f := intRange(bigint.NewInt(-2147483648), bigint.NewInt(2147483647))
		if f != nil {
			return f
		}
		bits = v & 0xffffffff
	case "u64":
		v, f := intRange(bigint.NewInt(0), maxU64)
		if f != nil {
			return f
		}
		bits = v
	case "i64":
		v, f := intRange(minI64, maxI64)
		if f != nil {
			return f
		}
		bits = v
	case "f16":
		ebits, mbits = 5, 10
	case "bf16":
		ebits, mbits = 8, 7
	case "f32":
		ebits, mbits = 8, 23
	default: // f64
		ebits, mbits = 11, 52
	}
	if ebits > 0 {
		rv, over := roundIEEE(x, ebits, mbits)
		if over {
			return NewFailure("bytes.write_num: %s needs a finite number that fits; %s rounds to infinity", typ, formatNumber(x))
		}
		bits = rv
	}
	out := append([]byte(nil), b.b...)
	var order binary.ByteOrder = binary.LittleEndian
	if big {
		order = binary.BigEndian
	}
	p := out[off : off+n]
	switch n {
	case 1:
		p[0] = byte(bits)
	case 2:
		order.PutUint16(p, uint16(bits))
	case 4:
		order.PutUint32(p, uint32(bits))
	case 8:
		order.PutUint64(p, bits)
	}
	bytesCharge(c, len(out))
	return NewBytes(out)
}
