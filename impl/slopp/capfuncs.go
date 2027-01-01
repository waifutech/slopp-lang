package slopp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Scope kinds for capabilities.
const (
	scopeNone = ""
	scopeDir  = "dir"
	scopeHost = "host"
	scopeVar  = "var"
	scopePort = "port"
	scopeExec = "exec"
	scopeDB   = "db" // a folder for SQLite files, or postgres://host[:port]
)

// KnownCapabilities maps each v1 capability name to its scope kind.
var KnownCapabilities = map[string]string{
	"fs.load": scopeDir, "fs.save": scopeDir, "import": scopeDir,
	"http.request": scopeHost, "env": scopeVar, "http.serve": scopePort, "db.open": scopeDB, "ws.connect": scopeHost, "ws.room": scopeNone, "net.connect": scopeHost,
	"print": scopeNone, "args": scopeNone, "fs.glob": scopeDir, "fs.walk": scopeDir,
	"sleep": scopeNone, "uuid": scopeNone,
	"yaml.parse": scopeNone, "yaml.encode": scopeNone,
	"base64.encode": scopeNone, "base64.decode": scopeNone,
	"hash.sha256": scopeNone, "hash.md5": scopeNone, "hash.hmac": scopeNone, "hash.equal?": scopeNone,
	"math.sqrt": scopeNone, "math.sin": scopeNone, "math.cos": scopeNone, "math.log": scopeNone,
	"math.pi": scopeNone, "math.e": scopeNone,
	"time.parse": scopeNone, "time.format": scopeNone,
	"bytes.at": scopeNone, "bytes.starts_with?": scopeNone, "fs.patch": scopeNone, "fs.copy": scopeNone, "fs.hash": scopeNone, "fs.open": scopeNone, "http.download": scopeNone, "http.open": scopeNone,
	"exec": scopeExec, "shell": scopeNone, "eval": scopeNone, "input": scopeNone, "now": scopeNone, "proc.start": scopeNone,
	"bytes.from_text": scopeNone, "bytes.to_text": scopeNone, "bytes.from_base64": scopeNone, "bytes.to_base64": scopeNone, "bytes.from_hex": scopeNone, "bytes.to_hex": scopeNone, "bytes.of": scopeNone, "bytes.to_list": scopeNone, "bytes.slice": scopeNone, "bytes.concat": scopeNone, "bytes.find": scopeNone, "bytes.read_num": scopeNone, "bytes.write_num": scopeNone,
	"random": scopeNone, "json.parse": scopeNone, "json.encode": scopeNone,
	"regex.match": scopeNone, "regex.replace": scopeNone, "regex.find": scopeNone, "regex.find_all": scopeNone, "exit": scopeNone,
	"fs.list": scopeDir, "fs.delete": scopeDir, "fs.stat": scopeDir, "fs.utimes": scopeDir, "fs.temp": scopeNone, "fs.tempdir": scopeNone,
	"script":        scopeNone,
	"random.seeded": scopeNone, "timeout": scopeNone, "store": scopeNone, "store.default": scopeNone, "parallel": scopeNone,
	"debug.pause": scopeNone, "debug.breakpoint": scopeNone,
	"debug.value": scopeNone, "debug.bindings": scopeNone, "debug.source": scopeNone,
	"meta.type": scopeNone, "meta.number_kind": scopeNone, "meta.frames": scopeNone, "meta.current_frame": scopeNone,
	"meta.caller_frame": scopeNone, "meta.bindings": scopeNone, "meta.value": scopeNone,
	"meta.source": scopeNone, "meta.defined?": scopeNone,
}

// MetaCapabilities is the @meta family (part of the safe profile).
var MetaCapabilities = []string{"meta.bindings", "meta.caller_frame", "meta.current_frame",
	"meta.defined?", "meta.frames", "meta.number_kind", "meta.source", "meta.type", "meta.value"}

// SafeCapabilities are the scope-free capabilities of the safe profile:
// deterministic, touching nothing outside the script. The profile also
// grants import:std:.
var SafeCapabilities = append([]string{"print", "args", "input", "script",
	"json.parse", "json.encode", "yaml.parse", "yaml.encode",
	"regex.match", "regex.replace", "regex.find", "regex.find_all", "base64.encode", "base64.decode",
	"hash.sha256", "hash.md5", "hash.hmac", "hash.equal?",
	"math.sqrt", "math.sin", "math.cos", "math.log", "math.pi", "math.e",
	"time.parse", "time.format", "random.seeded", "store", "store.default", "ws.room",
	"bytes.from_text", "bytes.to_text", "bytes.from_base64", "bytes.to_base64", "bytes.from_hex", "bytes.to_hex", "bytes.of", "bytes.to_list", "bytes.slice", "bytes.concat", "bytes.find", "bytes.read_num", "bytes.write_num", "bytes.at", "bytes.starts_with?"}, MetaCapabilities...)

// stdScope is the import scope for the standard library (import:std:).
const stdScope = "std:"

