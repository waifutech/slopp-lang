package slopp

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"math"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// newStdCap builds the capabilities added with the standard library
// (print, args, files, sleep, uuid and the pure ones). nil if name isn't
// one of them.
func (it *Interp) newStdCap(name, cname string, scopes []string) *VFunc {
	p := func(min, max int, fn func(c *Ctx, a []Value) Value) *VFunc {
		return &VFunc{FuncInfo: &FuncInfo{Name: cname, Min: min, Max: max, Native: pureFn(fn), Scopes: scopes}}
	}
	str1 := func(fn func(s string) Value) *VFunc {
		return p(1, 1, func(_ *Ctx, a []Value) Value {
			s, fl := wantStr(cname, a[0])
			if fl != nil {
				return fl
			}
			return fn(s)
		})
	}
	num1 := func(fn func(x float64) Value) *VFunc {
		return p(1, 1, func(_ *Ctx, a []Value) Value {
			x, fl := wantNum(cname, a[0])
			if fl != nil {
				return fl
			}
			return fn(x)
		})
	}
	switch name {
	case "print":
		return p(1, 2, func(c *Ctx, a []Value) Value {
			toStderr := false
			bytesMode := ""
			newline := true
			if len(a) == 2 {
				opts, fl := wantRec(cname, a[1])
				if fl != nil {
					return fl
				}
				var bad *VFailure
				opts.each(func(k string, v Value) {
					if bad != nil {
						return
					}
					switch k {
					case "stderr":
						b, ok := v.(VBool)
						if !ok {
							bad = needs(cname, "stderr as true or false", v)
							return
						}
						toStderr = bool(b)
					case "newline":
						b, ok := v.(VBool)
						if !ok {
							bad = needs(cname, "newline as true or false", v)
							return
						}
						newline = bool(b)
					case "bytes":
						s, ok := v.(VString)
						if !ok || (string(s) != "hex" && string(s) != "base64" && string(s) != "none") {
							bad = NewFailure("%s: bytes must be \"hex\", \"base64\" or \"none\"", cname)
							return
						}
						if string(s) != "none" {
							bytesMode = string(s)
						}
					default:
						bad = NewFailure("%s: unknown option %s (use stderr, bytes and newline)", cname, k)
					}
				})
				if bad != nil {
					return bad
				}
			}
			line := c.It.prefixed(c.It.reqID, FormatValue(a[0], bytesMode))
			if !newline {
				c.It.rawWrite(line, toStderr)
				return VNil{}
			}
			if toStderr {
				c.It.errLine(line)
				return VNil{}
			}
			sh := c.It.shared
			sh.outMu.Lock()
			defer sh.outMu.Unlock()
			c.It.Out(line) // whole lines, one at a time, across tasks
			return VNil{}
		})
	case "args":
		return p(0, 0, func(c *Ctx, _ []Value) Value {
			out := make([]Value, len(c.It.Args))
			for i, s := range c.It.Args {
				out[i] = VString(s)
			}
			return NewList(out)
		})
	case "fs.glob":
		return p(1, 1, func(_ *Ctx, a []Value) Value { return fsGlob(scopes, a[0]) })
	case "fs.walk":
		return p(1, 1, func(_ *Ctx, a []Value) Value {
			dir, fl := scopedPath(cname, scopes, a[0], "")
			if fl != nil {
				return fl
			}
			paths, err := walkRel(dir)
			if err != nil {
				return NewFailure("fs.walk: cannot read %s: %v", ToString(a[0]), unwrapPathErr(err))
			}
			out := make([]Value, len(paths))
			for i, s := range paths {
				out[i] = VString(s)
			}
			return NewList(out)
		})
	case "sleep":
		return &VFunc{FuncInfo: &FuncInfo{Name: cname, Min: 1, Max: 1, Scopes: scopes, Native: func(c *Ctx, a []Value) (Value, error) {
			return c.It.sleep(a[0])
		}}}
	case "store":
		return p(0, 1, func(c *Ctx, a []Value) Value { return c.It.newStore(a) })
	case "store.default":
		return p(0, 1, func(c *Ctx, a []Value) Value { return c.It.defaultStore(a) })
	case "parallel":
		return &VFunc{FuncInfo: &FuncInfo{Name: cname, Min: 1, Max: 2, Scopes: scopes, Native: func(c *Ctx, a []Value) (Value, error) {
			return c.It.parallel(c, a)
		}}}
	case "timeout":
		return &VFunc{FuncInfo: &FuncInfo{Name: cname, Min: 2, Max: 2, Scopes: scopes, Native: func(c *Ctx, a []Value) (Value, error) {
			return c.It.timeout(c, a)
		}}}
	case "uuid":
		return p(0, 0, func(*Ctx, []Value) Value {
			var b [16]byte
			if _, err := rand.Read(b[:]); err != nil {
				return NewFailure("uuid: %v", err)
			}
			b[6] = b[6]&0x0f | 0x40
			b[8] = b[8]&0x3f | 0x80
			h := hex.EncodeToString(b[:])
			return VString(h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:])
		})
	case "yaml.parse":
		return str1(yamlParse)
	case "yaml.encode":
		return p(1, 1, func(_ *Ctx, a []Value) Value { return yamlEncode(a[0]) })
	case "base64.encode":
		return str1(func(s string) Value { return VString(base64.StdEncoding.EncodeToString([]byte(s))) })
	case "base64.decode":
		return str1(func(s string) Value {
			b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
			if err != nil {
				return NewFailure("base64.decode: not valid base64: %v", err)
			}
			if !utf8.Valid(b) {
				return NewFailure("base64.decode: the result is binary data, not text")
			}
			return VString(b)
		})
	case "hash.sha256":
		return p(1, 1, func(_ *Ctx, a []Value) Value {
			raw, fl := textOrBytes(cname, a[0])
			if fl != nil {
				return fl
			}
			h := sha256.Sum256(raw)
			return VString(hex.EncodeToString(h[:]))
		})
	case "hash.md5":
		return p(1, 1, func(_ *Ctx, a []Value) Value {
			raw, fl := textOrBytes(cname, a[0])
			if fl != nil {
				return fl
			}
			h := md5.Sum(raw)
			return VString(hex.EncodeToString(h[:]))
		})
	case "hash.hmac":
		return p(2, 3, func(_ *Ctx, a []Value) Value {
			key, fl := textOrBytes(cname, a[0])
			if fl != nil {
				return fl
			}
			data, fl := textOrBytes(cname, a[1])
			if fl != nil {
				return fl
			}
			alg := "sha256"
			rawOut := false
			if len(a) == 3 {
				opts, fl := wantRec(cname, a[2])
				if fl != nil {
					return fl
				}
				var bad *VFailure
				opts.each(func(k string, v Value) {
					if bad != nil {
						return
					}
					switch k {
					case "algorithm":
						s, ok := v.(VString)
						if !ok {
							bad = NewFailure("hash.hmac: algorithm must be sha256, sha1 or sha512")
							return
						}
						alg = string(s)
					case "raw":
						b, ok := v.(VBool)
						if !ok {
							bad = NewFailure("hash.hmac: raw needs true or false")
							return
						}
						rawOut = bool(b)
					default:
						bad = NewFailure("hash.hmac: unknown option %s (use algorithm and raw)", k)
					}
				})
				if bad != nil {
					return bad
				}
			}
			var hf func() hash.Hash
			switch alg {
			case "sha256":
				hf = sha256.New
			case "sha1":
				hf = sha1.New
			case "sha512":
				hf = sha512.New
			default:
				return NewFailure("hash.hmac: algorithm must be sha256, sha1 or sha512")
			}
			mac := hmac.New(hf, key)
			mac.Write(data)
			sum := mac.Sum(nil)
			if rawOut {
				return NewBytesCopy(sum)
			}
			return VString(hex.EncodeToString(sum))
		})
	case "hash.equal?":
		return p(2, 2, func(_ *Ctx, a []Value) Value {
			x, fl := textOrBytes(cname, a[0])
			if fl != nil {
				return fl
			}
			y, fl := textOrBytes(cname, a[1])
			if fl != nil {
				return fl
			}
			return VBool(subtle.ConstantTimeCompare(x, y) == 1)
		})
	case "math.sqrt":
		return num1(func(x float64) Value {
			if x < 0 {
				return NewFailure("math.sqrt needs a number that isn't negative, got %s", formatNumber(x))
			}
			return VNumber(math.Sqrt(x))
		})
	case "math.log":
		return num1(func(x float64) Value {
			if x <= 0 {
				return NewFailure("math.log needs a number above 0, got %s", formatNumber(x))
			}
			return VNumber(math.Log(x))
		})
	case "math.sin":
		return num1(func(x float64) Value { return VNumber(math.Sin(x)) })
	case "math.cos":
		return num1(func(x float64) Value { return VNumber(math.Cos(x)) })
	case "math.pi":
		return p(0, 0, func(*Ctx, []Value) Value { return VNumber(math.Pi) })
	case "math.e":
		return p(0, 0, func(*Ctx, []Value) Value { return VNumber(math.E) })
	case "time.format":
		return p(1, 3, func(_ *Ctx, a []Value) Value {
			t, fl := wantNum(cname, a[0])
			if fl != nil {
				return fl
			}
			layout, fl := timeLayout(cname, a)
			if fl != nil {
				return fl
			}
			loc := time.UTC
			if len(a) == 3 {
				r, rfl := wantRec(cname, a[2])
				if rfl != nil {
					return rfl
				}
				var bad *VFailure
				r.each(func(k string, v Value) {
					if bad != nil {
						return
					}
					switch k {
					case "local":
						if _, isNil := v.(VNil); isNil {
							return
						}
						b, ok := v.(VBool)
						if !ok {
							bad = needs(cname, "local as true or false", v)
							return
						}
						if bool(b) {
							loc = time.Local
						}
					case "utc_offset":
						if _, isNil := v.(VNil); isNil {
							return
						}
						secs, ok := asFloat(v)
						if !ok || math.IsNaN(float64(secs)) || math.IsInf(float64(secs), 0) {
							bad = needs(cname, "utc_offset as a number of minutes", v)
							return
						}
						loc = time.FixedZone("", int(secs*60))
					default:
						bad = NewFailure("%s: unknown option %s (use local and utc_offset)", cname, k)
					}
				})
				if bad != nil {
					return bad
				}
			}
			sec := int64(math.Floor(t))
			nsec := int64((t - math.Floor(t)) * 1e9)
			return VString(timeFormat(time.Unix(sec, nsec).In(loc), layout))
		})
	case "time.parse":
		return p(1, 2, func(_ *Ctx, a []Value) Value {
			s, fl := wantStr(cname, a[0])
			if fl != nil {
				return fl
			}
			layout, fl := timeLayout(cname, a)
			if fl != nil {
				return fl
			}
			return timeParse(s, layout)
		})
	}
	return nil
}

