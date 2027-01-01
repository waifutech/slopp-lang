package slopp

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

var importEffectOK = map[string]bool{"import": true, "env": true, "script": true}

// checkImportEffects warns when an imported local module's top level calls
// capabilities other than @import/@env/@script (effects run on import).
func checkImportEffects(path string, stmts []Expr, opts runOpts, stderr io.Writer) {
	seen := map[string]bool{}
	var visit func(file string, ast []Expr)
	visit = func(file string, ast []Expr) {
		dir := folderOf(file)
		for _, ref := range literalImportSpecs(ast) {
			spec := ref.spec
			if strings.HasPrefix(spec, "std:") || strings.Contains(spec, "://") || strings.HasPrefix(spec, "git:") {
				continue
			}
			if _, ok, perr := parseRemoteImport(spec); ok || perr != nil {
				continue
			}
			p := spec
			if !filepath.IsAbs(p) {
				p = filepath.Join(dir, p)
			}
			abs, err := filepath.Abs(p)
			if err != nil {
				continue
			}
			if seen[abs] {
				continue
			}
			seen[abs] = true
			data, err := os.ReadFile(abs)
			if err != nil {
				continue
			}
			mod, err := Parse(string(data))
			if err != nil {
				continue
			}
			var eff *Cap
			for _, st := range mod {
				eff = firstTopEffect(st)
				if eff != nil {
					break
				}
			}
			if eff != nil {
				fmt.Fprintf(stderr, "%s:%d:%d: warning: imported module does effects at import time (e.g. @%s); move them into a function or the entry script\n", abs, eff.Line, eff.Col, eff.Name)
			}
			visit(abs, mod)
		}
	}
	visit(path, stmts)
}

// firstTopEffect finds a capability use in top-level code, skipping lambda
// bodies (functions) and @import/@env/@script.
func firstTopEffect(e Expr) *Cap {
	switch x := e.(type) {
	case *Cap:
		if !importEffectOK[x.Name] {
			return x
		}
	case *InterpStr:
		for _, p := range x.Parts {
			if c := firstTopEffect(p); c != nil {
				return c
			}
		}
	case *ListLit:
		for _, p := range x.Elems {
			if c := firstTopEffect(p); c != nil {
				return c
			}
		}
	case *RecordLit:
		for _, p := range x.Vals {
			if c := firstTopEffect(p); c != nil {
				return c
			}
		}
	case *Block:
		for _, p := range x.Stmts {
			if c := firstTopEffect(p); c != nil {
				return c
			}
		}
	case *Call:
		if c := firstTopEffect(x.Fn); c != nil {
			return c
		}
		for _, p := range x.Args {
			if c := firstTopEffect(p); c != nil {
				return c
			}
		}
	case *Spread:
		return firstTopEffect(x.X)
	case *Field:
		return firstTopEffect(x.Obj)
	case *Index:
		if c := firstTopEffect(x.Obj); c != nil {
			return c
		}
		return firstTopEffect(x.Key)
	case *If:
		for _, p := range []Expr{x.C, x.A, x.B} {
			if c := firstTopEffect(p); c != nil {
				return c
			}
		}
	case *AndOr:
		if c := firstTopEffect(x.A); c != nil {
			return c
		}
		return firstTopEffect(x.B)
	case *Return:
		return firstTopEffect(x.Value)
	case *Binding:
		return firstTopEffect(x.Value)
	case *Destructure:
		if c := firstTopEffect(x.Value); c != nil {
			return c
		}
		for _, f := range x.Fields {
			if f.Default != nil {
				if c := firstTopEffect(f.Default); c != nil {
					return c
				}
			}
		}
	case *Lambda:
		// A function body (and defaults) are not import-time effects.
		return nil
	}
	return nil
}

var knownStringTags = map[string]bool{
	"sql": true, "sh": true, "json": true, "yaml": true, "toml": true,
	"html": true, "css": true, "js": true, "ts": true, "python": true,
	"graphql": true, "xml": true, "md": true, "text": true,
}

const knownStringTagsList = "sql sh json yaml toml html css js ts python graphql xml md text"