// capabilityInfo describes each capability for `slopp caps --available`.
var capabilityInfo = map[string]string{
	"fs.load":            "read a file as text, or bytes with {raw: true, offset, length}",
	"fs.patch":           "overwrite bytes in place: patch(path, offset, bytes); never extends (comes with fs.save)",
	"fs.copy":            "host-side copy: copy(from, to, {offset, length, append}) -> {bytes} (comes with fs.load and fs.save)",
	"fs.hash":            "streaming hash of a file or range: hash(path, {algorithm, offset, length}) (comes with fs.load)",
	"fs.open":            "open a file as a stream: open(path, {mode: read|write|append}) -> handle (read needs fs.load; write/append need fs.save)",
	"http.download":      "download a URL to a file, streaming to path.part: download(url, path, {headers, resume, timeout, stall, sha256}) (comes with http.request and fs.save)",
	"http.open":          "open a URL and read its body as a stream: open(method, url, {headers, body, stall}) -> {status, headers, body} (comes with http.request)",
	"fs.save":            "write a text file (atomic by default; {append, mkdir})",
	"fs.stat":            "file size, modification time and whether it is a folder, or nil when absent",
	"fs.utimes":          "set a file's modification time (Unix seconds)",
	"script":             "the script's path and folder",
	"import":             "load another .slopp file",
	"http.request":       "HTTP request (method, url, {body, headers}), returns {status, body, headers}",
	"net.connect":        "open a TCP connection (host, port, {timeout, stall, tls}) -> {input, output, peer} stream pair",
	"print":              "write a value and a newline to stdout (or stderr with {stderr: true}; bytes are hidden, {bytes: \"hex\"|\"base64\"} shows a preview)",
	"args":               "the script's command-line arguments",
	"fs.glob":            "paths matching a pattern (*, ?, [...], **)",
	"fs.walk":            "every path under a folder",
	"sleep":              "wait a number of seconds",
	"uuid":               "a random UUID",
	"yaml.parse":         "YAML text to a value",
	"yaml.encode":        "value to YAML text",
	"base64.encode":      "text to base64",
	"base64.decode":      "base64 to text",
	"hash.sha256":        "SHA-256 of text or bytes, as hex",
	"hash.md5":           "MD5 of text or bytes, as hex",
	"hash.hmac":          "HMAC of data with a key: hmac(key, data, {algorithm, raw}) -> hex or bytes",
	"hash.equal?":        "constant-time comparison of two texts or bytes",
	"math.sqrt":          "square root",
	"math.sin":           "sine (radians)",
	"math.cos":           "cosine (radians)",
	"math.log":           "natural logarithm",
	"math.pi":            "the number pi",
	"math.e":             "the number e",
	"time.parse":         "text to Unix seconds (YYYY MM DD HH mm ss, UTC)",
	"time.format":        "Unix seconds to text (YYYY MM DD HH mm ss; UTC, or {local: true} / {utc_offset: minutes})",
	"env":                "read an environment variable",
	"bytes.from_text":    "text to bytes (UTF-8)",
	"bytes.to_text":      "bytes to text; invalid UTF-8 fails unless {lossy: true}",
	"bytes.from_base64":  "base64 text to bytes ({url: true} for URL-safe; padding optional there; CR/LF ignored)",
	"bytes.to_base64":    "bytes to base64 text ({url: true} gives URL-safe without padding)",
	"bytes.from_hex":     "hex text to bytes",
	"bytes.to_hex":       "bytes to hex text",
	"bytes.of":           "a list of numbers 0..255 to bytes",
	"bytes.to_list":      "bytes to a list of numbers 0..255 (1 MiB cap)",
	"bytes.slice":        "part of bytes: slice(b, from, to), half-open",
	"bytes.concat":       "join a list of bytes values into one",
	"bytes.find":         "index of a bytes needle, or nil: find(b, needle, {from})",
	"bytes.read_num":     "read a number: read_num(b, offset, {type, endian}); type u8..f64, f16, bf16; endian (little, big or native) required above 1 byte",
	"bytes.write_num":    "overwrite a number, returns new bytes: write_num(b, offset, n, {type, endian})",
	"bytes.at":           "one byte as a number 0..255: at(b, i)",
	"bytes.starts_with?": "does b start with prefix: starts_with(b, prefix)",
	"shell":              "run a shell command or argv list, returns {stdout, stderr, code}",
	"exec":               "grant one program to @shell(argv) / @proc.start: --caps=exec:git or exec:/usr/bin/git (child gets full user rights)",
	"proc.start":         "start a program in the background, returns a process handle (comes with shell; @proc.wait/kill need no grant)",
	"eval":               "run Slopp source text",
	"input":              "read a line from stdin (or all of it with {all: true})",
	"now":                "current Unix time in seconds (fractional)",
	"random":             "random number in [0, 1)",
	"random.seeded":      "start a repeatable random sequence (a handle; @random.next(s) needs no grant)",
	"timeout":            "run a function with a time limit: @timeout(seconds, f)",
	"store":              "make an in-memory key-value store (a handle; its @store.* operations need no grant)",
	"store.default":      "the one shared store: @store.default()",
	"parallel":           "run functions at the same time: @parallel([f, g])",
	"ws.connect":         "open a WebSocket connection to a host (its @ws.send/receive/close need no grant)",
	"ws.room":            "make a room to broadcast WebSocket messages to: @ws.room()",
	"db.open":            "open a SQLite file in a folder, or a Postgres database on a host (db.open:postgres://host:5432)",
	"http.serve":         "serve HTTP on a port (localhost only unless an address is given, e.g. http.serve:0.0.0.0:8080)",
	"fs.list":            "list a directory's names",
	"fs.delete":          "delete a file (permanent; {missing_ok: true} tolerates an absent path)",
	"fs.temp":            "grant: a private temp folder, removed at script end (gives @fs.tempdir)",
	"fs.tempdir":         "create a private temp folder: tempdir({prefix, keep}) -> path (comes with fs.temp)",
	"json.parse":         "JSON text to a value",
	"json.encode":        "value to JSON text",
	"regex.match":        "does text match a pattern",
	"regex.replace":      "replace pattern matches",
	"regex.find":         "first match as {text, start, end, groups}, or nil",
	"regex.find_all":     "every match as a list of {text, start, end, groups}",
	"exit":               "stop the script with an exit code",
	"debug.pause":        "pause and open the debug prompt",
	"debug.breakpoint":   "pause each time a line is reached",
	"debug.value":        "read a name in any call frame",
	"debug.bindings":     "list the names in any call frame",
	"debug.source":       "source text of a name in any call frame",
	"meta.type":          "a value's type, as a string",
	"meta.number_kind":   "a number's representation: int or float",
	"meta.frames":        "the call stack: [{function, line, col}, ...]",
	"meta.current_frame": "the current call frame",
	"meta.caller_frame":  "the caller's frame",
	"meta.bindings":      "the names in scope here",
	"meta.value":         "the value of a name in scope",
	"meta.source":        "the source text of a binding",
	"meta.defined?":      "is a name in scope",
}

// AvailableLines lists every capability this binary supports, sorted, as
// "name:<scope>  description" lines.
func AvailableLines() []string {
	scopeSyntax := map[string]string{scopeDir: ":<dir>", scopeHost: ":<host[:port]>", scopeVar: ":<NAME>", scopePort: ":<[address:]port>", scopeExec: ":<program>", scopeDB: ":<dir|postgres://host[:port]>"}
	var names []string
	width := 0
	for n, kind := range KnownCapabilities {
		if !capabilityProvided(n) {
			continue
		}
		names = append(names, n)
		if w := len(n) + len(scopeSyntax[kind]); w > width {
			width = w
		}
	}
	sort.Strings(names)
	out := make([]string, len(names))
	for i, n := range names {
		syntax := scopeSyntax[KnownCapabilities[n]]
		if n == "net.connect" {
			syntax = ":<host>:<port>"
		}
		out[i] = fmt.Sprintf("%-*s  %s", width, n+syntax, capabilityInfo[n])
	}
	return out
}

// ShellTimeout is the wall-clock limit for one @shell call.
var ShellTimeout = 60 * time.Second

// HTTPTimeout is the wall-clock limit for one @http call.
var HTTPTimeout = 30 * time.Second

// NewCapability builds the named capability. scopes are absolute
// directories (dir kind), host[:port] (host kind) or variable names.
func (it *Interp) NewCapability(name string, scopes []string) (*VFunc, error) {
	return it.newCapability(name, scopes, false)
}

// newAutoCapability builds a scoped capability that starts with no static
// scopes; used for fs.load/fs.save/fs.delete when fs.temp is the only grant.
func (it *Interp) newAutoCapability(name string) (*VFunc, error) {
	return it.newCapability(name, nil, true)
}

