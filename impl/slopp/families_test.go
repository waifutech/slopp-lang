package slopp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withFamilies simulates a build that claims only the given optional
// capability families (and subfeatures). No names means a core-only build.
func withFamilies(t *testing.T, families ...string) {
	t.Helper()
	prev := providedFamilies
	set := make(map[string]bool, len(families))
	for _, f := range families {
		set[f] = true
	}
	providedFamilies = set
	t.Cleanup(func() { providedFamilies = prev })
}

func hasLine(lines []string, want string) bool {
	for _, l := range lines {
		if l == want {
			return true
		}
	}
	return false
}

// hasCapLine reports whether the table names want, with or without a scope.
func hasCapLine(lines []string, want string) bool {
	for _, l := range lines {
		if l == want || strings.HasPrefix(l, want+":") {
			return true
		}
	}
	return false
}

func TestAbsentFamiliesProfilesDropQuietly(t *testing.T) {
	withFamilies(t) // core only

	safe, err := ResolveCaps("safe", CapFlags{})
	if err != nil {
		t.Fatal(err)
	}
	lines := safe.Lines()
	for _, want := range []string{"print", "json.parse", "json.encode", "base64.encode", "hash.sha256", "bytes.from_text", "import:std:"} {
		if !hasLine(lines, want) {
			t.Errorf("safe profile lost core capability %s: %v", want, lines)
		}
	}
	for _, gone := range []string{"yaml.parse", "yaml.encode", "regex.match", "math.sqrt", "time.parse",
		"args", "input", "script", "sleep", "uuid", "random.seeded", "store", "ws.room", "meta.type", "fs.load"} {
		if hasLine(lines, gone) {
			t.Errorf("safe profile kept absent capability %s: %v", gone, lines)
		}
	}

	sandbox, err := ResolveCaps("sandbox", CapFlags{})
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"fs.load", "timeout", "parallel"} {
		if hasLine(sandbox.Lines(), gone) {
			t.Errorf("sandbox profile kept absent capability %s: %v", gone, sandbox.Lines())
		}
	}

	shell, err := ResolveCaps("shell", CapFlags{})
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"shell", "proc.start", "eval", "fs.temp"} {
		if hasLine(shell.Lines(), gone) {
			t.Errorf("shell profile kept absent capability %s: %v", gone, shell.Lines())
		}
	}
	if !hasLine(shell.Lines(), "print") {
		t.Errorf("shell profile lost print: %v", shell.Lines())
	}

	// caps --available lists only what this build provides.
	code, out, errs := cli("--profile=none", "caps", "--available")
	if code != 0 || errs != "" {
		t.Fatalf("caps --available: %d %q", code, errs)
	}
	if !strings.Contains(out, "json.parse") || !strings.Contains(out, "print") {
		t.Errorf("available lacks core capabilities: %q", out)
	}
	if strings.Contains(out, "yaml.parse") || strings.Contains(out, "fs.load") {
		t.Errorf("available lists absent capabilities: %q", out)
	}
}

