package slopp

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Version of the slopp binary.
var Version = "0.3.0-draft"

// Budgets used by the CLI (script and REPL; the REPL resets per entry).
const (
	DefaultMaxSteps = 10_000_000
	DefaultMaxDepth = 10_000
)

const usage = `usage:
  slopp [flags] <script.slopp> [args...]   run a script
  slopp [flags] -e '<code>' [args...]     run code given on the command line
  slopp [flags] repl                      interactive prompt
  slopp [flags] check <file.slopp>...      check files without running them
  slopp tree <script.slopp>                print the static import graph (never fetches)
  slopp update <script.slopp> [<src>@<ref>] re-resolve slopp.lock entries next to the script
  slopp [flags] test [path...] [--run=x]  run the *.test.slopp files under path (default .)
  slopp fmt [--check|--diff] [path...]    format *.slopp files in place (default .; - for stdin)
  slopp [flags] caps [--file=<path>]      print the resolved capability table
  slopp caps --available                 list every capability this slopp supports
  slopp --conformance [dir] [--claim=<tokens>] run this implementation's conformance suite (default: embedded; default claim: all families, subfeatures and host features this build supports; bare tokens, --claim= runs core only)
  slopp --version

flags:
  --max-steps=N                       step budget for this run (0 = unlimited; default 10000000)
  --profile=<none|safe|sandbox|shell>  starting capability table (default
                                       for this build: see --version)
  --caps=<name[:scope],...>            grant capabilities (fs.* and import
                                       need a directory, http.request a
                                       host[:port], env a variable name)
  --no-caps=<name[:scope],...>         deny capabilities (always wins)
  --caps-file=<path>                   apply a caps file (repeatable)
  --import-root=<dir>                  where bare import names load from
                                       (@import("textlib") -> <dir>/textlib.slopp)
  --import-caps=<all|safe|none>        what imports get without a table
                                       (default all: the importer's table)
  --locked                             never write slopp.lock; fail on a remote
                                       import that isn't pinned in it
  --access-log                         while serving, log each request
  --log=plain                          while serving, no [r12] line prefixes
  --serve-requests=<file>              test a server: send it the requests in file
`

// Main is the CLI entry point. profile is the default profile
// (none/sandbox/shell). It returns the process exit code.
func Main(profile string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return mainWith(profile, args, stdin, stdout, stderr, false)
}

