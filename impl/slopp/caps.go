package slopp

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// CapTable is a resolved capability grant: name -> directory scopes (empty
// for capabilities that take no scope).
type CapTable map[string][]string

// capOp is one allow or deny of a capability, optionally with a scope.
type capOp struct {
	allow    bool
	name     string
	scope    string
	hasScope bool
	source   string // for error messages
}

// VExecGrant carries the program scopes of --caps=exec:<program> grants.
// It is a capability-table marker, not a callable function.
type VExecGrant struct {
	scopes    []string
	shellFull bool
}

func (v *VExecGrant) valueNode() {}

func fullShellAllowed(env *Env) bool {
	caps := env.rootInfo().caps
	if caps["shell"] == nil {
		return false
	}
	if eg, ok := caps["exec"].(*VExecGrant); ok {
		return eg.shellFull
	}
	return true
}

func execProgramAllowed(env *Env, program, cwd string) bool {
	if fullShellAllowed(env) {
		return true
	}
	eg, ok := env.rootInfo().caps["exec"].(*VExecGrant)
	if !ok {
		return false
	}
	abs := filepath.IsAbs(program)
	clean := filepath.Clean(program)
	if !abs && (strings.Contains(program, "/") || strings.Contains(program, "\\")) {
		base := cwd
		if base == "" {
			base, _ = os.Getwd()
		}
		clean = filepath.Clean(filepath.Join(base, program))
		abs = true
	}
	for _, sc := range eg.scopes {
		if filepath.IsAbs(sc) {
			if abs && filepath.Clean(sc) == clean {
				return true
			}
		} else if !abs && !strings.ContainsAny(sc, "/\\") && sc == program {
			return true
		}
	}
	return false
}

func execProgramName(program string) string {
	return program
}

// Profiles name the built-in starting tables (--profile=<name>; the
// default is compiled in with -ldflags "-X main.profile=<name>").
var Profiles = []string{"none", "safe", "sandbox", "shell"}

// ProfileOps returns the grants of a profile (scopes relative to cwd).
func ProfileOps(profile string) ([]capOp, error) {
	src := "profile " + profile
	allow := func(name, scope string) capOp {
		return capOp{allow: true, name: name, scope: scope, hasScope: scope != "", source: src}
	}
	safe := []capOp{allow("import", "std:")}
	for _, n := range SafeCapabilities {
		safe = append(safe, allow(n, ""))
	}
	sandbox := append(safe, allow("fs.load", "."), allow("timeout", ""), allow("parallel", ""))
	switch profile {
	case "none":
		return nil, nil
	case "", "safe":
		return providedProfileOps(safe), nil
	case "sandbox":
		return providedProfileOps(sandbox), nil
	case "shell":
		return providedProfileOps(append(sandbox, allow("shell", ""), allow("proc.start", ""), allow("eval", ""), allow("import", "."), allow("import", "git:"), allow("fs.temp", ""))), nil
	}
	return nil, fmt.Errorf("unknown profile %q (want one of %s)", profile, strings.Join(Profiles, ", "))
}

// providedProfileOps quietly drops profile grants that belong to a family
// or subfeature this implementation does not provide (SPEC §8, §9).
func providedProfileOps(ops []capOp) []capOp {
	out := make([]capOp, 0, len(ops))
	for _, op := range ops {
		if op.allow && !capabilityProvided(op.name) {
			continue
		}
		out = append(out, op)
	}
	return out
}

// parseCapList parses "name[:scope],..." as given to --caps / --no-caps.
func parseCapList(s string, allow bool, source string) ([]capOp, error) {
	var ops []capOp
	for _, item := range strings.Split(s, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		op := capOp{allow: allow, name: item, source: source}
		if i := strings.Index(item, ":"); i >= 0 {
			op.name, op.scope, op.hasScope = item[:i], item[i+1:], true
			if op.scope == "" {
				return nil, fmt.Errorf("%s: empty scope in %q", source, item)
			}
		}
		if err := validateOp(op); err != nil {
			return nil, err
		}
		ops = append(ops, op)
	}
	return ops, nil
}

