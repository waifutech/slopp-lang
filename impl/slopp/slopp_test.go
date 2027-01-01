package slopp

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestConformance runs the suite in tests/ (the same files `slopp --conformance`
// embeds), one subtest per test.
func TestConformance(t *testing.T) {
	results, err := ConformanceResults("tests")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) < 40 {
		t.Fatalf("only %d tests found", len(results))
	}
	for _, r := range results {
		r := r
		t.Run(r.Name, func(t *testing.T) {
			if r.Skipped {
				t.Skip(r.Why)
			}
			if !r.OK {
				t.Fatal(r.Why)
			}
		})
	}
}

// runWith runs src with the given capabilities and returns output and error.
func runWith(t *testing.T, it *Interp, caps map[string]Value, src string) (string, error) {
	t.Helper()
	var out strings.Builder
	it.Out = func(s string) { out.WriteString(s + "\n") }
	if caps == nil {
		caps = map[string]Value{}
	}
	if _, ok := caps["print"]; !ok {
		p, err := it.NewCapability("print", nil)
		if err != nil {
			t.Fatal(err)
		}
		caps["print"] = p // tests print their results
	}
	_, err := it.RunSource(slashWindowsPaths(src), caps, "")
	return out.String(), err
}

func capsOf(t *testing.T, it *Interp, names map[string][]string) map[string]Value {
	t.Helper()
	caps := map[string]Value{}
	for n, scopes := range names {
		v, err := it.NewCapability(n, scopes)
		if err != nil {
			t.Fatal(err)
		}
		caps[n] = v
	}
	return caps
}

func TestExitIsHostLevel(t *testing.T) {
	it := NewInterp(100_000, 100)
	out, err := runWith(t, it, capsOf(t, it, map[string][]string{"exit": nil}), `
@print("a")
f = n -> @exit(n)
f(2)
@print("b")
`)
	var ex *ExitError
	if !errors.As(err, &ex) || ex.Code != 2 {
		t.Fatalf("want ExitError{2}, got %v", err)
	}
	if out != "a\n" {
		t.Fatalf("output %q", out)
	}
	// The process is still here, and the CLI maps it to the exit code.
	dir := t.TempDir()
	p := filepath.Join(dir, "x.slopp")
	os.WriteFile(p, []byte("@exit(7)\n"), 0o644)
	if code := Main("none", []string{"--caps=exit", p}, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}); code != 7 {
		t.Fatalf("CLI exit code %d, want 7", code)
	}
}

