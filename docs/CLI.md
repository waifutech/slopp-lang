# Slopp command line

Back to the [README](../README.md) · [Capabilities](CAPABILITIES.md) · [Built-ins](BUILTINS.md) · [Standard library](STDLIB.md) · [Specification](../SPEC.md)

The command line is the optional `host:cli` host feature. A conforming implementation may be core-only through an embedding API; one that exposes a CLI may offer fewer commands and flags and reports the ones it lacks as usage errors. The normative CLI contract is [spec/host/cli.md](../spec/host/cli.md); profiles and capability resolution are in [SPEC.md](../SPEC.md) §9. Related host features are `host:repl`, `host:fmt` ([spec/host/fmt.md](../spec/host/fmt.md)) and `host:import` (filesystem and remote imports, `slopp.lock`).

## Building the reference CLI

The Go reference implementation builds the `slopp` binary from `impl/slopp` (Go 1.22 or newer):

```sh
cd impl/slopp
go build -o slopp ./cmd/slopp                                    # default profile: safe
go build -ldflags "-X main.profile=shell" -o slopp ./cmd/slopp   # default profile: shell
```

The default profile is fixed when the binary is built: `safe` for a plain build, `shell` for the official installer, which trades a stricter default for a first script that can run commands. `slopp --version` prints the version and default profile. Reference build and platform details are in [reference/GO.md](../reference/GO.md).

## Commands