func (it *Interp) newCapability(name string, scopes []string, autoScope bool) (*VFunc, error) {
	kind, known := KnownCapabilities[name]
	if !known {
		return nil, fmt.Errorf("unknown capability %q", name)
	}
	if kind != scopeNone && len(scopes) == 0 && !(autoScope && kind == scopeDir) {
		return nil, fmt.Errorf("capability %s requires a scope", name)
	}
	if kind == scopeNone && len(scopes) > 0 {
		return nil, fmt.Errorf("capability %s does not take a scope", name)
	}
	if kind == scopePort {
		for _, s := range scopes {
			if _, _, err := parseBindAddr(s); err != nil {
				return nil, err
			}
		}
	}
	if kind == scopeDB {
		norm := make([]string, len(scopes))
		for i, s := range scopes {
			norm[i] = s
			if !strings.Contains(s, "://") {
				if abs, err := filepath.Abs(s); err == nil {
					norm[i] = abs
					if real, err := filepath.EvalSymlinks(abs); err == nil {
						norm[i] = real
					}
				}
			}
		}
		scopes = norm
	}
	if kind == scopeDir {
		norm := make([]string, len(scopes))
		for i, s := range scopes {
			norm[i] = s
			if name == "import" && (s == stdScope || isRemoteImportScope(s)) {
				continue
			}
			if abs, err := filepath.Abs(s); err == nil {
				norm[i] = abs
				if real, err := filepath.EvalSymlinks(abs); err == nil {
					norm[i] = real
				}
			}
		}
		scopes = norm
	}
	cname := "@" + name
	f := func(min, max int, fn nativeFn) *VFunc {
		return &VFunc{FuncInfo: &FuncInfo{Name: cname, Min: min, Max: max, Native: fn, Scopes: scopes}}
	}
	p := func(min, max int, fn func(c *Ctx, a []Value) Value) *VFunc { return f(min, max, pureFn(fn)) }
	switch name {
	case "bytes.from_text", "bytes.to_text", "bytes.from_base64", "bytes.to_base64", "bytes.from_hex", "bytes.to_hex", "bytes.of", "bytes.to_list", "bytes.slice", "bytes.concat", "bytes.find", "bytes.read_num", "bytes.write_num", "bytes.at", "bytes.starts_with?":
		d := bytesCapDefs[name]
		return p(d.min, d.max, d.fn), nil
	case "fs.load":
		return p(1, 2, func(c *Ctx, a []Value) Value {
			sc := capScopes(c, strings.TrimPrefix(cname, "@"))
			raw, hasOffset, hasLen := false, false, false
			offset, length := 0, 0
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
					case "raw":
						b, ok := v.(VBool)
						if !ok {
							bad = needs(cname, "raw as true or false", v)
							return
						}
						raw = bool(b)
					case "offset":
						n, fl := wantInt(cname, v)
						if fl != nil || n < 0 {
							bad = NewFailure("fs.load: offset needs a whole number of 0 or more")
							return
						}
						offset, hasOffset = n, true
					case "length":
						n, fl := wantInt(cname, v)
						if fl != nil || n < 0 {
							bad = NewFailure("fs.load: length needs a whole number of 0 or more")
							return
						}
						length, hasLen = n, true
					default:
						bad = NewFailure("fs.load: unknown option %s (use raw, offset and length)", k)
					}
				})
				if bad != nil {
					return bad
				}
			}
			if (hasOffset || hasLen) && !raw {
				return NewFailure("fs.load: offset and length need raw: true (bytes, so characters can't be cut in half)")
			}
			path, fl := scopedPath(cname, sc, a[0], "")
			if fl != nil {
				return fl
			}
			if !raw {
				data, err := os.ReadFile(path)
				if err != nil {
					return NewFailure("fs.load: cannot read %s: %v", ToString(a[0]), unwrapPathErr(err))
				}
				chargeSize(c, len(data))
				return VString(data)
			}
			f, err := os.Open(path)
			if err != nil {
				return NewFailure("fs.load: cannot read %s: %v", ToString(a[0]), unwrapPathErr(err))
			}
			defer f.Close()
			st, err := f.Stat()
			if err != nil {
				return NewFailure("fs.load: cannot read %s: %v", ToString(a[0]), unwrapPathErr(err))
			}
			size := st.Size()
			if st.IsDir() {
				return NewFailure("fs.load: %s is a folder", ToString(a[0]))
			}
			n := int64(0)
			if int64(offset) < size {
				n = size - int64(offset)
				if hasLen && int64(length) < n {
					n = int64(length)
				}
			}
			if n > int64(MaxBytes) {
				return bytesSizeFail("fs.load", int(n))
			}
			buf := make([]byte, n)
			if n > 0 {
				m, rerr := f.ReadAt(buf, int64(offset))
				if rerr != nil && m == 0 && n > 0 {
					return NewFailure("fs.load: cannot read %s: %v", ToString(a[0]), unwrapPathErr(rerr))
				}
				buf = buf[:m]
			}
			bytesCharge(c, len(buf))
			return NewBytes(buf)
		}), nil
	case "fs.save":
		return p(2, 3, func(c *Ctx, a []Value) Value {
			sc := capScopes(c, strings.TrimPrefix(cname, "@"))
			appendMode, mkdir := false, false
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
					case "append", "mkdir":
						b, ok := v.(VBool)
						if !ok {
							bad = needs(cname, k+" as true or false", v)
							return
						}
						if k == "append" {
							appendMode = bool(b)
						} else {
							mkdir = bool(b)
						}
					default:
						bad = NewFailure("%s: unknown option %s (use append and mkdir)", cname, k)
					}
				})
				if bad != nil {
					return bad
				}
			}
			if mkdir {
				raw, fl := wantStr(cname, a[0])
				if fl != nil {
					return fl
				}
				abs, err := filepath.Abs(raw)
				if err != nil {
					return NewFailure("fs.save: %v", err)
				}
				if !inScopesLexical(abs, sc) {
					return NewFailure("fs.save: %s is outside the allowed directories", ToString(a[0]))
				}
				if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
					return NewFailure("fs.save: cannot make the folder for %s: %v", ToString(a[0]), unwrapPathErr(err))
				}
			}
			path, fl := scopedPath(cname, sc, a[0], "")
			if fl != nil {
				return fl
			}
			data, fl := textOrBytes(cname, a[1])
			if fl != nil {
				return fl
			}
			if appendMode {
				f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
				if err == nil {
					_, err = f.Write(data)
				}
				if cerr := f.Close(); err == nil {
					err = cerr
				}
				if err != nil {
					return NewFailure("fs.save: cannot write %s: %v", ToString(a[0]), unwrapPathErr(err))
				}
				return VNil{}
			}
			// atomic by default: write a temp file in the same folder, then rename it over the target
			tmp, err := os.CreateTemp(filepath.Dir(path), ".slopp-save-*")
			if err != nil {
				return NewFailure("fs.save: cannot write %s: %v", ToString(a[0]), unwrapPathErr(err))
			}
			tmpName := tmp.Name()
			if _, err = tmp.Write(data); err == nil {
				err = tmp.Sync()
			}
			if err == nil {
				err = tmp.Close()
			} else {
				tmp.Close()
			}
			if err == nil {
				_ = os.Chmod(tmpName, 0o644)
				err = os.Rename(tmpName, path)
			}
			if err != nil {
				os.Remove(tmpName)
				return NewFailure("fs.save: cannot write %s: %v", ToString(a[0]), unwrapPathErr(err))
			}
			return VNil{}
		}), nil
	case "fs.open":
		return p(1, 2, fsOpen), nil
	case "http.download":
		return p(2, 3, httpDownload), nil
	case "fs.patch":
		return p(3, 3, fsPatch), nil
	case "fs.copy":
		return p(2, 3, fsCopy), nil
	case "fs.hash":
		return p(1, 2, fsHash), nil
	case "fs.list":
		return p(1, 1, func(_ *Ctx, a []Value) Value {
			path, fl := scopedPath(cname, scopes, a[0], "")
			if fl != nil {
				return fl
			}
			entries, err := os.ReadDir(path)
			if err != nil {
				return NewFailure("fs.list: cannot list %s: %v", ToString(a[0]), unwrapPathErr(err))
			}
			out := make([]Value, 0, len(entries))
			for _, e := range entries { // ReadDir sorts by name
				n := e.Name()
				if e.IsDir() {
					n += "/"
				}
				out = append(out, VString(n))
			}
			return NewList(out)
		}), nil
	case "fs.temp":
		return p(0, 1, func(c *Ctx, a []Value) Value { return c.It.fsTempdir(c, a) }), nil
	case "fs.tempdir":
		return p(0, 1, func(c *Ctx, a []Value) Value { return c.It.fsTempdir(c, a) }), nil
	case "fs.delete":
		return p(1, 2, func(c *Ctx, a []Value) Value {
			sc := capScopes(c, strings.TrimPrefix(cname, "@"))
			missingOK := false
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
					case "missing_ok":
						b, ok := v.(VBool)
						if !ok {
							bad = needs(cname, k+" as true or false", v)
							return
						}
						missingOK = bool(b)
					default:
						bad = NewFailure("%s: unknown option %s (use missing_ok)", cname, k)
					}
				})
				if bad != nil {
					return bad
				}
			}
			path, fl := scopedPath(cname, sc, a[0], "")
			if fl != nil {
				return fl
			}
			st, err := os.Lstat(path)
			if err != nil {
				if missingOK && os.IsNotExist(err) {
					return VNil{}
				}
				return NewFailure("fs.delete: cannot delete %s: %v", ToString(a[0]), unwrapPathErr(err))
			}
			if st.IsDir() {
				return NewFailure("fs.delete: %s is a directory; only files can be deleted", ToString(a[0]))
			}
			if err := os.Remove(path); err != nil {
				if missingOK && os.IsNotExist(err) {
					return VNil{}
				}
				return NewFailure("fs.delete: cannot delete %s: %v", ToString(a[0]), unwrapPathErr(err))
			}
			return VNil{}
		}), nil
	case "fs.stat":
		return p(1, 1, func(_ *Ctx, a []Value) Value {
			path, fl := scopedPath(cname, scopes, a[0], "")
			if fl != nil {
				return fl
			}
			st, err := os.Stat(path)
			if err != nil {
				if os.IsNotExist(err) {
					return VNil{}
				}
				return NewFailure("fs.stat: cannot stat %s: %v", ToString(a[0]), unwrapPathErr(err))
			}
			return NewRecord([]string{"size", "mtime", "dir", "blocks"},
				[]Value{VNumber(float64(st.Size())), VNumber(float64(st.ModTime().UnixNano()) / 1e9), VBool(st.IsDir()), VNumber(statBlocks(st))})
		}), nil
	case "script":
		return p(0, 0, func(c *Ctx, _ []Value) Value {
			p := c.It.ScriptPath
			if p == "" {
				return NewFailure("script: no script file (running from -e or the REPL)")
			}
			if abs, err := filepath.Abs(p); err == nil {
				p = abs
			}
			cwd, _ := os.Getwd()
			return NewRecord([]string{"path", "dir", "cwd"}, []Value{VString(p), VString(filepath.Dir(p)), VString(cwd)})
		}), nil
	case "shell":
		return f(1, 2, func(c *Ctx, a []Value) (Value, error) { return runShell(c.It.taskCtx(), c, a) }), nil
	case "proc.start":
		return f(1, 2, it.procStart), nil
	case "eval":
		return f(1, 2, func(c *Ctx, a []Value) (Value, error) {
			src, fl := wantStr(cname, a[0])
			if fl != nil {
				return fl, nil
			}
			table, fl := tableArg(cname, a, c.Env.rootInfo().caps)
			if fl != nil {
				return fl, nil
			}
			return c.It.runModule(src, table, "", "eval")
		}), nil
	case "import":
		return f(1, 2, func(c *Ctx, a []Value) (Value, error) { return c.It.importModule(c, scopes, a) }), nil
	case "net.connect":
		return f(2, 3, func(c *Ctx, a []Value) (Value, error) { return it.netConnect(c, scopes, a) }), nil
	case "ws.connect":
		return f(1, 2, func(c *Ctx, a []Value) (Value, error) { return it.wsConnect(c, scopes, a) }), nil
	case "ws.room":
		return p(0, 0, func(c *Ctx, _ []Value) Value { return newRoom(c.It) }), nil
	case "db.open":
		return f(1, 1, func(c *Ctx, a []Value) (Value, error) { return c.It.dbOpen(c, cname, scopes, a) }), nil
	case "http.serve":
		return f(2, 3, func(c *Ctx, a []Value) (Value, error) { return c.It.httpServe(c, scopes, a) }), nil
	case "input":
		return p(0, 1, func(c *Ctx, a []Value) Value {
			all := false
			if len(a) == 1 {
				opts, fl := wantRec(cname, a[0])
				if fl != nil {
					return fl
				}
				var bad *VFailure
				opts.each(func(k string, v Value) {
					if bad != nil {
						return
					}
					if k != "all" {
						bad = NewFailure("%s: unknown option %s (use all)", cname, k)
						return
					}
					b, ok := v.(VBool)
					if !ok {
						bad = needs(cname, "all as true or false", v)
						return
					}
					all = bool(b)
				})
				if bad != nil {
					return bad
				}
			}
			if all {
				data, err := io.ReadAll(c.It.In)
				if err != nil {
					return NewFailure("input: %v", err)
				}
				return VString(string(data))
			}
			line, err := c.It.In.ReadString('\n')
			if err != nil {
				if errors.Is(err, io.EOF) {
					if line == "" {
						return VNil{}
					}
				} else {
					return NewFailure("input: %v", err)
				}
			}
			return VString(strings.TrimRight(line, "\r\n"))
		}), nil
	case "now":
		return p(0, 0, func(*Ctx, []Value) Value { return VNumber(float64(time.Now().UnixNano()) / 1e9) }), nil
	case "random":
		return p(0, 1, func(_ *Ctx, a []Value) Value {
			if len(a) > 0 {
				return NewFailure("@random takes no arguments; for a sequence use @random.next(s)")
			}
			return VNumber(rand.Float64())
		}), nil
	case "random.seeded":
		return p(1, 2, func(_ *Ctx, a []Value) Value { return it.randomSeeded(a) }), nil
	case "json.parse":
		return p(1, 1, func(_ *Ctx, a []Value) Value {
			s, fl := wantStr(cname, a[0])
			if fl != nil {
				return fl
			}
			return jsonParse(s)
		}), nil
	case "json.encode":
		return p(1, 2, func(_ *Ctx, a []Value) Value {
			indent := 0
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
					if k != "indent" {
						bad = NewFailure("%s: unknown option %s (use indent)", cname, k)
						return
					}
					n, ok := asFloat(v)
					if !ok || float64(n) != math.Trunc(float64(n)) || n < 0 || n > 16 {
						bad = NewFailure("%s: indent needs a whole number from 0 to 16", cname)
						return
					}
					indent = int(n)
				})
				if bad != nil {
					return bad
				}
			}
			var b bytes.Buffer
			if fl := jsonEncodeIndent(&b, a[0], indent, 0); fl != nil {
				return fl
			}
			return VString(b.String())
		}), nil
	case "regex.match":
		return p(2, 2, func(_ *Ctx, a []Value) Value {
			s, re, fl := regexArgs(cname, a[0], a[1])
			if fl != nil {
				return fl
			}
			return VBool(re.MatchString(s))
		}), nil
	case "regex.replace":
		return p(3, 3, func(_ *Ctx, a []Value) Value {
			s, re, fl := regexArgs(cname, a[0], a[1])
			if fl != nil {
				return fl
			}
			repl, fl := wantStr(cname, a[2])
			if fl != nil {
				return fl
			}
			return VString(re.ReplaceAllString(s, repl))
		}), nil
	case "regex.find":
		return p(2, 2, func(_ *Ctx, a []Value) Value {
			s, re, fl := regexArgs(cname, a[0], a[1])
			if fl != nil {
				return fl
			}
			loc := re.FindStringSubmatchIndex(s)
			if loc == nil {
				return VNil{}
			}
			return regexMatchRecord(s, loc)
		}), nil
	case "regex.find_all":
		return p(2, 2, func(_ *Ctx, a []Value) Value {
			s, re, fl := regexArgs(cname, a[0], a[1])
			if fl != nil {
				return fl
			}
			locs := re.FindAllStringSubmatchIndex(s, -1)
			elems := make([]Value, len(locs))
			for i, loc := range locs {
				elems[i] = regexMatchRecord(s, loc)
			}
			return NewList(elems)
		}), nil
	case "fs.utimes":
		return p(2, 2, func(_ *Ctx, a []Value) Value {
			path, fl := scopedPath(cname, scopes, a[0], "")
			if fl != nil {
				return fl
			}
			secs, fl := wantNum(cname, a[1])
			if fl != nil {
				return fl
			}
			t := time.Unix(0, int64(secs*float64(time.Second)))
			if err := os.Chtimes(path, t, t); err != nil {
				return NewFailure("fs.utimes: cannot set the time of %s: %v", ToString(a[0]), unwrapPathErr(err))
			}
			return VNil{}
		}), nil
	case "http.request":
		return f(2, 3, func(c *Ctx, a []Value) (Value, error) {
			v := c.It.httpCall(c, cname, scopes, a)
			if c.It.taskCtx().Err() != nil {
				return nil, &cancelError{}
			}
			return v, nil
		}), nil
	case "http.open":
		return f(2, 3, func(c *Ctx, a []Value) (Value, error) {
			reqScopes := capScopes(c, "http.request")
			if len(reqScopes) == 0 {
				return NewFailure("http.open needs the http.request grant"), nil
			}
			v := c.It.httpOpen(c, reqScopes, a, cname)
			if c.It.taskCtx().Err() != nil {
				return nil, &cancelError{}
			}
			return v, nil
		}), nil
	case "env":
		return p(1, 2, func(_ *Ctx, a []Value) Value {
			v, fl := wantStr(cname, a[0])
			if fl != nil {
				return fl
			}
			allowed := false
			for _, s := range scopes {
				allowed = allowed || s == v
			}
			if !allowed {
				return NewFailure("env: reading %s is not allowed (granted: %s)", v, strings.Join(scopes, ", "))
			}
			hasDefault := false
			var def Value = VNil{}
			if len(a) == 2 {
				opts, fl := wantRec("@env", a[1])
				if fl != nil {
					return fl
				}
				var bad *VFailure
				opts.each(func(k string, vv Value) {
					if bad != nil {
						return
					}
					if k != "default" {
						bad = NewFailure("env: unknown option %s (use default)", k)
						return
					}
					hasDefault = true
					def = vv
				})
				if bad != nil {
					return bad
				}
			}
			if val, ok := os.LookupEnv(v); ok {
				return VString(val)
			}
			if hasDefault {
				return def
			}
			return VNil{}
		}), nil
	case "exit":
		return f(0, 1, func(_ *Ctx, a []Value) (Value, error) {
			code := 0
			if len(a) == 1 {
				var fl *VFailure
				if code, fl = wantInt(cname, a[0]); fl != nil {
					return fl, nil
				}
			}
			if code < 0 || code > 255 {
				return NewFailure("exit needs a code from 0 to 255, got %d", code), nil
			}
			return nil, &ExitError{Code: code}
		}), nil
	default:
		if v := it.newStdCap(name, cname, scopes); v != nil {
			return v, nil
		}
		if v := it.newDebugMetaCap(name, cname); v != nil {
			return v, nil
		}
	}
	return nil, fmt.Errorf("capability %q not implemented", name)
}