func TestHTTP(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "other")
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/hello":
			w.Header().Set("X-Test", "yes")
			fmt.Fprint(w, "hi")
		case "/missing":
			w.WriteHeader(404)
			fmt.Fprint(w, "nope")
		case "/redirect-out":
			http.Redirect(w, r, other.URL+"/", http.StatusFound)
		case "/redirect-in":
			http.Redirect(w, r, "/hello", http.StatusFound)
		case "/echo":
			var b bytes.Buffer
			b.ReadFrom(r.Body)
			fmt.Fprintf(w, "%s %s %s %s", r.Method, r.Header.Get("Content-Type"), r.Header.Get("X-Token"), b.String())
		case "/json":
			var b bytes.Buffer
			b.ReadFrom(r.Body)
			if r.Method == "POST" {
				fmt.Fprintf(w, `{"got": %s, "type": %q}`, b.String(), r.Header.Get("Content-Type"))
			} else {
				fmt.Fprint(w, `{"ok": true}`)
			}
		}
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	scopes := map[string][]string{"http.request": {host}, "import": {"std:"}, "json.parse": nil, "json.encode": nil}

	// A literal private grant (host:port granted exactly, e.g. localhost:11434)
	// lets a loopback request through without lifting the block.
	it := NewInterp(100_000, 100)
	out, err := runWith(t, it, capsOf(t, it, scopes), fmt.Sprintf(`@print(@http.request("GET", "%s/hello").body)`, srv.URL))
	if err != nil || out != "hi\n" {
		t.Fatalf("literal loopback grant did not work: %q %v", out, err)
	}

	// The rest of the contract.
	out, err = runWith(t, it, capsOf(t, it, scopes), fmt.Sprintf(`
r = @http.request("GET", "%[1]s/hello")
@print([r.status, r.body, get(r.headers, "x-test")])
@print(keys(r))
m = @http.request("get", "%[1]s/missing")
@print([failed?(m), m.status, m.body])
@print(@http.request("GET", "%[1]s/redirect-in").body)
ro = @http.request("GET", "%[1]s/redirect-out")
@print(starts_with?(message!(ro), "http.request:") and contains?(message!(ro), "outside the allowed hosts"))
@print(message!(@http.request("GET", "%[2]s/")))
@print(@http.request("POST", "%[1]s/echo", {body: @json.encode({a: 1}), headers: {"content-type": "application/json", "x-token": "t1"}}).body)
@print(@http.request("PUT", "%[1]s/echo", {body: "plain"}).body)
@print(message!(@http.request("POST", "%[1]s/echo", {body: {a: 1}})))
fetch = @import("std:fetch")
@print(fetch.post_json("%[1]s/json", {n: 41}))
@print(fetch.get_json("%[1]s/json"))
@print(message!(fetch.get_json("%[1]s/missing")))
`, srv.URL, other.URL))
	if err != nil {
		t.Fatal(err)
	}
	otherHost := strings.TrimPrefix(other.URL, "http://")
	want := strings.Join([]string{
		`[200, "hi", "yes"]`,
		`["status", "body", "headers"]`,
		`[false, 404, "nope"]`,
		`hi`,
		`true`,
		fmt.Sprintf(`http.request: %s is not an allowed host`, otherHost),
		`POST application/json t1 {"a":1}`,
		`PUT text/plain; charset=utf-8  plain`,
		`@http.request needs a text, bytes or read-stream body (use @json.encode for records), got a record`,
		`{got: {n: 41}, type: "application/json"}`,
		`{ok: true}`,
		`fetch: GET ` + srv.URL + `/missing returned 404: nope`,
	}, "\n") + "\n"
	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestHostAllowed(t *testing.T) {
	u := func(s string) *url.URL { x, _ := url.Parse(s); return x }
	cases := []struct {
		url    string
		scopes []string
		ok     bool
	}{
		{"https://api.example.com/x", []string{"api.example.com"}, true},
		{"http://api.example.com/x", []string{"api.example.com"}, true},
		{"https://api.example.com:8443/x", []string{"api.example.com"}, false},
		{"https://api.example.com:8443/x", []string{"api.example.com:8443"}, true},
		{"https://evil.example.com/x", []string{"api.example.com"}, false},
	}
	for _, c := range cases {
		if got := hostAllowed(u(c.url), c.scopes); got != c.ok {
			t.Errorf("hostAllowed(%s, %v) = %v", c.url, c.scopes, got)
		}
	}
}

func TestShellTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX sleep")
	}
	old := ShellTimeout
	ShellTimeout = time.Second
	defer func() { ShellTimeout = old }()
	it := NewInterp(100_000, 100)
	caps := capsOf(t, it, map[string][]string{"shell": nil})

	start := time.Now()
	out, err := runWith(t, it, caps, `
r = @shell("sleep 4 & echo started")
@print([r.stdout, r.code])
`)
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 2500*time.Millisecond {
		t.Fatalf("background child held the call for %s", d)
	}
	if out != "[\"started\\n\", 0]\n" {
		t.Fatalf("output %q", out)
	}

	start = time.Now()
	out, err = runWith(t, it, caps, `@print(message!(@shell("sleep 5")))`)
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("timeout not enforced: %s", d)
	}
	if !strings.Contains(out, "timed out") {
		t.Fatalf("output %q", out)
	}
}

func cli(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Main("safe", args, strings.NewReader(""), &out, &errb) // a plain build's default
	return code, out.String(), errb.String()
}