// ---------------------------------------------------------------------------
// @sleep.

func (it *Interp) sleep(v Value) (Value, error) {
	secs, fl := wantNum("@sleep", v)
	if fl != nil {
		return fl, nil
	}
	if secs < 0 || math.IsNaN(secs) || math.IsInf(secs, 0) {
		return NewFailure("sleep needs a non-negative number of seconds, got %s", formatNumber(secs)), nil
	}
	timer := time.NewTimer(time.Duration(secs * float64(time.Second)))
	defer timer.Stop()
	var sig chan os.Signal
	if it.SleepInterrupt {
		sig = make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt)
		defer signal.Stop(sig)
	}
	select {
	case <-timer.C:
		return VNil{}, nil
	case <-it.Done:
		return nil, &StopError{F: NewFailure("stopped by the host during @sleep")}
	case <-it.taskCtx().Done():
		return nil, &cancelError{}
	case <-sig:
		return nil, &ExitError{Code: 130}
	}
}

// ---------------------------------------------------------------------------
// @fs.glob / @fs.walk.

// walkRel lists every path under dir, relative to it, in tree order;
// folders end in /; symlinks are not followed.
func walkRel(dir string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			rel += "/"
		}
		out = append(out, rel)
		return nil
	})
	if out == nil {
		out = []string{}
	}
	return out, err
}

