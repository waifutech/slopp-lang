//go:build unix

package slopp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func procStreamCaps(t *testing.T, it *Interp, dir string) map[string]Value {
	tbl := CapTable{"shell": nil, "print": nil, "bytes.to_text": nil, "bytes.from_text": nil, "bytes.to_hex": nil, "sleep": nil, "fs.load": nil, "fs.save": nil, "json.encode": nil}
	if dir != "" {
		tbl["fs.load"] = []string{dir}
		tbl["fs.save"] = []string{dir}
	} else {
		delete(tbl, "fs.load")
		delete(tbl, "fs.save")
	}
	return buildCaps(t, it, tbl)
}

func TestProcPipesReadWaitRule(t *testing.T) {
	it := NewInterp(3_000_000, 100)
	src := `
p = @proc.start(["sh", "-c", "printf out; printf err >&2"], {stdout: {pipe: true}, stderr: {pipe: true}, allow_both_pipes: true})
@print(message!(@proc.wait(p)))
@print(str(@proc.stdout(p) == @proc.stdout(p)))
o = @stream.read(@proc.stdout(p), {max: 100})
e = @stream.read(@proc.stderr(p), {max: 100})
@print(@bytes.to_text(o) + "|" + @bytes.to_text(e))
@print(str(length(@stream.read(@proc.stdout(p)))) + " " + str(length(@stream.read(@proc.stderr(p)))))
r = @proc.wait(p)
@print(str(r.code) + " " + str(r.stdout) + " " + str(r.stderr))
q = @proc.start(["true"])
@print(message!(@proc.stdout(q)))
w = @proc.wait(q, {timeout: 5})
@print(str(w.code))
`
	out, err := runWith(t, it, procStreamCaps(t, it, ""), src)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"proc.wait: stdout is still piped; read it to EOF first",
		"true",
		"out|err",
		"0 0",
		"0 nil nil",
		"proc.stdout: stdout was not piped at start",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestProcStreamTransferCommit(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out.bin")
	out2 := filepath.Join(dir, "out2.bin")
	out3 := filepath.Join(dir, "out3.bin")
	tdir := filepath.Join(dir, "targetdir")
	os.Mkdir(tdir, 0o755)
	it := NewInterp(3_000_000, 100)
	src := strings.ReplaceAll(`
w = @fs.open("OUT", {mode: "write"})
@proc.start(["sh", "-c", "printf hi"], {stdout: w})
@sleep(0.4)
`, "OUT", out)
	if _, err := runWith(t, it, procStreamCaps(t, it, dir), src); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(out)
	if string(data) != "hi" {
		t.Fatalf("commit without wait: %q", data)
	}

	it2 := NewInterp(3_000_000, 100)
	src2 := strings.ReplaceAll(`
w = @fs.open("OUT", {mode: "write"})
p = @proc.start(["sh", "-c", "printf hi; exit 3"], {stdout: w})
r = @proc.wait(p)
@print(str(r.code))
`, "OUT", out2)
	outStr, err := runWith(t, it2, procStreamCaps(t, it2, dir), src2)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(outStr) != "3" {
		t.Fatalf("nonzero exit: %q", outStr)
	}
	if _, err := os.Stat(out2); err == nil {
		t.Fatal("nonzero exit must discard the write stream")
	}

	it3 := NewInterp(3_000_000, 100)
	src3 := strings.ReplaceAll(`
w = @fs.open("TDIR", {mode: "write"})
p = @proc.start(["true"], {stdout: w})
@print(message!(@proc.wait(p)))
`, "TDIR", tdir)
	outStr, err = runWith(t, it3, procStreamCaps(t, it3, dir), src3)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(outStr, ": committing <stream 1> failed: cannot write ") || !strings.Contains(outStr, "targetdir") || !strings.HasPrefix(outStr, "<proc 1>") {
		t.Fatalf("commit failure: %q", outStr)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".slopp-stream-*")); len(left) != 0 {
		t.Fatalf("temp left after failed commit: %v", left)
	}

	it4 := NewInterp(3_000_000, 100)
	src4 := strings.ReplaceAll(`
ap = @fs.open("OUT", {mode: "append"})
p = @proc.start(["sh", "-c", "printf more"], {stdout: ap})
r = @proc.wait(p)
@print(str(r.code))
`, "OUT", out3)
	os.WriteFile(out3, []byte("start:"), 0o644)
	outStr, err = runWith(t, it4, procStreamCaps(t, it4, dir), src4)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(outStr) != "0" {
		t.Fatalf("append: %q", outStr)
	}
	data, _ = os.ReadFile(out3)
	if string(data) != "start:more" {
		t.Fatalf("append content %q", data)
	}
}

