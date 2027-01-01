package slopp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Test files are named *.test.slopp. Each one's last line is a record of
// named tests: {"name": () -> expect(...), ...}. `slopp test` runs every
// test on its own and reports each by name.
const testSuffix = ".test.slopp"

// findTestFiles lists the *.test.slopp files under paths (files or
// directories; hidden directories and node_modules are skipped), sorted.
func findTestFiles(paths []string) ([]string, error) { return findFiles(paths, testSuffix) }

// findFiles lists the files given and the files ending in suffix under
// the folders given, skipping hidden folders and node_modules.
func findFiles(paths []string, suffix string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !st.IsDir() {
			add(p)
			continue
		}
		err = filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := d.Name()
			if d.IsDir() && path != p && (strings.HasPrefix(name, ".") || name == "node_modules") {
				return filepath.SkipDir
			}
			if !d.IsDir() && strings.HasSuffix(name, suffix) {
				add(path)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(out)
	return out, nil
}

// testGrants are added to the safe profile for tests: importing from the
// current directory and the paths given. Capabilities that reach outside
// come from fakes passed to @import, or from --caps.
func testGrants(paths []string) []string {
	var grants []string
	dirs := append([]string{"."}, paths...)
	for _, d := range dirs {
		if st, err := os.Stat(d); err == nil && !st.IsDir() {
			d = filepath.Dir(d)
		}
		if abs, err := filepath.Abs(d); err == nil {
			grants = append(grants, "import:"+abs)
		}
	}
	return grants
}

type testCounts struct{ passed, failed, broken int }

func runTests(paths []string, filter string, table CapTable, opts runOpts, stdin io.Reader, stdout, stderr io.Writer) int {
	files, err := findTestFiles(paths)
	if err != nil {
		fmt.Fprintf(stderr, "slopp: %v\n", err)
		return 2
	}
	if len(files) == 0 {
		fmt.Fprintf(stderr, "slopp: no %s files in %s\n", "*"+testSuffix, strings.Join(paths, ", "))
		return 1
	}
	var c testCounts
	ran := 0
	for _, f := range files {
		if runTestFile(f, filter, table, opts, stdin, stdout, &c) {
			ran++
		}
	}
	total := c.passed + c.failed
	if total == 0 && c.broken == 0 {
		fmt.Fprintf(stdout, "no tests match %q\n", filter)
		return 1
	}
	summary := fmt.Sprintf("%s in %s: %d passed", plural(total, "test"), plural(ran, "file"), c.passed)
	if c.failed > 0 {
		summary += fmt.Sprintf(", %d failed", c.failed)
	}
	if c.broken > 0 {
		summary += fmt.Sprintf(", %s didn't load", plural(c.broken, "file"))
	}
	fmt.Fprintln(stdout, summary)
	if c.failed > 0 || c.broken > 0 {
		return 1
	}
	return 0
}

// runTestFile runs one file's tests and reports whether it printed anything.
func runTestFile(path, filter string, table CapTable, opts runOpts, stdin io.Reader, stdout io.Writer, c *testCounts) bool {
	broken := func(msg string) bool {
		fmt.Fprintf(stdout, "%s\n  FAIL  the file didn't load\n%s\n", path, indentBy(msg, "        "))
		c.broken++
		return true
	}
	src, err := os.ReadFile(path)
	if err != nil {
		return broken(err.Error())
	}
	body, table, herr := entryTable(string(src), path, table, false)
	if herr != nil {
		return broken(herr.Error())
	}
	it, caps, err := newCLIInterp(table, opts, stdin, stdout, stdout)
	if err != nil {
		return broken(err.Error())
	}
	v, err := it.RunSource(body, caps, path)
	if err != nil {
		return broken(testErrText(err))
	}
	tests, ok := v.(*VRecord)
	if !ok {
		return broken(fmt.Sprintf("a test file ends with a record of tests, like {\"adds up\": () -> expect(sum([1, 2]), 3)}; this one ends with %s", article(v)))
	}
	printed := false
	tests.each(func(name string, t Value) {
		if filter != "" && !strings.Contains(name, filter) {
			return
		}
		if !printed {
			fmt.Fprintln(stdout, path)
			printed = true
		}
		msg := runOneTest(it, t)
		if msg == "" {
			c.passed++
			fmt.Fprintf(stdout, "  ok    %s\n", name)
			return
		}
		c.failed++
		fmt.Fprintf(stdout, "  FAIL  %s\n%s\n", name, indentBy(msg, "        "))
	})
	return printed
}

// runOneTest calls a test function and returns "" when it passed, or why
// it failed.
func runOneTest(it *Interp, t Value) string {
	fn, ok := t.(*VFunc)
	if !ok {
		return fmt.Sprintf("a test is a function with no parameters, () -> ...; this is %s", article(t))
	}
	if lo, _ := fn.Arity(); lo > 0 {
		return "a test takes no parameters: write () -> ..."
	}
	it.ResetBudgets()
	r, err := it.CallFunction(context.Background(), fn)
	if err != nil {
		return testErrText(err)
	}
	if f, failed := r.(*VFailure); failed {
		return renderTestFailure(f)
	}
	return ""
}

// renderTestFailure is the failure with its location and call stack,
// without the runner's own call (line 0).
func renderTestFailure(f *VFailure) string {
	g := *f
	g.Stack = nil
	for _, fr := range f.Stack {
		if fr.Line > 0 {
			g.Stack = append(g.Stack, fr)
		}
	}
	return strings.TrimPrefix(g.Render(), "error: ")
}

func testErrText(err error) string {
	var ex *ExitError
	if errors.As(err, &ex) {
		return fmt.Sprintf("the test called @exit(%d)", ex.Code)
	}
	var stop *StopError
	if errors.As(err, &stop) {
		return renderTestFailure(stop.F)
	}
	return err.Error()
}

func indentBy(s, pad string) string {
	return pad + strings.ReplaceAll(s, "\n", "\n"+pad)
}
