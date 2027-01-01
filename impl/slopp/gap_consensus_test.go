package slopp

import (
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestShellAndProcEnvContract(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell idiom")
	}
	t.Setenv("SLOPP_ENV_KEEP", "kept")
	it := NewInterp(1_000_000, 100)
	caps := capsOf(t, it, map[string][]string{"shell": nil})
	out, err := runWith(t, it, caps, `
r = @shell(["sh", "-c", 'printf "%s|%s|%s" "$FOO" "${BAR-unset}" "$BAZ"'], {env: {FOO: "bar", BAR: nil, BAZ: "z"}})
@print(r.stdout)
s = @shell("printf '%s' \"$FOO\"", {env: {FOO: "cmd"}})
@print(s.stdout)
@print(message!(@shell(["true"], {env: {"1BAD": "x"}})))
@print(message!(@shell(["true"], {env: {PORT: 80}})))
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"bar|unset|z\ncmd\n", "env key 1BAD must match", "env PORT must be text"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
	rec := NewRecord([]string{"NUL"}, []Value{VString("a\x00b")})
	if _, fl := mergeChildEnv("@shell", os.Environ(), rec); fl == nil || !strings.Contains(fl.Msg, "must not contain a NUL") {
		t.Fatalf("NUL env: %v", fl)
	}
	// @proc.start shares the same contract (nil unsets, bad keys fail).
	it2 := NewInterp(1_000_000, 100)
	caps2, cerr2 := CapTable{"shell": nil}.Build(it2)
	if cerr2 != nil {
		t.Fatal(cerr2)
	}
	out2, err2 := runWith(t, it2, caps2, `
r = @proc.start(["sh", "-c", 'printf "%s|%s" "$FOO" "${BAR-unset}"'], {env: {FOO: "x", BAR: nil}})
@print(str(@proc.wait(r).stdout))
@print(message!(@proc.start(["true"], {env: {"bad-key": "x"}})))
`)
	if err2 != nil {
		t.Fatal(err2)
	}
	if !strings.Contains(out2, "x|unset\n") || !strings.Contains(out2, "env key bad-key must match") {
		t.Fatalf("proc env: %q", out2)
	}
}

func TestDetachedAppendStreamAndSharedStdoutStderr(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses proc.start and /bin/sh")
	}
	dir := t.TempDir()
	path := dir + "/svc.log"
	os.WriteFile(path, []byte("old\n"), 0o644)
	it := NewInterp(1_000_000, 100)
	caps, cerr := CapTable{"shell": nil, "fs.save": {dir}}.Build(it)
	if cerr != nil {
		t.Fatal(cerr)
	}
	_, err := runWith(t, it, caps, `
s = @fs.open("`+path+`", {mode: "append"})
@proc.start(["/bin/sh", "-c", "echo out; echo err >&2"], {detached: true, stdout: s, stderr: s})
nil
`)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	var data string
	for time.Now().Before(deadline) {
		b, _ := os.ReadFile(path)
		data = string(b)
		if strings.Contains(data, "out") && strings.Contains(data, "err") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !strings.HasPrefix(data, "old\n") || !strings.Contains(data, "out\n") || !strings.Contains(data, "err\n") {
		t.Fatalf("log = %q", data)
	}
	// A write-mode stream still needs the host commit, so detached rejects it.
	it2 := NewInterp(1_000_000, 100)
	caps2, cerr2 := CapTable{"shell": nil, "fs.save": {dir}}.Build(it2)
	if cerr2 != nil {
		t.Fatal(cerr2)
	}
	_, err2 := runWith(t, it2, caps2, `
s = @fs.open("`+dir+`/w.log", {mode: "write"})
@proc.start(["true"], {detached: true, stdout: s})
`)
	if err2 == nil || !strings.Contains(err2.Error(), "write-mode streams") {
		t.Fatalf("want write-mode rejection, got %v", err2)
	}
}

func TestFsTempdirAutoScopedAndCleaned(t *testing.T) {
	it := NewInterp(1_000_000, 100)
	caps, err := CapTable{"fs.temp": nil, "print": nil}.Build(it)
	if err != nil {
		t.Fatal(err)
	}
	out, err := runWith(t, it, caps, `
d = @fs.tempdir({prefix: "slopp-t-"})
@print(d)
@fs.save(d + "/a.txt", "hi")
@print(@fs.load(d + "/a.txt"))
@fs.delete(d + "/a.txt")
@print(message!(@fs.load(d + "/a.txt")))
@print(message!(@fs.load("/etc/hosts")))
`)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	dir := lines[0]
	if !strings.HasPrefix(dir, os.TempDir()) || !strings.Contains(lines[1], "hi") {
		t.Fatalf("out=%q dir=%q", out, dir)
	}
	if !strings.Contains(lines[2], "fs.load: cannot read") || !strings.Contains(lines[3], "outside the allowed directories") {
		t.Fatalf("out=%q", out)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("temp dir not removed at end: %v", err)
	}
	// keep: true survives; cleanup removes it manually in the test.
	it2 := NewInterp(1_000_000, 100)
	caps2, _ := CapTable{"fs.temp": nil, "print": nil}.Build(it2)
	out2, err := runWith(t, it2, caps2, "d = @fs.tempdir({prefix: \"slopp-k-\", keep: true})\n@print(d)\n")
	if err != nil {
		t.Fatal(err)
	}
	kept := strings.TrimSpace(out2)
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("kept dir missing: %v", err)
	}
	os.RemoveAll(kept)
	// Cleanup happens on failure too.
	it3 := NewInterp(1_000_000, 100)
	caps3, _ := CapTable{"fs.temp": nil, "print": nil}.Build(it3)
	out3, err3 := runWith(t, it3, caps3, "d = @fs.tempdir({prefix: \"slopp-f-\"})\n@print(d)\nfail(\"boom\")\n")
	if err3 == nil {
		t.Fatal("expected failure")
	}
	fdir := strings.TrimSpace(out3)
	if _, err := os.Stat(fdir); !os.IsNotExist(err) {
		t.Fatalf("temp dir not removed after failure: %v", err)
	}
	// Prefix path rejected.
	it4 := NewInterp(1_000_000, 100)
	caps4, _ := CapTable{"fs.temp": nil}.Build(it4)
	_, err4 := runWith(t, it4, caps4, `@fs.tempdir({prefix: "../x"})`)
	if err4 == nil || !strings.Contains(err4.Error(), "plain file name prefix") {
		t.Fatalf("prefix rejection: %v", err4)
	}
}

func TestCheckImportEffectsWarning(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(dir+"/clean.slopp", []byte("greet = n -> \"hi \" + n\n{greet: greet}\n"), 0o644)
	os.WriteFile(dir+"/noisy.slopp", []byte("@print(\"side effect\")\n{ok: true}\n"), 0o644)
	os.WriteFile(dir+"/okmain.slopp", []byte("c = @import(\"./clean.slopp\")\n@print(c.greet(\"x\"))\n"), 0o644)
	os.WriteFile(dir+"/badmain.slopp", []byte("n = @import(\"./noisy.slopp\")\n@print(str(n))\n"), 0o644)
	code, out, errs := cli("check", dir+"/okmain.slopp")
	if code != 0 || strings.Contains(errs, "imported module does effects") || !strings.Contains(out, "okmain.slopp: ok") {
		t.Fatalf("clean: code %d out %q err %q", code, out, errs)
	}
	code, out, errs = cli("check", dir+"/badmain.slopp")
	if code != 0 || !strings.Contains(errs, "imported module does effects at import time (e.g. @print)") || !strings.Contains(errs, "noisy.slopp") {
		t.Fatalf("noisy: code %d out %q err %q", code, out, errs)
	}
}
