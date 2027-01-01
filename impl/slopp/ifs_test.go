package slopp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStatementIfTwoParts(t *testing.T) {
	it := NewInterp(1_000_000, 100)
	caps := capsOf(t, it, map[string][]string{"print": nil})
	out, err := runWith(t, it, caps, `
f = x -> {
  if(x < 0, fail("neg"))
  if(x == 0, return(0))
  x * 2
}
@print(str(f(3)))
@print(str(f(0)))
@print(message!(f(-1)))
v = true
if(v, @print("top"))
@print("done")
`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "6\n0\nneg\ntop\ndone\n") {
		t.Fatalf("out=%q", out)
	}
}

func TestIfTwoPartsOnlyWhereDiscarded(t *testing.T) {
	bad := []string{
		"x = if(true, 1)\n",
		"f = () -> {\n  if(true, 1)\n}\n",
		"if(true, 1)\n",
		"@print(str(if(true, 1)))\n",
		"f = () -> if(true, 1)\n",
		"f = x -> {\n  if(x, { if(true, 1) }) ; 2\n}\n",
		"f = x -> {\n  if(x, 1) + 1\n}\n",
	}
	for _, src := range bad {
		_, err := Parse(src)
		if err == nil || !strings.Contains(err.Error(), "an `if` whose value is used needs a default as its last part") {
			t.Errorf("%q: want value-use error, got %v", src, err)
		}
	}
	// explicit three parts is fine in value positions
	for _, src := range []string{"x = if(true, 1, nil)\n", "f = () -> {\n  if(true, 1, nil)\n}\n", "if(true, 1, nil)\n"} {
		if _, err := Parse(src); err != nil {
			t.Errorf("%q: unexpected %v", src, err)
		}
	}
}

func TestIfTwoPartsCheckCommand(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.slopp")
	os.WriteFile(bad, []byte("x = if(true, 1)\n"), 0o644)
	code, out, errs := cli("check", bad)
	if code == 0 || !strings.Contains(errs+out, "an `if` whose value is used needs a default as its last part") {
		t.Fatalf("check: code %d out %q err %q", code, out, errs)
	}
}

func TestFormatIfCommentBeforeNil(t *testing.T) {
	src := "if(c, fail(\"x\"),\n  # why nil\n  nil)\n@print(1)\n"
	out, err := Format(src)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "nil") {
		t.Fatalf("comment before nil should block the rewrite: %q", out)
	}
}

func TestFailIsReserved(t *testing.T) {
	bad := []struct{ src, want string }{
		{"fail = 1\n", "fail is a reserved word and can't be bound"},
		{"f = fail -> fail\n", "fail is a reserved word and can't be a parameter"},
		{"[fail] = xs\n", "fail is a reserved word and can't be bound"},
		{"f = x -> { [fail] = x; fail }\n", "fail is a reserved word and can't be bound"},
		{"r = {fail: 1}\n", "fail is a reserved word; quote it to use it as a key"},
	}
	for _, c := range bad {
		_, err := Parse(c.src)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: want %q, got %v", c.src, c.want, err)
		}
	}
	// It stays a callable builtin, including as a value.
	it := NewInterp(1_000_000, 100)
	caps := capsOf(t, it, map[string][]string{"print": nil})
	out, err := runWith(t, it, caps, "h = fail\n@print(message!(h(\"boom\")))\n")
	if err != nil || out != "boom\n" {
		t.Fatalf("fail as value: out=%q err=%v", out, err)
	}
}
