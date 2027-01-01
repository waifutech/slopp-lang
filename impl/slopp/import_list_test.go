package slopp

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestImportListTables(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"lib.slopp":     "[any?(caps(), c -> c == \"shell\"), any?(caps(), c -> c == \"print\")]\n",
		"whole.slopp":   "@print(@import(\"lib.slopp\", caps()))\n",
		"subset.slopp":  "@print(@import(\"lib.slopp\", [\"print\"]))\n",
		"empty.slopp":   "@print(@import(\"lib.slopp\", []))\n",
		"unheld.slopp":  "@print(message!(@import(\"lib.slopp\", [\"shell\"])))\n",
		"derived.slopp": "@print(message!(@import(\"lib.slopp\", [\"fs.open\"])))\n",
		"eval.slopp":    "@print(@eval(\"any?(caps(), c -> c == \\\"print\\\")\", [\"print\"]))\n",
		"hdrlib.slopp":  "#: needs print\n[any?(caps(), c -> c == \"shell\"), any?(caps(), c -> c == \"print\")]\n",
		"hdr.slopp":     "@print(@import(\"hdrlib.slopp\", caps()))\n",
	})
	importFlag := "--caps=import:" + dir
	for _, c := range []struct{ file, want string }{
		{"whole.slopp", "[true, true]\n"},
		{"subset.slopp", "[false, true]\n"},
		{"empty.slopp", "[false, false]\n"},
		{"eval.slopp", "true\n"},
		{"hdr.slopp", "[false, true]\n"},
	} {
		if code, out, errs := runCLIEnv(t, "shell", importFlag, filepath.Join(dir, c.file)); code != 0 || out != c.want {
			t.Errorf("%s: code=%d out=%q err=%q (want %q)", c.file, code, out, errs, c.want)
		}
	}
	if code, out, errs := runCLIEnv(t, "safe", importFlag, filepath.Join(dir, "unheld.slopp")); code != 0 || !strings.Contains(out, "you don't hold shell") {
		t.Errorf("unheld: code=%d out=%q err=%q", code, out, errs)
	}
	if code, out, errs := runCLIEnv(t, "shell", importFlag, filepath.Join(dir, "derived.slopp")); code != 0 || !strings.Contains(out, "fs.open comes with fs.load or fs.save") {
		t.Errorf("derived: code=%d out=%q err=%q", code, out, errs)
	}
}

func TestCheckRemoteImportTableWarning(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"caps.slopp":   "@print(@import(\"gh:owner/repo@v1\", caps()))\n",
		"list.slopp":   "@print(@import(\"gh:owner/repo@v1\", [\"print\", \"shell\"]))\n",
		"narrow.slopp": "@print(@import(\"gh:owner/repo@v1\", [\"print\"]))\n",
	})
	if code, _, errs := cli("--profile=shell", "check", filepath.Join(dir, "caps.slopp")); code != 0 || !strings.Contains(errs, "receives your whole capability table") || !strings.Contains(errs, "via caps()") {
		t.Errorf("check caps warning: code=%d err=%q", code, errs)
	}
	if code, _, errs := cli("--profile=shell", "check", filepath.Join(dir, "list.slopp")); code != 0 || !strings.Contains(errs, "receives shell-equivalent capability shell") {
		t.Errorf("check list warning: code=%d err=%q", code, errs)
	}
	if code, _, errs := cli("--profile=shell", "check", filepath.Join(dir, "narrow.slopp")); code != 0 || strings.Contains(errs, "receives") {
		t.Errorf("check narrow: code=%d err=%q", code, errs)
	}
}
