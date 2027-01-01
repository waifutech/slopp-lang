package slopp

import (
	"os"
	"strings"
	"testing"
)

func TestReturnEarlyGuards(t *testing.T) {
	it := NewInterp(1_000_000, 100)
	out, err := runWith(t, it, nil, `
f = x -> {
  if(x < 0, return("neg"), nil)
  if(x == 0, return("zero"), nil)
  "pos"
}
@print(f(-1) + " " + f(0) + " " + f(2))
g = x -> {
  if(x < 10, return("small"), nil)
  return("big")
}
@print(g(3) + " " + g(10))
h = x -> if(x == 1, return("one"), x == 2, return("two"), "other")
@print(h(1) + " " + h(2) + " " + h(3))
`)
	if err != nil {
		t.Fatal(err)
	}
	want := "neg zero pos\nsmall big\none two other\n"
	if out != want {
		t.Fatalf("got %q want %q", out, want)
	}
}

func TestReturnNearestLambdaAndFailures(t *testing.T) {
	it := NewInterp(1_000_000, 100)
	out, err := runWith(t, it, nil, `
helper = v -> return(v)
g = () -> {
  helper(1)
  2
}
@print(str(g()))
xs = [1, -2, 3, -4]
ys = map(xs, x -> {
  if(x < 0, return(0), nil)
  x * 2
})
@print(join(map(ys, x -> str(x)), ","))
short = x -> if(x < 0, return(0), x * 2)
@print(join(map(xs, short), ","))
h = x -> {
  if(x, return(fail("boom")), nil)
  1
}
r = h(true)
@print(str(failed?(r)) + " " + message!(r))
@print(str(h(false)))
`)
	if err != nil {
		t.Fatal(err)
	}
	want := "2\n2,0,6,0\n2,0,6,0\ntrue boom\n1\n"
	if out != want {
		t.Fatalf("got %q want %q", out, want)
	}
}

func TestReturnStaticErrors(t *testing.T) {
	cases := []struct{ src, want string }{
		{"return(1)\n", "return: not inside a function"},
		{"if(true, return(1), nil)\n", "return: not inside a function"},
		{"f = x -> { y = return(1); y }\n", "return(v) can only be a statement"},
		{"f = x -> { y = [return(1)]; y }\n", "return(v) can only be a statement"},
		{"f = x -> { r = {a: return(1)}; r }\n", "return(v) can only be a statement"},
		{"f = x -> { @print(str(if(true, return(1), 2))) }\n", "return(v) can only be a statement"},
		{"f = x -> { g(return(1)) }\n", "return(v) can only be a statement"},
		{"f = (a = return(1)) -> a\n", "return(v) can only be a statement"},
		{"f = x -> { if(x and return(true), 1, 2) }\n", "return(v) can only be a statement"},
		{"f = x -> return(1, 2)\n", "return needs exactly one value"},
		{"f = x -> return()\n", "return needs exactly one value"},
		{"f = x -> return x\n", "return needs a value in parentheses"},
		{"f = x -> return(_)\n", "return needs a value, not a hole"},
		{"return = 1\n", "return is a reserved word and can't be bound"},
		{"f = return -> return\n", "return is a reserved word and can't be a parameter"},
	}
	for _, c := range cases {
		_, err := Parse(c.src)
		if err == nil {
			t.Errorf("%q: parsed, want %q", c.src, c.want)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: got %q, want %q", c.src, err.Error(), c.want)
		}
	}
}

func TestReturnValidPositionsAndFormat(t *testing.T) {
	valid := []string{
		"f = x -> return(x)\n",
		"f = x -> {\n  if(x < 0, return(0), nil)\n  return(x)\n}\n",
		"f = x -> if(x < 0, return(0), x)\n",
		"f = x -> {\n  g = y -> return(y)\n  g(x)\n}\n",
		"f = (a = () -> return(1)) -> a()\n",
		"f = x -> {\n  if(true, {\n    return(1)\n  }, nil)\n  2\n}\n",
	}
	for _, src := range valid {
		if _, err := Parse(src); err != nil {
			t.Errorf("valid %q: %v", src, err)
		}
	}
	src := "f = x -> {\n  if(x < 0, return(0), nil)\n  return(x)\n}\n"
	out, err := Format(src)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "return(0)") || !strings.Contains(out, "return(x)") {
		t.Fatalf("fmt dropped or rewrote return: %q", out)
	}
	if _, err := Format("f = x -> { y = return(1); y }\n"); err == nil {
		t.Fatal("fmt accepted return in a binding RHS")
	}
}

func TestReturnInHostThunks(t *testing.T) {
	it := NewInterp(1_000_000, 100)
	caps := capsOf(t, it, map[string][]string{"parallel": nil, "timeout": nil})
	out, err := runWith(t, it, caps, `
@print(str(@parallel([() -> { if(true, return(7), nil); 0 }, () -> 2])))
@print(str(@timeout(1, () -> { if(true, return(5), nil); 0 })))
`)
	if err != nil {
		t.Fatal(err)
	}
	if out != "[7, 2]\n5\n" {
		t.Fatalf("got %q", out)
	}
}

func TestPrintNewlineFalse(t *testing.T) {
	dir := t.TempDir()
	f := dir + "/p.slopp"
	os.WriteFile(f, []byte(`
@print("a", {newline: false})
@print("b", {newline: false})
@print("c")
@print("err", {stderr: true, newline: false})
`), 0o644)
	code, out, errs := cli("--profile=safe", f)
	if code != 0 || out != "abc\n" || errs != "err" {
		t.Fatalf("code %d out %q err %q", code, out, errs)
	}
	bad := dir + "/bad.slopp"
	os.WriteFile(bad, []byte(`@print("x", {newline: 1})
`), 0o644)
	code, _, errs = cli("--profile=safe", bad)
	if code != 1 || !strings.Contains(errs, "newline as true or false") {
		t.Fatalf("bad newline: code %d err %q", code, errs)
	}
}