func TestProcStdinStreamOffsetAndOwnership(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.bin")
	os.WriteFile(in, []byte("0123456789"), 0o644)
	it := NewInterp(3_000_000, 100)
	src := strings.ReplaceAll(`
r = @fs.open("IN", {mode: "read"})
head = @stream.read(r, {max: 4})
@print(@bytes.to_text(head))
p = @proc.start(["cat"], {stdin: r})
w = @proc.wait(p, {timeout: 5})
@print(w.stdout)
@print(message!(@stream.read(r)))
`, "IN", in)
	out, err := runWith(t, it, procStreamCaps(t, it, dir), src)
	if err != nil {
		t.Fatal(err)
	}
	want := "0123\n456789\n<stream 1> was given to <proc 1>\n"
	if out != want {
		t.Fatalf("got %q\nwant %q", out, want)
	}
}

func TestProcSpliceYesHead(t *testing.T) {
	it := NewInterp(3_000_000, 100)
	src := `
p1 = @proc.start(["yes"], {stdout: {pipe: true}})
p2 = @proc.start(["head", "-c", "1"], {stdin: @proc.stdout(p1)})
r2 = @proc.wait(p2, {timeout: 5})
@print(str(r2.code) + " |" + r2.stdout + "|")
r1 = @proc.wait(p1, {timeout: 5})
@print(str(r1.signal) + " " + str(r1.code))
`
	out, err := runWith(t, it, procStreamCaps(t, it, ""), src)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "0 |y|") || !strings.Contains(out, "PIPE nil") {
		t.Fatalf("got %q", out)
	}
}

func TestProcStreamValidationMatrix(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.bin")
	out := filepath.Join(dir, "out.bin")
	os.WriteFile(in, []byte("0123"), 0o644)
	it := NewInterp(3_000_000, 100)
	src := strings.ReplaceAll(`
i = @fs.open("IN", {mode: "read"})
o = @fs.open("OUT", {mode: "write"})
c = @fs.open("IN", {mode: "read"})
@stream.close(c)
@print(message!(@proc.start(["true"], {stdin: i, stdout: i})))
@print(message!(@proc.start(["true"], {stdout: i})))
@print(message!(@proc.start(["true"], {stdin: o})))
@print(message!(@proc.start(["true"], {stdout: {pipe: false}})))
@print(message!(@proc.start(["true"], {stdout: c})))
@print(message!(@proc.start(["true"], {stdout: {pipe: true}, detached: true})))
@print(message!(@proc.start(["true"], {stdin: {pipe: false}})))
@print(@bytes.to_text(@stream.read(i, {max: 2})))
@stream.close(i)
@stream.close(o)
`, "IN", in)
	src = strings.ReplaceAll(src, "OUT", out)
	outStr, err := runWith(t, it, procStreamCaps(t, it, dir), src)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"the same stream can't be used twice (stdin and stdout)",
		"stdout needs a writable stream",
		"stdin needs a readable stream",
		"the only record option is {pipe: true}",
		"is closed",
		"a detached process can't use pipes or write-mode streams (append and read streams are fine)",
		"01",
	} {
		if !strings.Contains(outStr, want) {
			t.Fatalf("missing %q in:\n%s", want, outStr)
		}
	}
}

func TestProcEPIPEQuietAndKillDiscard(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "kill.bin")
	it := NewInterp(3_000_000, 100)
	src := strings.ReplaceAll(`
p = @proc.start(["true"], {stdin: "@bytes.from_text("x")"})
r = @proc.wait(p, {timeout: 5})
@print(str(r.code))
w = @fs.open("OUT", {mode: "write"})
q = @proc.start(["sleep", "10"], {stdout: w})
@proc.wait(q, {timeout: 0})
@proc.kill(q)
k = @proc.wait(q, {timeout: 5})
@print(str(k.signal))
`, "OUT", out)
	// fix the stdin line to a plain text literal
	src = strings.Replace(src, `"@bytes.from_text("x")"`, `"hello"`, 1)
	outStr, err := runWith(t, it, procStreamCaps(t, it, dir), src)
	if err != nil {
		t.Fatal(err)
	}
	if outStr != "0\nTERM\n" {
		t.Fatalf("got %q", outStr)
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("killed process must discard the write stream")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".slopp-stream-*")); len(left) != 0 {
		t.Fatalf("temp left: %v", left)
	}
}

