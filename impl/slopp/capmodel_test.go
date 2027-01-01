package slopp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCapabilityModelRows keeps spec/caps/00-model.md honest: every capability
// row names a registered capability (or a wildcard covering some), and every
// registered capability appears in the model.
func TestCapabilityModelRows(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "spec", "caps", "00-model.md"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	wildcards := []string{}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "| `@") {
			continue
		}
		cell := strings.Split(line, "|")[1]
		prefix := ""
		for _, part := range strings.Split(cell, "/") {
			part = strings.TrimSpace(part)
			if i := strings.Index(part, "("); i >= 0 {
				part = strings.TrimSpace(part[:i])
			}
			part = strings.Trim(part, "` ")
			if part == "" {
				continue
			}
			if strings.HasPrefix(part, "@") {
				name := strings.TrimPrefix(part, "@")
				if strings.HasSuffix(name, ".*") {
					wildcards = append(wildcards, strings.TrimSuffix(name, "*"))
					continue
				}
				if _, ok := KnownCapabilities[name]; !ok && !IsHandleOp(name) {
					t.Errorf("00-model.md names unknown capability %s", name)
				}
				seen[name] = true
				if i := strings.LastIndex(name, "."); i >= 0 {
					prefix = name[:i]
				} else {
					prefix = name
				}
				continue
			}
			if prefix == "" {
				t.Errorf("00-model.md suffix %q has no capability prefix", part)
				continue
			}
			name := prefix + "." + part
			if _, ok := KnownCapabilities[name]; !ok && !IsHandleOp(name) {
				t.Errorf("00-model.md names unknown capability %s (from %q)", name, cell)
			}
			seen[name] = true
		}
	}
	for _, w := range wildcards {
		found := false
		for name := range KnownCapabilities {
			if strings.HasPrefix(name, w) {
				found = true
				seen[name] = true
			}
		}
		if !found {
			t.Errorf("00-model.md wildcard %s* covers no registered capability", w)
		}
	}
	for name := range KnownCapabilities {
		if name == "exec" {
			continue // the special exec:<program> grant, not a callable capability
		}
		if !seen[name] {
			t.Errorf("registered capability %s is missing from 00-model.md", name)
		}
	}
}

func TestCapabilityModelHeaders(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"ceiling.slopp":        "#: needs print\n@print(failed?(@fs.load(\"x\")))\n",
		"missing.slopp":        "#: needs print, fs.load:data\n@print(1)\n",
		"lib_header.slopp":     "#: needs print\n@print(1)\n7\n",
		"lib_nothing.slopp":    "#: needs nothing\n@print(1)\n7\n",
		"import_empty.slopp":   "@print(message!(@import(\"lib_header.slopp\", {})))\n",
		"import_nothing.slopp": "@print(message!(@import(\"lib_nothing.slopp\", {})))\n",
		"caps_exec.slopp":      "@print(caps())\n",
		"caps_header.slopp":    "#: needs print\n@print(caps())\n",
	})
	// A header is a ceiling: fs.load is in G but not H, so it is absent.
	if code, out, errs := runCLIEnv(t, "safe", "--caps=fs.load:"+dir, filepath.Join(dir, "ceiling.slopp")); code != 0 || out != "true\n" {
		t.Errorf("header ceiling: code=%d out=%q err=%q", code, out, errs)
	}
	// Missing grant fails before running.
	if code, _, errs := runCLIEnv(t, "safe", filepath.Join(dir, "missing.slopp")); code != 1 || !strings.Contains(errs, "requires fs.load") {
		t.Errorf("missing header grant: code=%d err=%q", code, errs)
	}
	// @import(..., {}) gives G = {}; a header requiring print fails, and
	// core capabilities are not injected into an empty table.
	if code, out, errs := runCLIEnv(t, "safe", "--caps=import:"+dir, filepath.Join(dir, "import_empty.slopp")); code != 0 || !strings.Contains(out, "requires print") {
		t.Errorf("empty import table header: code=%d out=%q err=%q", code, out, errs)
	}
	if code, out, errs := runCLIEnv(t, "safe", "--caps=import:"+dir, filepath.Join(dir, "import_nothing.slopp")); code != 0 || !strings.Contains(out, "unknown capability: print") {
		t.Errorf("empty import table core: code=%d out=%q err=%q", code, out, errs)
	}
	// caps() lists table entries (exec grant also yields the shell entry),
	// while a header narrows the table to its grants plus core.
	if code, out, errs := runCLIEnv(t, "none", "--caps=print,exec:ls", filepath.Join(dir, "caps_exec.slopp")); code != 0 || out != `["exec", "print", "shell"]`+"\n" {
		t.Errorf("caps exec: code=%d out=%q err=%q", code, out, errs)
	}
	if code, out, errs := runCLIEnv(t, "none", "--caps=print,exec:ls", filepath.Join(dir, "caps_header.slopp")); code != 0 || out != `["print"]`+"\n" {
		t.Errorf("caps header: code=%d out=%q err=%q", code, out, errs)
	}
}
