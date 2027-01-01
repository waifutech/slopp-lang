package slopp

import (
	"bytes"
	"embed"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// The conformance suite is embedded so `slopp --conformance` works anywhere: it is
// copied to a temporary directory and each test runs in-process through
// Main with that directory as the working directory (runner contract §1).

//go:embed all:tests
var conformanceFS embed.FS

// ConformanceResult is one test's outcome.
type ConformanceResult struct {
	Name     string
	OK       bool
	Skipped  bool // requires a family/subfeature/host tag outside the claim
	Why      string
	Requires []string // the test's conformance tier tokens (from .requires)
}

// RunConformance runs the suite in dir (or the embedded copy when dir is
// "") with the default claim: every family this build supports plus the
// standard host features. It reports whether everything run passed.
func RunConformance(dir string, out io.Writer) bool {
	return RunConformanceClaim(dir, out, DefaultClaim())
}

// RunConformanceClaim is RunConformance with an explicit claim. A nil claim
// means DefaultClaim(); an empty non-nil claim means core only.
func RunConformanceClaim(dir string, out io.Writer, claim []string) bool {
	if dir == "" {
		tmp, err := os.MkdirTemp("", "slopp-tests-")
		if err != nil {
			fmt.Fprintf(out, "FAIL cannot create a temp dir: %v\n", err)
			return false
		}
		defer os.RemoveAll(tmp)
		if err := copyEmbedded(tmp); err != nil {
			fmt.Fprintf(out, "FAIL cannot extract the tests: %v\n", err)
			return false
		}
		dir = filepath.Join(tmp, "tests")
	}
	results, err := ConformanceResultsWithClaim(dir, claim)
	if err != nil {
		fmt.Fprintf(out, "FAIL %v\n", err)
		return false
	}
	passed, skipped, failed := 0, 0, 0
	needSet := map[string]bool{}
	allowed := map[string]bool{}
	for _, tok := range claim {
		allowed[tok] = true
	}
	for _, r := range results {
		if r.Skipped {
			skipped++
			fmt.Fprintf(out, "SKIP %s (%s)\n", r.Name, r.Why)
			for _, tok := range claimMissing(r.Requires, allowed) {
				needSet[tok] = true
			}
			continue
		}
		if r.OK {
			passed++
			fmt.Fprintf(out, "PASS %s\n", r.Name)
		} else {
			failed++
			fmt.Fprintf(out, "FAIL %s\n%s", r.Name, indent(r.Why))
		}
	}
	if skipped == 0 {
		fmt.Fprintf(out, "%d/%d passed\n", passed, len(results))
	} else {
		var needs []string
		for tok := range needSet {
			needs = append(needs, tok)
		}
		sort.Strings(needs)
		fmt.Fprintf(out, "%d passed, %d skipped (needs %s)\n", passed, skipped, strings.Join(needs, ", "))
	}
	return failed == 0
}

// DefaultClaim is the families, subfeatures and host features the reference
// build supports: every capability family and subfeature this build provides
// (from KnownCapabilities and the test hook), plus the host features its CLI
// implements.
func DefaultClaim() []string {
	set := map[string]bool{
		"host:cli": true, "host:repl": true, "host:fmt": true, "host:import": true,
	}
	// Derive families and subfeatures from what this build actually provides,
	// not just from family names: a build with only http.serve must not claim
	// the http family.
	for name := range KnownCapabilities {
		if !capabilityProvided(name) {
			continue
		}
		req := capabilityRequirement(name)
		f := capabilityFamily(name)
		if req != "" && claimProvides(req) {
			set[req] = true
		}
		if f != "" && f != "stream" && claimProvides(f) {
			set[f] = true
		}
	}
	for _, sub := range knownSubfeatures {
		if claimProvides(sub) {
			set[sub] = true
		}
	}
	var out []string
	for t := range set {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

var knownSubfeatures = []string{"http.serve", "proc.sh"}

// knownClaimFamilies are the family tokens a --claim list may name.
var knownClaimFamilies = map[string]bool{
	"json": true, "bytes": true, "base64": true, "hash": true, "math": true,
	"time": true, "yaml": true, "regex": true, "random": true, "fs": true,
	"http": true, "ws": true, "net": true, "db": true, "store": true,
	"proc": true, "system": true, "tasks": true, "meta": true, "debug": true,
	"eval": true,
}

var knownClaimHostFeatures = map[string]bool{
	"host:cli": true, "host:repl": true, "host:fmt": true, "host:import": true,
}

// ValidateClaim checks a claim list's tokens. Tokens are bare family,
// subfeature or host feature names (`fs`, `http.serve`, `host:cli`); `core`
// is accepted as an implicit no-op. An unknown token is an error so a typo
// cannot silently skip tests.
func ValidateClaim(claim []string) error {
	for _, tok := range claim {
		if tok == "core" || knownClaimFamilies[tok] || knownSubfeaturesSet[tok] || knownClaimHostFeatures[tok] {
			continue
		}
		return fmt.Errorf("unknown claim token %q (valid: %s)", tok, strings.Join(validClaimTokenList(), ", "))
	}
	return nil
}

var knownSubfeaturesSet = map[string]bool{"http.serve": true, "proc.sh": true}

func validClaimTokenList() []string {
	var out []string
	for t := range knownClaimFamilies {
		out = append(out, t)
	}
	for t := range knownSubfeaturesSet {
		out = append(out, t)
	}
	for t := range knownClaimHostFeatures {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// capabilityFamily maps a capability name to its conformance family. It
// mirrors extract-tests' mapping; keep the two in step.
func capabilityFamily(name string) string {
	switch {
	case name == "print" || name == "import" || name == "exit" || name == "caps":
		return ""
	}
	prefix := name
	if i := strings.IndexByte(name, '.'); i >= 0 {
		prefix = name[:i]
	}
	switch prefix {
	case "stream":
		return ""
	case "shell", "exec", "proc":
		return "proc"
	case "args", "input", "env", "script", "now", "sleep", "uuid":
		return "system"
	case "timeout", "parallel":
		return "tasks"
	case "store", "random", "eval":
		return prefix
	case "json", "bytes", "base64", "hash", "math", "time", "yaml", "regex",
		"fs", "http", "ws", "net", "db", "meta", "debug":
		return prefix
	}
	return ""
}

func indent(s string) string {
	var b strings.Builder
	for _, l := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		b.WriteString("    " + l + "\n")
	}
	return b.String()
}

func copyEmbedded(dst string) error {
	return fs.WalkDir(conformanceFS, "tests", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(dst, filepath.FromSlash(p))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := conformanceFS.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

// ConformanceResults runs every test in dir with the default claim.
func ConformanceResults(dir string) ([]ConformanceResult, error) {
	return ConformanceResultsWithClaim(dir, nil)
}

// ConformanceResultsWithClaim runs the tests in dir whose .requires tokens
// are all covered by core plus claim. A nil claim means DefaultClaim(); an
// empty non-nil claim means core only. A test with no .requires sidecar
// falls back to `#: families` header directives.
func ConformanceResultsWithClaim(dir string, claim []string) ([]ConformanceResult, error) {
	if claim == nil {
		claim = DefaultClaim()
	}
	if err := ValidateClaim(claim); err != nil {
		return nil, err
	}
	allowed := map[string]bool{}
	for _, tok := range claim {
		allowed[tok] = true
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	names := map[string]string{} // name -> kind (slopp / input)
	for _, e := range entries {
		n := e.Name()
		switch {
		case strings.HasSuffix(n, ".slopp"):
			if ext := filepath.Ext(n); ext != "" {
				names[strings.TrimSuffix(n, ext)] = "slopp"
			}
		case strings.HasSuffix(n, ".input"):
			names[strings.TrimSuffix(n, ".input")] = "input"
		}
	}
	var sorted []string
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	old, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	if err := os.Chdir(abs); err != nil {
		return nil, err
	}
	defer os.Chdir(old)
	var results []ConformanceResult
	for _, n := range sorted {
		results = append(results, runConformanceTest(n, names[n], allowed))
	}
	return results, nil
}

// readRequirements returns a test's requirement tokens from its .requires
// sidecar, or from `#: families` header directives when there is no sidecar.
func readRequirements(name, kind string) []string {
	if b, ok := readOpt(name + ".requires"); ok {
		return splitTokens(string(b))
	}
	src, _ := readOpt(name + ".slopp")
	if kind == "input" {
		src, _ = readOpt(name + ".input")
	}
	var toks []string
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "#: families "); ok {
			toks = append(toks, splitTokens(v)...)
		}
	}
	if kind == "input" {
		toks = append(toks, "host:repl")
	}
	return toks
}

func splitTokens(s string) []string {
	s = strings.ReplaceAll(s, ",", " ")
	return strings.Fields(s)
}

// coreFamilies are always covered: the pure core families of SPEC §8.
var coreFamilies = map[string]bool{"json": true, "bytes": true, "base64": true, "hash": true}

// claimMissing returns the requirement tokens not covered by the claim. Core
// families are always allowed, and a family claim covers its subfeatures
// (`http` covers `http.serve`).
func claimMissing(reqs []string, allowed map[string]bool) []string {
	var missing []string
	for _, tok := range reqs {
		if coreFamilies[tok] || allowed[tok] {
			continue
		}
		if i := strings.IndexByte(tok, '.'); i >= 0 && (coreFamilies[tok[:i]] || allowed[tok[:i]]) {
			continue
		}
		missing = append(missing, tok)
	}
	return missing
}

func readOpt(name string) (string, bool) {
	b, err := os.ReadFile(name)
	if err != nil {
		return "", false
	}
	return string(b), true
}

func runConformanceTest(name, kind string, allowed map[string]bool) (res ConformanceResult) {
	res.Name = name
	res.Requires = readRequirements(name, kind)
	if missing := claimMissing(res.Requires, allowed); len(missing) > 0 {
		res.Skipped, res.Why = true, "needs "+strings.Join(missing, ", ")
		return res
	}
	defer func() {
		if r := recover(); r != nil {
			res.OK, res.Why = false, fmt.Sprintf("panic: %v", r)
		}
	}()
	var stdout, stderr bytes.Buffer
	var code int
	stdin, _ := readOpt(name + ".stdin")
	if kind == "input" {
		in, _ := readOpt(name + ".input")
		code = mainWith("safe", []string{"repl"}, strings.NewReader(in), &stdout, &stderr, true)
	} else {
		src, _ := readOpt(name + ".slopp")
		args := []string{}
		profile := "safe"
		for _, line := range strings.Split(src, "\n") {
			line = strings.TrimSpace(line)
			rest, isDirective := strings.CutPrefix(line, "#: ")
			if !isDirective {
				continue
			}
			name, v, _ := strings.Cut(rest, " ")
			v = strings.TrimSpace(v)
			switch name {
			case "profile":
				profile = v
			case "caps":
				args = append(args, "--caps="+strings.ReplaceAll(v, " ", ""))
			case "max-steps":
				args = append(args, "--max-steps="+v)
			case "requests":
				args = append(args, "--serve-requests="+v)
			case "no-caps":
				args = append(args, "--no-caps="+strings.ReplaceAll(v, " ", ""))
			}
		}
		args = append([]string{"--profile=" + profile}, args...)
		runFile := name + ".slopp"
		args = append(args, runFile)
		code = mainWith("safe", args, strings.NewReader(stdin), &stdout, &stderr, true)
	}
	want, hasWant := readOpt(name + ".expected")
	if stdout.String() != want {
		res.Why = "stdout differs:\n" + diffLines(want, stdout.String())
		if !hasWant {
			res.Why = "expected no stdout, got:\n" + stdout.String()
		}
		res.Why += "stderr:\n" + stderr.String()
		return res
	}
	errSpec, hasErr := readOpt(name + ".error")
	if !hasErr {
		if code != 0 {
			res.Why = fmt.Sprintf("exit code %d, want 0\nstderr:\n%s", code, stderr.String())
			return res
		}
		res.OK = true
		return res
	}
	lines := strings.Split(strings.TrimRight(errSpec, "\n"), "\n")
	exitSpec := strings.TrimSpace(strings.TrimPrefix(lines[0], "exit:"))
	if exitSpec == "nonzero" {
		if code == 0 {
			res.Why = "exit code 0, want non-zero"
			return res
		}
	} else if n, err := strconv.Atoi(exitSpec); err != nil || n != code {
		res.Why = fmt.Sprintf("exit code %d, want %s\nstderr:\n%s", code, exitSpec, stderr.String())
		return res
	}
	for _, sub := range lines[1:] {
		if sub != "" && !strings.Contains(stderr.String(), sub) {
			res.Why = fmt.Sprintf("stderr lacks %q:\n%s", sub, stderr.String())
			return res
		}
	}
	res.OK = true
	return res
}

func diffLines(want, got string) string {
	w := strings.Split(want, "\n")
	g := strings.Split(got, "\n")
	var b strings.Builder
	n := len(w)
	if len(g) > n {
		n = len(g)
	}
	for i := 0; i < n; i++ {
		var wl, gl string
		if i < len(w) {
			wl = w[i]
		}
		if i < len(g) {
			gl = g[i]
		}
		if wl != gl {
			fmt.Fprintf(&b, "  line %d:\n    want: %q\n    got:  %q\n", i+1, wl, gl)
		}
	}
	return b.String()
}
