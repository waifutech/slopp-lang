package slopp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Host-level checks from CONFORMANCE §5 for tasks (async steps 1-2).

func taskInterp(t *testing.T, src string, names ...string) (*Interp, *VRecord) {
	t.Helper()
	it := NewInterp(1_000_000, 1000)
	caps := map[string]Value{}
	for _, n := range names {
		caps[n] = mustCap(t, it, n)
	}
	v, err := it.RunSource(src, caps, "")
	if err != nil {
		t.Fatal(err)
	}
	r, ok := v.(*VRecord)
	if !ok {
		t.Fatalf("want a record, got %s", ToString(v))
	}
	return it, r
}

func fnField(t *testing.T, r *VRecord, k string) *VFunc {
	t.Helper()
	v, _ := r.Get(k)
	f, ok := v.(*VFunc)
	if !ok {
		t.Fatalf("%s is not a function", k)
	}
	return f
}

func TestConcurrentCalls(t *testing.T) {
	it, r := taskInterp(t, `
fib = n -> if(n < 2, n, fib(n - 1) + fib(n - 2))
seq = @random.seeded(1)
{ fib, roll: () -> @random.next(seq) }
`, "random.seeded")
	fib, roll := fnField(t, r, "fib"), fnField(t, r, "roll")
	var wg sync.WaitGroup
	var bad atomic.Int32
	seen := sync.Map{}
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := it.CallFunction(context.Background(), fib, VNumber(15))
			if err != nil || !Equal(v, VNumber(610)) {
				bad.Add(1)
			}
			n, err := it.CallFunction(context.Background(), roll)
			if err != nil {
				bad.Add(1)
			}
			if _, dup := seen.LoadOrStore(n, true); dup {
				bad.Add(1) // each task gets a distinct number
			}
		}()
	}
	wg.Wait()
	if bad.Load() != 0 {
		t.Fatalf("%d wrong results", bad.Load())
	}
}

func TestHostCancelsTask(t *testing.T) {
	it, r := taskInterp(t, `
{ spin: () -> loop(0, n -> n + 1, n -> false), nap: () -> @sleep(30) }
`, "sleep")
	it.MaxSteps = 0
	for _, name := range []string{"spin", "nap"} {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		start := time.Now()
		_, err := it.CallFunction(ctx, fnField(t, r, name))
		cancel()
		var se *StopError
		if !errors.As(err, &se) || !strings.Contains(se.F.Msg, "stopped by the host") {
			t.Errorf("%s: got %v", name, err)
		}
		if time.Since(start) > 2*time.Second {
			t.Errorf("%s: took %s to stop", name, time.Since(start))
		}
	}
}

func TestConcurrentImportRunsOnce(t *testing.T) {
	dir := t.TempDir()
	mod := filepath.Join(dir, "slow.slopp")
	os.WriteFile(mod, []byte("@sleep(0.1)\n@print(\"ran\")\n{ x: 1 }\n"), 0o644)
	var lines atomic.Int32
	it := NewInterp(1_000_000, 1000)
	it.Out = func(s string) {
		if s == "ran" {
			lines.Add(1)
		}
	}
	imp, err := it.NewCapability("import", []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	caps := map[string]Value{"import": imp, "sleep": mustCap(t, it, "sleep"), "print": mustCap(t, it, "print")}
	v, err := it.RunSource(slashWindowsPaths(`{ load: () -> @import("`+mod+`").x }`), caps, filepath.Join(dir, "main.slopp"))
	if err != nil {
		t.Fatal(err)
	}
	load := fnField(t, v.(*VRecord), "load")
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if v, err := it.CallFunction(context.Background(), load); err != nil || !Equal(v, VNumber(1)) {
				t.Errorf("load: %v %v", v, err)
			}
		}()
	}
	wg.Wait()
	if lines.Load() != 1 {
		t.Fatalf("module ran %d times", lines.Load())
	}
}

func mustCap(t *testing.T, it *Interp, name string) Value {
	t.Helper()
	v, err := it.NewCapability(name, nil)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestStoreAcrossTasks(t *testing.T) {
	it, r := taskInterp(t, `
s = @store()
loads = @store()
bump = () -> loop(0, i -> {
  @store.update(s, "n", n -> n + 1, 0)
  i + 1
}, i -> i == 20)
slow = () -> @store.cached(s, "page", nil, () -> {
  @store.update(loads, "n", n -> n + 1, 0)
  @sleep(0.05)
  "page"
})
{ bump, slow, count: () -> @store.get(s, "n"), loads: () -> @store.get(loads, "n") }
`, "store", "sleep")
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := it.CallFunction(context.Background(), fnField(t, r, "bump")); err != nil {
				t.Error(err)
			}
		}()
	}
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if v, err := it.CallFunction(context.Background(), fnField(t, r, "slow")); err != nil || !Equal(v, VString("page")) {
				t.Errorf("slow: %v %v", v, err)
			}
		}()
	}
	wg.Wait()
	if v, _ := it.CallFunction(context.Background(), fnField(t, r, "count")); !Equal(v, VNumber(1000)) {
		t.Errorf("count: %s", ToString(v))
	}
	if v, _ := it.CallFunction(context.Background(), fnField(t, r, "loads")); !Equal(v, VNumber(1)) {
		t.Errorf("cached ran f %s times", ToString(v))
	}
}

func TestStoreCaps(t *testing.T) {
	if code, _, errs := cli("--profile=none", "--caps=store.get", "caps"); code != 2 || !strings.Contains(errs, "needs no grant") {
		t.Errorf("--caps=store.get: %d %q", code, errs)
	}
	if _, out, _ := cli("--no-caps=store", "caps"); strings.Contains(out, "store") {
		t.Errorf("--no-caps=store left: %q", out)
	}
}

func TestParallelSharesBudget(t *testing.T) {
	it, r := taskInterp(t, `
spin = () -> loop(0, i -> i + 1, i -> i == 2000)
{ one: () -> @parallel([spin]), four: () -> @parallel([spin, spin, spin, spin]) }
`, "parallel")
	it.MaxSteps = 25_000 // one spin fits, four don't
	if _, err := it.CallFunction(context.Background(), fnField(t, r, "one")); err != nil {
		t.Fatalf("one item: %v", err)
	}
	_, err := it.CallFunction(context.Background(), fnField(t, r, "four"))
	if err == nil || !strings.Contains(err.Error(), "step budget exceeded") {
		t.Fatalf("four items: %v", err)
	}
}

func TestParallelExitCancelsSiblings(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "p.slopp")
	os.WriteFile(f, []byte("@parallel([() -> @sleep(30), () -> @exit(3)])\n@print(\"not reached\")\n"), 0o644)
	start := time.Now()
	code, out, errs := cli("--caps=parallel,sleep,exit", f)
	if code != 3 || out != "" {
		t.Errorf("got %d %q %q", code, out, errs)
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("took %s", time.Since(start))
	}
}

func TestParallelProfiles(t *testing.T) {
	if _, out, _ := cli("caps"); strings.Contains(out, "parallel") {
		t.Error("safe grants parallel")
	}
	if _, out, _ := cli("--profile=sandbox", "caps"); !strings.Contains(out, "parallel") {
		t.Error("sandbox lacks parallel")
	}
}