func TestProcStdinPipe(t *testing.T) {
	it := NewInterp(3_000_000, 100)
	src := `
p = @proc.start(["cat"], {stdin: {pipe: true}})
@print(message!(@proc.wait(p)))
w = @proc.stdin(p)
@print(str(w == @proc.stdin(p)))
@print(message!(@stream.discard(w)))
@stream.write(w, @bytes.from_text("hi "))
poll = @proc.wait(p, {timeout: 0})
@print(str(poll.running) + " " + str(poll.code))
@stream.write(w, @bytes.from_text("there"))
@stream.close(w)
r = @proc.wait(p)
@print(str(r.code) + " |" + r.stdout + "|")
`
	out, err := runWith(t, it, procStreamCaps(t, it, ""), src)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"proc.wait: stdin is still piped; close it first",
		"true",
		"stream.discard: a pipe can't be discarded",
		"true nil",
		"0 |hi there|",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestProcStdinPipeSpliceAndWriteAfterExit(t *testing.T) {
	it := NewInterp(3_000_000, 100)
	src := `
p1 = @proc.start(["cat"], {stdin: {pipe: true}})
w = @proc.stdin(p1)
p2 = @proc.start(["sh", "-c", "printf hi"], {stdout: w})
r2 = @proc.wait(p2)
@print(str(r2.code))
r1 = @proc.wait(p1, {timeout: 5})
@print(str(r1.code) + " |" + r1.stdout + "|")
q = @proc.start(["true"], {stdin: {pipe: true}})
wq = @proc.stdin(q)
@print(message!(@proc.stdout(q)))
@proc.wait(q, {timeout: 5})
@print(message!(@stream.write(wq, @bytes.from_text("x"))))
@stream.close(wq)
`
	out, err := runWith(t, it, procStreamCaps(t, it, ""), src)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"0",
		"0 |hi|",
		"proc.stdout: stdout was not piped at start",
		"stream.write: the process has ended (broken pipe)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestProcBothPipesBanAndEscape(t *testing.T) {
	it := NewInterp(3_000_000, 100)
	src := `
@print(message!(@proc.start(["true"], {stdout: {pipe: true}, stderr: {pipe: true}})))
@print(message!(@proc.start(["true"], {stdout: {pipe: true}, stderr: {pipe: true}, allow_both_pipes: "yes"})))
p = @proc.start(["sh", "-c", "printf a; printf b >&2"], {stdout: {pipe: true}, stderr: {pipe: true}, allow_both_pipes: true})
@stream.read(@proc.stdout(p))
@stream.read(@proc.stdout(p))
@stream.read(@proc.stderr(p))
@stream.read(@proc.stderr(p))
r = @proc.wait(p)
@print(str(r.code))
`
	out, err := runWith(t, it, procStreamCaps(t, it, ""), src)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"stdout and stderr are both piped, which can deadlock",
		"pass {allow_both_pipes: true} to opt in",
		"allow_both_pipes as true or false",
		"0",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestProcCommitFailureWithoutWaitFailsAtEnd(t *testing.T) {
	dir := t.TempDir()
	tdir := filepath.Join(dir, "targetdir")
	os.Mkdir(tdir, 0o755)
	it := NewInterp(3_000_000, 100)
	src := strings.ReplaceAll(`
w = @fs.open("TDIR", {mode: "write"})
@proc.start(["true"], {stdout: w})
@sleep(0.4)
`, "TDIR", tdir)
	_, err := runWith(t, it, procStreamCaps(t, it, dir), src)
	if err == nil || !strings.Contains(err.Error(), "committing <stream 1> failed") {
		t.Fatalf("end-of-run commit failure: %v", err)
	}
}

func TestProcWaitDeterministicAfterExit(t *testing.T) {
	it := NewInterp(3_000_000, 100)
	src := `
p = @proc.start(["sh", "-c", "printf x"], {stdout: {pipe: true}})
@proc.wait(p, {timeout: 5})
@print(message!(@proc.wait(p)))
@print(@bytes.to_text(@stream.read(@proc.stdout(p))))
@proc.wait(p, {timeout: 0})
@print(str(length(@stream.read(@proc.stdout(p)))))
r = @proc.wait(p)
@print(str(r.code))
`
	out, err := runWith(t, it, procStreamCaps(t, it, ""), src)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"proc.wait: stdout is still piped; read it to EOF first",
		"x",
		"0",
		"0",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}
