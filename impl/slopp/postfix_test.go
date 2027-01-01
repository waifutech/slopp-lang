package slopp

import (
	"strings"
	"testing"
)

func TestPostfixGuardEval(t *testing.T) {
	it := NewInterp(1_000_000, 100)
	caps := capsOf(t, it, map[string][]string{"print": nil})
	out, err := runWith(t, it, caps, `
seen = () -> {
  @print("cond")
  true
}
f = x -> {
  return("zero") if x == 0
  fail("negative") if x < 0
  @print("body")
  "pos"
}
@print(f(1))
@print(f(0))
@print(message!(f(-1)))
g = x -> {
  fail("lazy") if false and seen()
  "ok"
}
@print(g(1))
h = x -> {
  return(1) if(seen())
  2
}
@print(h(1))
`)
	if err != nil {
		t.Fatal(err)
	}
	want := "body\npos\nzero\nnegative\nok\ncond\n1\n"
	if out != want {
		t.Fatalf("out=%q want=%q", out, want)
	}
	// non-boolean condition
	out, err = runWith(t, it, caps, "f = x -> {\n  return(1) if 7\n  2\n}\n@print(message!(f(0)))\n")
	if err != nil || !strings.Contains(out, "if needs true or false as its condition, got a number") {
		t.Fatalf("nonbool: out=%q err=%v", out, err)
	}
	// failure travels
	out, err = runWith(t, it, caps, "f = x -> {\n  return(1) if fail(\"bad\")\n  2\n}\n@print(message!(f(0)))\n")
	if err != nil || out != "bad\n" {
		t.Fatalf("failure travel: out=%q err=%v", out, err)
	}
}

func TestPostfixGuardErrors(t *testing.T) {
	cases := []struct{ src, want string }{
		{"@print(1) if true\n", "postfix `if` only follows return(…) or fail(…) at the start of a statement"},
		{"x = 1 if true\n", "postfix `if` only follows return(…) or fail(…) at the start of a statement"},
		{"f = x -> {\n  (fail(\"x\")) if c\n  1\n}\n", "postfix `if` only follows return(…) or fail(…) at the start of a statement"},
		{"f = x -> {\n  return(1) if a if b\n  1\n}\n", "one postfix `if` per line; combine the conditions with `and`"},
		{"f = x -> {\n  return(1) if c\n}\n", "a guard can't be the last statement of a block; add the value after it"},
		{"f = x -> {\n  return(1) if c }\n", "a guard can't be the last statement of a block; add the value after it"},
		{"return(1) unless c\n", "Slopp has no `unless`"},
		{"unless c\n@print(1)\n", "Slopp has no `unless`"},
		{"f = x -> {\n  fail(\"m\") unless c\n  1\n}\n", "Slopp has no `unless`"},
		{"return if c\n", "return needs a value in parentheses"},
		{"f = x -> {\n  return(1) if c, x\n  1\n}\n", "unexpected ,"},
		{"f = x -> {\n  return(1) if c ?> x\n  1\n}\n", "`?>` only separates"},
	}
	for _, c := range cases {
		_, err := Parse(c.src)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: want %q, got %v", c.src, c.want, err)
		}
	}
	// unless stays a legal ordinary identifier / call
	for _, src := range []string{"unless = 1\n@print(unless)\n", "unless = x -> x\n@print(unless(1))\n"} {
		if _, err := Parse(src); err != nil {
			t.Errorf("%q: unexpected %v", src, err)
		}
	}
	// return(…)/fail(…) inside a lambda expression (not a block) can't take postfix
	if _, err := Parse("f = x -> return(1) if c\n"); err == nil {
		t.Errorf("postfix in lambda expression body should fail")
	}
}

func TestPostfixGuardFormat(t *testing.T) {
	cases := []struct{ in, want string }{
		{"f = x -> {\n  if(x < 0 ?> fail(\"neg\"))\n  x\n}\n", "f = x -> {\n  fail(\"neg\") if x < 0\n\n  x\n}\n"},
		{"f = x -> {\n  if(x < 0 ?> fail(\"neg\"), nil)\n  x\n}\n", "f = x -> {\n  fail(\"neg\") if x < 0\n\n  x\n}\n"},
		{"f = x -> {\n  return(1) if(ready)\n  x\n}\n", "f = x -> {\n  return(1) if ready\n\n  x\n}\n"},
		{"f = x -> {\n  if(x > 0 ?> fail(\"neg\")) # why\n  x\n}\n", "f = x -> {\n  fail(\"neg\") if x > 0     # why\n\n  x\n}\n"},
		{"f = x -> {\n  if(x > 0  # inside\n    ?> fail(\"neg\"))\n  x\n}\n", "f = x -> {\n  if(\n    x > 0   # inside\n      ?> fail(\"neg\"),\n  )\n\n  x\n}\n"},
		// nested arm guard stays prefix; block guard inside an arm becomes postfix
		{"f = x -> {\n  if(x ?> if(y ?> return(1))) ; 2\n}\n", "f = x -> {\n  if(x ?> if(y ?> return(1)))\n  2\n}\n"},
		{"f = x -> {\n  if(c ?> {\n    return(1) if d\n    x\n  }, 2)\n}\n", "f = x -> {\n  if(c ?> {\n    return(1) if d\n\n    x\n  }, 2)\n}\n"},
	}
	for _, c := range cases {
		got, err := Format(c.in)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("in=%q\ngot:\n%s\nwant:\n%s", c.in, got, c.want)
		}
		again, err := Format(got)
		if err != nil || again != got {
			t.Errorf("not stable %q: %v\n%s", c.in, err, again)
		}
	}
	// long fail message breaks action args before if
	in := "f = x -> {\n  fail(\"{path}: {size} bytes, over the {MAX} limit and some more words to make it long\") if size > MAX\n  x\n}\n"
	out, err := Format(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "fail(\n") || !strings.Contains(out, ") if size > MAX") {
		t.Fatalf("wrap action:\n%s", out)
	}
	// long condition wraps in parentheses
	in = "f = x -> {\n  return(nil) if nil?(cfg) and not(allow_missing) and another_long_condition_name_here_that_is_definitely_too_long_for_the_line\n  x\n}\n"
	out, err = Format(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "if (") || !strings.Contains(out, "and not(allow_missing)") {
		t.Fatalf("wrap condition:\n%s", out)
	}
}