// scopedPath resolves a path (relative to base, or the working directory)
// and checks it lies inside one of the scope directories. The file itself
// need not exist (fs.save creates it).
func scopedPath(cname string, scopes []string, arg Value, base string) (string, *VFailure) {
	name := strings.TrimPrefix(cname, "@")
	p, fl := wantStr(cname, arg)
	if fl != nil {
		return "", fl
	}
	if base != "" && !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", NewFailure("%s: %v", name, err)
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		// A path that doesn't exist yet (even under missing folders) still
		// compares against the scope by resolving its deepest real ancestor.
		real = resolveForScope(abs)
	}
	for _, s := range scopes {
		if rel, err := filepath.Rel(s, real); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return real, nil
		}
	}
	return "", NewFailure("%s: %s is outside the allowed directories", name, ToString(arg))
}

// resolveForScope resolves symlinks in the deepest existing ancestor of abs and
// re-attaches the parts that don't exist yet, so a not-yet-created folder still
// compares against the resolved scope folders.
func resolveForScope(abs string) string {
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	dir := filepath.Dir(abs)
	tail := []string{filepath.Base(abs)}
	for {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				real = filepath.Join(real, tail[i])
			}
			return real
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return abs
		}
		tail = append([]string{filepath.Base(dir)}, tail...)
		dir = parent
	}
}

