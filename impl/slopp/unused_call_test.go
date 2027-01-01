package slopp

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestUnusedCallBindings(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"direct.slopp":       "x = @fs.load(\"a\")\n1\n",
		"indirect.slopp":     "helper = () -> @fs.load(\"a\")\nr = helper()\n1\n",
		"pure.slopp":         "x = length([1, 2])\n1\n",
		"used.slopp":         "x = @fs.load(\"a\")\n@print(x)\n",
		"lambda.slopp":       "f = x -> x\n1\n",
		"partial.slopp":      "add = (a, b) -> a + b\nadd1 = add(1, _)\n1\n",
		"partial_call.slopp": "add = (a, b) -> a + b\nbad = add(@fs.load(\"a\"), _)\n1\n",
		"destructure.slopp":  "{a} = @fs.load(\"a\")\n1\n",
		"meta.slopp":         "x = @fs.load(\"a\")\n@meta.value(\"x\")\n1\n",
		"interp.slopp":       "x = @fs.load(\"a\")\n@print(\"{x}\")\n",
	})
	for _, name := range []string{"direct.slopp", "indirect.slopp", "pure.slopp", "partial_call.slopp"} {
		code, _, errs := cli("--profile=shell", "check", filepath.Join(dir, name))
		if code != 1 || !strings.Contains(errs, "never read") || !strings.Contains(errs, "Write the call as its own statement") {
			t.Errorf("%s: code=%d err=%q", name, code, errs)
		}
	}
	for _, name := range []string{"used.slopp", "lambda.slopp", "partial.slopp", "destructure.slopp", "meta.slopp", "interp.slopp"} {
		code, out, errs := cli("--profile=shell", "check", filepath.Join(dir, name))
		if code != 0 || out != filepath.Join(dir, name)+": ok\n" {
			t.Errorf("%s: code=%d out=%q err=%q", name, code, out, errs)
		}
	}
}

func TestUnusedCallAllowedInREPL(t *testing.T) {
	stmts, err := Parse("x = @fs.load(\"a\")\n")
	if err != nil {
		t.Fatal(err)
	}
	it := NewInterp(1000, 100)
	env := newProgramEnv(it.Globals, map[string]Value{}, "repl")
	if err := it.Check(stmts, env); err == nil || !strings.Contains(err.Error(), "never read") {
		t.Fatalf("script Check: %v", err)
	}
	if err := it.CheckREPL(stmts, env); err != nil {
		t.Fatalf("CheckREPL: %v", err)
	}
	stmts2, err := Parse("1\n2\n")
	if err != nil {
		t.Fatal(err)
	}
	if err := it.Check(stmts2, env); err == nil {
		t.Fatal("script Check accepted a discarded expression")
	}
	if err := it.CheckREPL(stmts2, env); err != nil {
		t.Fatalf("CheckREPL expression: %v", err)
	}
}

func TestNonFinalExpressionStatements(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"stray.slopp": "- 2\n@print(1)\n",
		"eq.slopp":    "x = 1\n@print(1)\nx == 5\n@print(2)\n",
		"and.slopp":   "ok = true\n@print(1)\nok and @print(2)\n@print(3)\n",
		"field.slopp": "u = {email: \"a\"}\n@print(1)\nu.email\n@print(2)\n",
		"ok.slopp":    "@print(1)\nif(true ?> @print(2))\nfail(\"never\") if false\n3\n",
	})
	for _, c := range []struct{ file, want string }{
		{"stray.slopp", "value is discarded"},
		{"eq.slopp", "comparison's value is discarded"},
		{"and.slopp", "computes a value"},
		{"field.slopp", "field access is discarded"},
	} {
		code, _, errs := cli("--profile=shell", "check", filepath.Join(dir, c.file))
		if code != 1 || !strings.Contains(errs, c.want) {
			t.Errorf("%s: code=%d err=%q (want %q)", c.file, code, errs, c.want)
		}
	}
	if code, out, errs := cli("--profile=shell", "check", filepath.Join(dir, "ok.slopp")); code != 0 || out != filepath.Join(dir, "ok.slopp")+": ok\n" {
		t.Errorf("ok: code=%d out=%q err=%q", code, out, errs)
	}
}

func TestREPLBindingFailureNotice(t *testing.T) {
	var out, errb strings.Builder
	code := Main("shell", []string{"repl"}, strings.NewReader("x = @fs.load(\"nope\")\n:quit\n"), &out, &errb)
	if code != 0 || !strings.Contains(out.String(), "x holds a failure:") {
		t.Fatalf("repl: code=%d out=%q err=%q", code, out.String(), errb.String())
	}
}

func TestLambdaBodyRecordShorthand(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"bad.slopp":       "f = x -> { x }\n1\n",
		"direct.slopp":    "f = x -> x\n1\n",
		"explicit.slopp":  "f = x -> {x: x}\n1\n",
		"shorthand.slopp": "x = 1\nr = {x}\n@print(r)\n",
	})
	if code, _, errs := cli("--profile=shell", "check", filepath.Join(dir, "bad.slopp")); code != 1 || !strings.Contains(errs, "record shorthand") {
		t.Errorf("bad: code=%d err=%q", code, errs)
	}
	for _, name := range []string{"direct.slopp", "explicit.slopp", "shorthand.slopp"} {
		if code, _, errs := cli("--profile=shell", "check", filepath.Join(dir, name)); code != 0 {
			t.Errorf("%s: code=%d err=%q", name, code, errs)
		}
	}
}
