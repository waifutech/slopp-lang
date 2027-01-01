package slopp

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// entryTable applies a file's #: needs header to the CLI capability
// table: every name it lists must be granted, and the table narrows to
// what the header asks for. Returns the source with the header blanked.
func entryTable(src, file string, table CapTable, allowTestHeaders bool) (string, CapTable, error) {
	body, hdr, err := readHeader(src, file, allowTestHeaders)
	if err != nil {
		return "", nil, err
	}
	if hdr == nil {
		return body, table, nil
	}
	eff, rerr := restrictCaps(table, hdr, "script")
	if rerr != nil {
		return "", nil, rerr
	}
	return body, eff, nil
}

// runUpdate is `slopp update <script> [<source>@<ref>]`: re-resolve refs in
// slopp.lock next to the script (all, or one entry) and rewrite it.
func runUpdate(args []string, stdout, stderr io.Writer) int {
	if len(args) < 1 || len(args) > 2 {
		fmt.Fprintln(stderr, "slopp: update needs a script (and optionally one source@ref to update)")
		return 2
	}
	script := args[0]
	filter := ""
	if len(args) == 2 {
		filter = args[1]
	}
	dir := folderOf(script)
	lock, err := loadLockAt(dir)
	if err != nil {
		fmt.Fprintf(stderr, "slopp: %v\n", err)
		return 1
	}
	if len(lock.entries) == 0 {
		fmt.Fprintf(stderr, "slopp: no %s next to %s\n", lockFileName, script)
		return 1
	}
	if _, err := os.Stat(script); err != nil && filter == "" {
		// the script itself need not exist, but make a missing path obvious
		_ = err
	}
	var keys []string
	for k := range lock.entries {
		if filter == "" || k == filter {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		fmt.Fprintf(stderr, "slopp: %s is not in %s\n", filter, lockFileName)
		return 1
	}
	root, rerr := pkgCacheRoot()
	if rerr != nil {
		fmt.Fprintf(stderr, "slopp: %v\n", rerr)
		return 1
	}
	code := 0
	for _, key := range keys {
		spec, ok, perr := parseRemoteImport(key)
		if !ok || perr != nil {
			fmt.Fprintf(stderr, "slopp: %s entry %s is not a remote spec\n", lockFileName, key)
			code = 1
			continue
		}
		old := lock.entries[key]
		fetchSpec, err := refFetchSpec(spec.url, spec.ref)
		if err != nil {
			fmt.Fprintf(stderr, "slopp: %s: %v\n", key, err)
			code = 1
			continue
		}
		bare := bareRepoDir(root, spec)
		if err := ensureBare(bare); err != nil {
			fmt.Fprintf(stderr, "slopp: %s: %v\n", key, err)
			code = 1
			continue
		}
		if _, err := runGit("", "-C", bare, "fetch", "--quiet", "--depth", "1", "--no-tags", spec.url, fetchSpec); err != nil {
			fmt.Fprintf(stderr, "slopp: %s: %v\n", key, err)
			code = 1
			continue
		}
		commit, err := runGit("", "-C", bare, "rev-parse", "FETCH_HEAD^{commit}")
		if err != nil {
			fmt.Fprintf(stderr, "slopp: %s: %v\n", key, err)
			code = 1
			continue
		}
		tree, err := gitTreeOf(bare, commit)
		if err != nil {
			fmt.Fprintf(stderr, "slopp: %s: %v\n", key, err)
			code = 1
			continue
		}
		if commit == old.Commit && tree == old.Tree {
			fmt.Fprintf(stdout, "%s unchanged (%s)\n", key, shortHex(commit))
			continue
		}
		fmt.Fprintf(stdout, "%s %s -> %s\n", key, shortHex(old.Commit), shortHex(commit))
		lock.entries[key] = lockEntry{Commit: commit, Tree: tree}
	}
	if code == 0 {
		if err := lock.write(); err != nil {
			fmt.Fprintf(stderr, "slopp: %s: %v\n", lockFileName, err)
			return 1
		}
	}
	return code
}

// ---------------------------------------------------------------------------
// slopp tree: the static import graph.

type importRef struct {
	line, col int
	spec      string
	table     string // "default", "caps()", or the source text of the second argument
}

func importTableLabel(c *Call) string {
	if len(c.Args) < 2 {
		return "default"
	}
	if len(c.ArgSrc) >= 2 {
		if src := strings.TrimSpace(c.ArgSrc[1]); src != "" {
			return src
		}
	}
	if isCapsCall(c.Args[1]) {
		return "caps()"
	}
	switch c.Args[1].(type) {
	case *ListLit:
		return "list"
	case *RecordLit:
		return "record"
	}
	return "explicit"
}

// literalImportSpecs collects every @import("<literal>") in stmts.
func literalImportSpecs(stmts []Expr) []importRef {
	var out []importRef
	var walk func(e Expr)
	walk = func(e Expr) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *Call:
			if c, ok := x.Fn.(*Cap); ok && c.Name == "import" && len(x.Args) >= 1 {
				if s, ok := x.Args[0].(*StringLit); ok {
					out = append(out, importRef{line: x.Line, col: x.Col, spec: s.Val, table: importTableLabel(x)})
				}
			}
			walk(x.Fn)
			for _, a := range x.Args {
				walk(a)
			}
		case *InterpStr:
			for _, p := range x.Parts {
				walk(p)
			}
		case *ListLit:
			for _, p := range x.Elems {
				walk(p)
			}
		case *RecordLit:
			for _, p := range x.Vals {
				walk(p)
			}
		case *Block:
			for _, p := range x.Stmts {
				walk(p)
			}
		case *Lambda:
			for _, p := range x.Defaults {
				walk(p)
			}
			walk(x.Body)
		case *Spread:
			walk(x.X)
		case *Field:
			walk(x.Obj)
		case *Index:
			walk(x.Obj)
			walk(x.Key)
		case *If:
			walk(x.C)
			walk(x.A)
			walk(x.B)
		case *AndOr:
			walk(x.A)
			walk(x.B)
		case *Return:
			walk(x.Value)
		case *Binding:
			walk(x.Value)
		case *Destructure:
			walk(x.Value)
			for _, f := range x.Fields {
				walk(f.Default)
			}
		}
	}
	for _, s := range stmts {
		walk(s)
	}
	return out
}