// inScopesLexical checks an absolute path against the scope folders before
// creating folders that don't exist yet (symlinks in existing ancestors resolved).
func inScopesLexical(abs string, scopes []string) bool {
	real := resolveForScope(abs)
	for _, s := range scopes {
		if rel, err := filepath.Rel(s, real); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func unwrapPathErr(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

func runShell(task context.Context, c *Ctx, a []Value) (Value, error) {
	v := runShellIn(task, c, a)
	if task.Err() != nil {
		return nil, &cancelError{} // @timeout or the host ended the task
	}
	return v, nil
}

func runShellIn(task context.Context, c *Ctx, a []Value) Value {
	dir := ""
	timeout := ShellTimeout
	var stdinData []byte
	hasStdin := false
	rawOut := false
	var envRec *VRecord
	var argv []string
	cmdStr := ""
	isList := false

	parseOpts := func(r *VRecord) *VFailure {
		var bad *VFailure
		r.each(func(k string, v Value) {
			if bad != nil {
				return
			}
			switch k {
			case "cwd":
				if _, isNil := v.(VNil); isNil {
					return
				}
				s, ok := v.(VString)
				if !ok {
					bad = needs("@shell", "cwd as a folder path", v)
					return
				}
				dir = string(s)
			case "timeout":
				secs, ok := asFloat(v)
				if !ok || !(secs > 0) || math.IsInf(float64(secs), 0) {
					bad = NewFailure("shell: timeout needs a positive number of seconds")
					return
				}
				timeout = time.Duration(float64(secs) * float64(time.Second))
			case "stdin":
				if _, isNil := v.(VNil); isNil {
					return
				}
				b, fl := textOrBytes("@shell", v)
				if fl != nil {
					bad = needs("@shell", "stdin as text or bytes", v)
					return
				}
				stdinData = b
				hasStdin = true
			case "raw":
				b, ok := v.(VBool)
				if !ok {
					bad = needs("@shell", "raw as true or false", v)
					return
				}
				rawOut = bool(b)
			case "env":
				r, ok := v.(*VRecord)
				if !ok {
					bad = needs("@shell", "env as a record of text", v)
					return
				}
				envRec = r
			default:
				bad = NewFailure("shell: unknown option %s (use cwd, env, timeout, stdin and raw)", k)
			}
		})
		return bad
	}

	switch first := a[0].(type) {
	case *VList:
		isList = true
		parts := first.Elems()
		if len(parts) == 0 {
			return NewFailure("shell: the argv list is empty")
		}
		argv = make([]string, len(parts))
		for i, part := range parts {
			s, fl := wantStr("@shell", part)
			if fl != nil {
				return fl
			}
			argv[i] = s
		}
		if len(a) > 1 {
			if _, ok := a[1].(*VRecord); !ok {
				return NewFailure("shell: with an argv list, the second argument is an options record {cwd, env, timeout, stdin, raw}")
			}
		}
	default:
		s, fl := wantStr("@shell", a[0])
		if fl != nil {
			return fl
		}
		cmdStr = s
		if len(a) > 1 {
			switch v := a[1].(type) {
			case VString:
				dir = string(v)
			case *VRecord:
			default:
				return NewFailure("shell: the second argument is a folder (text) or an options record {cwd, env, timeout, stdin, raw}")
			}
		}
	}
	if len(a) > 1 {
		if r, ok := a[1].(*VRecord); ok {
			if fl := parseOpts(r); fl != nil {
				return fl
			}
		}
	}

	if !fullShellAllowed(c.Env) {
		if !isList {
			return NewFailure("shell: string commands need the shell grant; use an argv list with --caps=exec:<program>")
		}
		if !execProgramAllowed(c.Env, argv[0], dir) {
			return NewFailure("shell: %s is not granted; run with --caps=exec:%s (or shell)", argv[0], argv[0])
		}
	}
	ctx, cancel := context.WithTimeout(task, timeout)
	defer cancel()
	var cmd *exec.Cmd
	if isList {
		cmd = exec.CommandContext(ctx, argv[0], argv[1:]...)
	} else if runtime.GOOS == "windows" {
		sh := os.Getenv("COMSPEC")
		if sh == "" {
			sh = "cmd.exe"
		}
		cmd = exec.CommandContext(ctx, sh, "/c", cmdStr)
	} else {
		cmd = exec.CommandContext(ctx, "/bin/sh", "-c", cmdStr)
	}
	if dir != "" {
		cmd.Dir = dir
	}
	if envRec != nil {
		merged, bad := mergeChildEnv("@shell", os.Environ(), envRec)
		if bad != nil {
			return bad
		}
		cmd.Env = merged
	}
	if hasStdin {
		cmd.Stdin = bytes.NewReader(stdinData)
	}
	killGroupOnCancel(cmd)
	cmd.WaitDelay = 500 * time.Millisecond
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return NewFailure("shell: timed out after %s", timeout)
	}
	code := 0
	if errors.Is(err, exec.ErrWaitDelay) {
		// The shell exited but a background child still holds the
		// pipes: keep what was captured and kill the leftovers.
		killGroup(cmd)
		err = nil
		code = cmd.ProcessState.ExitCode()
	}
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			return NewFailure("shell: %v", err)
		}
		code = ee.ExitCode()
	}
	size := stdout.Len() + stderr.Len()
	chargeSize(c, size)
	var outV, errV Value
	if rawOut {
		outV, errV = NewBytes(stdout.Bytes()), NewBytes(stderr.Bytes())
	} else {
		outV, errV = VString(lossyUTF8(stdout.Bytes())), VString(lossyUTF8(stderr.Bytes()))
	}
	return NewRecord([]string{"stdout", "stderr", "code"}, []Value{outV, errV, VNumber(code)})
}

