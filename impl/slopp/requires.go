package slopp

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ---------------------------------------------------------------------------
// The `#: needs` header.
//
// A file may start (after blank lines and # comments) with one or more
// `#: needs <caps>` lines, in the same syntax as --caps. The header is a
// ceiling and a requirement: the file runs with the capabilities it names
// (narrowed by what the runner grants), and a name the runner doesn't grant
// stops it with an error.
//
// The header lines are blanked out before parsing so line numbers stay the
// same. A remote module without a header gets only the safe set.

// parseRequires finds `#: needs` header directives at the top of src and
// returns the source with those lines emptied (newlines kept), the parsed
// capability ops, and whether a header was present (`#: needs nothing` is a
// present header with no ops).
func parseRequires(src string, allowTestHeaders bool) (string, []capOp, bool, error) {
	lines := strings.SplitAfter(src, "\n")
	var b strings.Builder
	var ops []capOp
	present := false
	nothingSeen := false
	inHeader := true
	tripleState := ""
	for i, raw := range lines {
		line := strings.TrimRight(raw, "\n")
		line = strings.TrimRight(line, "\r")
		trimmed := strings.TrimSpace(line)
		if inHeader {
			switch {
			case trimmed == "" || (strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, "#:")):
				b.WriteString(raw)
				continue
			case strings.HasPrefix(trimmed, "#:"):
				rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "#:"))
				name, args, _ := strings.Cut(rest, " ")
				args = strings.TrimSpace(args)
				if name != "needs" {
					if allowTestHeaders {
						// Test-runner headers are handled by the test runner;
						// they are ordinary comments to the script.
						b.WriteString(raw)
						continue
					}
					if isTestHeaderName(name) {
						return "", nil, false, &SloppError{Kind: "syntax", Msg: "#: " + name + " is a test-runner header; scripts get grants from the command line", Line: i + 1, Col: 1}
					}
					return "", nil, false, &SloppError{Kind: "syntax", Msg: "unknown directive #: " + name, Line: i + 1, Col: 1}
				}
				if args == "" {
					return "", nil, true, &SloppError{Kind: "syntax", Msg: "#: needs needs at least one capability", Line: i + 1, Col: 1}
				}
				if args == "nothing" {
					if nothingSeen || len(ops) > 0 {
						return "", nil, true, &SloppError{Kind: "syntax", Msg: "#: needs nothing can't be combined with other needs", Line: i + 1, Col: 1}
					}
					nothingSeen = true
					present = true
					if strings.HasSuffix(raw, "\n") {
						b.WriteString("\n")
					}
					continue
				}
				if nothingSeen {
					return "", nil, true, &SloppError{Kind: "syntax", Msg: "#: needs nothing can't be combined with other needs", Line: i + 1, Col: 1}
				}
				present = true
				got, err := parseCapList(args, true, "needs")
				if err != nil {
					return "", nil, true, &SloppError{Kind: "syntax", Msg: err.Error(), Line: i + 1, Col: 1}
				}
				ops = append(ops, got...)
				if strings.HasSuffix(raw, "\n") {
					b.WriteString("\n")
				}
				continue
			default:
				inHeader = false
			}
		}
		if strings.HasPrefix(trimmed, "#:") && !allowTestHeaders && tripleState == "" {
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "#:"))
			name, _, _ := strings.Cut(rest, " ")
			if name == "needs" {
				return "", nil, present, &SloppError{Kind: "syntax", Msg: "#: needs must be in the file header, before the first statement", Line: i + 1, Col: 1}
			}
			if isTestHeaderName(name) {
				return "", nil, present, &SloppError{Kind: "syntax", Msg: "#: " + name + " is a test-runner header; scripts get grants from the command line", Line: i + 1, Col: 1}
			}
			return "", nil, present, &SloppError{Kind: "syntax", Msg: "unknown directive #: " + name, Line: i + 1, Col: 1}
		}
		tripleState = advanceTripleState(line, tripleState)
		b.WriteString(raw)
	}
	return b.String(), ops, present, nil
}

// advanceTripleState tracks whether a line leaves us inside a multi-line
// string, so a "#:" line inside one is string content, not a directive.
func advanceTripleState(line, state string) string {
	for i := 0; i < len(line); {
		if state != "" {
			if strings.HasPrefix(line[i:], state) {
				state = ""
				i += 3
			} else {
				i++
			}
			continue
		}
		if line[i] == '#' {
			break
		}
		if strings.HasPrefix(line[i:], "'''") {
			state = "'''"
			i += 3
			continue
		}
		if strings.HasPrefix(line[i:], `"""`) {
			state = `"""`
			i += 3
			continue
		}
		if line[i] == '\'' {
			i++
			for i < len(line) && line[i] != '\'' {
				i++
			}
			if i < len(line) {
				i++
			}
			continue
		}
		if line[i] == '"' {
			i++
			for i < len(line) {
				if line[i] == '\\' {
					i += 2
					continue
				}
				if line[i] == '"' {
					i++
					break
				}
				i++
			}
			continue
		}
		i++
	}
	return state
}

