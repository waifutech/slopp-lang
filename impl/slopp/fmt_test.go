package slopp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFormat(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"spacing", "x=1+2*3\ny = f( a,b )\nz = [ 1,2 ]\n", "x = 1 + 2 * 3\ny = f(a, b)\nz = [1, 2]\n"},
		{"unary minus", "a = - 1\nb = f(-x, 3 - -y)\nc = [- 2]\n", "a = -1\nb = f(-x, 3 - -y)\nc = [-2]\n"},
		{"operators as functions", "@print(+(1, 2))\nm = mod(7, 2)\n", "@print(+(1, 2))\nm = mod(7, 2)\n"},
		{"records keep inner spacing", "a = {x: 1}\nb = { x }\n{ ... } = @import(\"std:strings\")\nc = {  }\n", "a = {x: 1}\nb = { x }\n{ ... } = @import(\"std:strings\")\nc = {}\n"},
		{"fields, indexes, spreads", "a = r . b\nb = xs[0]\nc = [ ...xs , 1]\nd = r[\"k\"].v\n", "a = r.b\nb = xs[0]\nc = [...xs, 1]\nd = r[\"k\"].v\n"},
		{"strings and numbers as written", "a = 'x{y}'\nb = \"a {x+1} b\"\nc = 1.50\n", "a = 'x{y}'\nb = \"a {x+1} b\"\nc = 1.50\n"},
		{"indentation", "f = x -> {\n        y = x\n  if(y > 1,\n      \"a\",\n   \"b\")\n}\n", "f = x -> {\n  y = x\n  if(\n    y > 1 ?> \"a\",\n    \"b\",\n  )\n}\n"},
		{"blank lines", "\n\na = 1\n\n\n\nb = {\n\n  c = 2\n\n  c\n\n}\n\n", "a = 1\n\nb = {\n  c = 2\n\n  c\n}\n"},
		{"comments", "# top\n\na = 1   # one\nb = [\n    # first\n  1,\n  2, # two\n    # last\n]\n# end\n", "# top\n\na = 1   # one\n\nb = [\n  # first\n  1,\n  2, # two\n  # last\n]\n# end\n"},
		{"comment keeps its column when it can", "abc = 1 # c\nlong_name_here = [1,2] # d\n", "abc = 1 # c\nlong_name_here = [1, 2] # d\n"},
		{"trailing commas", "a = [\n  1,\n  2\n]\nb = f(1, 2,)\nc = {x: 1,}\n", "a = [\n  1,\n  2,\n]\n\nb = f(1, 2)\nc = {x: 1}\n"},
		{"no comma for parameters or patterns", "f = (\n  a,\n  b\n) -> a\n", "f = (\n  a,\n  b\n) -> a\n"},
		{"stray comma in parameters or patterns is removed", "f = (\n  a,\n  b,\n) -> a\n{ x, } = r\n", "f = (\n  a,\n  b\n) -> a\n\n{ x } = r\n"},
		{"trailing comma iff the closer dangles", "a = f(\n  x\n)\nb = [\n  1\n]\nc = {k: 1,}\nd = f(x,)\nif(\n  cnd,\n  action,\n)\nx = if(c, 1, nil,)\n",
			"a = f(\n  x,\n)\n\nb = [\n  1,\n]\n\nc = {k: 1}\nd = f(x)\n\nif(\n  cnd ?> action,\n)\n\nx = if(c ?> 1, nil)\n"},
		{"hug outer call has no dangling comma", "d = map(xs, x -> {\n  x + 1\n})\n",
			"d = map(xs, x -> {\n  x + 1\n})\n"},
		{"hug record keeps inner comma, none outside", "d = f({\n  a: 1\n})\n",
			"d = f({\n  a: 1,\n})\n"},
		{"pipes one per line once broken", "r = xs |> map(f)\n  |> sum\n", "r = xs\n  |> map(f)\n  |> sum\n"},
		{"short pipes stay", "r = xs |> map(f) |> sum\n", "r = xs |> map(f) |> sum\n"},
		{"continuation indents once", "p = reduce(xs, 0, (a, x) ->\n        a + x)\n", "p = reduce(\n  xs,\n  0,\n  (a, x) ->\n    a + x,\n)\n"},
		{"cond values under conditions", "g = n -> if(\n  n > 1,\n  \"big\",\n  n > 0, \"small\",\n  \"none\")\n", "g = n -> if(\n  n > 1 ?> \"big\",\n  n > 0 ?> \"small\",\n  \"none\",\n)\n"},
		{"long call", "result = some_function(first_argument_value, second_argument_value, third_argument_value, fourth_value)\n",
			"result = some_function(\n  first_argument_value,\n  second_argument_value,\n  third_argument_value,\n  fourth_value,\n)\n"},
		{"long record", "user = {name: \"Ana Maria\", email: \"ana.maria@example.com\", city: \"Oslo\", country: \"Norway\", age: 30, admin: true}\n",
			"user = {\n  name: \"Ana Maria\",\n  email: \"ana.maria@example.com\",\n  city: \"Oslo\",\n  country: \"Norway\",\n  age: 30,\n  admin: true,\n}\n"},
		{"long cond in pairs", "k = if(aaaaaaaaaaaaaaaaaa > 1, \"first value\", bbbbbbbbbbbbbbbbbbbb > 2, \"second value\", \"the default value\")\n",
			"k = if(\n  aaaaaaaaaaaaaaaaaa > 1 ?> \"first value\",\n  bbbbbbbbbbbbbbbbbbbb > 2 ?> \"second value\",\n  \"the default value\",\n)\n"},
		{"long pipe", "total = orders |> filter(o -> o.status == \"paid\") |> map(o -> o.total * o.quantity) |> sum |> round(_)\n",
			"total = orders\n  |> filter(o -> o.status == \"paid\")\n  |> map(o -> o.total * o.quantity)\n  |> sum\n  |> round(_)\n"},
		{"long and unbreakable stays", "x = \"" + strings.Repeat("a", 110) + "\"\n", "x = \"" + strings.Repeat("a", 110) + "\"\n"},
		{"guard groups fenced both sides", "f = x -> {\n  if(x < 0, fail(\"neg\"), nil)\n  if(x == 0, return(0), nil)\n  y = x * 2\n  if(y > 10, return(y), nil)\n  if(y < 5, fail(\"small\"), nil)\n  y + 1\n}\n",
			"f = x -> {\n  fail(\"neg\") if x < 0\n  return(0) if x == 0\n\n  y = x * 2\n\n  return(y) if y > 10\n  fail(\"small\") if y < 5\n\n  y + 1\n}\n"},
		{"guard at block end: blank before, none after", "f = x -> {\n  y = x + 1\n  if(y < 0, return(0), nil)\n}\n",
			"f = x -> {\n  y = x + 1\n\n  if(y < 0 ?> return(0), nil)\n}\n"},
		{"top-level guard at file start: no blank before", "if(x < 0, fail(\"neg\"), nil)\n@print(x)\n",
			"fail(\"neg\") if x < 0\n\n@print(x)\n"},
		{"multi-statement block is multiline", "f = x -> { y = x; y + 1 }\n",
			"f = x -> {\n  y = x\n  y + 1\n}\n"},
		{"symmetrical brackets keep a hug for one block argument", "f = c -> if(c, { x = 1; x + 1 }, nil)\n",
			"f = c -> if(c ?> {\n  x = 1\n  x + 1\n}, nil)\n"},
		{"hug lambda block argument", "f = x -> map(xs, v -> { q = v; q + 1 })\n",
			"f = x -> map(xs, v -> {\n  q = v\n  q + 1\n})\n"},
		{"cond with a block value keeps pairs, no hug", "x = if(c, { a = 1; a + 1 }, d)\n",
			"x = if(c ?> {\n  a = 1\n  a + 1\n}, d)\n"},
		{"record with a multiline entry stays one per line", "app = f({a: 1, b: x -> {\n  x\n}, c: 3})\n",
			"app = f({\n  a: 1,\n  b: x -> {\n    x\n  },\n  c: 3,\n})\n"},
		{"multiline if breaks fully", "f = c -> if(y == 4,\n  foo(y),\n  nil)\n",
			"f = c -> if(\n  y == 4 ?> foo(y),\n  nil,\n)\n"},
		{"section comment: blank before, none after", "f = () -> 1\n# --- util ---\n\ng = () -> 2\n",
			"f = () -> 1\n\n# --- util ---\ng = () -> 2\n"},
		{"blank line around multiline top-level bindings", "a = 1\nf = x -> {\n  x + 1\n}\nb = 2\nc = 3\n",
			"a = 1\n\nf = x -> {\n  x + 1\n}\n\nb = 2\nc = 3\n"},
		{"statement if drops trailing nil", "f = x -> {\n  if(x < 0, fail(\"neg\"), nil)\n  x\n}\n",
			"f = x -> {\n  fail(\"neg\") if x < 0\n\n  x\n}\n"},
		{"value-position if keeps three parts", "x = if(c ?> 1, nil)\n",
			"x = if(c ?> 1, nil)\n"},
		{"block last if keeps three parts", "f = () -> {\n  if(c ?> 1, nil)\n}\n",
			"f = () -> {\n  if(c ?> 1, nil)\n}\n"},
		{"top-level last if keeps three parts", "if(c ?> 1, nil)\n",
			"if(c ?> 1, nil)\n"},
		{"mixed two and three part guard group fences as one", "f = x -> {\n  if(x < 0, fail(\"neg\"))\n  if(x == 0, return(0), nil)\n  x\n}\n",
			"f = x -> {\n  fail(\"neg\") if x < 0\n  return(0) if x == 0\n\n  x\n}\n"},
		{"cond is always a multiline table", "size = n -> if(n > 100, \"huge\", n > 10, \"big\", \"small\")\n",
			"size = n -> if(\n  n > 100 ?> \"huge\",\n  n > 10 ?> \"big\",\n  \"small\",\n)\n"},
		{"short cond in a lambda mapper still expands", "m = map(xs, x -> if(x > 0, 1, 0))\n",
			"m = map(xs, x -> if(x > 0 ?> 1, 0))\n"},
		{"simple one-line if default stays", "label = if(n > 10 ?> \"big\", \"small\")\nname = if(empty?(u.name) ?> \"anon\", u.name)\nsize = if(big ?> length(xs) * 2, length(xs))\n",
			"label = if(n > 10 ?> \"big\", \"small\")\nname = if(empty?(u.name) ?> \"anon\", u.name)\nsize = if(big ?> length(xs) * 2, length(xs))\n"},
		{"if default with branch comma breaks", "v = if(a > b ?> max(a, b), min(a, b))\n",
			"v = if(\n  a > b ?> max(a, b),\n  min(a, b),\n)\n"},
		{"if default with record comma breaks", "r = if(ok ?> {status: 200, body: b}, {status: 500})\n",
			"r = if(\n  ok ?> {status: 200, body: b},\n  {status: 500},\n)\n"},
		{"if default with lambda breaks", "f = if(fast ?> x -> x * 2, x -> x)\n",
			"f = if(\n  fast ?> x -> x * 2,\n  x -> x,\n)\n"},
		{"if default with nested if breaks", "s = if(c1 ?> if(c2 ?> \"a\", \"b\"), \"c\")\n",
			"s = if(\n  c1 ?> if(c2 ?> \"a\", \"b\"),\n  \"c\",\n)\n"},
		{"if line break after arrow indents value", "x = if(c ?>\n  a, b)\n",
			"x = if(\n  c ?>\n    a,\n  b,\n)\n"},
		{"if line break before arrow moves after it", "x = if(c\n  ?> a,\n  b)\n",
			"x = if(\n  c ?>\n    a,\n  b,\n)\n"},
		{"if arrow alone on a line moves to condition", "x = if(c\n  ?>\n  a,\n  b)\n",
			"x = if(\n  c ?>\n    a,\n  b,\n)\n"},
		{"semicolons", "a = 1 ;b = 2\n", "a = 1; b = 2\n"},
		{"no final newline", "a = 1", "a = 1\n"},
	}
	for _, c := range cases {
		got, err := Format(c.in)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s:\ngot:\n%s\nwant:\n%s", c.name, got, c.want)
		}
		if again, _ := Format(got); again != got {
			t.Errorf("%s: not stable:\n%s", c.name, again)
		}
	}
	if _, err := Format("x = (1 +\n"); err == nil || !strings.Contains(err.Error(), "syntax error") {
		t.Errorf("syntax error: %v", err)
	}
}