// regexMatchRecord turns a submatch index list into {text, start, end,
// groups} with character positions (the same units as slice/length).
func regexMatchRecord(s string, loc []int) Value {
	text := s[loc[0]:loc[1]]
	start := utf8.RuneCountInString(s[:loc[0]])
	end := utf8.RuneCountInString(s[:loc[1]])
	var groups []Value
	for i := 2; i+1 < len(loc); i += 2 {
		if loc[i] < 0 {
			groups = append(groups, VNil{})
			continue
		}
		groups = append(groups, VString(s[loc[i]:loc[i+1]]))
	}
	return NewRecord([]string{"text", "start", "end", "groups"},
		[]Value{VString(text), VNumber(float64(start)), VNumber(float64(end)), NewList(groups)})
}

func regexArgs(cname string, s, pat Value) (string, *regexp.Regexp, *VFailure) {
	str, fl := wantStr(cname, s)
	if fl != nil {
		return "", nil, fl
	}
	p, fl := wantStr(cname, pat)
	if fl != nil {
		return "", nil, fl
	}
	re, err := regexp.Compile(p)
	if err != nil {
		return "", nil, NewFailure("%s: bad pattern: %v", strings.TrimPrefix(cname, "@"), err)
	}
	return str, re, nil
}

// ---------------------------------------------------------------------------
// @eval / @import.

// tableArg reads the optional capability table argument: a record of
// capability name -> function (exact table, fakes allowed) or a list of
// capability names resolved against the importer's current table. A list
// can only pass capabilities the importer holds; [] is an empty table.
func tableArg(cname string, a []Value, importer map[string]Value) (map[string]Value, *VFailure) {
	table := map[string]Value{}
	if len(a) < 2 {
		return table, nil
	}
	short := strings.TrimPrefix(cname, "@")
	switch x := a[1].(type) {
	case *VRecord:
		var bad *VFailure
		x.each(func(k string, v Value) {
			if _, ok := v.(*VFunc); !ok && bad == nil {
				bad = NewFailure("%s: the table entry %s must be a capability function, got %s", short, k, article(v))
			}
			table[k] = v
		})
		return table, bad
	case *VList:
		for i := 0; i < x.Len(); i++ {
			s, ok := x.At(i).(VString)
			if !ok {
				return nil, NewFailure("%s: table list entry %d must be a capability name, got %s", short, i+1, article(x.At(i)))
			}
			name := string(s)
			if strings.Contains(name, ":") {
				return nil, NewFailure("%s: table list entries are capability names; pass a record for scoped capabilities or fakes", short)
			}
			if hint, derived := derivedHint[name]; derived {
				return nil, NewFailure("%s: %s comes with %s; pass %s instead", short, name, hint, hint)
			}
			v, ok := importer[name]
			if !ok {
				if _, known := KnownCapabilities[name]; known {
					return nil, NewFailure("%s: you don't hold %s; caps() lists what you hold", short, name)
				}
				return nil, NewFailure("%s: unknown capability: %s", short, name)
			}
			table[name] = v
		}
		return table, nil
	default:
		return nil, NewFailure("%s: the table must be a record of capability functions or a list of capability names, got %s", short, article(a[1]))
	}
}

func tableKey(path string, table map[string]Value) string {
	var names []string
	for n := range table {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString(path)
	for _, n := range names {
		fmt.Fprintf(&b, "|%s=%p", n, table[n])
	}
	return b.String()
}

// runModule runs src as a separate program with the given table. A
// failure that would stop it becomes the result (P15); syntax and static
// errors become failures too.
func (it *Interp) runModule(src string, table map[string]Value, file, what string) (Value, error) {
	stmts, err := Parse(src)
	if err == nil {
		env := newProgramEnv(it.Globals, table, file)
		if err = it.Check(stmts, env); err == nil {
			v, failed, rerr := it.evalStmts(stmts, env)
			if rerr != nil {
				var se *SloppError
				if errors.As(rerr, &se) && se.Kind != "runtime" {
					return NewFailure("%s: %v", what, se), nil
				}
				return nil, rerr
			}
			if failed != nil {
				return failed, nil
			}
			return v, nil
		}
	}
	return NewFailure("%s: %v", what, err), nil
}

func (it *Interp) importModule(c *Ctx, scopes []string, a []Value) (Value, error) {
	base := ""
	if f := c.Env.rootInfo().file; f != "" {
		base = filepath.Dir(f)
	}
	mod, fl := it.resolveImport(scopes, a[0], base)
	if fl != nil {
		return fl, nil
	}
	importer := c.Env.rootInfo().caps
	var table map[string]Value
	explicit := len(a) >= 2
	if explicit {
		var tfl *VFailure
		table, tfl = tableArg("@import", a, importer)
		if tfl != nil {
			return tfl, nil
		}
	} else {
		var err error
		table, err = it.inheritedTable(importer)
		if err != nil {
			return nil, err
		}
	}
	table, fl = it.moduleTable(table, mod, ToString(a[0]), explicit)
	if fl != nil {
		return fl, nil
	}
	return it.loadModule(mod, table, a[0])
}

// moduleTable applies a module's #: needs header to the table it would
// get: the header's names must all be there (narrowed to its scopes). A
// remote module without an explicit table is capped at safe (and without
// a header gets only safe); an explicit table bypasses the safe cap, but
// the module's own header still narrows it. Its own package folder is
// always added to import so relative imports inside the package work (and
// can't climb out).
func (it *Interp) moduleTable(base map[string]Value, mod resolvedImport, label string, explicit bool) (map[string]Value, *VFailure) {
	baseT := capMapTable(base)
	if mod.remote && !explicit {
		baseT = intersectCaps(baseT, safeCapTable())
	}
	var eff CapTable
	switch {
	case mod.hdrPresent:
		ops := mod.hdrOps
		bt, aerr := filepath.Abs(folderOf(mod.file))
		if aerr != nil {
			bt = folderOf(mod.file)
		}
		hdr, err := headerTable(ops, bt)
		if err != nil {
			return nil, NewFailure("import %s: %v", label, err)
		}
		eff, err = restrictCaps(baseT, hdr, "module")
		if err != nil {
			return nil, NewFailure("import %s: %v", label, err)
		}
	case mod.remote && !explicit:
		eff = baseT
	default:
		return base, nil // a local module (or an explicit table) without a header keeps what it got
	}
	if mod.treeRoot != "" {
		eff["import"] = append(append([]string{}, eff["import"]...), mod.treeRoot)
	}
	out, cfl := it.capsFromTable(base, eff)
	if cfl != nil {
		return nil, NewFailure("import %s: %s", label, cfl.Msg)
	}
	return out, nil
}

// capsFromTable builds capability functions for a restricted table,
// reusing the originals whose scopes didn't change.
func (it *Interp) capsFromTable(base map[string]Value, t CapTable) (map[string]Value, *VFailure) {
	out := map[string]Value{}
	names := make([]string, 0, len(t))
	for n := range t {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		scopes := t[name]
		if v, ok := base[name]; ok {
			if f, ok := v.(*VFunc); ok && sameScopes(f.Scopes, scopes) {
				out[name] = v
				continue
			}
		}
		v, err := it.NewCapability(name, scopes)
		if err != nil {
			return nil, NewFailure("%v", err)
		}
		out[name] = v
	}
	return out, nil
}

// sameScopes compares two scope lists as sets.
func sameScopes(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	as := append([]string(nil), a...)
	bs := append([]string(nil), b...)
	sort.Strings(as)
	sort.Strings(bs)
	for i := range as {
		if as[i] != bs[i] {
			return false
		}
	}
	return true
}

// loadModule runs (or reuses) a resolved module with a capability table.
func (it *Interp) loadModule(mod resolvedImport, table map[string]Value, arg Value) (Value, error) {
	path := mod.key
	key := tableKey(path, table)
	stamp := mod.stamp
	if it.importing[path] {
		return NewFailure("import: cycle: %s is already being imported", ToString(arg)), nil
	}
	sh := it.shared
	sh.importMu.Lock()
	if e, ok := sh.importCache[key]; ok && e.stamp == stamp {
		sh.importMu.Unlock()
		return e.v, nil // unchanged since it was cached
	}
	if run, ok := sh.importRuns[key]; ok {
		// Another task is running this module: wait for its result.
		sh.importMu.Unlock()
		select {
		case <-run.done:
			return run.v, run.err
		case <-it.taskCtx().Done():
			return nil, &cancelError{}
		}
	}
	run := &importRun{done: make(chan struct{})}
	sh.importRuns[key] = run
	sh.importMu.Unlock()

	it.importing[path] = true
	defer delete(it.importing, path)
	run.v, run.err = it.runModule(mod.body, table, mod.file, "import "+ToString(arg))

	sh.importMu.Lock()
	delete(sh.importRuns, key)
	if run.err == nil {
		sh.importCache[key] = importEntry{v: run.v, stamp: stamp}
	}
	sh.importMu.Unlock()
	close(run.done)
	return run.v, run.err
}

// importEntry is a cached module result and the file's state when cached.
type importEntry struct {
	v     Value
	stamp string
}

// fileStamp identifies a file version by modification time and size.
func fileStamp(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d/%d", st.ModTime().UnixNano(), st.Size())
}

// ---------------------------------------------------------------------------
// @http.

func (it *Interp) httpClient(scopes []string) *http.Client {
	return it.httpClientOpts(scopes, false)
}

// httpScopesKey carries the host grant list into the shared transport's
// dialer (the private-address guard needs per-request scopes).
type httpScopesKey struct{}

func withHTTPScopes(ctx context.Context, scopes []string) context.Context {
	return context.WithValue(ctx, httpScopesKey{}, scopes)
}

// sharedHTTPTransport returns the interpreter's pooled HTTP transport.
// There are two: one keeps Go's transparent gzip (@http.request), one
// disables compression so bytes are exact (@http.open, @http.download).
func (it *Interp) sharedHTTPTransport(noGzip bool) *http.Transport {
	sh := it.shared
	sh.httpMu.Lock()
	defer sh.httpMu.Unlock()
	if noGzip {
		if sh.httpTrNoGz != nil {
			return sh.httpTrNoGz
		}
	} else if sh.httpTr != nil {
		return sh.httpTr
	}
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, portStr, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		port, err := strconv.Atoi(portStr)
		if err != nil {
			return nil, err
		}
		scopes, _ := ctx.Value(httpScopesKey{}).([]string)
		pol := newNetPolicy("http.request", scopes, scopeWeb, it.netHooks())
		conn, _, err := pol.dial(ctx, host, port)
		return conn, err
	}
	tr := &http.Transport{DialContext: dial, Proxy: nil, DisableCompression: noGzip}
	if noGzip {
		sh.httpTrNoGz = tr
	} else {
		sh.httpTr = tr
	}
	return tr
}