func isTestHeaderName(name string) bool {
	switch name {
	case "profile", "caps", "no-caps", "max-steps", "requests", "families":
		return true
	}
	return false
}

// headerTable builds the capability table a header asks for. Import scopes
// are relative to baseDir (the header file's folder); fs and db scopes
// resolve against the current directory, like --caps and calls.
func headerTable(ops []capOp, baseDir string) (CapTable, error) {
	t := CapTable{}
	for _, op := range ops {
		if err := t.applyAt(op, baseDir); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// readHeader strips a #: needs header from src and builds its table.
// file is the source file (for relative scopes); nil table when there is
// no header.
func readHeader(src, file string, allowTestHeaders bool) (body string, hdr CapTable, err error) {
	body, ops, present, err := parseRequires(src, allowTestHeaders)
	if err != nil || !present {
		return body, nil, err
	}
	base, aerr := filepath.Abs(folderOf(file))
	if aerr != nil {
		base = folderOf(file)
	}
	hdr, err = headerTable(ops, base)
	if err != nil {
		return "", nil, err
	}
	return body, hdr, nil
}

func folderOf(file string) string {
	if file == "" {
		if wd, err := os.Getwd(); err == nil {
			return wd
		}
		return "."
	}
	if abs, err := filepath.Abs(file); err == nil {
		return filepath.Dir(abs)
	}
	return filepath.Dir(file)
}

// capMapTable reads the scopes of the capability functions in a module's
// capability table.
func capMapTable(caps map[string]Value) CapTable {
	t := CapTable{}
	for name, v := range caps {
		f, ok := v.(*VFunc)
		if !ok {
			continue
		}
		if KnownCapabilities[name] != scopeNone && len(f.Scopes) > 0 {
			t[name] = append([]string(nil), f.Scopes...)
		} else {
			t[name] = nil
		}
	}
	return t
}

// intersectCaps returns the capabilities both tables allow: names present
// in both, each with the narrower of its scopes. Nothing is reported.
func intersectCaps(avail, req CapTable) CapTable {
	out := CapTable{}
	for name, rscopes := range req {
		ascopes, ok := avail[name]
		if !ok {
			continue
		}
		if KnownCapabilities[name] == scopeNone {
			out[name] = nil
			continue
		}
		if eff := scopeIntersect(name, ascopes, rscopes); len(eff) > 0 {
			out[name] = eff
		}
	}
	return out
}

// isCoreCapability reports whether a capability is core (SPEC §8): the
// language's own print/import/exit and the core pure families.
func isCoreCapability(name string) bool {
	switch name {
	case "print", "import", "exit":
		return true
	}
	for _, pfx := range []string{"json.", "bytes.", "base64.", "hash."} {
		if strings.HasPrefix(name, pfx) {
			return true
		}
	}
	return false
}

// restrictCaps is intersectCaps with a requirement: every name the request
// asks for must be satisfied, or the error says what is missing.
func restrictCaps(avail, req CapTable, what string) (CapTable, error) {
	out := intersectCaps(avail, req)
	// Core capabilities are always present in whatever profile the script
	// has; a needs header never removes them.
	for name, scopes := range avail {
		if isCoreCapability(name) {
			if _, ok := out[name]; !ok {
				out[name] = scopes
			}
		}
	}
	// shell implies every exec:<program> grant; a header that asks for a
	// program while the runner grants shell is satisfied.
	if _, hasShell := avail["shell"]; hasShell {
		if reqExec, wantExec := req["exec"]; wantExec {
			if _, ok := out["exec"]; !ok {
				out["exec"] = append([]string(nil), reqExec...)
			}
		}
	}
	var missing []string
	for name, scopes := range req {
		if _, ok := out[name]; !ok {
			label := name
			if len(scopes) == 1 && scopes[0] != "" && !filepath.IsAbs(scopes[0]) {
				label += ":" + scopes[0]
			}
			missing = append(missing, label)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return nil, fmt.Errorf("%s requires %s, which isn't granted here", what, strings.Join(missing, ", "))
	}
	return out, nil
}

// scopeIntersect narrows the granted scopes of one capability by asked ones.
func scopeIntersect(name string, granted, asked []string) []string {
	kind := KnownCapabilities[name]
	var out []string
	add := func(s string) {
		if s == "" {
			return
		}
		for _, x := range out {
			if x == s {
				return
			}
		}
		out = append(out, s)
	}
	for _, a := range asked {
		for _, g := range granted {
			switch kind {
			case scopeNone:
				return nil
			case scopeVar, scopePort:
				if a == g {
					add(a)
				}
			case scopeDir:
				if name == "import" {
					add(importScopeIntersect(g, a))
				} else {
					add(dirIntersect(g, a))
				}
			case scopeDB:
				if strings.Contains(a, "://") || strings.Contains(g, "://") {
					if a == g {
						add(a)
					}
				} else {
					add(dirIntersect(g, a))
				}
			case scopeHost:
				for _, s := range hostScopeIntersect(g, a) {
					add(s)
				}
			case scopeExec:
				if a == g {
					add(a)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// dirIntersect returns the narrower of two folder scopes when one is inside
// the other, or "".
func dirIntersect(a, b string) string {
	if pathWithin(a, b) {
		return a
	}
	if pathWithin(b, a) {
		return b
	}
	return ""
}

// pathWithin reports whether child is parent or inside it.
func pathWithin(child, parent string) bool {
	if child == parent {
		return true
	}
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// importScopeIntersect narrows two import scopes: std:, folder paths and
// remote scopes (gh:owner[/repo], git:<prefix>, git: for any).
func importScopeIntersect(g, a string) string {
	if a == "git:" {
		if g == "git:" {
			return "git:"
		}
		return ""
	}
	if g == "git:" && isRemoteImportScope(a) {
		return a
	}
	if a == stdScope || g == stdScope {
		if a == g {
			return stdScope
		}
		return ""
	}
	if isRemoteImportScope(a) || isRemoteImportScope(g) {
		if importScopeCovers(g, a) {
			return a
		}
		if importScopeCovers(a, g) {
			return g
		}
		return ""
	}
	return dirIntersect(g, a)
}

// isRemoteImportScope reports whether s is a git-import grant scope.
func isRemoteImportScope(s string) bool {
	return s == "git:" || strings.HasPrefix(s, "git:") || strings.HasPrefix(s, "gh:")
}

// validRemoteImportScope checks the shape of a remote import scope.
func validRemoteImportScope(s string) bool {
	if s == "git:" {
		return true
	}
	if rest, ok := strings.CutPrefix(s, "gh:"); ok {
		if rest == "" || strings.ContainsAny(rest, " \t\r\n") {
			return false
		}
		parts := strings.Split(rest, "/")
		if len(parts) != 2 || parts[0] == "" {
			return false
		}
		if p := parts[1]; p != "" && strings.ContainsAny(p, " \t\r\n") {
			return false
		}
		return true
	}
	if rest, ok := strings.CutPrefix(s, "git:"); ok {
		return rest != "" && !strings.ContainsAny(rest, " \t\r\n")
	}
	return false
}

// importScopeCovers reports whether an import grant scope allows importing
// from source (gh:owner/repo or git:<url>).
func importScopeCovers(scope, source string) bool {
	if scope == "git:" {
		return strings.HasPrefix(source, "gh:") || strings.HasPrefix(source, "git:")
	}
	if strings.HasPrefix(source, "gh:") {
		if !strings.HasPrefix(scope, "gh:") {
			return false
		}
	} else if strings.HasPrefix(source, "git:") {
		if !strings.HasPrefix(scope, "git:") {
			return false
		}
	} else {
		return false
	}
	if scope == source {
		return true
	}
	return strings.HasSuffix(scope, "/") && strings.HasPrefix(source, scope)
}

// hostScopeParts splits a host scope into host + ports (no port: 80, 443).
func hostScopeParts(s string) (string, map[string]bool) {
	s = strings.ToLower(s)
	if h, p, err := net.SplitHostPort(s); err == nil {
		return h, map[string]bool{p: true}
	}
	return s, map[string]bool{"80": true, "443": true}
}

// hostScopeIntersect narrows two host scopes; "" when they don't overlap.
func hostScopeIntersect(g, a string) []string {
	gh, gp := hostScopeParts(g)
	ah, ap := hostScopeParts(a)
	if gh != ah {
		return nil
	}
	var ports []string
	for p := range gp {
		if ap[p] {
			ports = append(ports, p)
		}
	}
	sort.Strings(ports)
	if len(ports) == 0 {
		return nil
	}
	if len(ports) == 2 && ports[0] == "443" && ports[1] == "80" {
		return []string{gh}
	}
	out := make([]string, len(ports))
	for i, p := range ports {
		out[i] = gh + ":" + p
	}
	return out
}

// safeCapTable is the safe profile as a table (used as the default for a
// remote module without a #: needs header).
func safeCapTable() CapTable {
	ops, _ := ProfileOps("safe")
	t := CapTable{}
	for _, op := range ops {
		t.apply(op)
	}
	return t
}