func TestAbsentFamiliesProfileKeepsProvided(t *testing.T) {
	withFamilies(t, "fs", "tasks", "proc", "eval")

	sandbox, err := ResolveCaps("sandbox", CapFlags{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"fs.load", "timeout", "parallel"} {
		if !hasCapLine(sandbox.Lines(), want) {
			t.Errorf("sandbox profile dropped provided capability %s: %v", want, sandbox.Lines())
		}
	}
	if hasLine(sandbox.Lines(), "yaml.parse") {
		t.Errorf("sandbox profile kept absent yaml.parse: %v", sandbox.Lines())
	}

	shell, err := ResolveCaps("shell", CapFlags{})
	if err != nil {
		t.Fatal(err)
	}
	wantShell := []string{"shell", "eval", "fs.temp", "timeout", "parallel"}
	if procSupported {
		wantShell = append(wantShell, "proc.start")
	}
	for _, want := range wantShell {
		if !hasLine(shell.Lines(), want) {
			t.Errorf("shell profile dropped provided capability %s: %v", want, shell.Lines())
		}
	}

	code, out, errs := cli("--profile=sandbox", "caps")
	if code != 0 || errs != "" {
		t.Fatalf("caps with absent families: %d %q", code, errs)
	}
	for _, want := range []string{"fs.load", "timeout", "parallel", "print", "json.parse"} {
		if !strings.Contains(out, want+"\n") && !strings.Contains(out, want+":") {
			t.Errorf("caps output lacks %s: %q", want, out)
		}
	}
	for _, gone := range []string{"yaml.parse\n", "regex.match\n", "math.sqrt\n", "ws.room\n", "meta.type\n"} {
		if strings.Contains(out, gone) {
			t.Errorf("caps output kept absent capability %s: %q", gone, out)
		}
	}
}

func TestAbsentFamilyExplicitGrantFails(t *testing.T) {
	withFamilies(t) // core only

	code, _, errs := cli("--profile=none", "--caps=yaml.parse", "caps")
	want := "slopp: --caps: yaml.parse is not available (this implementation does not provide the yaml family)\n"
	if code != 2 || errs != want {
		t.Fatalf("explicit absent grant: %d %q, want %q", code, errs, want)
	}

	code, _, errs = cli("--profile=none", "--caps=http.serve:8080", "caps")
	want = "slopp: --caps: http.serve is not available (this implementation does not provide the http.serve subfeature)\n"
	if code != 2 || errs != want {
		t.Fatalf("explicit absent subfeature grant: %d %q, want %q", code, errs, want)
	}

	// A caps-file line is refused the same way, prefixed by its source.
	dir := t.TempDir()
	capsFile := filepath.Join(dir, "x.caps")
	if err := os.WriteFile(capsFile, []byte("# test\nallow print, yaml.parse\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, errs = cli("--profile=none", "--caps-file="+capsFile, "caps")
	want = "slopp: " + capsFile + ":2: yaml.parse is not available (this implementation does not provide the yaml family)\n"
	if code != 2 || errs != want {
		t.Fatalf("caps-file absent grant: %d %q, want %q", code, errs, want)
	}

	// Core capabilities are always grantable.
	code, out, errs := cli("--profile=none", "--caps=json.parse,print", "caps")
	if code != 0 || errs != "" || out != "json.parse\nprint\n" {
		t.Fatalf("core grant: %d %q %q", code, out, errs)
	}

	// A claimed family is grantable, subfeature included.
	withFamilies(t, "http")
	code, out, errs = cli("--profile=none", "--caps=http.request:example.com,http.serve:8080", "caps")
	if code != 0 || errs != "" {
		t.Fatalf("provided http grant: %d %q", code, errs)
	}
	if !strings.Contains(out, "http.request:example.com\n") || !strings.Contains(out, "http.serve:8080\n") {
		t.Fatalf("provided http grant output: %q", out)
	}
}

func TestAbsentFamilyNoCapsIsFine(t *testing.T) {
	withFamilies(t) // core only

	code, out, errs := cli("--profile=none", "--no-caps=yaml", "--no-caps=yaml.parse", "--no-caps=random", "caps")
	if code != 0 || out != "" || errs != "" {
		t.Fatalf("--no-caps absent family: %d %q %q", code, out, errs)
	}

	dir := t.TempDir()
	capsFile := filepath.Join(dir, "deny.caps")
	if err := os.WriteFile(capsFile, []byte("deny yaml\ndeny yaml.parse\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errs = cli("--profile=safe", "--caps-file="+capsFile, "caps")
	if code != 0 || out == "" || errs != "" {
		t.Fatalf("caps-file deny absent family: %d %q %q", code, out, errs)
	}
}

func TestAbsentFamilyCallFailsUnknown(t *testing.T) {
	withFamilies(t) // core only

	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--profile=safe", "-e", `@yaml.parse("a: 1")`}, "unknown capability: yaml.parse"},
		{[]string{"--profile=safe", "-e", `@timeout(1, () -> nil)`}, "unknown capability: timeout"},
		{[]string{"--profile=safe", "-e", `@args()`}, "unknown capability: args"},
	}
	for _, c := range cases {
		code, out, errs := cli(c.args...)
		if code != 1 || out != "" || !strings.Contains(errs, c.want) {
			t.Errorf("%v: got %d %q %q, want failure containing %q", c.args, code, out, errs, c.want)
		}
	}
}

func TestAbsentFamilyStdModules(t *testing.T) {
	withFamilies(t) // core only

	const listing = "cli, collections, csv, path, query, strings, test"
	for _, mod := range []string{"fetch", "lines", "router"} {
		code, out, errs := cli("--profile=safe", "-e", `@print(@import("std:`+mod+`") |> message!)`)
		want := "import: no such std module: " + mod + " (there are " + listing + ")\n"
		if code != 0 || out != want || errs != "" {
			t.Errorf("std:%s absent: %d %q %q, want %q", mod, code, out, errs, want)
		}
	}

	// The modules come back with their families.
	for _, fam := range []struct{ family, mod string }{
		{"http", "fetch"}, {"fs", "lines"}, {"http", "router"},
	} {
		t.Run(fam.mod, func(t *testing.T) {
			withFamilies(t, fam.family)
			code, out, errs := cli("--profile=safe", "-e", `@print(record?(@import("std:`+fam.mod+`")))`)
			if code != 0 || out != "true\n" || errs != "" {
				t.Fatalf("std:%s with %s: %d %q %q", fam.mod, fam.family, code, out, errs)
			}
		})
	}
}
