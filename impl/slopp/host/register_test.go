package host

import (
	"errors"
	"strings"
	"testing"

	"github.com/waifutech/slopp-lang/impl/slopp"
)

func run(t *testing.T, caps map[string]slopp.Value, src string) []string {
	t.Helper()
	it := slopp.NewInterp(100_000, 100)
	var out []string
	it.Out = func(s string) { out = append(out, s) }
	p, err := it.NewCapability("print", nil)
	if err != nil {
		t.Fatal(err)
	}
	caps["print"] = p
	if _, err := it.RunSource(src, caps, ""); err != nil {
		t.Fatalf("run: %v", err)
	}
	return out
}

func check(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestRegisterGoRoundTrip(t *testing.T) {
	caps := map[string]slopp.Value{}
	RegisterGo(caps, "echo.map", func(m map[string]interface{}) map[string]interface{} { return m })
	RegisterGo(caps, "echo.list", func(l []interface{}) []interface{} { return l })
	RegisterGo(caps, "upper", strings.ToUpper)
	RegisterGo(caps, "sum", func(xs []int) int {
		n := 0
		for _, x := range xs {
			n += x
		}
		return n
	})
	got := run(t, caps, `
@print(@echo.map({ b: 1, a: ["x", { c: true }], n: nil }))
@print(@echo.list([1, "two", [3], { k: "v" }]))
@print(@upper("hi"))
@print(["s"] |> @echo.list)
@print(@sum([1, 2, 3]))
@print(message!(@sum([1.5])))
@print(message!(@upper(5)))
@print(message!(@upper("a", "b")))
`)
	check(t, got, []string{
		`{a: ["x", {c: true}], b: 1, n: nil}`, // Go maps have no order: keys sorted
		`[1, "two", [3], {k: "v"}]`,
		"HI",
		`["s"]`,
		"6",
		"sum: argument 1: item 0: expected a whole number for int, got 1.5",
		"upper: argument 1: expected string, got number",
		"upper needs 1 argument, got 2",
	})
}

func TestRegisterGoErrorsAndPanics(t *testing.T) {
	caps := map[string]slopp.Value{}
	RegisterGo(caps, "div", func(a, b float64) (float64, error) {
		if b == 0 {
			return 0, errors.New("divide by zero")
		}
		return a / b, nil
	})
	RegisterGo(caps, "check", func(ok bool) error {
		if !ok {
			return errors.New("not ok")
		}
		return nil
	})
	RegisterGo(caps, "boom", func() string { panic("kaboom") })
	RegisterGo(caps, "weird", func() chan int { return make(chan int) })
	RegisterGo(caps, "mixed", func() []interface{} { return []interface{}{1, make(chan int)} })
	RegisterGo(caps, "notfunc", 42)
	RegisterGo(caps, "takesfn", func(s string) string { return s })
	got := run(t, caps, `
@print(@div(1, 4))
@print(message!(@div(1, 0)))
@print(failed?(@div(1, 0)))
@print(@check(true))
@print(message!(@check(false)))
@print(message!(@boom()))
@print(message!(@weird()))
@print(@mixed())
@print(message!(@notfunc()))
@print(message!(@takesfn((x) -> x)))
@print(message!(@takesfn(fail("e"))))
`)
	check(t, got, []string{
		"0.25",
		"div: divide by zero",
		"true",
		"nil",
		"check: not ok",
		"boom: panic: kaboom",
		"cannot convert chan int to Slopp",
		"[1, Error(cannot convert chan int to Slopp)]",
		"notfunc: registered value is not a function (int)",
		"takesfn: argument 1: cannot pass a function to Go",
		"e", // a failed argument skips the Go function (travel rule)
	})
}

func TestGoToSloppSloppToGo(t *testing.T) {
	in := map[string]interface{}{"xs": []interface{}{1.0, "a", nil, true}, "m": map[string]interface{}{"k": 2.0}}
	v := goToSlopp(in)
	back, err := toAny(v)
	if err != nil {
		t.Fatal(err)
	}
	if !slopp.Equal(goToSlopp(back), v) {
		t.Fatalf("round trip mismatch: %s", slopp.ToString(goToSlopp(back)))
	}
	if _, ok := goToSlopp(struct{}{}).(*slopp.VFailure); !ok {
		t.Fatal("struct should convert to a failure")
	}
}
