package slopp

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestHashHMACAndEqual(t *testing.T) {
	it := NewInterp(1_000_000, 100)
	src := `
@print(@hash.hmac("key", "The quick brown fox jumps over the lazy dog"))
@print(@bytes.to_base64(@hash.hmac("key", "The quick brown fox jumps over the lazy dog", {raw: true})))
@print(@hash.hmac("key", "abc", {algorithm: "sha1"}))
@print(str(@hash.equal?("abc", "abc")) + " " + str(@hash.equal?("abc", "abd")))
@print(message!(@hash.hmac("k", "d", {algorithm: "md5"})))
`
	caps := capsOf(t, it, map[string][]string{
		"print": nil, "hash.hmac": nil, "hash.equal?": nil, "bytes.to_base64": nil,
	})
	out, err := runWith(t, it, caps, src)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"f7bc83f430538424b13298e6aa6fb143ef4d59a14946175997479dbc2d1a3cd8",
		"true false",
		"hash.hmac: algorithm must be sha256, sha1 or sha512",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
}

func TestBytesU64I64(t *testing.T) {
	it := NewInterp(1_000_000, 100)
	src := `
b = @bytes.from_hex("0000000000000000")
@print(@bytes.to_hex(@bytes.write_num(b, 0, 9007199254740991, {type: "u64", endian: "little"})))
@print(str(@bytes.read_num(@bytes.write_num(b, 0, -1, {type: "i64", endian: "little"}), 0, {type: "i64", endian: "little"})))
@print(str(@bytes.read_num(@bytes.from_hex("0100000000002000"), 0, {type: "u64", endian: "little"})))
@print(@bytes.to_hex(@bytes.write_num(b, 0, 9007199254740991 + 1, {type: "u64", endian: "little"})))
@print(message!(@bytes.write_num(b, 0, -1, {type: "u64", endian: "little"})))
`
	caps := capsOf(t, it, map[string][]string{
		"print": nil, "bytes.from_hex": nil, "bytes.to_hex": nil, "bytes.write_num": nil, "bytes.read_num": nil,
	})
	out, err := runWith(t, it, caps, src)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ffffffffffff1f00", "-1", "9007199254740993", "0000000000002000", "needs a whole number"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
}

func TestExecGrants(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses /bin/echo and /bin/printf")
	}
	it := NewInterp(1_000_000, 100)
	caps, err := CapTable{"print": nil, "exec": {"/bin/echo"}}.Build(it)
	if err != nil {
		t.Fatal(err)
	}
	out, err := runWith(t, it, caps, `
@print(@shell(["/bin/echo", "hi"]).stdout)
@print(message!(@shell(["/bin/printf", "x"])))
@print(message!(@shell("echo hi")))
`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "hi") || !strings.Contains(out, "is not granted; run with --caps=exec:") || !strings.Contains(out, "string commands need the shell grant") {
		t.Fatalf("output %q", out)
	}
	// Validation rejects relative paths with a slash.
	bad := []string{"--profile=none", "--caps=exec:./git", "caps"}
	code, _, errs := cli(bad...)
	if code == 0 || !strings.Contains(errs, "exec: needs a program name or an absolute path") {
		t.Fatalf("bad exec scope: code=%d errs=%q", code, errs)
	}
}

func TestStdLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.txt")
	os.WriteFile(path, []byte("a\r\nb\n\nc"), 0o644)
	it := NewInterp(1_000_000, 100)
	src := fmt.Sprintf(`
lines = @import("std:lines")
s = @fs.open(%q, {mode: "read"})
@print(lines.fold(s, "", (acc, line) -> acc + "[" + line + "]"))
@stream.close(s)
`, path)
	caps := capsOf(t, it, map[string][]string{
		"print": nil, "import": {"std:"}, "fs.load": {dir}, "fs.open": nil, "bytes.from_text": nil, "bytes.to_text": nil, "bytes.find": nil, "bytes.slice": nil, "bytes.at": nil, "bytes.concat": nil, "base64.decode": nil,
	})
	out, err := runWith(t, it, caps, src)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "[a][b][][c]\n") {
		t.Fatalf("lines output %q", out)
	}
}

func TestRedactURLInMessage(t *testing.T) {
	raw := "https://u:pw@h/x?token=abc&ok=1"
	got := redactURLInMessage("Get \""+raw+"\": boom", raw)
	if strings.Contains(got, "pw") || strings.Contains(got, "abc") || !strings.Contains(got, "token=%2A%2A%2A") || !strings.Contains(got, "ok=1") {
		t.Fatalf("redacted %q", got)
	}
}

func TestStdLinesEdges(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.txt")
	os.WriteFile(empty, nil, 0o644)
	long := filepath.Join(dir, "long.txt")
	os.WriteFile(long, []byte("ok\nthis-line-is-way-too-long\n"), 0o644)
	bad := filepath.Join(dir, "bad.txt")
	os.WriteFile(bad, []byte{0xff, '\n'}, 0o644)
	it := NewInterp(1_000_000, 100)
	src := fmt.Sprintf(`
lines = @import("std:lines")
caps = ["print", "import", "fs.load", "fs.open", "bytes.from_text", "bytes.to_text", "bytes.find", "bytes.slice", "bytes.at", "bytes.concat"]
s1 = @fs.open(%q, {mode: "read"})
@print("e=" + lines.fold(s1, "-", (a, l) -> a + l))
@stream.close(s1)
s2 = @fs.open(%q, {mode: "read"})
@print(message!(lines.fold(s2, 0, (a, l) -> a, {max_line: 8})))
@stream.close(s2)
s3 = @fs.open(%q, {mode: "read"})
@print(message!(lines.fold(s3, 0, (a, l) -> a)))
@stream.close(s3)
s4 = @fs.open(%q, {mode: "read"})
@print(str(lines.fold(s4, 0, (a, l) -> a + 1, {lossy: true})))
@stream.close(s4)
q = @import("std:query")
@print(q.parse("?q=%%C3%%A9")["q"])
`, empty, long, bad, bad)
	caps := capsOf(t, it, map[string][]string{
		"print": nil, "import": {"std:"}, "fs.load": {dir}, "fs.open": nil,
		"bytes.from_text": nil, "bytes.to_text": nil, "bytes.find": nil, "bytes.slice": nil, "bytes.at": nil, "bytes.concat": nil, "base64.decode": nil,
	})
	out, err := runWith(t, it, caps, src)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"e=-", "longer than 8 bytes", "64", "1", "é"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
}