// closeHTTPIdle closes pooled keep-alive connections (end of a run).
func (it *Interp) closeHTTPIdle() {
	sh := it.shared
	sh.httpMu.Lock()
	tr1, tr2 := sh.httpTr, sh.httpTrNoGz
	sh.httpMu.Unlock()
	if tr1 != nil {
		tr1.CloseIdleConnections()
	}
	if tr2 != nil {
		tr2.CloseIdleConnections()
	}
}

// httpClientOpts builds an HTTP client: per-call redirect policy scopes
// over a shared transport (connections are pooled, never leaked).
func (it *Interp) httpClientOpts(scopes []string, disableCompression bool) *http.Client {
	return &http.Client{
		Transport: it.sharedHTTPTransport(disableCompression),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			if len(via) > 0 && via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme == "http" {
				return errors.New("redirect from https to http is refused")
			}
			if !hostAllowed(req.URL, scopes) {
				return fmt.Errorf("redirect to %s is outside the allowed hosts", req.URL.Host)
			}
			// A redirect may not lead into a private address, even when that
			// exact host:port is granted (only a direct request may use it).
			if len(via) > 0 && privateHostPort(req.URL.Host) && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
				return fmt.Errorf("redirect to %s is blocked: a redirect into a private address is not followed", req.URL.Host)
			}
			return nil
		},
	}
}

