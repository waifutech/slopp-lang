package slopp

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// The standard library: plain Slopp modules built into the binary and
// loaded with @import("std:<name>") (scope import:std:).
//
//go:embed std/*.slopp
var stdFS embed.FS

// StdModules lists the standard-library module names this build provides,
// sorted. Modules owned by an absent family or subfeature are left out.
func StdModules() []string {
	entries, _ := fs.ReadDir(stdFS, "std")
	var out []string
	for _, e := range entries {
		name := strings.TrimSuffix(e.Name(), ".slopp")
		if stdModuleProvided(name) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// resolvedImport is an @import path turned into a module to run.
type resolvedImport struct {
	key        string // cache and cycle key: std:<name>, a file path or pkg:<tree>/<path>
	file       string // file for the module's own relative imports ("" for std)
	src        string
	body       string // src with the #: needs header blanked out
	hdrOps     []capOp
	hdrPresent bool
	hdrErr     error
	stamp      string
	treeRoot   string // folder of the package a remote module came from
	remote     bool   // came from a git package
}

// isBareImport: a path with no folder separator and no dot (`textlib`),
// which loads from the import root.
func isBareImport(p string) bool {
	return p != "" && !strings.ContainsAny(p, `/\.`)
}

// resolveImport finds the module an @import path names: std:<name> from
// the binary, a bare name from the import root, anything else relative
// to base (the importing file's folder). The result must lie inside a
// granted scope.
func (it *Interp) resolveImport(scopes []string, arg Value, base string) (resolvedImport, *VFailure) {
	p, fl := wantStr("@import", arg)
	if fl != nil {
		return resolvedImport{}, fl
	}
	if name, ok := strings.CutPrefix(p, "std:"); ok {
		granted := false
		for _, s := range scopes {
			granted = granted || s == stdScope
		}
		if !granted {
			return resolvedImport{}, NewFailure("import: %s is outside the allowed directories (the standard library needs import:std:)", p)
		}
		src, err := stdFS.ReadFile("std/" + name + ".slopp")
		if err != nil || strings.ContainsAny(name, `/\.`) || name == "" || !stdModuleProvided(name) {
			return resolvedImport{}, NewFailure("import: no such std module: %s (there are %s)", name, strings.Join(StdModules(), ", "))
		}
		return resolvedImport{key: p, src: string(src), body: string(src), stamp: "std"}, nil
	}
	if spec, ok, perr := parseRemoteImport(p); ok {
		if perr != nil {
			return resolvedImport{}, NewFailure("import: %v", perr)
		}
		granted := false
		for _, s := range scopes {
			if importScopeCovers(s, spec.source) {
				granted = true
				break
			}
		}
		if !granted {
			return resolvedImport{}, NewFailure("import: %s is not granted here (add --caps=import:%s or import:git:)", spec.source, spec.source)
		}
		mod, fl := it.resolveRemoteImport(spec)
		if fl != nil {
			return resolvedImport{}, fl
		}
		return splitModHeader(mod, p)
	}
	if isBareImport(p) {
		if it.ImportRoot == "" {
			return resolvedImport{}, NewFailure("import: no import root: use --import-root=dir, or write ./%s.slopp", p)
		}
		p, base = filepath.Join(it.ImportRoot, p+".slopp"), ""
	}
	var dirs []string
	for _, s := range scopes {
		if s != stdScope {
			dirs = append(dirs, s)
		}
	}
	path, fl := scopedPath("@import", dirs, VString(p), base)
	if fl != nil {
		return resolvedImport{}, fl
	}
	src, err := os.ReadFile(path)
	if err != nil {
		return resolvedImport{}, NewFailure("import: cannot read %s: %v", ToString(arg), unwrapPathErr(err))
	}
	return splitModHeader(resolvedImport{key: path, file: path, src: string(src), stamp: fileStamp(path)}, p)
}

// splitModHeader pulls a module's #: needs header out of its source.
func splitModHeader(mod resolvedImport, label string) (resolvedImport, *VFailure) {
	body, ops, present, herr := parseRequires(mod.src, false)
	if herr != nil {
		return resolvedImport{}, NewFailure("import %s: %v", label, herr)
	}
	mod.body, mod.hdrOps, mod.hdrPresent, mod.hdrErr = body, ops, present, herr
	return mod, nil
}

// Import-caps settings: what @import(path) passes when no table is given.
const (
	ImportCapsAll  = "all"
	ImportCapsSafe = "safe"
	ImportCapsNone = "none"
)

var safeSet = func() map[string]bool {
	m := map[string]bool{}
	for _, n := range SafeCapabilities {
		m[n] = true
	}
	return m
}()

// inheritedTable is the table an import gets by default: the importer's
// whole table (all), its safe part (safe), or nothing (none). Under safe,
// import keeps only its std: scope.
func (it *Interp) inheritedTable(caps map[string]Value) (map[string]Value, error) {
	out := map[string]Value{}
	switch it.ImportCaps {
	case ImportCapsNone:
		return out, nil
	case ImportCapsSafe:
		for n, v := range caps {
			if safeSet[n] {
				out[n] = v
			}
		}
		if imp, ok := caps["import"].(*VFunc); ok {
			for _, s := range imp.Scopes {
				if s != stdScope {
					continue
				}
				it.shared.mu.Lock()
				if it.shared.stdImport == nil {
					v, err := it.NewCapability("import", []string{stdScope})
					if err != nil {
						it.shared.mu.Unlock()
						return nil, err
					}
					it.shared.stdImport = v
				}
				out["import"] = it.shared.stdImport
				it.shared.mu.Unlock()
			}
		}
		return out, nil
	}
	for n, v := range caps {
		out[n] = v
	}
	return out, nil
}