// runTree is `slopp tree <script>`: prints the static import graph with
// #: needs headers and lock status. It never fetches anything.
func runTree(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "slopp: tree needs one script file")
		return 2
	}
	abs, err := filepath.Abs(args[0])
	if err != nil {
		abs = args[0]
	}
	root, cerr := pkgCacheRoot()
	if cerr != nil {
		root = ""
	}
	locks := readLockEntries(filepath.Dir(abs))
	var out strings.Builder
	visited := map[string]bool{}
	var node func(path, label string, depth int, remote bool, specKey string)
	indent := func(d int) string { return strings.Repeat("  ", d) }
	node = func(path, label string, depth int, remote bool, specKey string) {
		key := path
		if visited[key] {
			fmt.Fprintf(&out, "%s%s (already shown)\n", indent(depth), label)
			return
		}
		visited[key] = true
		src, rerr := os.ReadFile(path)
		if rerr != nil {
			fmt.Fprintf(&out, "%s%s (cannot read)\n", indent(depth), label)
			return
		}
		line := indent(depth) + label
		if remote && specKey != "" {
			line += "  [" + specKey + "]"
		}
		fmt.Fprintln(&out, line)
		treeBody, ops, present, herr := parseRequires(string(src), false)
		if herr != nil {
			fmt.Fprintf(&out, "%s  needs: <error: %v>\n", indent(depth), herr)
			return
		}
		if present {
			var labels []string
			for _, op := range ops {
				l := op.name
				if op.hasScope {
					l += ":" + op.scope
				}
				labels = append(labels, l)
			}
			fmt.Fprintf(&out, "%s  needs: %s\n", indent(depth), strings.Join(labels, ", "))
		}
		stmts, perr := Parse(treeBody)
		if perr != nil {
			fmt.Fprintf(&out, "%s  (parse error: %v)\n", indent(depth), perr)
			return
		}
		for _, ref := range literalImportSpecs(stmts) {
			where := fmt.Sprintf("  line %d: @import(%q)  table: %s", ref.line, ref.spec, ref.table)
			if strings.HasPrefix(ref.spec, "std:") {
				fmt.Fprintf(&out, "%s%s\n", indent(depth), where)
				continue
			}
			if spec, ok, serr := parseRemoteImport(ref.spec); ok {
				if serr != nil {
					fmt.Fprintf(&out, "%s%s -> bad remote path: %v\n", indent(depth), where, serr)
					continue
				}
				lk := spec.source + "@" + spec.ref
				entry, found := locks[lk]
				if !found {
					fmt.Fprintf(&out, "%s%s -> not in %s\n", indent(depth), where, lockFileName)
					continue
				}
				child := ""
				if root != "" {
					child = filepath.Join(root, "trees", entry.Tree, filepath.FromSlash(spec.path))
				}
				status := fmt.Sprintf("%s (locked)", shortHex(entry.Commit))
				if child != "" {
					if _, serr := os.Stat(child); serr == nil {
						fmt.Fprintf(&out, "%s%s -> %s\n", indent(depth), where, status)
						node(child, spec.path, depth+1, true, lk)
						continue
					}
					status += " (not fetched)"
				}
				fmt.Fprintf(&out, "%s%s -> %s\n", indent(depth), where, status)
				continue
			}
			// local path
			p := ref.spec
			if isBareImport(p) {
				fmt.Fprintf(&out, "%s%s -> (import root)\n", indent(depth), where)
				continue
			}
			child := p
			if !filepath.IsAbs(child) {
				child = filepath.Join(filepath.Dir(path), child)
			}
			if _, serr := os.Stat(child); serr != nil {
				fmt.Fprintf(&out, "%s%s -> %s (missing)\n", indent(depth), where, p)
				continue
			}
			if filepath.IsAbs(p) {
				fmt.Fprintf(&out, "%s%s -> %s\n", indent(depth), where, p)
			} else {
				fmt.Fprintf(&out, "%s%s\n", indent(depth), where)
			}
			node(child, p, depth+1, false, "")
		}
	}
	node(abs, args[0], 0, false, "")
	fmt.Fprint(stdout, out.String())
	return 0
}
