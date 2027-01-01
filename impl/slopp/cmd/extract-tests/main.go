// Command extract-tests rebuilds tests/ from CONFORMANCE.md and the
// family files under spec/ (capabilities, std: modules, host).
//
//	go run ./cmd/extract-tests [../CONFORMANCE.md] [tests]
//
// The spec/ directory next to the given CONFORMANCE.md is read too, every
// .md file in it, in path order. A file name defined twice is an error.
//
// It writes every fenced block that follows a file name in backticks
// (`NN_name.slopp`, `.expected`, `.error`, `.input`, `.stdin`,
// `fixtures/...`), turns each row of the §15 table into a .slopp/.error
// pair, and creates the directory fixtures listed under "Directory
// fixtures". The target directory is emptied first.
//
// For every top-level test it also writes a `NN_name.requires` sidecar:
// the sorted whitespace-separated conformance requirements derived from
// the test source (`@family.*` calls, `#: caps` grants, explicit
// `#: families` lines), plus host tags (`host:repl`, `host:cli`, ...).
// See CONFORMANCE.md §1 "Conformance tiers and claims".
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	fileHead = regexp.MustCompile("^(?:#### )?`((?:fixtures/[\\w./-]+)|(?:\\w+\\.(?:slopp|expected|error|input|stdin)))`\\s*$")
	fence    = regexp.MustCompile("^```")
	tableRow = regexp.MustCompile("^\\| `(15\\w+)` \\| (.*) \\| (.*) \\|\\s*$")
	backtick = regexp.MustCompile("`([^`]*)`")
	dirFix   = regexp.MustCompile("`(fixtures/[\\w./-]+\\.\\w+)`")
	reqLine  = regexp.MustCompile(`^\s*#:\s*families\s+(.*)$`)
	capsLine = regexp.MustCompile(`^\s*#:\s*caps\s+(.*)$`)
)

func main() {
	src, dst := "../CONFORMANCE.md", "tests"
	if len(os.Args) > 1 {
		src = os.Args[1]
	}
	if len(os.Args) > 2 {
		dst = os.Args[2]
	}
	sources := []string{src}
	filepath.WalkDir(filepath.Join(filepath.Dir(src), "spec"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".md") {
			sources = append(sources, p)
		}
		return nil
	})
	if err := os.RemoveAll(dst); err != nil {
		fail(err)
	}
	files := map[string]string{}
	from := map[string]string{}
	for _, s := range sources {
		doc, err := os.ReadFile(s)
		if err != nil {
			fail(err)
		}
		mine := map[string]string{}
		extract(string(doc), mine)
		for k, v := range mine {
			if prev, dup := from[k]; dup {
				fail(fmt.Errorf("%s is defined in both %s and %s", k, prev, s))
			}
			files[k], from[k] = v, s
		}
	}
	// Derive the .requires sidecar for every top-level test.
	var bases []string
	for name := range files {
		if strings.Contains(name, "/") {
			continue
		}
		if strings.HasSuffix(name, ".slopp") || strings.HasSuffix(name, ".input") {
			bases = append(bases, strings.TrimSuffix(strings.TrimSuffix(name, ".slopp"), ".input"))
		}
	}
	sort.Strings(bases)
	for _, base := range bases {
		req := deriveRequires(base, files)
		files[base+".requires"] = strings.Join(req, " ") + "\n"
	}
	for name, body := range files {
		p := filepath.Join(dst, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			fail(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			fail(err)
		}
	}
	fmt.Printf("wrote %d files to %s from %d documents\n", len(files), dst, len(sources))
}