func TestCLICaps(t *testing.T) {
	dir := t.TempDir()
	capsFile := filepath.Join(dir, "x.caps")
	os.WriteFile(capsFile, []byte("# test\nallow now, random\ndeny random\nallow env:HOME\n"), 0o644)

	code, out, _ := cli("--profile=sandbox", "--no-caps=input,fs.load", "--caps=input", "caps")
	if code != 0 || strings.Contains(out, "input") || strings.Contains(out, "fs.load") {
		t.Fatalf("--no-caps must win: %d %q", code, out)
	}
	if !strings.Contains(out, "json.parse") {
		t.Fatalf("sandbox lacks json: %q", out)
	}
	code, out, _ = cli("--profile=none", "caps", "--file="+capsFile)
	if code != 0 || out != "env:HOME\nnow\n" {
		t.Fatalf("caps --file: %d %q", code, out)
	}
	code, out, _ = cli("--profile=shell", "caps")
	if code != 0 || !strings.Contains(out, "import:") || strings.Contains(out, "http") {
		t.Fatalf("shell profile: %q", out)
	}
	for _, bad := range [][]string{
		{"--caps=now:/tmp", "caps"}, // scope on a no-scope capability
		{"--caps=fs.load", "caps"},  // missing scope
		{"--caps=http.get", "caps"}, // missing host
		{"--caps=nosuch", "caps"},   // unknown capability
		{"--frobnicate", "caps"},    // unknown flag
		{"--caps-file=/nonexistent", "caps"},
	} {
		if code, _, _ := cli(bad...); code == 0 {
			t.Errorf("%v: want a startup error", bad)
		}
	}
	bad := filepath.Join(dir, "bad.caps")
	os.WriteFile(bad, []byte("permit now\n"), 0o644)
	if code, _, msg := cli("--caps-file="+bad, "caps"); code == 0 || !strings.Contains(msg, "bad.caps:1") {
		t.Errorf("caps-file parse error: %d %q", code, msg)
	}
}

func TestCapsAvailable(t *testing.T) {
	code, out, _ := cli("caps", "--available")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	wantCount := 0
	for n := range KnownCapabilities {
		if capabilityProvided(n) {
			wantCount++
		}
	}
	if code != 0 || len(lines) != wantCount {
		t.Fatalf("%d, %d lines:\n%s", code, len(lines), out)
	}
	for _, want := range []string{"env:<NAME>", "fs.load:<dir>", "http.request:<host[:port]>", "shell ", "run a shell command"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	for n := range KnownCapabilities {
		if capabilityInfo[n] == "" {
			t.Errorf("%s has no description", n)
		}
	}
	if code, _, _ := cli("caps", "--available", "--file=x"); code != 2 {
		t.Errorf("want usage error, got %d", code)
	}
}

func TestTestCommand(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(src), 0o644)
	}
	write("lib/report.slopp", `total = orders -> sum(map(orders, o -> o.total))
users = () -> @http.request("GET", "https://api.example.com/users", {}).body |> @json.parse
{ total, users }
`)
	write("lib/report.test.slopp", `{ total } = @import("./report.slopp")
fake = (m, u, o) -> {status: 200, headers: {}, body: '[{"name": "Ana"}]'}
app = @import("./report.slopp", {"http.request": fake, "json.parse": @json.parse})
real = @import("./report.slopp")
{
  "totals": () -> expect(total([{total: 2}, {total: 3}]), 5),
  "wrong": () -> expect(total([{total: 1}]), 3),
  "fake http": () -> expect(app.users(), [{name: "Ana"}]),
  "real http": () -> real.users(),
  "not a test": 5,
}
`)
	write(".hidden/x.test.slopp", "{ \"hidden\": () -> fail(\"ran\") }\n")
	write("broken.test.slopp", "x = (1 +\n")
	code, out, _ := cli("test", dir)
	for _, want := range []string{
		"  ok    totals", "  FAIL  wrong\n        expected 3, got 1\n          at line 7",
		"  ok    fake http", "  FAIL  real http\n        unknown capability: http.request",
		"  FAIL  not a test", "broken.test.slopp\n  FAIL  the file didn't load\n        syntax error",
		"5 tests in 2 files: 2 passed, 3 failed, 1 file didn't load",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if code != 1 || strings.Contains(out, "hidden") || strings.Contains(out, "called at line 0") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if code, out, _ := cli("test", "--run=totals", filepath.Join(dir, "lib")); code != 0 || !strings.Contains(out, "1 test in 1 file: 1 passed") {
		t.Errorf("--run: %d\n%s", code, out)
	}
	if code, out, _ := cli("test", "--run=zzz", filepath.Join(dir, "lib")); code != 1 || !strings.Contains(out, "no tests match") {
		t.Errorf("no match: %d\n%s", code, out)
	}
	empty := filepath.Join(dir, "empty")
	os.MkdirAll(empty, 0o755)
	if code, _, errs := cli("test", empty); code != 1 || !strings.Contains(errs, "no *.test.slopp files") {
		t.Errorf("empty: %d %s", code, errs)
	}
}

