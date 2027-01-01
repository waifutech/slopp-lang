package slopp

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Host-level checks from CONFORMANCE §5 for the stdlib iteration.

func TestSafeIsTheDefault(t *testing.T) {
	_, out, _ := cli("caps")
	want := append([]string{"import:std:"}, SafeCapabilities...)
	got := strings.Fields(out)
	if len(got) != len(want) {
		t.Fatalf("safe table:\n%s", out)
	}
	for _, w := range want {
		if !strings.Contains("\n"+out, "\n"+w+"\n") {
			t.Errorf("safe lacks %s", w)
		}
	}
	for _, n := range []string{"random", "now", "fs.load", "http.request", "sleep", "uuid", "env", "exit"} {
		if strings.Contains("\n"+out, "\n"+n+"\n") || strings.Contains("\n"+out, "\n"+n+":") {
			t.Errorf("safe must not grant %s", n)
		}
	}
	var o, e strings.Builder
	Main("", []string{"--version"}, strings.NewReader(""), &o, &e)
	if !strings.Contains(o.String(), "default profile safe") {
		t.Errorf("--version: %q", o.String())
	}
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, src := range files {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestImportCaps(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"lib.slopp":  "[failed?(@print(\"lib prints\")), any?(caps(), c -> c == \"fs.load\"), any?(caps(), c -> c == \"import\")]\n",
		"main.slopp": "@print(@import(\"lib.slopp\"))\n@print(@eval(\"caps()\"))\n@print(@import(\"lib.slopp\", {\"print\": @print}))\n",
	})
	main := filepath.Join(dir, "main.slopp")
	cases := []struct{ flag, want string }{
		{"--import-caps=all", "lib prints\n[false, true, true]\n[]\nlib prints\n[false, false, false]\n"},
		{"--import-caps=safe", "lib prints\n[false, false, true]\n[]\nlib prints\n[false, false, false]\n"},
		{"--import-caps=none", "[true, false, false]\n[]\nlib prints\n[false, false, false]\n"},
	}
	for _, c := range cases {
		code, out, errs := cli("--profile=shell", "--caps=fs.load:"+dir+",import:"+dir, c.flag, main)
		if code != 0 || out != c.want {
			t.Errorf("%s: %d %q %s", c.flag, code, out, errs)
		}
	}
	if code, _, errs := cli("--import-caps=some", main); code != 2 || !strings.Contains(errs, "all, safe or none") {
		t.Errorf("bad --import-caps: %d %s", code, errs)
	}
	// Under safe, an import keeps only import:std:.
	writeFiles(t, dir, map[string]string{
		"lib2.slopp":  "{ ... } = @import(\"std:collections\")\n[reverse([1, 2]), failed?(@import(\"lib.slopp\"))]\n",
		"main2.slopp": "@print(@import(\"lib2.slopp\"))\n",
	})
	code, out, errs := cli("--profile=shell", "--caps=import:"+dir, "--import-caps=safe", filepath.Join(dir, "main2.slopp"))
	if code != 0 || out != "[[2, 1], true]\n" {
		t.Errorf("safe imports: %d %q %s", code, out, errs)
	}
}

func TestImportRoot(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "lib")
	writeFiles(t, dir, map[string]string{
		"lib/textlib.slopp": "{ ... } = @import(\"helpers\")\nshout = s -> exclaim(upper(s))\n{ shout }\n",
		"lib/helpers.slopp": "exclaim = s -> s + \"!\"\n{ exclaim }\n",
		"app/main.slopp":    "{ shout } = @import(\"textlib\")\n@print(shout(\"hi\"))\n",
	})
	main := filepath.Join(dir, "app", "main.slopp")
	if code, out, errs := cli("--import-root="+root, main); code != 0 || out != "HI!\n" {
		t.Fatalf("import root: %d %q %s", code, out, errs)
	}
	if code, out, _ := cli("--import-root="+root, "caps"); code != 0 || !strings.Contains(out, "import:"+evalSymlinks(root)) {
		t.Errorf("root not granted: %q", out)
	}
	if code, _, errs := cli("--import-root="+root, "--no-caps=import", main); code == 0 || !strings.Contains(errs, "unknown capability: import") {
		t.Errorf("--no-caps=import: %d %s", code, errs)
	}
	if code, _, errs := cli(main); code == 0 || !strings.Contains(errs, "no import root") {
		t.Errorf("no root: %d %s", code, errs)
	}
	if code, _, errs := cli("--import-root="+filepath.Join(dir, "nope"), main); code != 2 || !strings.Contains(errs, "not a directory") {
		t.Errorf("bad root: %d %s", code, errs)
	}
}

func evalSymlinks(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

func TestSleepCancel(t *testing.T) {
	it := NewInterp(100_000, 100)
	done := make(chan struct{})
	it.Done = done
	caps := capsOf(t, it, map[string][]string{"sleep": nil})
	go func() { time.Sleep(50 * time.Millisecond); close(done) }()
	start := time.Now()
	_, err := runWith(t, it, caps, "@sleep(30)")
	if err == nil || !strings.Contains(err.Error(), "stopped by the host") {
		t.Fatalf("want a host stop, got %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("sleep not cancelled: %s", d)
	}
	out, err := runWith(t, it, caps, `@print(message!(@sleep(-1)))`)
	if err != nil || !strings.Contains(out, "non-negative number of seconds") {
		t.Fatalf("negative sleep: %q %v", out, err)
	}
}

// The bind-all modules export no builtin's name, and every module loads.
func TestStdModules(t *testing.T) {
	it := NewInterp(1_000_000, 1000)
	builtins := map[string]bool{}
	for _, n := range it.Globals.Names() {
		builtins[n] = true
	}
	tail := regexp.MustCompile(`(?s)\{([^{}]*)\}\s*$`)
	for _, m := range StdModules() {
		src, err := stdFS.ReadFile("std/" + m + ".slopp")
		if err != nil {
			t.Fatal(err)
		}
		caps := capsOf(t, it, map[string][]string{"import": {"std:"}})
		if _, err := runWith(t, it, caps, `x = @import("std:`+m+`")`+"\n"+`check(record?(x), "not a record")`); err != nil {
			t.Errorf("std:%s: %v", m, err)
		}
		if m != "collections" && m != "strings" {
			continue
		}
		g := tail.FindStringSubmatch(string(src))
		if g == nil {
			t.Fatalf("std:%s: no export record", m)
		}
		for _, name := range strings.Split(g[1], ",") {
			if name = strings.TrimSpace(name); builtins[name] {
				t.Errorf("std:%s exports the builtin name %s", m, name)
			}
		}
	}
}
