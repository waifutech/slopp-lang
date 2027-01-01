package slopp

import (
	"strings"
	"testing"
)

func TestArmSyntaxParseAndEval(t *testing.T) {
	it := NewInterp(1_000_000, 100)
	caps := capsOf(t, it, map[string][]string{"print": nil})
	out, err := runWith(t, it, caps, `
size = n -> if(
  n > 100 ?> "huge",
  n > 10 ?> "big",
  "small",
)
@print(size(200))
@print(size(50))
@print(size(1))

size2 = n -> if(n > 100, "huge", n > 10, "big", "small")
@print(size2(50))

label = if(1 > 2 ?> "yes", "no")
@print(label)

f = x -> {
  if(x < 0 ?> fail("neg"))
  if(x == 0 ?> return(0))
  if(x == 42 ?> fail("answer"), x == 7 ?> return(7))
  x + 1
}
@print(str(f(3)))
@print(str(f(0)))
@print(str(f(7)))
@print(message!(f(-1)))
@print(message!(f(42)))
`)
	if err != nil {
		t.Fatal(err)
	}
	if out != "huge\nbig\nsmall\nbig\nno\n4\n0\n7\nneg\nanswer\n" {
		t.Fatalf("out=%q", out)
	}
}

func TestArmSyntaxErrors(t *testing.T) {
	cases := []struct{ src, want string }{
		{"if(c, a, b, c, d, e)\n", "an `if` whose value is used needs a default"},
		{"if(c ?> a, d, e)\n", "this `if` uses `?>` arms"},
		{"if()\n", "if needs a condition and a value"},
		{"if(x)\n", "if needs a condition and a value"},
		{"if(c ?> a ?> b)\n", "one `?>` per arm"},
		{"xs |> if(c ?> a, b)\n", "if/and/or can't be a pipe stage"},
		{"match = 1\n", "reserved for future pattern matching"},
		{"x = [1 ?> 2]\n", "`?>` only separates"},
		{"ready?>go\n", "`?>` needs spaces around it"},
		{"c ?>a\n", "`?>` needs a space after it"},
		{"c?> a\n", "`?>` needs spaces around it"},
		{"x = if(c ?> 1)\n", "an `if` whose value is used needs a default"},
		{"f = x -> { if(x) }\n", "if needs a condition and a value"},
	}
	for _, c := range cases {
		_, err := Parse(c.src)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: want %q, got %v", c.src, c.want, err)
		}
	}
	if _, err := Parse("f = x -> { if(c ?> if(d ?> return(1))) ; 2 }\n"); err != nil {
		t.Errorf("nested discarded statement if: %v", err)
	}
	if _, err := Parse("f = r -> if(r > 0, 1, 0)\n"); err != nil {
		t.Errorf("comparison parse: %v", err)
	}
}

func TestArmCanonicalFormatting(t *testing.T) {
	cases := []struct{ in, want string }{
		{"if(c, a, b)\n", "if(c ?> a, b)\n"},
		{"if(c, a)\n@print(1)\n", "if(c ?> a)\n@print(1)\n"},
		{"if(c, a, nil)\n@print(1)\n", "if(c ?> a)\n@print(1)\n"},
		{"x = if(c, a, nil)\n", "x = if(c ?> a, nil)\n"},
		{"if(c1, v1, c2, v2)\n@print(1)\n", "if(\n  c1 ?> v1,\n  c2 ?> v2,\n)\n\n@print(1)\n"},
		{"if(c1, v1, c2, v2, d)\n", "if(\n  c1 ?> v1,\n  c2 ?> v2,\n  d,\n)\n"},
		{"size = n -> if(n > 100, \"huge\", n > 10, \"big\", \"small\")\n", "size = n -> if(\n  n > 100 ?> \"huge\",\n  n > 10 ?> \"big\",\n  \"small\",\n)\n"},
		{"f = c -> if(c ?> { x = 1; x + 1 }, d)\n", "f = c -> if(c ?> {\n  x = 1\n  x + 1\n}, d)\n"},
		{"f = x -> {\n  if(x < 0, fail(\"neg\"), nil)\n  x\n}\n", "f = x -> {\n  fail(\"neg\") if x < 0\n\n  x\n}\n"},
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
			t.Errorf("not stable for %q: %v\n%s", c.in, err, again)
		}
	}
}

func TestCondIsAnOrdinaryName(t *testing.T) {
	if _, err := Parse("cond = 1\n@print(cond)\n"); err != nil {
		t.Fatalf("cond can still be used as a name: %v", err)
	}
	it := NewInterp(1_000_000, 100)
	caps := capsOf(t, it, map[string][]string{"print": nil})
	out, err := runWith(t, it, caps, "cond = 1\n@print(cond)\n")
	if err != nil || out != "1\n" {
		t.Fatalf("out=%q err=%v", out, err)
	}
}