func mainWith(profile string, args []string, stdin io.Reader, stdout, stderr io.Writer, allowTestHeaders bool) int {
	var fl CapFlags
	var opts runOpts
	opts.maxSteps = -1
	opts.allowTestHeaders = allowTestHeaders
	var positional, scriptArgs []string
	var capsFile string
	hasCapsFile, test, version, available := false, false, false, false
	evalCode, hasEval := "", false
	profileSet, runFilter := false, ""
	var claim []string
	claimSet := false
	addClaim := func(s string) {
		claimSet = true
		if claim == nil {
			claim = []string{}
		}
		claim = append(claim, strings.Fields(strings.ReplaceAll(s, ",", " "))...)
	}
	fmtCheck, fmtDiff := false, false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if hasEval || (len(positional) == 1 && positional[0] != "caps" && positional[0] != "repl" && positional[0] != "check" && positional[0] != "test" && positional[0] != "fmt" && positional[0] != "update" && positional[0] != "tree" && !test) {
			scriptArgs = args[i:]
			break
		}
		switch {
		case a == "-e" || a == "--eval":
			if i+1 >= len(args) {
				fmt.Fprintf(stderr, "slopp: %s needs the code to run\n%s", a, usage)
				return 2
			}
			evalCode, hasEval = args[i+1], true
			i++
		case strings.HasPrefix(a, "--eval="):
			evalCode, hasEval = strings.TrimPrefix(a, "--eval="), true
		case a == "--version":
			version = true
		case a == "--conformance":
			test = true
		case strings.HasPrefix(a, "--claim="):
			addClaim(strings.TrimPrefix(a, "--claim="))
		case a == "--claim":
			if i+1 >= len(args) {
				fmt.Fprintf(stderr, "slopp: --claim needs a list of families\n")
				return 2
			}
			addClaim(args[i+1])
			i++
		case a == "--test":
			fmt.Fprintf(stderr, "slopp: --test is now --conformance; to run your own *.test.slopp files, use slopp test\n")
			return 2
		case a == "-h" || a == "--help":
			fmt.Fprint(stdout, usage)
			return 0
		case strings.HasPrefix(a, "--profile="):
			profile, profileSet = strings.TrimPrefix(a, "--profile="), true
		case strings.HasPrefix(a, "--max-steps="):
			n, err := strconv.Atoi(strings.TrimPrefix(a, "--max-steps="))
			if err != nil || n < 0 {
				fmt.Fprintf(stderr, "slopp: --max-steps needs a whole number of 0 or more\n")
				return 2
			}
			opts.maxSteps = n
		case a == "--check" && len(positional) >= 1 && positional[0] == "fmt":
			fmtCheck = true
		case a == "--diff" && len(positional) >= 1 && positional[0] == "fmt":
			fmtDiff = true
		case strings.HasPrefix(a, "--run=") && len(positional) >= 1 && positional[0] == "test":
			runFilter = strings.TrimPrefix(a, "--run=")
		case strings.HasPrefix(a, "--caps="):
			fl.Allow = append(fl.Allow, strings.TrimPrefix(a, "--caps="))
		case strings.HasPrefix(a, "--no-caps="):
			fl.Deny = append(fl.Deny, strings.TrimPrefix(a, "--no-caps="))
		case a == "--locked":
			opts.locked = true
		case strings.HasPrefix(a, "--import-root="):
			opts.importRoot = strings.TrimPrefix(a, "--import-root=")
		case strings.HasPrefix(a, "--import-caps="):
			opts.importCaps = strings.TrimPrefix(a, "--import-caps=")
			if opts.importCaps != ImportCapsAll && opts.importCaps != ImportCapsSafe && opts.importCaps != ImportCapsNone {
				fmt.Fprintf(stderr, "slopp: --import-caps must be all, safe or none, got %q\n", opts.importCaps)
				return 2
			}
		case a == "--log=plain":
			opts.plainLog = true
		case a == "--access-log":
			opts.accessLog = true
		case strings.HasPrefix(a, "--serve-requests="):
			opts.serveRequests = strings.TrimPrefix(a, "--serve-requests=")
		case strings.HasPrefix(a, "--caps-file="):
			fl.CapsFiles = append(fl.CapsFiles, strings.TrimPrefix(a, "--caps-file="))
		case a == "--available" && len(positional) == 1 && positional[0] == "caps":
			available = true
		case strings.HasPrefix(a, "--file=") && len(positional) == 1 && positional[0] == "caps":
			capsFile, hasCapsFile = strings.TrimPrefix(a, "--file="), true
		case strings.HasPrefix(a, "-") && a != "-":
			fmt.Fprintf(stderr, "slopp: unknown flag %s\n%s", a, usage)
			return 2
		default:
			positional = append(positional, a)
		}
	}
	if version {
		fmt.Fprintf(stdout, "slopp %s (default profile %s)\n", Version, profileName(profile))
		return 0
	}
	if test {
		if len(positional) > 1 {
			fmt.Fprintf(stderr, "slopp: --conformance takes at most one directory\n%s", usage)
			return 2
		}
		dir := ""
		if len(positional) == 1 {
			dir = positional[0]
		}
		if claimSet && claim == nil {
			claim = []string{}
		}
		if claimSet {
			if err := ValidateClaim(claim); err != nil {
				fmt.Fprintf(stderr, "slopp: --claim: %v\n", err)
				return 2
			}
		}
		var runClaim []string
		if claimSet {
			runClaim = claim
		}
		if RunConformanceClaim(dir, stdout, runClaim) {
			return 0
		}
		return 1
	}
	if opts.importRoot != "" {
		root, err := filepath.Abs(opts.importRoot)
		if err == nil {
			root, err = filepath.EvalSymlinks(root)
		}
		if st, serr := os.Stat(root); err != nil || serr != nil || !st.IsDir() {
			fmt.Fprintf(stderr, "slopp: --import-root %s is not a directory\n", opts.importRoot)
			return 2
		}
		opts.importRoot = root
		fl.Base = append(fl.Base, "import:"+root) // --no-caps=import still removes it
	}
	if hasEval {
		if len(positional) > 0 {
			fmt.Fprintf(stderr, "slopp: -e can't be combined with %s\n%s", positional[0], usage)
			return 2
		}
		table, err := ResolveCaps(profile, fl)
		if err != nil {
			fmt.Fprintf(stderr, "slopp: %v\n", err)
			return 2
		}
		return runEval(evalCode, scriptArgs, table, opts, stdin, stdout, stderr)
	}
	if len(positional) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	if available {
		if hasCapsFile || len(positional) > 1 {
			fmt.Fprintf(stderr, "slopp: caps --available takes no other arguments\n%s", usage)
			return 2
		}
		for _, l := range AvailableLines() {
			fmt.Fprintln(stdout, l)
		}
		return 0
	}
	if positional[0] == "fmt" {
		if fmtCheck && fmtDiff {
			fmt.Fprintf(stderr, "slopp: fmt takes --check or --diff, not both\n%s", usage)
			return 2
		}
		return runFmt(positional[1:], fmtCheck, fmtDiff, stdin, stdout, stderr)
	}
	if hasCapsFile {
		fl.CapsFiles = append(fl.CapsFiles, capsFile)
	}
	if positional[0] == "test" {
		// Tests get the safe profile (nothing outside the script) and
		// imports from here; fakes passed to @import stand in for the
		// rest unless --caps or --profile adds it.
		if !profileSet {
			profile = "safe"
		}
		fl.Base = append(fl.Base, testGrants(positional[1:])...)
	}
	if positional[0] == "repl" {
		// @exit is how you leave the REPL with a code; caps files and
		// --no-caps=exit can still remove it.
		fl.Base = append(fl.Base, "exit")
	}
	table, err := ResolveCaps(profile, fl)
	if err != nil {
		fmt.Fprintf(stderr, "slopp: %v\n", err)
		return 2
	}
	switch positional[0] {
	case "tree":
		return runTree(positional[1:], stdout, stderr)
	case "update":
		return runUpdate(positional[1:], stdout, stderr)
	case "caps":
		for _, l := range table.Lines() {
			fmt.Fprintln(stdout, l)
		}
		return 0
	case "check":
		if len(positional) < 2 {
			fmt.Fprintf(stderr, "slopp: check needs a file to check\n%s", usage)
			return 2
		}
		return checkFiles(positional[1:], table, opts, stdout, stderr)
	case "test":
		paths := positional[1:]
		if len(paths) == 0 {
			paths = []string{"."}
		}
		return runTests(paths, runFilter, table, opts, stdin, stdout, stderr)
	case "repl":
		if len(positional) > 1 {
			fmt.Fprintf(stderr, "slopp: unexpected argument %s\n%s", positional[1], usage)
			return 2
		}
		it, caps, err := newCLIInterp(table, opts, stdin, stdout, stderr)
		if err != nil {
			fmt.Fprintf(stderr, "slopp: %v\n", err)
			return 2
		}
		return RunREPL(it, caps, table.Lines(), stdin, stdout, stderr)
	}
	return runScript(positional[0], scriptArgs, table, opts, stdin, stdout, stderr)
}