func TestCheckCommand(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) string {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(src), 0o644)
		return p
	}
	good := write("good.slopp", "@print(\"ran\")\nx = @fs.load(\"a.txt\")\n@print(x)\n")
	bad := write("bad.slopp", "y = @fs.read(\"a\")\nz = nope(1)\n")
	syntax := write("syntax.slopp", "x = (1 +\n")
	code, out, errs := cli("--profile=safe", "check", good)
	if code != 0 || out != good+": ok\n" || !strings.Contains(errs, "good.slopp:2:5: warning: @fs.load isn't granted") || !strings.Contains(errs, "--caps=fs.load:<dir>") {
		t.Errorf("good: %d %q %q", code, out, errs)
	}
	code, out, errs = cli("--profile=safe", "check", bad, good)
	if code != 1 || out != good+": ok\n" || !strings.Contains(errs, "bad.slopp:1:5: there is no capability @fs.read") || !strings.Contains(errs, "unknown name nope") {
		t.Errorf("bad: %d %q %q", code, out, errs)
	}
	code, _, errs = cli("check", syntax)
	if code != 1 || strings.Contains(errs, "capability") {
		t.Errorf("syntax: %d %q", code, errs)
	}
	if code, _, _ := cli("check"); code != 2 {
		t.Errorf("check alone: %d", code)
	}
}

func TestREPLCommands(t *testing.T) {
	var out, errb bytes.Buffer
	code := Main("none", []string{"--caps=print", "repl"}, strings.NewReader(":caps\n:help\nf = a ->\n:help\n"), &out, &errb)
	_, caps, _ := cli("--profile=none", "--caps=print,exit", "caps")
	if code != 0 || !strings.HasPrefix(out.String(), caps+"Type Slopp") {
		t.Errorf("repl :caps/:help: %d %q, want :caps like %q", code, out.String(), caps)
	}
	for _, c := range []string{":help", ":caps", ":reset", ":quit"} {
		if !strings.Contains(out.String(), "  "+c) {
			t.Errorf(":help lacks %s", c)
		}
	}
	if strings.Count(out.String(), "Type Slopp") != 1 || !strings.Contains(errb.String(), "unexpected :") {
		t.Errorf("a : line inside an entry should be input: %q %q", out.String(), errb.String())
	}
}

func TestREPLGetsExit(t *testing.T) {
	run := func(args ...string) (int, string) {
		var out, errb bytes.Buffer
		code := Main("none", append(args, "--caps=print", "repl"), strings.NewReader("@print(caps())\n@exit(3)\n@print(1)\n"), &out, &errb)
		return code, out.String() + errb.String()
	}
	if code, out := run(); code != 3 || out != "[\"exit\", \"print\"]\n" {
		t.Fatalf("repl: %d %q", code, out)
	}
	if code, out := run("--no-caps=exit"); code != 0 || !strings.HasPrefix(out, "[\"print\"]\nError(unknown capability: exit)\n1\n") {
		t.Fatalf("repl --no-caps=exit: %d %q", code, out)
	}
	// Scripts don't get it.
	if code, out, _ := cli("--profile=none", "caps"); code != 0 || out != "" {
		t.Fatalf("script table: %q", out)
	}
}

func TestCtrlCReader(t *testing.T) {
	r := ctrlCReader{strings.NewReader("ab\x03c")}
	buf := make([]byte, 64)
	n, _ := r.Read(buf)
	if got := string(buf[:n]); got != "ab\x07\rc" {
		t.Fatalf("got %q", got)
	}
}

