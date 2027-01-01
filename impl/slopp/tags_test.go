package slopp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStringTagsValues(t *testing.T) {
	it := NewInterp(1_000_000, 100)
	caps := capsOf(t, it, map[string][]string{"print": nil})
	out, err := runWith(t, it, caps, `
x = 7
a = '''sql
  SELECT {x}
  '''
b = "SELECT {x}"
c = """html
  <b>{x}</b>
  """
d = '''one line'''
@print(str(a))
@print(str(b))
@print(str(c))
@print(d)
@print(str(a == 'SELECT {x}'))
`)
	if err != nil {
		t.Fatal(err)
	}
	want := "SELECT {x}\nSELECT 7\n<b>7</b>\none line\ntrue\n"
	if out != want {
		t.Fatalf("out=%q want=%q", out, want)
	}
}

func TestStringTagErrors(t *testing.T) {
	bad := []struct{ src, want string }{
		{"x = '''SQL\n  hi\n'''\n", "must be a tag like"},
		{"x = '''sql extra\n  hi\n'''\n", "must be a tag like"},
		{"x = ''' sql\n  hi\n'''\n", "must be a tag like"},
	}
	for _, c := range bad {
		if _, err := Parse(c.src); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: want %q, got %v", c.src, c.want, err)
		}
	}
	// one-line triple strings and single-quoted strings cannot take a tag; they stay plain values
	if _, err := Parse("x = '''one line'''\ny = 'raw'\n"); err != nil {
		t.Errorf("one-line triple: %v", err)
	}
}

func TestStringTagCheckWarnings(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) (int, string, string) {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(src), 0o644)
		code, out, errs := cli("check", p)
		return code, out, errs
	}
	// unknown tag warns, not an error
	code, _, errs := write("unknown.slopp", "x = '''select\n  hi\n'''\n@print(x)\n")
	if code != 0 || !strings.Contains(errs, "unknown string tag \"select\"") {
		t.Fatalf("unknown tag: code=%d errs=%q", code, errs)
	}
	// sql interpolation warns
	code, _, errs = write("interp.slopp", "name = \"a\"\nq = \"\"\"sql\n  SELECT {name}\n  \"\"\"\n@print(q)\n")
	if code != 0 || !strings.Contains(errs, "interpolated value inside a sql tagged string") {
		t.Fatalf("sql interp: code=%d errs=%q", code, errs)
	}
	// raw sql with braces is fine, no warning
	code, _, errs = write("rawsql.slopp", "q = '''sql\n  SELECT '{a}'\n  '''\n@print(q)\n")
	if code != 0 || strings.Contains(errs, "warning") {
		t.Fatalf("raw sql: code=%d errs=%q", code, errs)
	}
	// invalid raw json fails check
	code, _, errs = write("badjson.slopp", "data = '''json\n  {nope}\n  '''\n@print(data)\n")
	if code == 0 || !strings.Contains(errs, "tagged json string is not valid JSON") {
		t.Fatalf("bad json: code=%d errs=%q", code, errs)
	}
	// valid raw json passes
	code, _, errs = write("goodjson.slopp", "data = '''json\n  {\"a\": 1}\n  '''\n@print(data)\n")
	if code != 0 || strings.Contains(errs, "error") {
		t.Fatalf("good json: code=%d errs=%q", code, errs)
	}
	// invalid raw yaml fails check
	code, _, errs = write("badyaml.slopp", "data = '''yaml\n  a: [1, 2\n  '''\n@print(data)\n")
	if code == 0 || !strings.Contains(errs, "tagged yaml string is not valid YAML") {
		t.Fatalf("bad yaml: code=%d errs=%q", code, errs)
	}
}

func TestStringTagFormatPreserved(t *testing.T) {
	in := "q = '''sql\n  SELECT 1\n  '''\n\nh = \"\"\"html\n  <h1>{name}</h1>\n  \"\"\"\n"
	out, err := Format(in)
	if err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Fatalf("fmt changed tagged strings:\n%s", out)
	}
}