// runOpts are the CLI settings for imports.
type runOpts struct {
	importRoot       string
	importCaps       string
	locked           bool
	plainLog         bool
	accessLog        bool
	serveRequests    string
	maxSteps         int // -1 = default, 0 = unlimited
	allowTestHeaders bool
}

func profileName(p string) string {
	if p == "" {
		return "safe"
	}
	return p
}

func runScript(path string, args []string, table CapTable, opts runOpts, stdin io.Reader, stdout, stderr io.Writer) int {
	src, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(stderr, "slopp: %v\n", err)
		return 2
	}
	body, table, herr := entryTable(string(src), path, table, opts.allowTestHeaders)
	if herr != nil {
		return reportRunError(path, herr, stderr)
	}
	it, caps, err := newCLIInterp(table, opts, stdin, stdout, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "slopp: %v\n", err)
		return 2
	}
	it.Args = args
	_, err = it.RunSource(body, caps, path)
	if err != nil {
		return reportRunError(path, err, stderr)
	}
	return afterRun(it, path, stderr)
}

// afterRun serves: in fixture mode it sends the requests file to the
// server; otherwise it keeps running while any server is.
func afterRun(it *Interp, path string, stderr io.Writer) int {
	rc := 0
	if it.ServeRequests != "" {
		if err := it.RunServeRequests(it.ServeRequests); err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", path, err)
			rc = 1
		}
	} else {
		rc = it.WaitServers()
	}
	if serr := it.finishStreams(rc == 0); serr != nil {
		fmt.Fprintf(stderr, "%s: %v\n", path, serr)
		if rc == 0 {
			rc = 1
		}
	}
	if rc == 0 {
		if perr := it.procErrors(); perr != nil {
			fmt.Fprintf(stderr, "%s: %v\n", path, perr)
			rc = 1
		}
	}
	it.cleanupTempDirs()
	return rc
}

// runEval runs -e code like a script and prints its last value like the
// REPL (not when it's nil).
func runEval(code string, args []string, table CapTable, opts runOpts, stdin io.Reader, stdout, stderr io.Writer) int {
	body, table, herr := entryTable(code, "", table, opts.allowTestHeaders)
	if herr != nil {
		return reportRunError("-e", herr, stderr)
	}
	it, caps, err := newCLIInterp(table, opts, stdin, stdout, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "slopp: %v\n", err)
		return 2
	}
	it.Args = args
	v, err := it.RunSource(body, caps, "")
	if err != nil {
		return reportRunError("-e", err, stderr)
	}
	if _, isNil := v.(VNil); !isNil && v != nil {
		fmt.Fprintln(stdout, ToString(v))
	}
	return afterRun(it, "-e", stderr)
}

