package slopp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConstructorNamingCheck(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	bad := write("bad.slopp", "Parser = 1\n")
	if code, _, errs := cli("check", bad); code != 1 || !strings.Contains(errs, "UpperCamelCase") {
		t.Errorf("non-function constructor: %d %q", code, errs)
	}
	good := write("good.slopp", "Parser = cfg -> {parse: s -> s}\n")
	if code, out, errs := cli("check", good); code != 0 || out != good+": ok\n" || strings.Contains(errs, "warning") {
		t.Errorf("constructor: %d %q %q", code, out, errs)
	}
	block := write("block.slopp", "Parser = cfg -> {\n  n = 1\n  {parse: s -> s}\n}\n")
	if code, out, errs := cli("check", block); code != 0 || out != block+": ok\n" || strings.Contains(errs, "warning") {
		t.Errorf("block constructor: %d %q %q", code, out, errs)
	}
	suffix := write("suffix.slopp", "Parser? = cfg -> {parse: s -> s}\n")
	if code, _, errs := cli("check", suffix); code != 1 || !strings.Contains(errs, "can't end in ? or !") {
		t.Errorf("constructor suffix: %d %q", code, errs)
	}
}
