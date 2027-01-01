package slopp

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// runFmt is `slopp fmt [--check|--diff] [path...]`: formats *.slopp files
// in place (folders: every *.slopp file under them; default "."), or
// standard input to standard output with "-". --check lists the files
// that would change and exits 1 if any would; --diff shows the changes.
func runFmt(paths []string, check, diff bool, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(paths) == 0 {
		paths = []string{"."}
	}
	if len(paths) == 1 && paths[0] == "-" {
		b, err := io.ReadAll(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "slopp fmt: %v\n", err)
			return 1
		}
		out, err := Format(string(b))
		if err != nil {
			fmt.Fprintf(stderr, "<stdin>: %v\n", err)
			return 1
		}
		switch {
		case check && out != string(b):
			fmt.Fprintln(stdout, "<stdin>")
			return 1
		case check:
			return 0
		case diff:
			fmt.Fprint(stdout, lineDiff("<stdin>", string(b), out))
			return 0
		}
		fmt.Fprint(stdout, out)
		return 0
	}
	files, err := findFiles(paths, ".slopp")
	if err != nil {
		fmt.Fprintf(stderr, "slopp fmt: %v\n", err)
		return 1
	}
	if len(files) == 0 {
		fmt.Fprintf(stderr, "slopp fmt: no *.slopp files in %s\n", strings.Join(paths, ", "))
		return 1
	}
	code := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			fmt.Fprintf(stderr, "slopp fmt: %v\n", err)
			code = 1
			continue
		}
		src := string(b)
		out, err := Format(src)
		if err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", f, err)
			code = 1
			continue
		}
		if out == src {
			continue
		}
		switch {
		case check:
			fmt.Fprintln(stdout, f)
			code = 1
		case diff:
			fmt.Fprint(stdout, lineDiff(f, src, out))
		default:
			st, err := os.Stat(f)
			if err == nil {
				err = os.WriteFile(f, []byte(out), st.Mode().Perm())
			}
			if err != nil {
				fmt.Fprintf(stderr, "slopp fmt: %v\n", err)
				code = 1
				continue
			}
			fmt.Fprintf(stdout, "formatted %s\n", f)
		}
	}
	return code
}

// lineDiff is a unified diff of a and b with 2 lines of context.
func lineDiff(name, a, b string) string {
	x := strings.SplitAfter(a, "\n")
	y := strings.SplitAfter(b, "\n")
	if x[len(x)-1] == "" {
		x = x[:len(x)-1]
	}
	if y[len(y)-1] == "" {
		y = y[:len(y)-1]
	}
	// lcs[i][j]: the longest common subsequence of x[i:] and y[j:]
	lcs := make([][]int, len(x)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(y)+1)
	}
	for i := len(x) - 1; i >= 0; i-- {
		for j := len(y) - 1; j >= 0; j-- {
			if x[i] == y[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	type op struct {
		kind byte // ' ', '-', '+'
		text string
		ai   int // line in a (from 0) before which this op sits
		bi   int
	}
	var ops []op
	i, j := 0, 0
	for i < len(x) || j < len(y) {
		switch {
		case i < len(x) && j < len(y) && x[i] == y[j]:
			ops = append(ops, op{' ', x[i], i, j})
			i++
			j++
		case i < len(x) && (j == len(y) || lcs[i+1][j] >= lcs[i][j+1]):
			ops = append(ops, op{'-', x[i], i, j})
			i++
		default:
			ops = append(ops, op{'+', y[j], i, j})
			j++
		}
	}
	const ctx = 2
	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s (formatted)\n", name, name)
	for k := 0; k < len(ops); {
		if ops[k].kind == ' ' {
			k++
			continue
		}
		start := max(k-ctx, 0)
		end := k
		for end < len(ops) {
			if ops[end].kind != ' ' {
				end++
				continue
			}
			run := end
			for run < len(ops) && ops[run].kind == ' ' {
				run++
			}
			if run-end > 2*ctx || run == len(ops) {
				end = min(end+ctx, len(ops))
				break
			}
			end = run
		}
		na, nb := 0, 0
		for _, o := range ops[start:end] {
			if o.kind != '+' {
				na++
			}
			if o.kind != '-' {
				nb++
			}
		}
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", ops[start].ai+1, na, ops[start].bi+1, nb)
		for _, o := range ops[start:end] {
			t := o.text
			if !strings.HasSuffix(t, "\n") {
				t += "\n"
			}
			out.WriteString(string(o.kind) + t)
		}
		k = end
	}
	return out.String()
}
