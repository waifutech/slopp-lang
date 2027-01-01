package slopp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGetOrListAndRecord(t *testing.T) {
	it := NewInterp(1_000_000, 100)
	out, err := runWith(t, it, nil, `
@print(str(get_or([10, 20, 30], 1, 0)))
@print(str(get_or([10, 20], 5, -1)))
@print(str(get_or([], 0, nil)))
@print(str(get_or([1, 2], -1, 9)))
@print(str(get_or({a: 1, b: nil}, "a", 0)))
@print(str(get_or({a: nil}, "a", 7)))
@print(str(get_or({a: nil}, "b", 8)))
@print(message!(get_or([1, 2], "x", 0)))
@print(message!(get_or([1, 2], 1.5, 0)))
@print(message!(get_or(5, 0, 0)))
`)
	if err != nil {
		t.Fatal(err)
	}
	want := "20\n-1\nnil\n9\n1\n7\n8\nget_or needs a whole-number index for a list, got a string\nget_or needs a whole-number index for a list, got 1.5\nget_or needs a record or a list, got a number\n"
	if out != want {
		t.Fatalf("got %q\nwant %q", out, want)
	}
}

func TestEnvDefault(t *testing.T) {
	it := NewInterp(1_000_000, 100)
	t.Setenv("SLOPP_ENV_TEST_SET", "val")
	caps := buildCaps(t, it, CapTable{"env": {"SLOPP_ENV_TEST_SET", "SLOPP_ENV_TEST_UNSET"}, "print": nil})
	out, err := runWith(t, it, caps, `
@print(@env("SLOPP_ENV_TEST_SET"))
@print(@env("SLOPP_ENV_TEST_SET", {default: "d"}))
@print(str(@env("SLOPP_ENV_TEST_UNSET")))
@print(@env("SLOPP_ENV_TEST_UNSET", {default: "fallback"}))
@print(str(@env("SLOPP_ENV_TEST_UNSET", {default: nil})))
@print(message!(@env("SLOPP_ENV_TEST_UNSET", {nope: 1})))
`)
	if err != nil {
		t.Fatal(err)
	}
	want := "val\nval\nnil\nfallback\nnil\nenv: unknown option nope (use default)\n"
	if out != want {
		t.Fatalf("got %q", out)
	}
}

func TestScriptCwd(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "s.slopp")
	os.WriteFile(f, []byte("@print(@script().cwd)\n@print(@script().dir)\n"), 0o644)
	code, out, errs := cli("--caps=print,script", f)
	if code != 0 {
		t.Fatalf("code %d err %s", code, errs)
	}
	wd, _ := os.Getwd()
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 || lines[0] != wd || lines[1] != dir {
		t.Fatalf("script record: %q (want cwd %q dir %q)", out, wd, dir)
	}
}

func TestPathExpandAndNormalize(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "p.slopp")
	os.WriteFile(f, []byte(`
path = @import("std:path")
@print(path.expand("~/models"))
@print(path.expand("~"))
@print(path.expand("plain"))
@print(path.normalize("/a//b/../c/./d"))
@print(path.normalize("a/../../b"))
@print(path.normalize("/../x"))
@print(path.normalize(""))
@print(path.normalize("./a/"))
`), 0o644)
	t.Setenv("HOME", "/tmp/fakehome")
	code, out, errs := cli("--profile=safe", "--caps=env:HOME,print", f)
	if code != 0 {
		t.Fatalf("code %d err %s", code, errs)
	}
	want := "/tmp/fakehome/models\n/tmp/fakehome\nplain\n/a/c/d\n../b\n/x\n.\na\n"
	if out != want {
		t.Fatalf("got %q\nwant %q", out, want)
	}
}