func TestShebangAndArgs(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "s.slopp")
	os.WriteFile(p, []byte("#!/usr/bin/env slopp\n@print(caps())\n@print(@args())\n"), 0o644)
	code, out, errs := cli("--profile=none", "--caps=print,args,fs.load:.", p, "one", "--two")
	if code != 0 {
		t.Fatalf("%d %s", code, errs)
	}
	want := `["args", "fs.load", "print"]` + "\n" + `["one", "--two"]` + "\n"
	if out != want {
		t.Fatalf("got %q", out)
	}
}

func TestNoneProfile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "s.slopp")
	os.WriteFile(p, []byte("@print(@fs.load(\"x\") |> message!)\n@print(caps())\n@print('hi')\n"), 0o644)
	code, out, errs := cli("--profile=none", "--caps=print", p)
	if code != 0 || out != "unknown capability: fs.load\n[\"print\"]\nhi\n" {
		t.Fatalf("%d %q %s", code, out, errs)
	}
	// fs.load scoped to a directory; outside paths fail.
	os.WriteFile(filepath.Join(dir, "data.txt"), []byte("ok"), 0o644)
	p2 := filepath.Join(dir, "r.slopp")
	os.WriteFile(p2, []byte(slashWindowsPaths("@print(@fs.load(\""+filepath.Join(dir, "data.txt")+"\"))\n@print(failed?(@fs.load(\"/etc/hosts\")))\n")), 0o644)
	code, out, errs = cli("--caps=fs.load:"+dir, p2)
	if code != 0 || out != "ok\ntrue\n" {
		t.Fatalf("%d %q %s", code, out, errs)
	}
}

func TestFsSaveAndEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SLOPP_TEST_VAR", "v1")
	it := NewInterp(100_000, 100)
	caps := capsOf(t, it, map[string][]string{"fs.save": {dir}, "env": {"SLOPP_TEST_VAR", "SLOPP_UNSET"}})
	target := filepath.Join(dir, "out.txt")
	out, err := runWith(t, it, caps, fmt.Sprintf(`
@print(@fs.save(%q, "data"))
@print(failed?(@fs.save("/tmp/slopp-outside.txt", "x")))
@print(@env("SLOPP_TEST_VAR"))
@print(@env("SLOPP_UNSET"))
@print(failed?(@env("HOME")))
`, target))
	if err != nil {
		t.Fatal(err)
	}
	if out != "nil\ntrue\nv1\nnil\ntrue\n" {
		t.Fatalf("got %q", out)
	}
	if b, _ := os.ReadFile(target); string(b) != "data" {
		t.Fatalf("file has %q", b)
	}
}

func TestEval(t *testing.T) {
	it := NewInterp(100_000, 100)
	caps := capsOf(t, it, map[string][]string{"eval": nil, "now": nil})
	out, err := runWith(t, it, caps, `
@print(@eval("1 + 2"))
@print(@eval("caps()"))
@print(@eval("caps()", {now: @now}))
@print(message!(@eval("1 +")) |> starts_with?("eval:"))
@print(message!(@eval("fail('x')")))
`)
	if err != nil {
		t.Fatal(err)
	}
	if out != "3\n[]\n[\"now\"]\ntrue\nx\n" {
		t.Fatalf("got %q", out)
	}
}

func TestBudgets(t *testing.T) {
	it := NewInterp(50_000, 100)
	_, err := runWith(t, it, nil, "x = 1\nloop(0,\n  s -> s + 1,\n  s -> false)\n")
	var se *SloppError
	if !errors.As(err, &se) || !strings.Contains(se.Error(), "step budget exceeded") || !strings.Contains(se.Error(), "most-run lines: line ") {
		t.Fatalf("got %v", err)
	}
	it = NewInterp(1_000_000, 50)
	_, err = runWith(t, it, nil, "f = n -> f(n + 1)\nf(0)\n")
	if err == nil || !strings.Contains(err.Error(), "depth budget exceeded") {
		t.Fatalf("got %v", err)
	}
}