// extract adds the test files defined in one document.
func extract(doc string, files map[string]string) {
	lines := strings.Split(doc, "\n")
	inDirFixtures := false
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if m := fileHead.FindStringSubmatch(l); m != nil && i+1 < len(lines) && fence.MatchString(lines[i+1]) {
			var body []string
			j := i + 2
			for ; j < len(lines) && !fence.MatchString(lines[j]); j++ {
				body = append(body, lines[j])
			}
			files[m[1]] = strings.Join(body, "\n") + "\n"
			i = j
			continue
		}
		if m := tableRow.FindStringSubmatch(l); m != nil {
			files[m[1]+".slopp"] = tableCode(m[2])
			errSpec := "exit: nonzero\n"
			for _, s := range backtick.FindAllStringSubmatch(m[3], -1) {
				errSpec += unescape(s[1]) + "\n"
			}
			files[m[1]+".error"] = errSpec
			continue
		}
		if strings.HasPrefix(l, "#### Directory fixtures") {
			inDirFixtures = true
			continue
		}
		if inDirFixtures {
			if strings.HasPrefix(l, "#") || strings.HasPrefix(l, "* * *") {
				inDirFixtures = false
				continue
			}
			for _, m := range dirFix.FindAllStringSubmatch(l, -1) {
				base := strings.TrimLeft(filepath.Base(m[1]), ".")
				files[m[1]] = base[:1] + "\n"
			}
		}
	}
}

// tableCode turns a §15 table cell (`code` ⏎ `code`) into source lines.
func tableCode(cell string) string {
	var out []string
	for _, part := range strings.Split(cell, "⏎") {
		part = strings.TrimSpace(part)
		part = strings.TrimSuffix(strings.TrimPrefix(part, "`"), "`")
		out = append(out, unescape(part))
	}
	return strings.Join(out, "\n") + "\n"
}

func unescape(s string) string { return strings.ReplaceAll(s, `\|`, "|") }

// ---------------------------------------------------------------------------
// Conformance requirements derivation.

// knownFamilies are the capability families a test can require.
var knownFamilies = map[string]bool{
	"json": true, "bytes": true, "base64": true, "hash": true, "math": true,
	"time": true, "yaml": true, "regex": true, "random": true, "fs": true,
	"http": true, "ws": true, "net": true, "db": true, "store": true,
	"proc": true, "system": true, "tasks": true, "meta": true, "debug": true,
	"eval": true,
}

// coreCaps need no capability family.
var coreCaps = map[string]bool{"print": true, "import": true, "exit": true, "caps": true}

// capFamily maps a capability name (with or without its namespace) to its
// conformance family and any subfeatures it implies. Core capabilities map
// to ""; the pure core families (json, bytes, base64, hash) keep their
// family name so metadata shows what a test exercises, and the runner
// always allows them. Unknown names map to ""; namespace-free handle
// operations keep their family through their namespace (@proc.wait -> proc,
// @store.get -> store). @stream.* is generic and contributes nothing.
func capFamily(name string) (family string, subs []string) {
	name = strings.TrimSpace(name)
	if name == "" || coreCaps[name] {
		return "", nil
	}
	switch name {
	case "http.serve", "http.stop", "http.address":
		return "http", []string{"http.serve"}
	}
	prefix := name
	if i := strings.IndexByte(name, '.'); i >= 0 {
		prefix = name[:i]
	}
	switch prefix {
	case "stream":
		return "", nil
	case "shell", "exec", "proc":
		return "proc", nil
	case "args", "input", "env", "script", "now", "sleep", "uuid":
		return "system", nil
	case "timeout", "parallel":
		return "tasks", nil
	case "store":
		return "store", nil
	case "random":
		return "random", nil
	case "eval":
		return "eval", nil
	}
	if !knownFamilies[prefix] {
		return "", nil
	}
	return prefix, subs
}

// stdModuleRequirement maps an optional std: module to the family or
// subfeature that provides it (SPEC §8).
func stdModuleRequirement(mod string) (family string, subs []string) {
	switch mod {
	case "fetch":
		return "http", nil
	case "lines":
		return "fs", nil
	case "router":
		return "", []string{"http.serve"}
	}
	return "", nil
}

