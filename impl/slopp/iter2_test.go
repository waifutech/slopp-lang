package slopp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Host-level checks from CONFORMANCE §5 for iteration 2.

func TestEvalFlag(t *testing.T) {
	cases := []struct {
		args       []string
		code       int
		out, inErr string
	}{
		{[]string{"-e", "1 + 2"}, 0, "3\n", ""},
		{[]string{"-e", `@print("hi")`}, 0, "hi\n", ""},
		{[]string{"-e", "x = 5; @print(x * 2)"}, 0, "10\n", ""},
		{[]string{"--eval=1 + 2"}, 0, "3\n", ""},
		{[]string{"-e", "1 / 0"}, 1, "", "division by zero"},
		{[]string{"--profile=none", "-e", `@fs.load("x")`}, 1, "", "unknown capability: fs.load"},
		{[]string{"-e", "@print(@args())", "a", "b"}, 0, `["a", "b"]` + "\n", ""},
		{[]string{"-e"}, 2, "", "needs the code"},
	}
	for _, c := range cases {
		code, out, errs := cli(c.args...)
		if code != c.code || out != c.out || !strings.Contains(errs, c.inErr) {
			t.Errorf("%v: got %d %q %q", c.args, code, out, errs)
		}
	}
}

func TestCapPrefixes(t *testing.T) {
	if code, _, errs := cli("--no-caps=bogus", "caps"); code != 2 || !strings.Contains(errs, "bogus") {
		t.Errorf("unknown prefix: %d %q", code, errs)
	}
	if code, out, _ := cli("--profile=none", "--caps=debug.pause,debug.value", "--no-caps=debug", "caps"); code != 0 || out != "" {
		t.Errorf("--no-caps=debug: %d %q", code, out)
	}
	if _, out, _ := cli("--profile=none", "--caps=random.seeded", "caps"); out != "random.seeded\n" {
		t.Errorf("no implied grants: %q", out)
	}
	for _, flag := range []string{"--caps=random.next", "--no-caps=random.next"} {
		if code, _, errs := cli("--profile=none", flag, "caps"); code != 2 || !strings.Contains(errs, "needs no grant") {
			t.Errorf("%s: %d %q", flag, code, errs)
		}
	}
	dir := t.TempDir()
	f := filepath.Join(dir, "x.caps")
	os.WriteFile(f, []byte("allow random, random.seeded\ndeny random\n"), 0o644)
	if _, out, _ := cli("--profile=none", "--caps-file="+f, "caps"); out != "" {
		t.Errorf("deny random in a caps file: %q", out)
	}
}

func TestExitCodes(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.caps")
	os.WriteFile(bad, []byte("grant everything\n"), 0o644)
	static := filepath.Join(dir, "s.slopp")
	os.WriteFile(static, []byte("@print(nope)\n"), 0o644)
	for _, c := range []struct {
		args []string
		code int
	}{
		{[]string{"--bogus", "x.slopp"}, 2},
		{[]string{"--caps-file=" + bad, "caps"}, 2},
		{[]string{"--caps=fs.load", "caps"}, 2},
		{[]string{"--profile=wide", "caps"}, 2},
		{[]string{"caps", "--available", "x"}, 2},
		{[]string{static}, 1},
	} {
		if code, _, _ := cli(c.args...); code != c.code {
			t.Errorf("%v: exit %d, want %d", c.args, code, c.code)
		}
	}
}

func TestDefaultProfileAndVersion(t *testing.T) {
	var out, errb strings.Builder
	if code := Main("shell", []string{"caps"}, strings.NewReader(""), &out, &errb); code != 0 || !strings.Contains(out.String(), "shell") {
		t.Errorf("built-in default shell: %d %q", code, out.String())
	}
	out.Reset()
	Main("shell", []string{"--version"}, strings.NewReader(""), &out, &errb)
	if !strings.Contains(out.String(), "default profile shell") {
		t.Errorf("--version: %q", out.String())
	}
}

func TestDebugPromptCommands(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "d.slopp")
	os.WriteFile(p, []byte("x = 1\nf = n -> {\n  @debug.pause()\n  n\n}\n@print(f(5))\n"), 0o644)
	in := ":help\n:frame 9\nn\n:frame 1\nx\ny = 2\n:bogus\n"
	var out, errb strings.Builder
	code := Main("none", []string{"--caps=debug.pause,print", p}, strings.NewReader(in), &out, &errb)
	want := "5\n1\nError(the debug prompt can't bind names; write an expression)\n5\n"
	if code != 0 || out.String() != want {
		t.Fatalf("got %d %q\nstderr %s", code, out.String(), errb.String())
	}
	for _, s := range []string{"[debug] pause at line 3 in f", ":continue", "frames are 0 to 1", "unknown command :bogus"} {
		if !strings.Contains(errb.String(), s) {
			t.Errorf("stderr lacks %q: %s", s, errb.String())
		}
	}
}

func TestImportReloadInREPL(t *testing.T) {
	dir := t.TempDir()
	mod := filepath.Join(dir, "m.slopp")
	os.WriteFile(mod, []byte("1\n"), 0o644)
	it := NewInterp(DefaultMaxSteps, DefaultMaxDepth)
	imp, _ := it.NewCapability("import", []string{dir})
	caps := map[string]Value{"import": imp}
	run := func() string {
		v, err := it.RunSource(slashWindowsPaths(`@import("`+mod+`")`), caps, "")
		if err != nil {
			t.Fatal(err)
		}
		return ToString(v)
	}
	if run() != "1" {
		t.Fatal("first import")
	}
	os.WriteFile(mod, []byte("22\n"), 0o644)
	if got := run(); got != "22" {
		t.Fatalf("changed module not re-run: %s", got)
	}
}