// TestNotQuadratic checks §11: append and set in a fold stay fast.
func TestNotQuadratic(t *testing.T) {
	it := NewInterp(0, 0)
	start := time.Now()
	out, err := runWith(t, it, nil, `
xs = reduce(range(0, 100000), [], (acc, i) -> append(acc, i))
@print(length(xs))
r = reduce(range(0, 20000), {}, (acc, i) -> set(acc, str(i), i))
@print(length(keys(r)))
@print(get(r, "19999"))
`)
	if err != nil {
		t.Fatal(err)
	}
	if out != "100000\n20000\n19999\n" {
		t.Fatalf("got %q", out)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("too slow: %s", d)
	}
}

func TestRecordPersistence(t *testing.T) {
	r := &VRecord{}
	var versions []*VRecord
	for i := 0; i < 200; i++ {
		r = r.Set(fmt.Sprint(i), VNumber(i))
		versions = append(versions, r)
	}
	for i, v := range versions {
		if v.Len() != i+1 {
			t.Fatalf("version %d has %d keys", i, v.Len())
		}
		if _, ok := v.Get(fmt.Sprint(i + 1)); ok {
			t.Fatalf("version %d sees a later key", i)
		}
	}
	w := r.Without("5").Without("150")
	if w.Len() != 198 || r.Len() != 200 {
		t.Fatal("without changed the original or miscounted")
	}
	keys := w.Keys()
	if keys[0] != "0" || keys[5] != "6" || keys[len(keys)-1] != "199" {
		t.Fatalf("order lost: %v", keys[:8])
	}
	// List views: appending to an old view must not clobber a newer one.
	a := NewList(nil).Append(VNumber(1))
	b := a.Append(VNumber(2))
	c := a.Append(VNumber(3))
	if ToString(b) != "[1, 2]" || ToString(c) != "[1, 3]" {
		t.Fatalf("list sharing bug: %s %s", ToString(b), ToString(c))
	}
}

func TestFormatting(t *testing.T) {
	cases := map[float64]string{
		0.1 + 0.2: "0.3", 1e15: "1000000000000000", 1e21: "1e+21", -0.0: "0",
		123456.789: "123456.789", 1.0 / 3: "0.333333333333333", 1e-7: "1e-07",
	}
	for f, want := range cases {
		if got := formatNumber(f); got != want {
			t.Errorf("formatNumber(%v) = %q, want %q", f, got, want)
		}
	}
	fixed := []struct {
		x    float64
		d    int
		want string
	}{{2.675, 2, "2.67"}, {1.005, 2, "1.00"}, {0.125, 2, "0.13"}, {-0.4, 0, "0"}, {9.995, 2, "9.99"}, {99.5, 0, "100"}}
	for _, c := range fixed {
		if got := formatFixed(c.x, c.d); got != c.want {
			t.Errorf("formatFixed(%v, %d) = %q, want %q", c.x, c.d, got, c.want)
		}
	}
}

func TestErrorRendering(t *testing.T) {
	it := NewInterp(100_000, 100)
	_, err := runWith(t, it, nil, "f = x -> x / 0\ng = x -> f(x)\ny = g(1)\n@print(y)\n")
	var stop *StopError
	if !errors.As(err, &stop) {
		t.Fatalf("got %v", err)
	}
	msg := stop.Error()
	for _, want := range []string{"y failed: division by zero", "at line 1, col 12", "in f, called at line 2", "in g, called at line 3", "y |> otherwise!(0)"} {
		if !strings.Contains(msg, want) {
			t.Errorf("rendering lacks %q:\n%s", want, msg)
		}
	}
	// assert: failure with the caller's location; true gives nil.
	out, err := runWith(t, NewInterp(1000, 100), nil, "a = check(false, \"x\")\n@print(message!(a))\n@print(check(true, \"x\"))\n")
	if err != nil || out != "x\nnil\n" {
		t.Fatalf("%q %v", out, err)
	}
}

func TestRuntimeBindingRule(t *testing.T) {
	it := NewInterp(100_000, 100)
	_, err := runWith(t, it, nil, "pick = () -> otherwise!\nh = pick()\n@print(h)\n")
	if err == nil || !strings.Contains(err.Error(), "must end in !") {
		t.Fatalf("got %v", err)
	}
}