func hasGlobMeta(s string) bool { return strings.ContainsAny(s, "*?[") }

func fsGlob(scopes []string, arg Value) Value {
	pat, fl := wantStr("@fs.glob", arg)
	if fl != nil {
		return fl
	}
	if strings.Contains(pat, "{") {
		return NewFailure("fs.glob: braces aren't supported; run two globs and concat them")
	}
	segs := strings.Split(strings.TrimSuffix(pat, "/"), "/")
	fixed := 0
	for fixed < len(segs) && !hasGlobMeta(segs[fixed]) {
		fixed++
	}
	prefix := strings.Join(segs[:fixed], "/")
	if fixed == len(segs) { // no wildcard: the path itself, if it exists
		p, fl := scopedPath("@fs.glob", scopes, VString(pat), "")
		if fl != nil {
			return fl
		}
		st, err := os.Lstat(p)
		if err != nil {
			return NewList([]Value{})
		}
		if st.IsDir() && !strings.HasSuffix(pat, "/") {
			pat += "/"
		}
		return NewList([]Value{VString(pat)})
	}
	baseArg := prefix
	if baseArg == "" {
		baseArg = "."
		if strings.HasPrefix(pat, "/") {
			baseArg = "/"
		}
	}
	base, fl := scopedPath("@fs.glob", scopes, VString(baseArg), "")
	if fl != nil {
		return fl
	}
	for _, s := range segs[fixed:] {
		if s != "**" {
			if _, err := path.Match(s, ""); err != nil {
				return NewFailure("fs.glob: bad pattern %s", pat)
			}
		}
	}
	paths, err := walkRel(base)
	if err != nil {
		if os.IsNotExist(err) {
			return NewList([]Value{})
		}
		return NewFailure("fs.glob: cannot read %s: %v", baseArg, unwrapPathErr(err))
	}
	out := []Value{}
	for _, rel := range paths {
		isDir := strings.HasSuffix(rel, "/")
		if globMatch(segs[fixed:], strings.Split(strings.TrimSuffix(rel, "/"), "/")) {
			full := rel
			if prefix != "" {
				full = prefix + "/" + rel
			}
			if isDir && !strings.HasSuffix(full, "/") {
				full += "/"
			}
			out = append(out, VString(full))
		}
	}
	return NewList(out)
}