func (it *Interp) httpCall(c *Ctx, cname string, scopes []string, a []Value) Value {
	name := strings.TrimPrefix(cname, "@")
	method, fl := wantStr(cname, a[0])
	if fl != nil {
		return fl
	}
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" || strings.ContainsAny(method, " \t/:") {
		return NewFailure("%s: %q is not an HTTP method", name, method)
	}
	raw, fl := wantStr(cname, a[1])
	if fl != nil {
		return fl
	}
	var body io.Reader
	bodyIsBytes := false
	var bodyStreamH *VHandle
	hasBody := false
	rawResp := false
	header := http.Header{}
	limit := HTTPTimeout
	var form *VRecord
	var files *VRecord
	multipartLen := int64(-1)
	bodyCleanup := func() {}
	defer func() { bodyCleanup() }()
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
			case "body":
				if _, isNil := v.(VNil); isNil {
					return
				}
				if hv, ok := v.(*VHandle); ok {
					sh, fl := checkBodyStream(cname, hv)
					if fl != nil {
						bad = fl
						return
					}
					bodyStreamH = sh
					hasBody = true
					return
				}
				data, fl := textOrBytes(cname, v)
				if fl != nil {
					bad = needs(cname, "a text, bytes or read-stream body (use @json.encode for records)", v)
					return
				}
				body = bytes.NewReader(data)
				hasBody = true
				_, bodyIsBytes = v.(VBytes)
			case "raw":
				b, ok := v.(VBool)
				if !ok {
					bad = needs(cname, "raw as true or false", v)
					return
				}
				rawResp = bool(b)
			case "headers":
				h, fl := parseReqHeaders(cname, v)
				if fl != nil {
					bad = fl
					return
				}
				header = h
			case "timeout":
				secs, ok := asFloat(v)
				if !ok || !(secs > 0) || math.IsInf(float64(secs), 0) {
					bad = NewFailure("%s: timeout needs a positive number of seconds", name)
					return
				}
				limit = time.Duration(float64(secs) * float64(time.Second))
			case "form":
				if _, isNil := v.(VNil); isNil {
					return
				}
				r, ok := v.(*VRecord)
				if !ok {
					bad = needs(cname, "form as a record of text fields", v)
					return
				}
				r.each(func(fk string, fv Value) {
					if _, ok := fv.(VString); !ok && bad == nil {
						bad = needs(cname, "form field "+fk+" as text", fv)
					}
				})
				form = r
			case "files":
				if _, isNil := v.(VNil); isNil {
					return
				}
				r, ok := v.(*VRecord)
				if !ok {
					bad = needs(cname, "files as a record of field -> path", v)
					return
				}
				r.each(func(fk string, fv Value) {
					if _, ok := fv.(VString); !ok && bad == nil {
						bad = needs(cname, "file field "+fk+" as a path", fv)
					}
				})
				files = r
			default:
				bad = NewFailure("%s: unknown option %s (use raw, body, headers, timeout, form and files)", name, k)
			}
		})
		if bad != nil {
			return bad
		}
	}
	multipartCT := ""
	if form != nil || files != nil {
		if hasBody || body != nil {
			return NewFailure("%s: use body or form/files, not both", name)
		}
		var loadScopes []string
		if cust := c.Env.rootInfo().caps["fs.load"]; cust != nil {
			if f, ok := cust.(*VFunc); ok {
				loadScopes = f.Scopes
			}
		}
		if files == nil {
			var buf bytes.Buffer
			mw := multipart.NewWriter(&buf)
			var keys, vals []string
			form.each(func(k string, v Value) {
				keys = append(keys, k)
				vals = append(vals, string(v.(VString)))
			})
			for i, k := range keys {
				if err := mw.WriteField(k, vals[i]); err != nil {
					return NewFailure("%s: %v", name, err)
				}
			}
			if err := mw.Close(); err != nil {
				return NewFailure("%s: %v", name, err)
			}
			multipartCT = mw.FormDataContentType()
			body = bytes.NewReader(buf.Bytes())
			hasBody = true
		} else {
			r, total, ct, cleanup, fl := buildMultipartStreaming(cname, form, files, loadScopes)
			if fl != nil {
				return fl
			}
			body = r
			multipartLen = total
			multipartCT = ct
			bodyCleanup = cleanup
			hasBody = true
		}
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return NewFailure("%s: %q is not an http(s) URL", name, redactURLText(raw))
	}
	if !hostAllowed(u, scopes) {
		return NewFailure("%s: %s is not an allowed host", name, u.Host)
	}
	explicitCL := int64(-1)
	if cl := header.Get("Content-Length"); cl != "" {
		n, perr := strconv.ParseInt(strings.TrimSpace(cl), 10, 64)
		if perr != nil || n < 0 {
			return NewFailure("%s: content-length must be a whole number of bytes", name)
		}
		explicitCL = n
		header.Del("Content-Length")
	}
	ctx, cancel := context.WithTimeout(it.taskCtx(), limit)
	defer cancel()
	ctx = withHTTPScopes(ctx, scopes)
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return NewFailure("%s: %v", name, err)
	}
	req.Header = header
	if bodyStreamH != nil {
		src, rem, unknown, fl := streamSource(bodyStreamH)
		if fl != nil {
			return fl
		}
		if explicitCL >= 0 && !unknown && explicitCL != rem {
			return NewFailure("%s: content-length %d does not match the body stream's %d bytes", name, explicitCL, rem)
		}
		req.Body = &nopReadCloser{r: src}
		req.ContentLength = 0
		if !unknown {
			req.ContentLength = rem
		}
		req.GetBody = nil
	} else if multipartLen >= 0 {
		req.ContentLength = multipartLen
		req.GetBody = nil
	}
	if explicitCL >= 0 && (bodyStreamH != nil || multipartLen >= 0) {
		req.ContentLength = explicitCL
	} else if explicitCL >= 0 && body != nil {
		req.ContentLength = explicitCL
	}
	if hasBody && header.Get("Content-Type") == "" {
		if multipartCT != "" {
			req.Header.Set("Content-Type", multipartCT)
		} else if bodyIsBytes || bodyStreamH != nil {
			req.Header.Set("Content-Type", "application/octet-stream")
		} else {
			req.Header.Set("Content-Type", "text/plain; charset=utf-8")
		}
	}
	if bodyStreamH != nil {
		bodyStreamH.Mu.Lock()
		if sst, ok := bodyStreamH.State.(*streamState); ok {
			sst.ownedBy = "@" + name
		}
		bodyStreamH.Mu.Unlock()
		defer func() { it.streamHostRelease(bodyStreamH, false) }()
	}
	client := it.httpClient(scopes)
	if bodyStreamH != nil {
		base := client.CheckRedirect
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if err := base(req, via); err != nil {
				return err
			}
			if req.Response != nil && (req.Response.StatusCode == http.StatusTemporaryRedirect || req.Response.StatusCode == http.StatusPermanentRedirect) {
				return http.ErrUseLastResponse
			}
			return nil
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return NewFailure("%s: %s", name, redactURLInMessage(err.Error(), raw))
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, (64<<20)+1))
	if err != nil {
		return NewFailure("%s: reading the body: %v", name, err)
	}
	if len(data) > 64<<20 {
		return NewFailure("%s: response is over 64 MiB; use @http.open or @http.download", name)
	}
	headers := responseHeadersRecord(resp.Header)
	chargeSize(c, len(data))
	var bodyV Value
	if rawResp {
		bodyV = NewBytes(data)
	} else {
		bodyV = VString(lossyUTF8(data))
	}
	return NewRecord([]string{"status", "body", "headers"}, []Value{VNumber(resp.StatusCode), bodyV, headers})
}

// ---------------------------------------------------------------------------
// JSON.

// jsonParse decodes JSON keeping object key order.
func jsonParse(s string) Value {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	v, err := jsonValue(dec)
	if err != nil {
		return NewFailure("json.parse: %v", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return NewFailure("json.parse: unexpected data after the value")
	}
	return v
}

func jsonValue(dec *json.Decoder) (Value, error) {
	tok, err := dec.Token()
	if err != nil {
		if err == io.EOF {
			return nil, errors.New("unexpected end of input")
		}
		return nil, err
	}
	switch t := tok.(type) {
	case nil:
		return VNil{}, nil
	case bool:
		return VBool(t), nil
	case string:
		return VString(t), nil
	case json.Number:
		raw := t.String()
		if !strings.ContainsAny(raw, ".eE") {
			v, ok := parseVInt(raw)
			if !ok {
				return nil, fmt.Errorf("integer %s has too many digits", raw)
			}
			return v, nil
		}
		f, err := t.Float64()
		if err != nil {
			return nil, err
		}
		return VNumber(f), nil
	case json.Delim:
		switch t {
		case '[':
			var elems []Value
			for dec.More() {
				v, err := jsonValue(dec)
				if err != nil {
					return nil, err
				}
				elems = append(elems, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return NewList(elems), nil
		case '{':
			r := &VRecord{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, _ := kt.(string)
				v, err := jsonValue(dec)
				if err != nil {
					return nil, err
				}
				r = r.Set(k, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return r, nil
		}
	}
	return nil, fmt.Errorf("unexpected %v", tok)
}

func jsonEncode(b *bytes.Buffer, v Value) *VFailure { return jsonEncodeIndent(b, v, 0, 0) }

// jsonEncodeIndent encodes v; indent 0 is compact, >0 puts items on their own lines.
func jsonEncodeIndent(b *bytes.Buffer, v Value, indent, level int) *VFailure {
	pad := func(n int) {
		if indent > 0 {
			b.WriteByte('\n')
			b.WriteString(strings.Repeat(" ", indent*n))
		}
	}
	switch x := v.(type) {
	case VNil:
		b.WriteString("null")
	case VBool:
		b.WriteString(strconv.FormatBool(bool(x)))
	case VInt:
		b.WriteString(x.String())
	case VNumber:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return NewFailure("json.encode: cannot encode %s", formatNumber(f))
		}
		if f == math.Trunc(f) && math.Abs(f) < 1e15 {
			b.WriteString(strconv.FormatFloat(f, 'f', 0, 64))
		} else {
			b.WriteString(strconv.FormatFloat(f, 'g', -1, 64))
		}
	case VString:
		b.Write(jsonString(string(x)))
	case *VList:
		elems := x.Elems()
		if len(elems) == 0 {
			b.WriteString("[]")
			return nil
		}
		b.WriteByte('[')
		for i, e := range elems {
			if i > 0 {
				b.WriteByte(',')
			}
			pad(level + 1)
			if fl := jsonEncodeIndent(b, e, indent, level+1); fl != nil {
				return fl
			}
		}
		pad(level)
		b.WriteByte(']')
	case *VRecord:
		if x.Len() == 0 {
			b.WriteString("{}")
			return nil
		}
		b.WriteByte('{')
		var fl *VFailure
		i := 0
		x.each(func(k string, val Value) {
			if fl != nil {
				return
			}
			if i > 0 {
				b.WriteByte(',')
			}
			i++
			pad(level + 1)
			enc := jsonString(k)
			b.Write(enc)
			b.WriteByte(':')
			if indent > 0 {
				b.WriteByte(' ')
			}
			fl = jsonEncodeIndent(b, val, indent, level+1)
		})
		if fl != nil {
			return fl
		}
		pad(level)
		b.WriteByte('}')
	case VBytes:
		return NewFailure("json.encode: cannot encode bytes; use bytes.to_base64")
	case *VFailure:
		return x
	default:
		return NewFailure("json.encode: cannot encode %s", article(v))
	}
	return nil
}

// jsonString encodes text as a JSON string without Go's HTML escaping
// (& < > stay as written; U+2028/U+2029 are still escaped).
func jsonString(s string) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}
