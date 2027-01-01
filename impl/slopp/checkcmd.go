package slopp

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

// checkFiles is `slopp check file...`: parse and run the pre-run checks
// without running anything, then report capabilities the code uses that
// don't exist (an error) or that these flags don't grant (a warning).
func checkFiles(paths []string, table CapTable, opts runOpts, stdout, stderr io.Writer) int {
	code := 0
	for _, path := range paths {
		if c := checkFile(path, table, opts, stdout, stderr); c > code {
			code = c
		}
	}
	return code
}

func checkFile(path string, table CapTable, opts runOpts, stdout, stderr io.Writer) int {
	src, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(stderr, "slopp: %v\n", err)
		return 2
	}
	body, table, herr := entryTable(string(src), path, table, false)
	if herr != nil {
		return reportRunError(path, herr, stderr)
	}
	for _, sc := range table["exec"] {
		base := sc
		if i := strings.LastIndexAny(base, "/\\"); i >= 0 {
			base = base[i+1:]
		}
		switch base {
		case "sh", "bash", "zsh", "fish", "python", "python3", "node", "ruby", "perl", "env", "xargs", "sudo":
			fmt.Fprintf(stderr, "%s:1:1: warning: exec:%s can run any code; it is equivalent to shell\n", path, sc)
		}
	}
	it, caps, err := newCLIInterp(table, opts, strings.NewReader(""), io.Discard, io.Discard)
	if err != nil {
		fmt.Fprintf(stderr, "slopp: %v\n", err)
		return 2
	}
	stmts, err := Parse(body)
	if err != nil {
		return reportRunError(path, err, stderr)
	}
	code := 0
	if err := it.Check(stmts, newProgramEnv(it.Globals, caps, path)); err != nil {
		code = reportRunError(path, err, stderr)
	}
	var uses []*Cap
	for _, s := range stmts {
		capUses(s, &uses)
	}
	sort.SliceStable(uses, func(i, j int) bool {
		if uses[i].Line != uses[j].Line {
			return uses[i].Line < uses[j].Line
		}
		return uses[i].Col < uses[j].Col
	})
	seen := map[string]bool{}
	for _, u := range uses {
		if seen[u.Name] {
			continue
		}
		seen[u.Name] = true
		_, op := handleOps[u.Name]
		kind, known := KnownCapabilities[u.Name]
		switch {
		case op:
		case !known:
			if reservedNetName(u.Name) {
				fmt.Fprintf(stderr, "%s:%d:%d: @%s is reserved and not implemented yet\n", path, u.Line, u.Col, u.Name)
			} else {
				fmt.Fprintf(stderr, "%s:%d:%d: there is no capability @%s (slopp caps --available lists them)\n", path, u.Line, u.Col, u.Name)
			}
			code = 1
		case caps[u.Name] == nil:
			grant := u.Name
			if u.Name == "net.connect" {
				grant += ":<host>:<port>"
			} else if u.Name == "shell" {
				grant += " (or --caps=exec:<program>)"
			} else if hint := grantHint[kind]; hint != "" {
				grant += hint
			}
			fmt.Fprintf(stderr, "%s:%d:%d: warning: @%s isn't granted with these flags; it fails when called (run with --caps=%s)\n", path, u.Line, u.Col, u.Name, grant)
		}
	}
	checkImportEffects(path, stmts, opts, stderr)
	checkRemoteImportTables(path, stmts, table, stderr)
	if sc := checkStringTags(path, stmts, stderr); sc > code {
		code = sc
	}
	if rcode := reportRemoteImports(path, stmts, stdout, stderr); rcode > code {
		code = rcode
	}
	if code == 0 {
		fmt.Fprintf(stdout, "%s: ok\n", path)
	}
	return code
}

// reportRemoteImports lists the literal remote imports of a file with
// their slopp.lock status; it never fetches. Bad remote paths are errors.
func reportRemoteImports(path string, stmts []Expr, stdout, stderr io.Writer) int {
	locks := readLockEntries(folderOf(path))
	code := 0
	for _, ref := range literalImportSpecs(stmts) {
		spec, ok, perr := parseRemoteImport(ref.spec)
		if !ok {
			continue
		}
		if perr != nil {
			fmt.Fprintf(stderr, "%s:%d:%d: %v\n", path, ref.line, ref.col, perr)
			code = 1
			continue
		}
		key := spec.source + "@" + spec.ref
		if e, found := locks[key]; found {
			fmt.Fprintf(stdout, "  import %s -> %s (locked)\n", key, shortHex(e.Commit))
		} else {
			fmt.Fprintf(stderr, "%s:%d:%d: warning: import %s (table: %s) is not in %s (fetched on first run; run with --locked in CI to require a pinned commit)\n", path, ref.line, ref.col, key, ref.table, lockFileName)
		}
	}
	return code
}

var grantHint = map[string]string{scopeDir: ":<dir>", scopeHost: ":<host>", scopeVar: ":<NAME>", scopePort: ":<port>", scopeDB: ":<dir>"}

// capUses collects every @name in e.
func capUses(e Expr, out *[]*Cap) {
	walk := func(xs ...Expr) {
		for _, x := range xs {
			if x != nil {
				capUses(x, out)
			}
		}
	}
	switch x := e.(type) {
	case *Cap:
		*out = append(*out, x)
	case *InterpStr:
		walk(x.Parts...)
	case *ListLit:
		walk(x.Elems...)
	case *RecordLit:
		walk(x.Vals...)
	case *Block:
		walk(x.Stmts...)
	case *Lambda:
		walk(x.Defaults...)
		walk(x.Body)
	case *Call:
		walk(x.Fn)
		walk(x.Args...)
	case *Spread:
		walk(x.X)
	case *Field:
		walk(x.Obj)
	case *Index:
		walk(x.Obj, x.Key)
	case *If:
		walk(x.C, x.A, x.B)
	case *AndOr:
		walk(x.A, x.B)
	case *Return:
		walk(x.Value)
	case *Binding:
		walk(x.Value)
	case *Destructure:
		walk(x.Value)
	}
}