// globMatch matches path segments against pattern segments; ** matches
// any number of segments, including none.
func globMatch(pat, segs []string) bool {
	if len(pat) == 0 {
		return len(segs) == 0
	}
	if pat[0] == "**" {
		if globMatch(pat[1:], segs) {
			return true
		}
		return len(segs) > 0 && globMatch(pat, segs[1:])
	}
	if len(segs) == 0 {
		return false
	}
	ok, _ := path.Match(pat[0], segs[0])
	return ok && globMatch(pat[1:], segs[1:])
}

// ---------------------------------------------------------------------------
// YAML.

func yamlParse(s string) Value {
	dec := yaml.NewDecoder(strings.NewReader(s))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if err.Error() == "EOF" {
			return VNil{}
		}
		return NewFailure("yaml.parse: %v", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err == nil {
		return NewFailure("yaml.parse: the text has more than one document")
	}
	v, err := yamlValue(&doc)
	if err != nil {
		return NewFailure("yaml.parse: %v", err)
	}
	return v
}

func yamlValue(n *yaml.Node) (Value, error) {
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return VNil{}, nil
		}
		return yamlValue(n.Content[0])
	case yaml.AliasNode:
		return yamlValue(n.Alias)
	case yaml.SequenceNode:
		elems := make([]Value, 0, len(n.Content))
		for _, c := range n.Content {
			v, err := yamlValue(c)
			if err != nil {
				return nil, err
			}
			elems = append(elems, v)
		}
		return NewList(elems), nil
	case yaml.MappingNode:
		r := &VRecord{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if k.Tag == "!!merge" {
				return nil, fmt.Errorf("line %d: merge keys (<<) aren't supported", k.Line)
			}
			val, err := yamlValue(v)
			if err != nil {
				return nil, err
			}
			r = r.Set(k.Value, val)
		}
		return r, nil
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!null":
			return VNil{}, nil
		case "!!bool":
			var b bool
			if err := n.Decode(&b); err != nil {
				return nil, err
			}
			return VBool(b), nil
		case "!!int":
			v, ok := parseVInt(n.Value)
			if !ok {
				return nil, fmt.Errorf("yaml.parse: integer %s is invalid or too long", n.Value)
			}
			return v, nil
		case "!!float":
			var f float64
			if err := n.Decode(&f); err != nil {
				return nil, err
			}
			return VNumber(f), nil
		}
		return VString(n.Value), nil // strings, and dates kept as text
	}
	return nil, fmt.Errorf("line %d: unsupported YAML", n.Line)
}

func yamlEncode(v Value) Value {
	n, fl := yamlNode(v)
	if fl != nil {
		return fl
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(n); err != nil {
		return NewFailure("yaml.encode: %v", err)
	}
	enc.Close()
	return VString(strings.TrimSuffix(b.String(), "\n"))
}

func yamlNode(v Value) (*yaml.Node, *VFailure) {
	switch x := v.(type) {
	case VNil:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
	case VBool:
		s := "false"
		if x {
			s = "true"
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: s}, nil
	case VInt:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: x.String()}, nil
	case VNumber:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, NewFailure("yaml.encode: cannot encode %s", formatNumber(f))
		}
		tag := "!!float"
		if f == math.Trunc(f) {
			tag = "!!int"
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: formatNumber(f)}, nil
	case VString:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: string(x)}, nil
	case *VList:
		n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, e := range x.Elems() {
			c, fl := yamlNode(e)
			if fl != nil {
				return nil, fl
			}
			n.Content = append(n.Content, c)
		}
		return n, nil
	case *VRecord:
		n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		var bad *VFailure
		x.each(func(k string, val Value) {
			if bad != nil {
				return
			}
			c, fl := yamlNode(val)
			if fl != nil {
				bad = fl
				return
			}
			n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, c)
		})
		return n, bad
	case VBytes:
		return nil, NewFailure("yaml.encode: cannot encode bytes; use bytes.to_base64")
	case *VFailure:
		return nil, x
	}
	return nil, NewFailure("yaml.encode: cannot encode %s", article(v))
}

