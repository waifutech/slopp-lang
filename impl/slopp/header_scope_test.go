package slopp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNeedsHeaderScopeBaseAndMissingDir(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"data/a.txt":           "cwd",
		"sub/data/a.txt":       "file",
		"sub/lib/helper.slopp": "{val: \"imported\"}\n",
		"sub/main.slopp":       "#: needs print, fs.load:data, import:lib\n@print(@fs.load(\"data/a.txt\"))\n@print(@import(\"lib/helper.slopp\").val)\n",
		"sub/missing.slopp":    "#: needs print, fs.load:newdir\n@print(1)\n",
	})
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)

	// fs header scopes resolve against cwd (like calls and --caps); import
	// header scopes resolve against the file's folder.
	code, out, errs := runCLIEnv(t, "none", "--caps=print,fs.load:data,import:sub/lib", filepath.Join(root, "sub", "main.slopp"))
	if code != 0 || out != "cwd\nimported\n" {
		t.Errorf("scope base: code=%d out=%q err=%q", code, out, errs)
	}
	// A folder scope need not exist yet; the header and --caps both accept it.
	code, out, errs = runCLIEnv(t, "none", "--caps=print,fs.load:newdir", filepath.Join(root, "sub", "missing.slopp"))
	if code != 0 || out != "1\n" {
		t.Errorf("missing dir scope: code=%d out=%q err=%q", code, out, errs)
	}
}
