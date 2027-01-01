package slopp

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestBuiltinsDocExamples runs every example in the BUILTINS.md tables
// (rows of the form | function | what | `example` | `result` |) under the
// safe profile and checks the printed result, so the docs can't drift.
func TestBuiltinsDocExamples(t *testing.T) {
	checkDocExamples(t, "docs/BUILTINS.md", 50, func(string) string { return "" })
}

// TestStdlibDocExamples does the same for STDLIB.md: each example runs
// after importing the module of its "## `std:name`" section.
func TestStdlibDocExamples(t *testing.T) {
	checkDocExamples(t, "docs/STDLIB.md", 40, func(section string) string {
		m := regexp.MustCompile("^## `std:([a-z]+)`").FindStringSubmatch(section)
		if m == nil {
			return ""
		}
		if m[1] == "collections" || m[1] == "strings" {
			return "{ ... } = @import(\"std:" + m[1] + "\")\n"
		}
		return m[1] + " = @import(\"std:" + m[1] + "\")\n"
	})
}

func checkDocExamples(t *testing.T, file string, min int, prelude func(section string) string) {
	doc, err := os.ReadFile(filepath.Join("..", "..", file))
	if err != nil {
		t.Skip(file+" not found:", err)
	}
	cellSplit := regexp.MustCompile(`(?:^|[^\\])\|`)
	type ex struct{ pre, code, want string }
	var exs []ex
	section := ""
	for _, line := range strings.Split(string(doc), "\n") {
		if strings.HasPrefix(line, "## ") {
			section = line
		}
		if !strings.HasPrefix(line, "|") {
			continue
		}
		// Split on unescaped pipes, keeping each cell's text.
		var cells []string
		last := 0
		for _, m := range cellSplit.FindAllStringIndex(line, -1) {
			end := m[1] - 1
			cells = append(cells, line[last:end])
			last = m[1]
		}
		cells = append(cells, line[last:])
		if len(cells) < 6 {
			continue
		}
		code, want := strings.TrimSpace(cells[3]), strings.TrimSpace(cells[4])
		if !strings.HasPrefix(code, "`") || !strings.HasPrefix(want, "`") {
			continue
		}
		unq := func(s string) string { return strings.ReplaceAll(strings.Trim(s, "`"), `\|`, "|") }
		exs = append(exs, ex{prelude(section), unq(code), unq(want)})
	}
	if len(exs) < min {
		t.Fatalf("found only %d examples; has the table format changed?", len(exs))
	}
	for _, e := range exs {
		dir := t.TempDir()
		p := filepath.Join(dir, "ex.slopp")
		os.WriteFile(p, []byte(e.pre+"@print("+e.code+")\n"), 0o644)
		var out, errb bytes.Buffer
		code := Main("safe", []string{p}, strings.NewReader(""), &out, &errb)
		got := strings.TrimSuffix(out.String(), "\n")
		if code != 0 || got != e.want {
			t.Errorf("%s\n  want %s\n  got  %s (exit %d) %s", e.code, e.want, got, code, errb.String())
		}
	}
	t.Logf("%d examples checked", len(exs))
}

// TestCheatsheetExamples runs the CHEATSHEET.md code blocks under the safe
// profile. Each line that prints and has a "# comment" must print a line
// the comment starts with. Blocks that serve are only checked.
func TestCheatsheetExamples(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "CHEATSHEET.md"))
	if err != nil {
		t.Skip("docs/CHEATSHEET.md not found:", err)
	}
	blocks := regexp.MustCompile("(?s)```elixir\n(.*?)```").FindAllStringSubmatch(string(doc), -1)
	if len(blocks) < 4 {
		t.Fatalf("only %d code blocks", len(blocks))
	}
	dir := t.TempDir()
	for i, b := range blocks {
		src := b[1]
		path := filepath.Join(dir, "block.slopp")
		os.WriteFile(path, []byte(src), 0o644)
		if strings.Contains(src, `@import("./`) || strings.Contains(src, "@fs.") || strings.Contains(src, "@http.") { // examples that need files/hosts
			if _, err := Parse(src); err != nil {
				t.Errorf("block %d: %v", i, err)
			}
			continue
		}
		if strings.Contains(src, "@http.serve") {
			if code, out, errs := cli("--caps=http.serve:8080", "check", path); code != 0 || strings.Contains(errs, "warning") {
				t.Errorf("block %d: check: %d %q %q", i, code, out, errs)
			}
			continue
		}
		code, out, errs := cli("--profile=safe", path)
		if code != 0 {
			t.Errorf("block %d: exit %d: %s", i, code, errs)
			continue
		}
		var want []string
		for _, l := range strings.Split(src, "\n") {
			if c := strings.Index(l, "# "); c > 0 && strings.Contains(l[:c], "@print") {
				want = append(want, strings.TrimSpace(l[c+2:]))
			}
		}
		got := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
		if len(got) != len(want) {
			t.Errorf("block %d: %d lines printed, %d commented:\n%s", i, len(got), len(want), out)
			continue
		}
		for j := range got {
			if !strings.HasPrefix(want[j], got[j]) {
				t.Errorf("block %d: printed %q, comment says %q", i, got[j], want[j])
			}
		}
	}
}

// The Slopp examples in the user docs are formatted the way slopp fmt
// formats them (blocks nested in lists, and examples of mistakes that
// don't parse, are left out).
func TestDocExamplesFormatted(t *testing.T) {
	block := regexp.MustCompile("(?sm)^```elixir\n(.*?)^```")
	n := 0
	for _, f := range []string{"README.md", "docs/CHEATSHEET.md", "docs/BUILTINS.md", "docs/STDLIB.md", "docs/CAPABILITIES.md", "docs/CLI.md"} {
		doc, err := os.ReadFile(filepath.Join("..", "..", f))
		if err != nil {
			if os.IsNotExist(err) && f != "README.md" {
				continue // optional user doc not present in this repo
			}
			t.Fatal(err)
		}
		for _, m := range block.FindAllStringSubmatch(string(doc), -1) {
			if _, err := Parse(m[1]); err != nil {
				continue
			}
			n++
			if out, err := Format(m[1]); err != nil || out != m[1] {
				t.Errorf("%s: not formatted (slopp fmt -):\n%s", f, lineDiff("example", m[1], out))
			}
		}
	}
	if n < 10 {
		t.Errorf("only %d examples", n)
	}
}