// deriveRequires computes the sorted requirement tokens for one test.
func deriveRequires(base string, files map[string]string) []string {
	set := map[string]bool{}
	add := func(tokens ...string) {
		for _, t := range tokens {
			t = strings.TrimSpace(t)
			if t != "" {
				set[t] = true
			}
		}
	}
	src := files[base+".slopp"]
	if _, ok := files[base+".input"]; ok {
		src = files[base+".input"]
		add("host:repl")
	}
	if _, ok := files[base+".stdin"]; ok {
		// The debug prompt is a CLI host feature that speaks the REPL's
		// line protocol over stdin (P21).
		add("host:cli", "host:repl")
	}
	for _, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		for _, pfx := range []string{"#: profile ", "#: caps ", "#: no-caps ", "#: max-steps ", "#: requests "} {
			if strings.HasPrefix(trimmed, pfx) {
				add("host:cli")
			}
		}
		if m := reqLine.FindStringSubmatch(line); m != nil {
			add(splitTokens(m[1])...)
		}
		if m := capsLine.FindStringSubmatch(line); m != nil {
			for _, entry := range strings.Split(m[1], ",") {
				entry = strings.TrimSpace(entry)
				if i := strings.IndexByte(entry, ':'); i >= 0 {
					entry = entry[:i]
				}
				f, subs := capFamily(entry)
				add(f)
				add(subs...)
				if entry == "shell" {
					add("proc.sh")
				}
			}
		}
	}
	for _, call := range callsIn(src) {
		if call.name == "import" {
			if call.hasArg {
				if call.argStr && strings.HasPrefix(call.arg, "std:") {
					f, subs := stdModuleRequirement(strings.TrimPrefix(call.arg, "std:"))
					add(f)
					add(subs...)
				} else {
					// Filesystem, bare-root and remote imports are the
					// optional host:import feature.
					add("host:import")
				}
			}
			continue
		}
		if call.name == "shell" && call.hasArg && call.argStr {
			add("proc.sh")
		}
		f, subs := capFamily(call.name)
		add(f)
		add(subs...)
	}
	if errText, ok := files[base+".error"]; ok && strings.Contains(errText, "slopp:") {
		add("host:cli")
	}
	out := make([]string, 0, len(set))
	for t := range set {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

func splitTokens(s string) []string {
	s = strings.ReplaceAll(s, ",", " ")
	return strings.Fields(s)
}

// capCall is one @capability occurrence in source. For calls whose first
// argument is a string literal, argStr/arg record it (used for @import paths
// and @shell's string form).
type capCall struct {
	name   string
	hasArg bool
	argStr bool
	arg    string
}

// callsIn returns every @capability occurrence in src, ignoring comments and
// string literals outside call arguments.
func callsIn(src string) []capCall {
	var out []capCall
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case c == '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '"' || c == '\'':
			q := c
			i++
			for i < len(src) {
				if src[i] == '\\' && i+1 < len(src) {
					i += 2
					continue
				}
				if src[i] == q {
					break
				}
				i++
			}
		case c == '@' && i+1 < len(src) && isIdentStart(src[i+1]):
			j := i + 1
			for j < len(src) && isIdentChar(src[j]) {
				j++
			}
			if j < len(src) && src[j] == '.' && j+1 < len(src) && isIdentChar(src[j+1]) {
				k := j + 1
				for k < len(src) && (isIdentChar(src[k]) || src[k] == '?' || src[k] == '!') {
					k++
				}
				j = k
			}
			call := capCall{name: src[i+1 : j]}
			k := j
			for k < len(src) && (src[k] == ' ' || src[k] == '	') {
				k++
			}
			if k < len(src) && src[k] == '(' {
				call.hasArg = true
				k++
				for k < len(src) && (src[k] == ' ' || src[k] == '	' || src[k] == '\n' || src[k] == '\r') {
					k++
				}
				if k < len(src) && (src[k] == '"' || src[k] == '\'') {
					q := src[k]
					start := k + 1
					k++
					for k < len(src) {
						if src[k] == '\\' && k+1 < len(src) {
							k += 2
							continue
						}
						if src[k] == q {
							break
						}
						k++
					}
					if k < len(src) {
						call.argStr, call.arg = true, src[start:k]
					}
				}
			}
			out = append(out, call)
			i = j - 1
		}
	}
	return out
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentChar(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "extract-tests:", err)
	os.Exit(1)
}
