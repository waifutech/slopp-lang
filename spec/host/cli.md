# Slopp spec --- Host CLI and optional features

Part of the Slopp spec (`../SPEC.md`). The command-line host is an optional host feature (`host:cli`, `SPEC.md` §8): a conforming implementation may be core-only through its embedding API, and an implementation that exposes a CLI may offer fewer commands and flags, reporting the ones it lacks as usage errors. This contract applies to implementations that expose a CLI: how the `slopp` binary runs code: flags, exit codes, the REPL, the debug prompt (Experimental), fixture mode (Experimental). Profiles and capability resolution are in the core spec (§9). The runner contract is in `runner.md`; the optional formatter contract is in `fmt.md`.

`slopp [flags] <script.slopp>` / `slopp [flags] -e '<code>'` / `slopp repl` / `slopp [flags] check <file.slopp>...` / `slopp tree <script.slopp>` / `slopp update <script.slopp> [source@ref]` / `slopp [flags] test [path...]` / `slopp fmt [--check|--diff] [path...]` / `slopp --conformance` / `slopp caps [--file=<path>]` / `slopp caps --available` / `slopp --version` / `slopp -h` / `slopp --help`.

Flags: `--profile=<name>`; `--caps=<name[:scope],...>` (additive); `--no-caps=<...>` (subtractive, deny wins); `--caps-file=<path>` (repeatable; `allow`/`deny` lines, `#` comments; parse errors → startup error); `--import-root=<dir>` (the root for bare import names; also grants `import:<dir>`, which `--no-caps=import` still removes); `--import-caps=<all|safe|none>` (what imports get by default; default `all`); `--locked` (never write `slopp.lock`; fail on a remote import that isn't pinned in it); `--log=plain` (no `[r12]` request prefixes); `--access-log` (one log line per request); `--serve-requests=<file>` (fixture mode, see Serving); `--max-steps=<n>` (default 10,000,000; `0` = unlimited; step budget for the run; negative/non-integer is a usage error; exact step counts are implementation-defined, so tests use coarse margins, `SPEC.md` §6); `--claim=<list>` (with `--conformance`: run core plus the claimed requirement tokens — bare family, subfeature and host-feature names, comma- or space-separated, repeatable, empty = core only; an unknown token is a usage error (exit 2); `CONFORMANCE.md` §1a); `--version`; `-h`/`--help` (print usage and exit 0).

Exit codes: 0 success; 1 a runtime stop, an error found before the run (syntax, static), or failed tests (`test`, `--conformance`); 2 a usage or startup error (bad flag, bad profile, bad caps or caps file); `n` for `@exit(n)`.

REPL (`slopp repl`): same binary, same flags/resolution, except that the REPL is also granted `exit` (applied right after the profile, so `--no-caps=exit` removes it). Line editing on a terminal: arrow keys, Home/End, history of single lines; Ctrl-C drops the entry being typed (including a half-finished multi-line one). Persistent environment: each entry runs in a new scope inside the previous one, so a later entry may define a name again; this shadows, it doesn't reassign, and functions from earlier entries keep seeing the old value (`f = () -> x`, then `x = 2`: `f()` still sees the old `x`); bindings silent; expressions print `toString(result)` if non-`nil`; failures print `Error(msg)` and the loop continues; host-level errors print and continue; multi-line input (v1): keep reading while a bracket is open or the line ends with `=`, `->`, an operator, or `|>` (the same continuation rule as the parser); `Ctrl-D` exits; `repl` is the first positional arg exactly. Commands, recognised only as the first line of an entry starting with `:`: `:help` prints the commands and keys; `:caps` prints the resolved capability table as `slopp caps` does; `:reset` forgets every binding (a fresh program scope) and prints `(everything you defined is gone)`; `:quit` (`:q`, `:exit`) exits with code 0; anything else → stderr `unknown command :x; :help lists them`. Inside a half-typed entry a `:` line is ordinary input (Ctrl-C drops the entry). An entry that is exactly `exit` or `quit` prints `to leave, type :quit or press Ctrl-D`, and `help` prints `type :help for the commands`, unless the session has defined that name. Command output and hints go to stdout.

`-e '<code>'` / `--eval='<code>'`: runs the code like a script (same resolution), printing like the REPL: the last expression's value goes to stdout unless it's `nil`; a failure reaching the top prints like a script stop on stderr, exit 1. Statements are separated by `;` or newlines. Arguments after the code go to `@args()`.

Debug prompt (opened by `@debug.pause()` and by breakpoints): expressions are evaluated in the selected frame and printed like the REPL; a binding is a failure; capabilities can't be used. Commands: `:help`; `:continue` (`:c`, `:q`) resumes until the next breakpoint or the end; `:frame n` selects the frame. On a terminal it uses the REPL's line editing; otherwise it reads lines from stdin, and end of input means `:continue`.

`slopp check <file.slopp>...`: checks each file without running it, with the same flags and capability resolution as a run (bind-all reads its modules under the same grants). It parses the file and runs the pre-run checks; a syntax or static error is reported as a run would report it. Then, for each capability the code names (`@name`, first use only, in source order), it reports on stderr `file:line:col: there is no capability @fs.read (slopp caps --available lists them)` (an error) for a name the binary doesn't have, and `file:line:col: warning: @fs.load isn't granted with these flags; it fails when called (run with --caps=fs.load:<dir>)` for one these flags don't grant. It warns on each literal remote import that is not in `slopp.lock` (without fetching), reporting its table argument; a locked import is listed on stdout. Handle operations are not reported; scopes are not checked (paths and hosts are known only at run time). A file with no errors prints `file.slopp: ok` on stdout. Exit code: 0 when every file is ok (warnings allowed), 1 when any has an error, 2 for usage errors or an unreadable file; `check` without a file is a usage error. `check` is the first positional argument exactly, like `repl`.

`slopp [flags] test [path...] [--run=text]`: runs tests. Test files are named `*.test.slopp`; `test` finds them under each path (a file, or a directory searched recursively, skipping directories whose names start with `.` and `node_modules`; default `.`), in sorted order. A test file's last line is a record of named tests whose values are functions with no parameters: `{"adds up": () -> expect(sum([1, 2]), 3), ...}`. Each file runs in its own interpreter; each test is called on its own with fresh budgets, in the record's order, so one failing test doesn't stop the others. A test fails when its result is a failure (its message, location and call stack are shown) or it stops the run (`@exit`, a budget); any other result passes. `--run=text` runs only tests whose names contain `text`. Capabilities: the `safe` profile plus `import` on the current directory and on each path (a file's directory), unless `--profile` is given; `--caps` and the other capability flags apply as for a run. Capabilities that reach outside the script are absent unless granted: tests pass fakes to `@import` (a record entry may be any function: `@import("./app.slopp", {"http.request": (m, u, o) -> {status: 200, headers: {}, body: "[]"}})`). Output on stdout: each file's path, then `  ok    name` or `  FAIL  name` with the reason indented below; a file that doesn't load (syntax or static error, a top-level failure, or a last line that isn't a record) is reported as `  FAIL  the file didn't load`; a value that isn't a function with no parameters fails as that test; then a summary, `7 tests in 2 files: 5 passed, 2 failed` (plus `, 1 file didn't load`). Exit code: 0 when every test passed, 1 when any failed or a file didn't load, or when there are no test files or no test matches `--run`; 2 for usage errors and unreadable paths. `slopp --conformance` is the reference CLI's conformance-suite runner; the portable suite itself is defined by `CONFORMANCE.md` and `spec/`.


`slopp caps --available`: every capability the binary supports, one per line, sorted, as `name[:<scope syntax>]` plus a short description, whatever is granted. This is where a build shows the families it provides (its claims, `SPEC.md` §8); capabilities of families the build omits are not listed.

`slopp tree <script.slopp>`: prints the static import graph: each file's `#: needs` header, remote import specs, the table each import received (default, `caps()`, list or record) and lock state. It never fetches.

`#: needs` headers are defined in [`SPEC.md`](../../SPEC.md) §8; `slopp check` enforces them without running the file, `slopp tree` prints them, and `slopp fmt` preserves directive lines as written. Test-runner headers are defined in [`CONFORMANCE.md`](../../CONFORMANCE.md) and accepted only by the conformance runner.

`slopp update <script.slopp> [source@ref]`: re-resolves remote imports in `slopp.lock` next to the script (all entries, or one `source@ref`) and rewrites the lock.

Filesystem imports (`@import` of relative/file paths and `--import-root` bare names) and the remote imports below are the optional `host:import` host feature (`SPEC.md` §8). Remote imports and `slopp.lock`: `@import("gh:owner/repo@ref")` loads `main.slopp` from `github.com` at `ref`; `@import("git:<url>@ref")` takes any URL `git` can fetch (https, ssh, file, local path). A `#<path>` suffix selects another file in the repo (default `main.slopp`). The ref is required; remote paths must be literal strings. Grants mirror the spec: `import:gh:<owner>/<repo>` (that repo), `import:gh:<owner>/` (that owner), or `import:git:` (any git package); `shell` includes `import:git:`, `safe` and `sandbox` do not, and `--no-caps=import` removes all of them. `slopp.lock` next to the entry script pins each remote import on one line as `<source>@<ref> <commit> <tree>`: it is written on the first resolve (trust-on-first-use), later runs use the locked commit even if the tag moved, and a changed tree is always an error. `--locked` never writes the lock and fails on a remote import that isn't pinned, which is what CI wants; lock changes show in diffs. A remote module without an explicit table is capped to `safe`: headerless gets `G ∩ safe`; with a header it gets `G ∩ safe ∩ (H ∪ core)`. An explicit table bypasses the `safe` cap, but the module's own `#: needs` header still narrows it. Its own package folder is importable for relative imports; importing another repo needs an `import:` grant that reaches it, and every repo used is recorded in `slopp.lock`. `slopp check` likewise warns on each literal remote import that is not locked, without fetching.

`--conformance [dir]`: runs the conformance suite in `dir`, or without `dir` the copy built into the binary; PASS/FAIL, exit 0/1. The old spelling `--test` is a usage error that names `--conformance` and `slopp test`.

Fixture mode, for testing servers (`caps/serve.md`): with `--serve-requests=<file>`, `@http.serve` opens no port (the grant is still needed). After the script's last line, the requests in the file are sent one at a time to the first server started, then the servers stop and the program ends. Requests are separated by lines that are exactly `---`; each is a line `METHOD /target`, header lines `name: value`, an empty line and the body (without its final newline). For each request, stdout gets `> METHOD /target`, the lines the handler prints, `< STATUS`, `< name: value` for each response header (lowercase, sorted) and the body if not empty. The request's `remote` is `127.0.0.1:40000` and its host `localhost`.

Conformance tests
-----------------

Same format as `../CONFORMANCE.md`.

#### `22_repl.input`
```text
f = x ->
  x + 1
f(1)
blk = {
  a = 1
  a + 1
}
blk
/(1, 0)
x = 5
x
```

#### `22_repl.expected`
```text
2
2
Error(division by zero)
5
```

#### `22b_repl_shadow_exit.input`
```text
x = 1
f = () -> x
x = 2
x
f()
@exit(3)
@print("not reached")
```

#### `22b_repl_shadow_exit.expected`
```text
2
1
```

#### `22b_repl_shadow_exit.error`
```text
exit: 3
```

What it checks: a later entry may define `x` again, which shadows rather than reassigns, so `f` keeps seeing the first `x`; the REPL has `exit` by default, and `@exit(3)` ends it with code 3.

#### `22c_repl_commands.input`
```text
x = 1
x
help
exit
quit = "q"
quit
:reset
quit
x
:nope
:quit
@print("not reached")
```

#### `22c_repl_commands.expected`
```text
1
type :help for the commands
to leave, type :quit or press Ctrl-D
q
(everything you defined is gone)
to leave, type :quit or press Ctrl-D
```

What it checks: `help` and `exit` typed as names give hints instead of "unknown name"; a session that defines `quit` gets its value; `:reset` forgets every binding (`quit` gives the hint again, `x` is an unknown name, reported on stderr); an unknown command is reported on stderr and the session goes on; `:quit` ends the session with code 0 before the last line. `:help` and `:caps` are covered by host tests (CONFORMANCE.md §5).

#### `30f_max_steps.slopp`
```elixir
#: max-steps 1000
@print("before")
loop(0, s -> s + 1, s -> false)
```

#### `30f_max_steps.expected`
```text
before
```

#### `30f_max_steps.error`
```text
exit: 1
runtime error at line 3
step budget exceeded
most-run lines: line 3
```

#### `30g_max_steps_usage.slopp`
```elixir
#: max-steps -5
@print("never")
```

#### `30g_max_steps_usage.error`
```text
exit: 2
slopp: --max-steps needs a whole number of 0 or more
```

What it checks: `#: max-steps 1000` passes `--max-steps=1000` to the runner; an infinite `loop` prints its output before the stop and ends with exit 1 and `step budget exceeded` (with the most-run lines summary); a negative budget is a usage error (exit 2) before the script runs.
