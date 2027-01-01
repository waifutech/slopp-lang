package slopp

import (
	"path/filepath"
	"strings"
)

func filepathBase(p string) string { return filepath.Base(p) }

// bindAllNames reads the module of `{ ... } = @import("path")` before the
// run and returns the names its final record literal provides. It reads
// the file only if the granted import scopes allow its path.
func (c *checker) bindAllNames(s *Destructure) ([]string, string, error) {
	call, ok := s.Value.(*Call)
	var lit *StringLit
	if ok {
		if cp, isCap := call.Fn.(*Cap); isCap && cp.Name == "import" && (len(call.Args) == 1 || len(call.Args) == 2) {
			lit, _ = call.Args[0].(*StringLit)
		}
	}
	if lit == nil {
		return nil, "", staticErr(s.At, "bind-all needs @import with a literal path: { ... } = @import(\"file.slopp\")")
	}
	path := lit.Val
	imp, _ := c.env.rootInfo().caps["import"].(*VFunc)
	if imp == nil {
		return nil, "", staticErr(s.At, "bind-all: no import permission for %s", path)
	}
	base := ""
	if f := c.env.rootInfo().file; f != "" {
		base = filepath.Dir(f)
	}
	mod, fl := c.it.resolveImport(imp.Scopes, VString(path), base)
	if fl != nil {
		if strings.Contains(fl.Msg, "outside the allowed") {
			return nil, "", staticErr(s.At, "bind-all: no import permission for %s", path)
		}
		return nil, "", staticErr(s.At, "bind-all: %s", strings.TrimPrefix(fl.Msg, "import: "))
	}
	stmts, err := Parse(mod.src)
	if err != nil {
		return nil, "", staticErr(s.At, "bind-all: %s: %v", path, err)
	}
	var rec *RecordLit
	if len(stmts) > 0 {
		rec, _ = stmts[len(stmts)-1].(*RecordLit)
	}
	if rec == nil {
		return nil, "", staticErr(s.At, "bind-all: %s must end with a record of names, like { a, b }", path)
	}
	srcs := map[string]string{}
	for _, st := range stmts {
		if b, ok := st.(*Binding); ok {
			srcs[b.Name] = b.Src
		}
	}
	s.AllSrc = map[string]string{}
	for i, k := range rec.Keys {
		if k == "" {
			return nil, "", staticErr(s.At, "bind-all: %s must end with a record without ... spreads, so its names are known before the run", path)
		}
		if id, ok := rec.Vals[i].(*Ident); ok {
			s.AllSrc[k] = srcs[id.Name]
		}
	}
	return append([]string(nil), rec.Keys...), path, nil
}