// ---------------------------------------------------------------------------
// Time: Unix seconds, UTC, tokens YYYY MM DD HH mm ss.

const isoLayout = "YYYY-MM-DDTHH:mm:ssZ"

var timeTokens = []string{"YYYY", "MM", "DD", "HH", "mm", "ss"}

func timeLayout(cname string, a []Value) (string, *VFailure) {
	if len(a) < 2 {
		return isoLayout, nil
	}
	return wantStr(cname, a[1])
}

// splitLayout cuts a layout into tokens and literal text.
func splitLayout(layout string) []string {
	var parts []string
	lit := ""
	for i := 0; i < len(layout); {
		tok := ""
		for _, t := range timeTokens {
			if strings.HasPrefix(layout[i:], t) {
				tok = t
				break
			}
		}
		if tok == "" {
			lit += layout[i : i+1]
			i++
			continue
		}
		if lit != "" {
			parts = append(parts, lit)
			lit = ""
		}
		parts = append(parts, "\x00"+tok)
		i += len(tok)
	}
	if lit != "" {
		parts = append(parts, lit)
	}
	return parts
}

func timeFormat(t time.Time, layout string) string {
	var b strings.Builder
	for _, p := range splitLayout(layout) {
		switch p {
		case "\x00YYYY":
			fmt.Fprintf(&b, "%04d", t.Year())
		case "\x00MM":
			fmt.Fprintf(&b, "%02d", int(t.Month()))
		case "\x00DD":
			fmt.Fprintf(&b, "%02d", t.Day())
		case "\x00HH":
			fmt.Fprintf(&b, "%02d", t.Hour())
		case "\x00mm":
			fmt.Fprintf(&b, "%02d", t.Minute())
		case "\x00ss":
			fmt.Fprintf(&b, "%02d", t.Second())
		default:
			b.WriteString(p)
		}
	}
	return b.String()
}

func timeParse(s, layout string) Value {
	fields := map[string]int{"YYYY": 1970, "MM": 1, "DD": 1}
	rest := s
	bad := func() Value { return NewFailure("time.parse: %q doesn't match %s", s, layout) }
	for _, p := range splitLayout(layout) {
		if tok, ok := strings.CutPrefix(p, "\x00"); ok {
			n := 2
			if tok == "YYYY" {
				n = 4
			}
			if len(rest) < n {
				return bad()
			}
			v := 0
			for _, ch := range rest[:n] {
				if ch < '0' || ch > '9' {
					return bad()
				}
				v = v*10 + int(ch-'0')
			}
			fields[tok] = v
			rest = rest[n:]
			continue
		}
		if !strings.HasPrefix(rest, p) {
			return bad()
		}
		rest = rest[len(p):]
	}
	if rest != "" {
		return bad()
	}
	t := time.Date(fields["YYYY"], time.Month(fields["MM"]), fields["DD"], fields["HH"], fields["mm"], fields["ss"], 0, time.UTC)
	if t.Year() != fields["YYYY"] || int(t.Month()) != fields["MM"] || t.Day() != fields["DD"] ||
		t.Hour() != fields["HH"] || t.Minute() != fields["mm"] || t.Second() != fields["ss"] {
		return NewFailure("time.parse: %q is not a real date and time", s)
	}
	return VNumber(t.Unix())
}