// Every .slopp file in the repository formats without changing its meaning
// (Format checks that), and formatting again changes nothing.
func TestFormatRepository(t *testing.T) {
	var files []string
	for _, g := range []string{"tests/*.slopp", "std/*.slopp"} {
		m, _ := filepath.Glob(g)
		files = append(files, m...)
	}
	n := 0
	for _, f := range files {
		b, _ := os.ReadFile(f)
		if _, err := Parse(string(b)); err != nil {
			continue // the tests of syntax errors
		}
		n++
		out, err := Format(string(b))
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		if again, err := Format(out); err != nil || again != out {
			t.Errorf("%s: formatting again changes it", f)
		}
	}
	if n < 30 {
		t.Errorf("only %d files", n)
	}
}

func TestFmtCommand(t *testing.T) {
	dir := t.TempDir()
	ugly := filepath.Join(dir, "a.slopp")
	os.WriteFile(ugly, []byte("x=1\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.slopp"), []byte("y = 2\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "bad.txt"), []byte("x=\n"), 0o644)
	if code, out, _ := cli("fmt", "--check", dir); code != 1 || strings.TrimSpace(out) != ugly {
		t.Errorf("--check: %d %q", code, out)
	}
	if code, out, _ := cli("fmt", "--diff", dir); code != 0 || !strings.Contains(out, "-x=1\n+x = 1\n") {
		t.Errorf("--diff: %d %q", code, out)
	}
	if code, out, _ := cli("fmt", dir); code != 0 || !strings.Contains(out, "formatted "+ugly) {
		t.Errorf("fmt: %d %q", code, out)
	}
	if b, _ := os.ReadFile(ugly); string(b) != "x = 1\n" {
		t.Errorf("rewritten: %q", b)
	}
	if code, out, _ := cli("fmt", "--check", dir); code != 0 || out != "" {
		t.Errorf("--check after: %d %q", code, out)
	}
	broken := filepath.Join(dir, "c.slopp")
	os.WriteFile(broken, []byte("x = (1 +\n"), 0o644)
	if code, _, errs := cli("fmt", broken); code != 1 || !strings.Contains(errs, "syntax error") {
		t.Errorf("broken: %d %q", code, errs)
	}
	if b, _ := os.ReadFile(broken); string(b) != "x = (1 +\n" {
		t.Errorf("broken file changed: %q", b)
	}
	if code, _, errs := cli("fmt", "--check", "--diff", dir); code != 2 || !strings.Contains(errs, "not both") {
		t.Errorf("both: %d %q", code, errs)
	}
}
