package slopp

import "testing"

func TestCarriageReturnEscape(t *testing.T) {
	cases := []struct {
		src  string
		want string
	}{
		{"x = \"a\\rb\"\n", "a\rb"},
		{"x = 'a\\rb'\n", "a\rb"},
		{"x = \"\"\"\na\\rb\n\"\"\"\n", "a\rb"},
		{"x = '''\na\\rb\n'''\n", "a\rb"},
	}
	for _, c := range cases {
		st, err := Parse(c.src)
		if err != nil {
			t.Fatalf("%q: %v", c.src, err)
		}
		b, ok := st[0].(*Binding)
		if !ok {
			t.Fatalf("%q: not a binding", c.src)
		}
		var got string
		switch v := b.Value.(type) {
		case *StringLit:
			got = v.Val
		case *InterpStr:
			if len(v.Parts) == 1 {
				if s, ok := v.Parts[0].(*StringLit); ok {
					got = s.Val
				}
			}
		}
		if got != c.want {
			t.Errorf("%q: got %q want %q", c.src, got, c.want)
		}
	}
}