// timeout is @timeout(seconds, f): f() under a deadline. It runs in the
// same task with a shorter-lived context; when that deadline (and not an
// outer one) ends the run, the result is a failure.
func (it *Interp) timeout(c *Ctx, a []Value) (Value, error) {
	secs, ok := asFloat(a[0])
	if !ok || !(secs > 0) || math.IsInf(float64(secs), 0) {
		return NewFailure("timeout needs a positive number of seconds"), nil
	}
	fn, ok := a[1].(*VFunc)
	if min, _ := arityOf(fn, ok); !ok || min > 0 {
		return NewFailure("timeout needs a function that takes no arguments"), nil
	}
	outer := it.taskCtx()
	ctx, cancel := context.WithTimeout(outer, time.Duration(float64(secs)*float64(time.Second)))
	defer cancel()
	it.ctx = ctx
	defer func() { it.ctx = outer }()
	v, err := c.Call(fn)
	var ce *cancelError
	if errors.As(err, &ce) && outer.Err() == nil && ctx.Err() == context.DeadlineExceeded && !it.hostDone() {
		return NewFailure("timed out after %ss", formatNumber(float64(secs))), nil
	}
	return v, err
}

func arityOf(fn *VFunc, ok bool) (int, int) {
	if !ok {
		return 0, 0
	}
	return fn.Arity()
}

// hostDone reports whether the host closed Done.
func (it *Interp) hostDone() bool {
	if it.Done == nil {
		return false
	}
	select {
	case <-it.Done:
		return true
	default:
		return false
	}
}

// DefaultParallel is how many @parallel items run at once by default.
const DefaultParallel = 16

// parallel is @parallel(fs, {max}): each function as its own task, results
// in order. Items share the caller's step budget through a pool, start at
// its depth and stack, run under its context, and have no debugger.
func (it *Interp) parallel(c *Ctx, a []Value) (Value, error) {
	l, ok := a[0].(*VList)
	if !ok {
		return NewFailure("parallel needs a list of functions, got %s", article(a[0])), nil
	}
	fns := make([]*VFunc, l.Len())
	for i, v := range l.Elems() {
		f, ok := v.(*VFunc)
		if min, _ := arityOf(f, ok); !ok || min > 0 {
			return NewFailure("parallel: item %d is %s, not a function that takes no arguments", i+1, article(v)), nil
		}
		fns[i] = f
	}
	limit := DefaultParallel
	if len(a) == 2 {
		opts, fl := wantRec("@parallel", a[1])
		if fl != nil {
			return fl, nil
		}
		var bad *VFailure
		opts.each(func(k string, v Value) {
			if bad != nil {
				return
			}
			if k != "max" {
				bad = NewFailure("parallel: unknown option %s (use max)", k)
				return
			}
			if _, isNil := v.(VNil); isNil {
				limit = 0
				return
			}
			n, ok := asFloat(v)
			if !ok || float64(n) != math.Trunc(float64(n)) || n < 1 || n > 1e9 {
				bad = NewFailure("parallel needs max as a positive whole number or nil")
				return
			}
			limit = int(n)
		})
		if bad != nil {
			return bad, nil
		}
	}
	if len(fns) == 0 {
		return NewList(nil), nil
	}

	// The step pool: shared with the caller's own pool, or made from what
	// is left of its budget.
	pool, own := it.pool, false
	if pool != nil {
		if err := it.charge(c.At); err != nil {
			return nil, err
		}
	} else if it.MaxSteps > 0 {
		pool, own = new(atomic.Int64), true
		pool.Store(int64(it.MaxSteps - it.steps))
	}

	ctx, cancel := context.WithCancel(it.taskCtx())
	defer cancel()
	var sem chan struct{}
	if limit > 0 {
		sem = make(chan struct{}, limit)
	}
	results := make([]Value, len(fns))
	errs := make([]error, len(fns))
	var wg sync.WaitGroup
	for i, fn := range fns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if sem != nil {
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					errs[i] = &cancelError{}
					return
				}
			}
			t := it.Fork()
			t.ctx, t.pool, t.MaxSteps = ctx, pool, 0
			t.OnPause, t.Step, t.Trace = nil, nil, nil
			t.depth = it.depth
			t.stack = append([]Frame(nil), it.stack...)
			v, err := t.apply(fn, nil, nil, c.At, c.Name, c.Env)
			if err == nil {
				err = t.charge(c.At)
			}
			if err != nil {
				errs[i] = err
				cancel()
				return
			}
			results[i] = v
		}()
	}
	wg.Wait()
	if own {
		it.steps = it.MaxSteps - int(pool.Load())
		it.flushed = it.steps
	}
	var first error
	for _, err := range errs {
		var ce *cancelError
		if err != nil && (first == nil || !errors.As(err, &ce)) {
			if first == nil || errors.As(first, &ce) {
				first = err
			}
		}
	}
	if first != nil {
		return nil, first
	}
	return NewList(results), nil
}