// family lists the known capabilities a removal of name applies to: the
// name itself and every name below it on a dot boundary.
func family(name string) []string {
	var out []string
	for n := range KnownCapabilities {
		if n == name || strings.HasPrefix(n, name+".") {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

func reservedNetName(name string) bool {
	return name == "net" || (strings.HasPrefix(name, "net.") && name != "net.connect")
}

func wildcardScope(scope string) bool {
	return scope == "*" || strings.HasPrefix(scope, "*:") || strings.HasSuffix(scope, ":*")
}

func validateOp(op capOp) error {
	if reservedNetName(op.name) {
		return fmt.Errorf("%s: %s is reserved and not implemented yet", op.source, op.name)
	}
	kind, known := KnownCapabilities[op.name]
	if !known && !op.allow && !op.hasScope && len(family(op.name)) > 0 {
		return nil // removal by prefix: --no-caps=random
	}
	if !known && IsHandleOp(op.name) {
		return fmt.Errorf("%s: %s needs no grant: holding the handle is the permission", op.source, op.name)
	}
	if !known {
		return fmt.Errorf("%s: unknown capability %q", op.source, op.name)
	}
	if op.allow && !capabilityProvided(op.name) {
		return fmt.Errorf("%s: %s is not available (this implementation does not provide the %s)", op.source, op.name, capabilityRequirementLabel(op.name))
	}
	if op.allow && op.name == "proc.start" {
		if op.hasScope {
			return fmt.Errorf("%s: proc.start takes no scope; the grant is exec:%s (or shell)", op.source, op.scope)
		}
		return fmt.Errorf("%s: proc.start comes with the shell grant or an exec:<program> grant; grant shell or exec:<program> instead", op.source)
	}
	if op.name == "exec" && op.allow {
		if !op.hasScope {
			return fmt.Errorf("%s: exec requires a program (exec:<program>)", op.source)
		}
		sc := op.scope
		if sc == "*" || (!filepath.IsAbs(sc) && strings.ContainsAny(sc, "/\\")) {
			return fmt.Errorf("%s: exec: needs a program name or an absolute path", op.source)
		}
		if strings.TrimSpace(sc) == "" {
			return fmt.Errorf("%s: exec: needs a program name or an absolute path", op.source)
		}
	}
	if op.allow && op.name == "fs.patch" {
		return fmt.Errorf("%s: fs.patch comes with the fs.save grant; grant fs.save instead", op.source)
	}
	if op.allow && op.name == "fs.hash" {
		return fmt.Errorf("%s: fs.hash comes with the fs.load grant; grant fs.load instead", op.source)
	}
	if op.allow && op.name == "fs.copy" {
		return fmt.Errorf("%s: fs.copy comes with the fs.load and fs.save grants; grant those instead", op.source)
	}
	if op.allow && op.name == "fs.open" {
		return fmt.Errorf("%s: fs.open comes with the fs.load / fs.save grants; grant those instead", op.source)
	}
	if op.allow && op.name == "http.download" {
		return fmt.Errorf("%s: http.download comes with the http.request and fs.save grants; grant those instead", op.source)
	}
	if op.allow && op.name == "http.open" {
		return fmt.Errorf("%s: http.open comes with the http.request grant; grant that instead", op.source)
	}
	if op.allow && (kind == scopeHost || kind == scopePort) && wildcardScope(op.scope) {
		return fmt.Errorf("%s: wildcard scopes are reserved for a later version", op.source)
	}
	if op.hasScope && kind == scopeHost {
		sk := scopeWeb
		if op.name == "net.connect" {
			sk = scopeExact
		}
		if _, err := parseNetScope(op.name, op.scope, sk); err != nil {
			return fmt.Errorf("%s: %v", op.source, err)
		}
	}
	if op.hasScope && kind == scopePort {
		if _, _, err := parseBindAddr(op.scope); err != nil {
			return fmt.Errorf("%s: %v", op.source, err)
		}
	}
	if op.hasScope && kind == scopeNone {
		return fmt.Errorf("%s: capability %s does not take a scope", op.source, op.name)
	}
	if op.hasScope && op.name == "import" && isRemoteImportScope(op.scope) && !validRemoteImportScope(op.scope) {
		return fmt.Errorf("%s: bad import scope %q (use std:, a folder, gh:<owner>[/<repo>], git: or git:<prefix>)", op.source, op.scope)
	}
	if op.allow && kind != scopeNone && !op.hasScope {
		what := map[string]string{scopeDir: "a directory (%s:<dir>)", scopeHost: "a host (%s:<host[:port]>)",
			scopeExec: "a program (%s:<program>)", scopeVar: "a variable name (%s:<NAME>)", scopePort: "a port (%s:<port>, or %[2]s:<address>:<port>)",
			scopeDB: "a folder or a database host (%s:<dir>, or %[2]s:postgres://<host>)"}[kind]
		return fmt.Errorf("%s: capability %s requires "+what, op.source, op.name, op.name)
	}
	return nil
}

// ParseCapsFile reads a caps file: one `allow <caps>` or `deny <caps>` per
// line (same list syntax as --caps), `#` comments, blank lines ignored.
func ParseCapsFile(path string) ([]capOp, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("caps file: %v", err)
	}
	defer f.Close()
	var ops []capOp
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		src := fmt.Sprintf("%s:%d", path, n)
		verb, rest, _ := strings.Cut(line, " ")
		rest = strings.TrimSpace(rest)
		if (verb != "allow" && verb != "deny") || rest == "" {
			return nil, fmt.Errorf("%s: expected `allow <caps>` or `deny <caps>`, got %q", src, line)
		}
		lineOps, err := parseCapList(rest, verb == "allow", src)
		if err != nil {
			return nil, err
		}
		ops = append(ops, lineOps...)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("caps file %s: %v", path, err)
	}
	return ops, nil
}

// normScope makes a scope absolute and resolves existing symlinks; a folder
// scope need not exist yet (paths are checked when used).
func normScope(op capOp) (string, error) {
	kind := KnownCapabilities[op.name]
	if kind == scopeDB && strings.Contains(op.scope, "://") {
		if !strings.HasPrefix(op.scope, "postgres://") && !strings.HasPrefix(op.scope, "postgresql://") {
			return "", fmt.Errorf("%s: db.open takes a folder or postgres://host[:port], got %s", op.source, op.scope)
		}
		return op.scope, nil
	}
	if (kind != scopeDir && kind != scopeDB) || (op.name == "import" && (op.scope == stdScope || isRemoteImportScope(op.scope))) {
		return op.scope, nil
	}
	abs, err := filepath.Abs(op.scope)
	if err != nil {
		return "", fmt.Errorf("%s: %v", op.source, err)
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		// The folder may not exist yet (e.g. fs.save with mkdir). Resolve
		// symlinks in the deepest existing ancestor; reject a path that
		// exists but is not a directory.
		real = resolveForScope(abs)
		if st, serr := os.Stat(real); serr == nil && !st.IsDir() {
			return "", fmt.Errorf("%s: scope %s is not a directory", op.source, op.scope)
		}
		return filepath.Clean(real), nil
	}
	if op.allow {
		if st, err := os.Stat(real); err != nil || !st.IsDir() {
			return "", fmt.Errorf("%s: scope %s is not a directory", op.source, op.scope)
		}
	}
	return real, nil
}

// apply runs one op against the table.
func (t CapTable) apply(op capOp) error {
	var scope string
	if op.hasScope {
		s, err := normScope(op)
		if err != nil {
			return err
		}
		scope = s
	}
	if !op.allow && !op.hasScope {
		for _, n := range family(op.name) {
			delete(t, n) // remove(N), and everything below N
		}
		return nil
	}
	if op.allow {
		scopes := t[op.name]
		if op.hasScope {
			for _, s := range scopes {
				if s == scope {
					return nil
				}
			}
			scopes = append(scopes, scope)
		}
		t[op.name] = scopes
		return nil
	}
	scopes, ok := t[op.name] // remove(N, S)
	if !ok {
		return nil
	}
	var kept []string
	for _, s := range scopes {
		if s != scope {
			kept = append(kept, s)
		}
	}
	if len(kept) == 0 {
		delete(t, op.name)
	} else {
		t[op.name] = kept
	}
	return nil
}

// applyAt is apply with import folder scopes taken relative to baseDir (the
// file a #: needs header belongs to). fs and db folder scopes resolve
// against the current directory, the same as --caps and calls.
func (t CapTable) applyAt(op capOp, baseDir string) error {
	if op.hasScope && op.name == "import" && baseDir != "" {
		kind, known := KnownCapabilities[op.name]
		special := op.scope == stdScope || isRemoteImportScope(op.scope)
		if known && kind == scopeDir && !special && !filepath.IsAbs(op.scope) {
			op.scope = filepath.Join(baseDir, op.scope)
		}
	}
	return t.apply(op)
}

// CapFlags are the capability-related command-line inputs.
type CapFlags struct {
	Base      []string // defaults added right after the profile (the REPL adds "exit")
	CapsFiles []string
	Allow     []string // --caps values
	Deny      []string // --no-caps values
}

// ResolveCaps applies, in order: profile, defaults (fl.Base), caps files (in CLI order),
// --caps, then --no-caps (so a deny on the command line always wins).
func ResolveCaps(profile string, fl CapFlags) (CapTable, error) {
	var ops []capOp
	p, err := ProfileOps(profile)
	if err != nil {
		return nil, err
	}
	ops = append(ops, p...)
	for _, s := range fl.Base {
		o, err := parseCapList(s, true, "default")
		if err != nil {
			return nil, err
		}
		ops = append(ops, o...)
	}
	for _, f := range fl.CapsFiles {
		fo, err := ParseCapsFile(f)
		if err != nil {
			return nil, err
		}
		ops = append(ops, fo...)
	}
	for _, s := range fl.Allow {
		o, err := parseCapList(s, true, "--caps")
		if err != nil {
			return nil, err
		}
		ops = append(ops, o...)
	}
	for _, s := range fl.Deny {
		o, err := parseCapList(s, false, "--no-caps")
		if err != nil {
			return nil, err
		}
		ops = append(ops, o...)
	}
	t := CapTable{}
	for _, op := range ops {
		if err := t.apply(op); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// Lines renders the table one capability (and scope) per line, sorted.
func (t CapTable) Lines() []string {
	var out []string
	for name, scopes := range t {
		if len(scopes) == 0 {
			out = append(out, name)
			continue
		}
		for _, s := range scopes {
			out = append(out, name+":"+s)
		}
	}
	sort.Strings(out)
	return out
}

// Build creates the capability functions for a program's table.
func (t CapTable) Build(it *Interp) (map[string]Value, error) {
	caps := map[string]Value{}
	execScopes, hasExecGrant := t["exec"]
	for name, scopes := range t {
		if name == "exec" {
			continue
		}
		v, err := it.NewCapability(name, scopes)
		if err != nil {
			return nil, err
		}
		caps[name] = v
	}
	_, hasShell := caps["shell"]
	if hasExecGrant {
		caps["exec"] = &VExecGrant{scopes: append([]string(nil), execScopes...), shellFull: hasShell}
		names := []string{"shell"}
		if procSupported {
			names = append(names, "proc.start")
		}
		for _, n := range names {
			if _, ok := caps[n]; !ok {
				v, err := it.NewCapability(n, nil)
				if err != nil {
					return nil, err
				}
				caps[n] = v
			}
		}
	}
	// Starting a process is what the shell grant means: @proc.start exists
	// whenever shell is granted, and only then.
	if hasShell && procSupported {
		if _, ok := caps["proc.start"]; !ok {
			v, err := it.NewCapability("proc.start", nil)
			if err != nil {
				return nil, err
			}
			caps["proc.start"] = v
		}
	}
	// File ops that ride on the fs grants: they exist when the grant they
	// need is granted (scopes come from that grant at call time).
	addCap := func(name string) error {
		if _, ok := caps[name]; ok {
			return nil
		}
		v, err := it.NewCapability(name, nil)
		if err != nil {
			return err
		}
		caps[name] = v
		return nil
	}
	if _, hasTemp := caps["fs.temp"]; hasTemp {
		if _, ok := caps["fs.tempdir"]; !ok {
			if err := addCap("fs.tempdir"); err != nil {
				return nil, err
			}
		}
		for _, n := range []string{"fs.load", "fs.save", "fs.delete"} {
			if _, ok := caps[n]; !ok {
				v, err := it.newAutoCapability(n)
				if err != nil {
					return nil, err
				}
				caps[n] = v
			}
		}
	}
	_, hasLoad := caps["fs.load"]
	_, hasSave := caps["fs.save"]
	if hasLoad || hasSave {
		if err := addCap("fs.open"); err != nil {
			return nil, err
		}
	}
	if hasSave {
		if err := addCap("fs.patch"); err != nil {
			return nil, err
		}
	}
	if hasLoad {
		if err := addCap("fs.hash"); err != nil {
			return nil, err
		}
	}
	if hasLoad && hasSave {
		if err := addCap("fs.copy"); err != nil {
			return nil, err
		}
	}
	if _, hasHTTP := caps["http.request"]; hasHTTP {
		if err := addCap("http.open"); err != nil {
			return nil, err
		}
		if hasSave {
			if err := addCap("http.download"); err != nil {
				return nil, err
			}
		}
	}
	return caps, nil
}

// derivedCapNames are capability names that exist only because a base grant
// is present. They are real functions at runtime, but the grantable
// vocabulary shown by caps() is only the base grants.
var derivedCapNames = map[string]bool{
	"proc.start":    true,
	"fs.open":       true,
	"fs.patch":      true,
	"fs.hash":       true,
	"fs.copy":       true,
	"http.open":     true,
	"http.download": true,
	"fs.tempdir":    true,
}

// derivedHint names the grant a derived capability rides on, for the
// @import/@eval list-table error message.
var derivedHint = map[string]string{
	"proc.start":    "shell",
	"fs.open":       "fs.load or fs.save",
	"fs.patch":      "fs.save",
	"fs.hash":       "fs.load",
	"fs.copy":       "fs.load and fs.save",
	"http.open":     "http.request",
	"http.download": "http.request",
	"fs.tempdir":    "fs.temp",
}