// reportRunError prints a run's error and returns the exit code.
func reportRunError(path string, err error, stderr io.Writer) int {
	if err == nil {
		return 0
	}
	var ex *ExitError
	if errors.As(err, &ex) {
		return ex.Code
	}
	var stop *StopError
	if errors.As(err, &stop) {
		fmt.Fprintf(stderr, "%s: %s\n", path, stop.Error())
		return 1
	}
	fmt.Fprintf(stderr, "%s: %v\n", path, err)
	return 1
}

// newCLIInterp builds an interpreter with the CLI's budgets, I/O and the
// granted capabilities. If debug.* markers are granted, it also installs a
// minimal host debugger that reports the signals on stderr.
func newCLIInterp(table CapTable, opts runOpts, stdin io.Reader, stdout, stderr io.Writer) (*Interp, map[string]Value, error) {
	maxSteps := DefaultMaxSteps
	if opts.maxSteps >= 0 {
		maxSteps = opts.maxSteps
	}
	it := NewInterp(maxSteps, DefaultMaxDepth)
	it.ImportRoot, it.ImportCaps, it.SleepInterrupt = opts.importRoot, opts.importCaps, true
	it.shared.locked = opts.locked
	it.Out = func(s string) { fmt.Fprintln(stdout, s) }
	it.RawOut = func(s string) { fmt.Fprint(stdout, s) }
	it.ErrOut = func(s string) { fmt.Fprintln(stderr, s) }
	it.RawErr = func(s string) { fmt.Fprint(stderr, s) }
	it.Log = func(s string) { fmt.Fprintln(stderr, s) }
	it.PlainLog, it.AccessLog, it.ServeRequests = opts.plainLog, opts.accessLog, opts.serveRequests
	it.In = bufio.NewReader(stdin)
	caps, err := table.Build(it)
	if err != nil {
		return nil, nil, err
	}
	installCLIDebugger(it, stdin, stdout, stderr)
	return it, caps, nil
}

// installCLIDebugger makes a pause (@debug.pause or a breakpoint) open the
// debug prompt.
func installCLIDebugger(it *Interp, stdin io.Reader, stdout, stderr io.Writer) {
	it.OnPause = func(p *Pause) { debugPrompt(p, stdin, stdout, stderr) }
}

const debugHelp = `debug prompt: type an expression to see its value in the selected frame
  :frame n       select frame n (0 = where the script paused)
  :continue, :c  run on, to the next breakpoint or the end (also :q, or end of input)
  :help          this text
`

// debugPrompt reads expressions until :continue. On a terminal it edits
// lines like the REPL; otherwise it reads lines from stdin (P21).
func debugPrompt(p *Pause, stdin io.Reader, stdout, stderr io.Writer) {
	var src lineSource
	if ed, ok := newLineEditor(stdin, stdout); ok {
		defer ed.close()
		src = ed
	} else {
		src = plainLines{p.It.In}
	}
	where := p.Frames[0]
	fmt.Fprintf(stderr, "[debug] %s at line %d in %s; :help for commands\n", p.Kind, where.Line, where.Func)
	frame := 0
	for {
		line, err := src.readLine(fmt.Sprintf("debug %d> ", frame))
		if err == errCancelled {
			continue
		}
		line = strings.TrimSpace(line)
		switch {
		case line == ":c" || line == ":continue" || line == ":q":
			return
		case line == ":help":
			fmt.Fprint(stderr, debugHelp)
		case strings.HasPrefix(line, ":frame"):
			var n int
			if _, e := fmt.Sscanf(strings.TrimPrefix(line, ":frame"), "%d", &n); e != nil || n < 0 || n >= len(p.Frames) {
				fmt.Fprintf(stderr, "frames are 0 to %d:\n", len(p.Frames)-1)
				for i, f := range p.Frames {
					fmt.Fprintln(stderr, "  "+FormatFrame(i, f))
				}
			} else {
				frame = n
			}
		case strings.HasPrefix(line, ":"):
			fmt.Fprintf(stderr, "unknown command %s; :help lists them\n", line)
		case line != "":
			v, e := p.Eval(line, frame)
			switch {
			case e != nil:
				fmt.Fprintln(stderr, e)
			case v != nil:
				if f, ok := v.(*VFailure); ok {
					fmt.Fprintln(stdout, "Error("+f.Msg+")")
				} else if _, isNil := v.(VNil); !isNil {
					fmt.Fprintln(stdout, ToString(v))
				}
			}
		}
		if err != nil {
			return // end of input: continue
		}
	}
}
