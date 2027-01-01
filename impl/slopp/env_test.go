package slopp

import (
	"fmt"
	"testing"
)

// TestEnvAcrossIndexThreshold checks lookups, order, declare-then-set,
// rebinding and sources in scopes below and above envScanMax names.
func TestEnvAcrossIndexThreshold(t *testing.T) {
	for _, n := range []int{0, 1, envScanMax, envScanMax + 1, 50} {
		parent := NewEnv(nil)
		parent.Set("outer", VNumber(-1))
		e := NewEnv(parent)
		for i := 0; i < n; i++ {
			name := fmt.Sprintf("v%d", i)
			if i%2 == 0 {
				e.declare(name)
				if _, ok := e.Lookup(name); ok {
					t.Fatalf("n=%d: %s found before it was bound", n, name)
				}
			}
			e.Set(name, VNumber(float64(i)))
			e.setSource(name, "src "+name)
		}
		if n > 0 {
			e.Set("v0", VString("again")) // rebinding keeps the place
		}
		names := e.Names()
		if len(names) != n {
			t.Fatalf("n=%d: %d names", n, len(names))
		}
		for i := 0; i < n; i++ {
			name := fmt.Sprintf("v%d", i)
			if names[i] != name {
				t.Fatalf("n=%d: names[%d] = %s", n, i, names[i])
			}
			v, ok := e.Lookup(name)
			want := Value(VNumber(float64(i)))
			if i == 0 {
				want = VString("again")
			}
			if !ok || !Equal(v, want) {
				t.Fatalf("n=%d: %s = %v", n, name, v)
			}
			if _, src, _ := e.local(name); src != "src "+name {
				t.Fatalf("n=%d: source of %s = %q", n, name, src)
			}
		}
		if v, ok := e.Lookup("outer"); !ok || !Equal(v, VNumber(-1)) {
			t.Fatalf("n=%d: parent lookup", n)
		}
		if _, ok := e.Lookup("missing"); ok {
			t.Fatalf("n=%d: found a missing name", n)
		}
		if _, _, ok := e.local("outer"); ok {
			t.Fatalf("n=%d: local found a parent's name", n)
		}
	}
}