// checkStringTags warns about unknown tags and interpolation in sql/sh
// strings; raw json/yaml tagged strings must parse.
func checkStringTags(path string, stmts []Expr, stderr io.Writer) int {
	code := 0
	var visit func(Expr)
	visit = func(e Expr) {
		if e == nil {
			return
		}
		walk := func(xs ...Expr) {
			for _, x := range xs {
				visit(x)
			}
		}
		switch x := e.(type) {
		case *StringLit:
			if x.Tag == "" {
				return
			}
			if !knownStringTags[x.Tag] {
				fmt.Fprintf(stderr, "%s:%d:%d: warning: unknown string tag %q; known: %s\n", path, x.Line, x.Col, x.Tag, knownStringTagsList)
			}
			raw := []byte(x.Val)
			switch x.Tag {
			case "json":
				var j any
				if err := json.Unmarshal(raw, &j); err != nil {
					fmt.Fprintf(stderr, "%s:%d:%d: error: tagged json string is not valid JSON: %v\n", path, x.Line, x.Col, err)
					code = 1
				}
			case "yaml":
				var y any
				if err := yaml.Unmarshal(raw, &y); err != nil {
					fmt.Fprintf(stderr, "%s:%d:%d: error: tagged yaml string is not valid YAML: %v\n", path, x.Line, x.Col, err)
					code = 1
				}
			}
		case *InterpStr:
			if x.Tag != "" {
				if !knownStringTags[x.Tag] {
					fmt.Fprintf(stderr, "%s:%d:%d: warning: unknown string tag %q; known: %s\n", path, x.Line, x.Col, x.Tag, knownStringTagsList)
				}
				if x.Tag == "sql" || x.Tag == "sh" {
					fmt.Fprintf(stderr, "%s:%d:%d: warning: interpolated value inside a %s tagged string; pass values as parameters or argv instead\n", path, x.Line, x.Col, x.Tag)
				}
			}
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
			for _, f := range x.Fields {
				if f.Default != nil {
					visit(f.Default)
				}
			}
		}
	}
	for _, st := range stmts {
		visit(st)
	}
	return code
}

// checkRemoteImportTables warns when a remote import is given an explicit
// table (or list) that carries a shell-equivalent capability or the
// importer's whole table through caps(). This is a warning, not an error:
// the importer may mean to trust the package.
func checkRemoteImportTables(path string, stmts []Expr, table CapTable, stderr io.Writer) {
	var walk func(Expr)
	walk = func(e Expr) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *Call:
			if c, ok := x.Fn.(*Cap); ok && c.Name == "import" && len(x.Args) >= 2 {
				if s, ok := x.Args[0].(*StringLit); ok {
					if spec, ok, perr := parseRemoteImport(s.Val); ok && perr == nil {
						if what := broadImportTable(x.Args[1], table); what != "" {
							fmt.Fprintf(stderr, "%s:%d:%d: warning: %s@%s receives %s via an explicit table; pass a narrower list\n", path, x.Line, x.Col, spec.source, spec.ref, what)
						}
					}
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
	for _, st := range stmts {
		walk(st)
	}
}

func broadImportTable(arg Expr, table CapTable) string {
	if isCapsCall(arg) {
		if hasBroadCapability(table) {
			return "your whole capability table (shell-equivalent) via caps()"
		}
		return ""
	}
	switch x := arg.(type) {
	case *ListLit:
		for _, e := range x.Elems {
			s, ok := e.(*StringLit)
			if !ok {
				continue
			}
			if broadName(s.Val, table) {
				return "shell-equivalent capability " + s.Val
			}
		}
	case *RecordLit:
		for _, k := range x.Keys {
			if broadName(k, table) {
				return "shell-equivalent capability " + k
			}
		}
	}
	return ""
}

func isCapsCall(e Expr) bool {
	c, ok := e.(*Call)
	if !ok || len(c.Args) != 0 {
		return false
	}
	id, ok := c.Fn.(*Ident)
	return ok && id.Name == "caps"
}

func hasBroadCapability(table CapTable) bool {
	for n := range table {
		if broadName(n, table) {
			return true
		}
	}
	return false
}

func broadName(name string, table CapTable) bool {
	switch name {
	case "shell", "eval", "proc.start", "fs.save", "exec":
		return true
	case "import":
		for _, sc := range table["import"] {
			if isRemoteImportScope(sc) {
				return true
			}
		}
	}
	return false
}