func TestCLIShortFlagsAndUsage(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.slopp")
	os.WriteFile(f, []byte(`
cli = @import("std:cli")
opts = cli.parse_args(@args(), {
  dir: {short: "d", default: "x", help: "target folder"},
  out: {short: "o", help: "name"},
  num: {short: "n", type: "number", default: 1},
  verbose: {short: "v", type: "bool"},
}, "test tool")
@print(@json.encode(opts))
`), 0o644)
	code, out, errs := cli("--caps=args,print,import:std:,json.encode,json.parse", f, "-d", "/tmp/out", "--out=y", "-n", "3", "-v", "pos")
	if code != 0 {
		t.Fatalf("code %d err %s", code, errs)
	}
	if out != "{\"dir\":\"/tmp/out\",\"out\":\"y\",\"num\":3,\"verbose\":true,\"positional\":[\"pos\"]}\n" {
		t.Fatalf("out %q", out)
	}
	code, _, errs = cli("--caps=args,print,import:std:,json.encode,json.parse", f, "-d=/tmp/e")
	if code != 0 || !strings.Contains(errs, "") {
		// -d=/tmp/e is accepted: check via a fresh run below
	}
	code, out, errs = cli("--caps=args,print,import:std:,json.encode,json.parse", f, "-d=/tmp/e")
	if code != 0 || !strings.Contains(out, "\"dir\":\"/tmp/e\"") {
		t.Fatalf("-d=: code %d out %q err %q", code, out, errs)
	}
	code, _, errs = cli("--caps=args,print,import:std:,json.encode,json.parse", f, "-z")
	if code != 1 || !strings.Contains(errs, "unknown flag -z") || !strings.Contains(errs, "test tool\n\nflags:") || !strings.Contains(errs, "-d, --dir=<string>") {
		t.Fatalf("unknown short: code %d out %q err %q", code, out, errs)
	}
	code, _, errs = cli("--caps=args,print,import:std:,json.encode,json.parse", f, "-d")
	if code != 1 || !strings.Contains(errs, "-d needs a value") {
		t.Fatalf("missing short value: code %d err %q", code, errs)
	}
	code, _, errs = cli("--caps=args,print,import:std:,json.encode,json.parse", f, "--help")
	if code != 1 || !strings.Contains(errs, "test tool\n\nflags:") {
		t.Fatalf("help: code %d err %q", code, errs)
	}
}

func TestCLIRunAndCommands(t *testing.T) {
	dir := t.TempDir()
	ok := filepath.Join(dir, "ok.slopp")
	os.WriteFile(ok, []byte(`
cli = @import("std:cli")
main = () -> cli.commands(@args(), {
  ping: {run: a -> @print("pong " + join(a, " ")), help: "say pong"},
}, "test tool", {default: "ping"})
cli.run(main, {name: "tool"})
`), 0o644)
	failf := filepath.Join(dir, "fail.slopp")
	os.WriteFile(failf, []byte(`
cli = @import("std:cli")
cli.run(() -> fail("boom"), {name: "tool"})
`), 0o644)
	exitf := filepath.Join(dir, "exit.slopp")
	os.WriteFile(exitf, []byte(`
cli = @import("std:cli")
cli.run(() -> @exit(3), {name: "tool"})
`), 0o644)
	code, out, errs := cli("--profile=safe", "--caps=exit", ok)
	if code != 0 || out != "pong \n" {
		t.Fatalf("default: code %d out %q err %q", code, out, errs)
	}
	code, out, _ = cli("--profile=safe", "--caps=exit", ok, "ping", "a", "b")
	if code != 0 || out != "pong a b\n" {
		t.Fatalf("ping: code %d out %q", code, out)
	}
	code, out, errs = cli("--profile=safe", "--caps=exit", ok, "help")
	if code != 0 || !strings.Contains(out, "test tool\n\ncommands:\n  ping  say pong\n") || errs != "" {
		t.Fatalf("help: code %d out %q err %q", code, out, errs)
	}
	code, out, errs = cli("--profile=safe", "--caps=exit", ok, "zz")
	if code != 1 || out != "" || !strings.Contains(errs, "tool: unknown command: zz\n\ntest tool\n\ncommands:") {
		t.Fatalf("unknown: code %d out %q err %q", code, out, errs)
	}
	code, out, errs = cli("--profile=safe", "--caps=exit", failf)
	if code != 1 || out != "" || errs != "tool: boom\n" {
		t.Fatalf("run failure: code %d out %q err %q", code, out, errs)
	}
	code, out, errs = cli("--profile=safe", "--caps=exit", exitf)
	if code != 3 || out != "" || errs != "" {
		t.Fatalf("run exit: code %d out %q err %q", code, out, errs)
	}
}
