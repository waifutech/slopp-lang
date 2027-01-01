package slopp

import (
	"fmt"
	"math/rand"
	"testing"
)

// TestRecordBuilderMatchesSet checks that building a record in one pass
// gives the same record as one Set per field: values, key order, size,
// and later Set/Without on the result.
func TestRecordBuilderMatchesSet(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for round := 0; round < 500; round++ {
		n := rng.Intn(40)
		keys := make([]string, n)
		vals := make([]Value, n)
		for i := range keys {
			keys[i] = fmt.Sprintf("k%d", rng.Intn(30)) // repeats on purpose
			vals[i] = VNumber(float64(i))
		}
		want := &VRecord{}
		for i, k := range keys {
			want = want.Set(k, vals[i])
		}
		got := NewRecord(keys, vals)
		same := func(what string, a, b *VRecord) {
			t.Helper()
			if a.Len() != b.Len() || fmt.Sprint(a.Keys()) != fmt.Sprint(b.Keys()) || !Equal(a, b) {
				t.Fatalf("round %d %s: %v / %v vs %v / %v", round, what, a.Keys(), ToString(a), b.Keys(), ToString(b))
			}
			for _, k := range a.Keys() {
				x, _ := a.Get(k)
				y, ok := b.Get(k)
				if !ok || !Equal(x, y) {
					t.Fatalf("round %d %s: key %s", round, what, k)
				}
			}
		}
		same("build", got, want)
		k := fmt.Sprintf("k%d", rng.Intn(35))
		same("set", got.Set(k, VString("x")), want.Set(k, VString("x")))
		same("without", got.Without(k), want.Without(k))
		same("set after without", got.Without(k).Set(k, VNil{}), want.Without(k).Set(k, VNil{}))
	}
}