| Command | What it does |
| --- | --- |
| `slopp [flags] script.slopp [args...]` | run a script; words after the script name reach it through `@args()` |
| `slopp [flags] -e 'code' [args...]`, `slopp [flags] --eval='code' [args...]` | run code and print the last expression's value |
| `slopp [flags] repl` | interactive prompt |
| `slopp [flags] check file.slopp...` | check files without running them ([Checking without running](#checking-without-running)) |
| `slopp tree script.slopp` | print the static import graph: `#: needs` headers, remote specs, each import's table and lock state; never fetches |
| `slopp update script.slopp [source@ref]` | re-resolve remote imports in `slopp.lock` next to the script (all, or one) |
| `slopp [flags] test [path...] [--run=text]` | run the tests in `*.test.slopp` files ([Tests](#tests)) |
| `slopp fmt [--check\|--diff] [path...]` | lay out `*.slopp` files in the standard style ([Formatting](#formatting)) |
| `slopp --conformance [dir] [--claim=<list>]` | run the conformance suite in `dir`, or the copy built into the binary ([Conformance suite](#conformance-suite)) |
| `slopp caps [--file=<path>]` | show which capabilities the flags would grant |
| `slopp caps --available` | list every capability this binary supports, with its scope syntax |
| `slopp --version` | version and default profile |
| `slopp -h`, `slopp --help` | usage; exits 0 |

`slopp caps --file=<path>` applies a caps file to the same view. `slopp caps --available` lists the binary's capability families and scopes; capabilities of absent families are not listed.

## Flags

Flags go before the script name; anything after it belongs to the script.

| Flag | Meaning |
| --- | --- |
| `--profile=none\|safe\|sandbox\|shell` | starting set of capabilities; see [Capabilities](CAPABILITIES.md#profiles) |
| `--caps=name[:scope],...` | grant more capabilities |
| `--no-caps=name[:scope],...` | take capabilities away; always wins |
| `--caps-file=<path>` | apply a caps file; repeatable |
| `--import-root=<dir>` | root for bare import names: `@import("textlib")` loads `<dir>/textlib.slopp`; also grants `import:<dir>`, which `--no-caps=import` still removes |
| `--import-caps=all\|safe\|none` | capabilities an import gets by default when no table is passed: all (default), only `safe`-profile ones, or none |
| `--locked` | never write `slopp.lock`; fail on a remote import not pinned in it, so CI runs exactly the commits under review |
| `--max-steps=<n>` | step budget for the run: default 10,000,000; `0` = unlimited; negative or non-integer is a usage error (exit 2) |
| `--access-log` | while serving, log one line per request: `[r12] GET /users/1 200 12ms` |
| `--log=plain` | while serving, omit `[r12]` request-id prefixes from output and log lines |
| `--serve-requests=<file>` | fixture mode for servers; see [spec/host/cli.md](../spec/host/cli.md) |
| `--claim=<list>` | with `--conformance`: run core plus the listed claim tokens (families, subfeatures, host features), comma- or space-separated, repeatable; empty = core only; unknown token is a usage error (exit 2) |
| `--version` | version and default profile |
| `-h`, `--help` | print usage and exit 0 |

Examples:

```sh
slopp report.slopp                                         # default profile only
slopp --profile=sandbox report.slopp data.csv              # @args() is ["data.csv"]
slopp --caps=fs.save:out report.slopp                      # may write files under ./out
slopp --profile=shell --no-caps=shell build.slopp          # shell profile, minus @shell
slopp --caps=http.request:api.example.com fetch.slopp      # may call that one host
slopp --import-root=~/slopp-lib report.slopp               # @import("textlib") loads ~/slopp-lib/textlib.slopp
slopp --caps=http.serve:8080 app.slopp                     # may serve on localhost:8080
slopp --caps=import:gh:ana/csvx transform.slopp            # may load that package (pinned in slopp.lock)
slopp --profile=sandbox caps                              # what a script would get
slopp --max-steps=0 large-stream.slopp                     # unlimited step budget
```

Capability resolution order is profile, caps files, `--caps`, then `--no-caps`; see [Capabilities](CAPABILITIES.md#granting-and-removing).

## Running a script

```sh
slopp hello.slopp
```

Scripts may start with a shebang line, which Slopp treats as a comment:

```elixir
#!/usr/bin/env slopp
@print("hello")
```

After `chmod +x hello.slopp`, run it as `./hello.slopp`. A shebang-run script gets the same capabilities as `slopp hello.slopp`: only the default profile. It cannot grant itself anything; only the invoker grants capabilities with flags. Every script run without flags, shebang scripts included, gets the default profile. With the installer's `shell` default that includes running shell commands; installing with `SLOPP_PROFILE=sandbox` (or `none`) makes the default stricter.

## One-liners: `-e`

```sh
slopp -e '1 + 2'                                   # 3
slopp -e 'x = 5; @print(x * 2)'                     # 10
slopp --profile=shell -e '@shell("date").stdout'    # the date
slopp -e '@args() |> map(num) |> sum' 1 2 3         # 6
```

`-e` (or `--eval=code`) runs the code like a script with the same flags and capability resolution, and prints the value of the last expression like the REPL does (not when it is `nil`). Statements are separated by `;` or newlines. Words after the code reach it through `@args()`. A failure reaching the top stops it with exit code 1. `-e` cannot be combined with a positional command such as `repl` or `test`.

## Exit codes

| Code | Meaning |
| --- | --- |
| `0` | success |
| `1` | a runtime stop, an error found before the run (syntax, static), or failed `test`/`--conformance` |
| `2` | usage or startup error: bad flag, bad profile, bad caps or caps file, unreadable check/test path |
| `n` | the script called `@exit(n)`; `@exit()` is code 0 |

When a script stops, stderr carries the failure message, location and call stack, and a hint for handling the failure:

```text
report.slopp: error: total failed: division by zero
  at line 1, col 12
To handle it, pass it to a ! function, e.g. total |> otherwise!(0)
```

Errors found before the run are reported as static errors:

```text
report.slopp: static error at line 2, col 7: add needs 2 arguments, got 1; to make a partial, write add(1, _)
```

## Limits

A run has an evaluation step budget (default 10,000,000; `--max-steps=<n>` changes it, `0` = unlimited) and a depth budget (the reference CLI uses 10,000 nested calls). The budgets catch runaway loops and recursion before they hang a machine; exceeding one stops the run with `step budget exceeded`, with a summary of the most-run lines, or `depth budget exceeded`. Exact step counts are implementation-defined. See [SPEC.md](../SPEC.md) §6 and [spec/host/cli.md](../spec/host/cli.md).

## Checking without running

```sh
slopp check report.slopp
```

`check` parses each file and runs the pre-run checks with the same flags and capability resolution as a run; bind-all reads its modules under the same grants. It reports syntax and static errors as a run would. For each capability name used in source order, it reports on stderr:

```text
report.slopp:1:10: there is no capability @fs.read (slopp caps --available lists them)
report.slopp:1:10: warning: @fs.load isn't granted with these flags; it fails when called (run with --caps=fs.load:<dir>)
```

The first is an error; the second is a warning. It also reports an unused `=` binding whose RHS evaluates a call as an error (a failure there would be silently lost), except lambdas, pure partials, destructuring/bind-all, REPL/debug entries and literal meta/debug name lookups. Non-final expression statements must be calls, `if`, or `return`/`fail` guards; other discarded expressions are errors (the final expression is exempt). `check` also warns on each literal remote import that is not in `slopp.lock`, without fetching. Handle operations are not reported, and scopes are not checked, because a scope depends on paths and values known only at run time. A file with no errors prints `file.slopp: ok` on stdout. Exit code is 0 when every file is ok (warnings allowed), 1 when any has an error, 2 for usage errors or an unreadable file; `check` without a file is a usage error.

## Tests

A test file is named `*.test.slopp` and its last line is a record of named tests whose values are functions with no parameters:

```elixir
{ total } = @import("./report.slopp")

{
  "empty list totals 0": () -> expect(total([]), 0),
  "skips refunds": () -> expect(total([{total: 5, status: "refunded"}]), 0),
}
```

```sh
slopp test                     # every *.test.slopp under this folder
slopp test lib --run=refunds   # only tests in lib whose names contain "refunds"
```

`test` finds `*.test.slopp` files under each path (a file, or a directory searched recursively, skipping directories whose names start with `.` and `node_modules`; default `.`), in sorted order. Each file runs in its own interpreter; each test is called on its own with fresh budgets, in record order, so one failing test does not stop the others. A test fails when its result is a failure (message, location and call stack shown) or when it stops the run (`@exit`, a budget); any other result passes. Output on stdout lists each file's path, then `  ok    name` or `  FAIL  name` with the reason indented below, and a summary such as `2 tests in 1 file: 1 passed, 1 failed`.

Capabilities for tests: the `safe` profile plus `import` on the current directory and on each test path (a file's directory), unless `--profile` is given; `--caps` and the other capability flags apply as for a run. Tests pass fakes to `@import` for capabilities that reach outside the script:

```elixir
fake_http = (method, url, opts) -> {status: 200, headers: {}, body: "[{\"name\": \"Ana\"}]"}
app = @import("./app.slopp", {"http.request": fake_http, "json.parse": @json.parse})
```

A record passed to `@import` replaces the whole capability table, so list every capability the file needs; tests need no real network, files or shell to exercise code that uses them. `expect` and `check` are builtins; ready-made matchers and capability-swap helpers (`fake_http`, `fake_now`, `fake_fs`) live in [`std:test`](../spec/std/test.md). Exit code is 0 when every test passed, 1 when any failed or any file did not load, or when there are no test files or no test matches `--run`; 2 for usage errors and unreadable paths.

## Conformance suite

```sh
slopp --conformance                 # built-in copy
slopp --conformance dir --claim="fs http proc"
```

`--conformance [dir]` runs the portable conformance suite from `dir`, or the copy built into the binary, reporting PASS/FAIL with exit 0 or 1. `--claim=<list>` runs core plus the claimed requirement tokens (bare family, subfeature and `host:*` names, comma- or space-separated, repeatable); an empty claim runs core only, and an unknown token is a usage error (exit 2). The old spelling `--test` is a usage error naming `--conformance` and `slopp test`. The suite and its claim rules are defined in [CONFORMANCE.md](../CONFORMANCE.md).

## Formatting

```sh
slopp fmt                  # every *.slopp file under this folder, rewritten in place
slopp fmt report.slopp     # one file
slopp fmt --diff lib       # show what would change, change nothing
slopp fmt --check .        # name files that would change; exit 1 if any
slopp fmt - < in.slopp     # standard input to standard output
```

`fmt` is the optional `host:fmt` feature; no capabilities are involved. Paths are files, or directories searched like `test` for `*.slopp` (default `.`); `-` alone reads standard input and writes the result to standard output. Without flags, each changed file is rewritten and named on stdout (`formatted <path>`). `--check` names files that would change and changes nothing; `--diff` prints a unified diff and changes nothing. Exit codes are 0, 1 when a file has a syntax error (reported on stderr as a run would; the file is left as it is) or when `--check` finds a file that would change, and 2 for usage errors (`--check` with `--diff`).

The style is one standard layout with no options, so code written by different people and tools looks the same and diffs show only real changes; token spelling, comments and meaning are never changed, and the result must parse to the same program (ignoring positions). In summary:

- two spaces per indentation step; one step inside a bracket opened on an earlier line, one more for a continuing line (`|>` or a binary operator at the start, or after a line ending in a binary operator, `=`, `->`);
- `?>` is the canonical arm separator inside `if(...)`; comma pairs are rewritten to it;
- single spaces around binary operators, `=`, `->`, after `,`, `:` and `;`; none inside `(` `)` and `[` `]`, before `,` `:` `;`, around `.`, after `...`, `@` and unary minus, or between a value and a call's `(`;
- author line breaks are kept; runs of blank lines become one; blank lines at the start or end of a block and file are removed;
- lists, records and call arguments get a trailing comma when the closing bracket starts its line and lose it when the group is on one line;
- a `|>` chain puts every `|>` on its own line once one is; lines wider than 100 characters break at `|>`s or by putting the items of the shallowest and then widest call, list or record one per line; a long `if` arm puts `?>` on its own line.

The full normative style contract is in [spec/host/fmt.md](../spec/host/fmt.md). Formatting is idempotent; if the result would not parse to the same program, nothing is written.

## REPL

```sh
slopp repl
```

```text
> x = 5
> x * 2
10
> double = n ->
...   n * 2
> double(x)
10
> 1 / 0
Error(division by zero)
```

- `repl` is the first positional argument exactly. It takes the same flags and capability resolution as scripts, and is also granted `exit` right after the profile; `--no-caps=exit` removes it.
- Bindings print nothing. Expressions print `toString(result)` unless the result is `nil`.
- A failure prints `Error(msg)` and the prompt continues; host-level errors print and continue.
- Input continues on the next line while a bracket is open, or when the line ends with `=`, `->`, an operator or `|>` (the parser's continuation rule). Whole functions can be pasted.
- Each entry runs in a new scope inside the previous one. Defining a name again shadows it rather than reassigning; earlier functions keep seeing the old value, because bindings never change:

  ```text
  > x = 1
  > f = () -> x
  > x = 2
  > f()
  1
  ```

  Define `f` again to make it use the new `x`.
- An import runs again when its file has changed, so a library can be edited and imported again.
- `:quit` (or `:q`, `:exit`, or Ctrl-D) exits with code 0. `@exit(n)` exits with code `n`.
- Commands are recognised only as the first line of an entry starting with `:`:

  | Command | Does |
  | --- | --- |
  | `:help` | prints the commands and keys |
  | `:caps` | prints the resolved capability table, as `slopp caps` does |
  | `:reset` | forgets every binding and prints `(everything you defined is gone)` |
  | `:quit` | leaves (also `:q`, `:exit`) |

  An unknown command prints `unknown command :x; :help lists them` on stderr. Inside a half-typed entry a `:` line is ordinary input.
- Typing exactly `exit` or `quit` prints `to leave, type :quit or press Ctrl-D`, and `help` prints `type :help for the commands`, unless the session has defined that name. Command output and hints go to stdout.
- Prompts (`> `, continuation `... `) appear only when typing at a terminal; piped input (`slopp repl < commands.txt`) prints results only.

Editing keys:

| Key | Does |
| --- | --- |
| ← → | move along the line |
| ↑ ↓ | previous / next line from history (single lines) |
| Home / End, Ctrl-A / Ctrl-E | start / end of line |
| Backspace, Delete | delete a character |
| Ctrl-W | delete the word before the cursor |
| Ctrl-U / Ctrl-K | delete to the start / end of the line |
| Ctrl-L | clear the screen |
| Ctrl-C | drop the entry being typed, including a half-finished multi-line entry |
| Ctrl-D | exit (on an empty line) |

History holds single lines, so a multi-line entry returns one line at a time. Normative REPL behavior is in [spec/host/cli.md](../spec/host/cli.md).

## Debugging (experimental)

`@debug.pause()` and `@debug.breakpoint(line)` are optional `debug` capabilities. Grant them to open the debug prompt:

```sh
slopp --caps=debug.pause report.slopp
```

At a pause, the prompt evaluates expressions in the selected frame and prints them like the REPL; a binding is a failure and capabilities cannot be used, so inspecting a paused program can read it but never change it or have side effects. Commands:

| Command | Does |
| --- | --- |
| `:help` | lists commands |
| `:continue`, `:c`, `:q` | resume until the next breakpoint or the end |
| `:frame n` | select the frame that called this one (1), its caller (2), and so on, up to top level |

On a terminal the prompt uses the REPL line editing; otherwise it reads lines from stdin, and end of input means `:continue`. From code, `@debug.value`, `@debug.bindings` and `@debug.source` read any frame by depth. `@meta.*` and `@debug.*` are described in [Capabilities](CAPABILITIES.md#meta-and-debug-meta-debug); the prompt contract is in [spec/host/cli.md](../spec/host/cli.md).
