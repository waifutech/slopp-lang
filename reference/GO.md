# Go reference implementation (non-normative)

This document describes the Go reference implementation of Slopp. It is **not
part of the language definition**: where it differs from `SPEC.md` or `spec/`,
the definition wins. Other implementations may choose differently where the
definition leaves behavior implementation-defined.

The Go implementation is the current reference implementation; its platform
support, internal layout, embedding bridge and exact runtime choices are
documented here. It may pin Go/OS-specific behavior.

## Reference implementation notes

- `RegisterGo` and the type-conversion rules (`goToSlopp`, `sloppToGo`, arity check, panic recovery, `(T)` / `(T, error)` / single `error`).
- Persistent-vector list backing and persistent ordered-map record backing (choices; §11 of the definition states the behavioral requirement).
- Go-specific signatures: evaluation, application, call evaluation, binding/destructure nodes, `Trace`/`Step` hooks, call stack, step-budget ring buffer.
- `encoding/json`, `net/http`, `os/exec`, `math` mappings for capabilities.
- CLI capability-resolution implementation (profile → caps files → `--caps` → `--no-caps`) and prefix removal.
- Seeded generator (counter-based, so `start` is O(1)), handle representation, and how handle operations bypass the capability table.
- Per-task state split from the shared interpreter, cancellation context/check interval, import-cache locking.
- How `std:` modules are embedded, glob matching over `fs.walk`, interruptible sleep, YAML/time mappings.
- Pre-run bind-all reading, frame/source-span storage behind `@meta`/`@debug`.
- Debug prompt loop and breakpoint detection on the `Step` seam.
- Parser and token API: `ParseProgram() ([]Expr, error)`, token kinds `TEOF TIdent TNumber TString TTrue TFalse TNil TDotDotDot TLParen TRParen TLBrace TRBrace TLBrack TRBrack TComma TSemi TColon TEq TEqEq TNeq TArrow TPipe TAt TDot TPlus TMinus TStar TSlash TLt TGt TLe TGe TUnderscore TNewline`, and `TokKind.String()` for readable token names; statement nodes are `*Binding`/`*Destructure`, and `*Partial`/`*Return` are expression nodes.
- Evaluator API: `eval(expr, env) (Value, error)`; `Trace` (evaluation/application entry) and `Step` (top of evaluation, before tick); `@exit` returns a distinguished host result that the CLI maps to a process exit code instead of calling `os.Exit` directly.
- Resource limit: `range` refuses more than 10,000,000 items with failure `range: N items is too many` (a reference-implementation cap, not core semantics).

## Go implementation details

The following are the Go-specific notes from the reference implementation.
Platform/runtime pins here apply only to the Go implementation.

# Slopp Go implementation notes

The Go-specific details that spec §14 leaves to the implementer. Language-level decisions are in `SPEC.md` and `spec/`.

## Layout

- **Package `slopp`** (module `github.com/waifutech/slopp-lang/impl/slopp`, Go 1.22, under `impl/slopp`) is the library. Its dependencies are `golang.org/x/term` v0.27.0 (pinned because later versions need a newer Go), `gopkg.in/yaml.v3` v3.0.1 for `@yaml.*`, and for `@db` `modernc.org/sqlite` v1.34.5 and `github.com/jackc/pgx/v5` v5.7.2 (the newest that build with Go 1.22), and `github.com/coder/websocket` v1.8.12 for `@ws.*`.
  - `cmd/slopp/main.go` is the CLI wrapper. It holds `var profile`, so `-ldflags "-X main.profile=shell"` sets the default profile (`safe` without it).
  - `host` is the `RegisterGo` bridge.
- **Files:**
  - `lexer.go`, `parser.go`, `ast.go`: tokens, the AST, and the parser (infix and pipe desugaring happen here).
  - `check.go`: the static pre-pass. `bindall.go`: reading a module's names for `{ ... } = @import(…)`.
  - `interp.go`: evaluation, application, failures, budgets and the call stack. `env.go` holds scopes.
  - `value.go`, `record.go`: values, display, equality, and the persistent list and record.
  - `builtins.go`: pure builtins and operators. `capfuncs.go`: the original capabilities, `@import` and `@http.request`. `stdcaps.go`: the capabilities added with the standard library (`print`, `args`, `fs.glob`/`walk`, `sleep`, `uuid`, yaml, base64, hash, math, time). `stdlib.go`: import resolution (`std:`, the import root, relative paths) and what an import inherits. `std/*.slopp`: the standard-library modules, embedded with `go:embed`. `random.go`: seeded sequences. `handles.go`: the handle value kind and handle operations (capabilities that need no grant). `store.go`: stores. `serve.go`: `@http.serve`, server handles, fixture mode and `WaitServers`. `db.go`: `@db.*`. `ws.go`: WebSocket client, server routes and rooms. `debug.go`: frames, pauses, `@meta.*` and `@debug.*`. `shell_unix.go` / `shell_other.go`: process-group handling for `@shell`.
  - `caps.go`: CLI capability resolution. `main.go`: the CLI. `repl.go`: the REPL. `lineeditor.go`: terminal line editing for it. `runner.go`: the conformance runner.
- **Tests:**
  - `tests/` is the conformance suite, extracted from `../../CONFORMANCE.md` and the files under `../../spec/` with `go run ./cmd/extract-tests ../../CONFORMANCE.md` and embedded with `go:embed all:tests` (`all:` keeps the dotfile fixtures).
  - `slopp_test.go` and `iter2_test.go` run the suite (one subtest per file) plus the host-level tests of `CONFORMANCE.md` §5. `stdlib_test.go` has the stdlib iteration's host-level tests (the `safe` table, `--import-caps`, the import root, sleep cancellation, std names). `docs_test.go` runs every example in the `BUILTINS.md` and `STDLIB.md` tables.
  - `host/register_test.go` tests the bridge.

Build: `go build -o slopp ./cmd/slopp`. Test: `go test ./...` or `slopp --conformance`.

## Evaluation API

- **`NewInterp(maxSteps, maxDepth)`** installs the builtins in `it.Globals`; 0 disables a budget.
- **Tasks.** `it.CallFunction(ctx, fn, args...)` calls a Slopp function as a new task: its own budgets and stack, sharing the import cache and handles. It's safe from many goroutines at once; ending `ctx` stops the task with "stopped by the host". `it.Fork()` gives a task to run source in; `WithContext(ctx)` sets one's cancellation.
- **`it.RunSource(src, caps, file)`** parses, runs the pre-pass (`it.Check`) and evaluates a program, in a fresh program scope under `Globals` with capability table `caps` (`map[string]Value`; `nil` is empty). `file` is the script path, which `@import` resolves relative paths against. It returns:
  - `*SloppError`: syntax, static or runtime (budgets, used-before-defined, binding rule);
  - `*StopError`: a failure reached the top level;
  - `*ExitError{Code}`: `@exit`. The host decides what to do; the CLI exits with the code.
- **`it.Eval(expr, env)`** evaluates one node.
  - Statements (`*Binding`, `*Destructure`) are handled by `evalStmts`. It declares every name of the statement list first (as an internal "undefined" marker), so forward references and recursion work and early reads report "used before defined".
  - Lambda application binds parameters in a child of the closure scope and evaluates the body.
- **Application (`apply`)**, in order:
  1. arity check (exact for lambdas, `Min..Max` for natives);
  2. the travel rule: unless the function is a `!`-handler (`VFunc.Bang`) or a type predicate (`VFunc.Receives`), the first failed argument is returned;
  3. depth budget;
  4. `Trace`;
  5. for a native, a step, then the call with a `*Ctx` (`Ctx.Call` lets builtins call back into Slopp with correct runtime arity messages); for a lambda, push a stack frame and evaluate the body.
- **Native failures** (`*VFailure` with no location yet) get the call's location and a stack snapshot.
- **Partials** are native `VFunc`s that close over the evaluated fixed arguments and the hole positions. They inherit `Bang`/`Receives` from the callee.
- **Infix and prefix operators** are `*OpRef` nodes resolved through `it.ops`, never through scope lookup. `mod` is also bound as a global name for prefix use.

## Debugging seams

- **`it.Trace(TraceEvent)`** is called on every evaluation (`Kind: "eval"`, with the scope) and every application (`Kind: "apply"`, with the function name).
- **`it.Step()`** is called on every evaluation tick. A non-nil error aborts the run, which a host debugger can use to pause or stop.
- **`it.OnPause(*Pause)`** is called by `@debug.pause()` and on breakpoint arrivals. `Pause.Frames` lists the frames innermost first (`FrameView{Func, Line, Col, Env}`); `Pause.Eval(src, depth)` evaluates an expression in a frame without capabilities. `Frame` records the caller's scope (`CallerEnv`) so outer frames can be read.
- **Breakpoints** are checked in `tick` only when any are registered: the file is found through the scope's root, and a pause fires when the line differs from the last ticked line.
- **The call stack** (`[]Frame`, function plus call site) is snapshotted into failures when they are created and rendered on stop:

  ```
  error: y failed: division by zero
    at line 1, col 12
    in f, called at line 2, col 10
    in g, called at line 3, col 5
  To handle it, ...
  ```
- **Step-budget summary.** Instead of a ~100-event ring buffer, the interpreter counts steps per source line. On "step budget exceeded" it reports the three most-run lines (`most-run lines: line 3 (16667 steps), …`). That answers the same question (where is the loop?) without a buffer.

## Data structures (spec §11)

- **Lists** (`VList`) are a view (`off`, `n`) over a shared backing slice.
  - `append` on the newest view of a backing slice extends it in place (amortized O(1)). Appending to an older view copies, so persistence holds.
  - `rest`, `take` and `drop` are O(1) views.
  - `reduce(xs, [], (acc, x) -> append(acc, x))` is linear.
- **Records** (`VRecord`) are a persistent binary tree keyed by a mixed 64-bit hash of the key (FNV-1a plus a splitmix finalizer).
  - Every entry carries an insertion sequence number, so iteration is in insertion order. Iteration sorts by it, at O(n log n).
  - `get`, `set` and `without` are expected O(log n), with path copying.
  - `set` on an existing key keeps its sequence number (P13).
- `TestNotQuadratic` checks 100k appends and 20k `set`s in a fold.

## Capability mappings

- **`encoding/json`:** `@json.parse` uses `json.Decoder` with `UseNumber`, token by token, to keep key order; integer tokens become exact Slopp integers and decimal/exponent tokens become `float64`. `@json.encode` is hand-written for insertion order and compact output.
- **`net/http`:** `@http.*` builds an `http.Client` per call.
  - The transport's `DialContext` resolves the host and refuses any private, loopback, link-local, multicast, unspecified or CGNAT address, then dials the checked IP (no DNS rebinding between check and dial). There is no proxy.
  - `CheckRedirect` re-checks every hop against the host scopes.
  - `Interp.AllowPrivateHTTP` lifts the address block. It exists for tests (`httptest` servers are on loopback) and is not reachable from the CLI.
- **`os`:** `@fs.delete` checks with `Lstat`, so a symlink to a directory is deleted as a link.
- **`os/exec`:** `@shell` uses `exec.CommandContext`.
  - The process gets its own process group (`Setpgid`), and `Cmd.Cancel` kills the whole group, so `sleep 4 &` can't outlive the timeout.
  - `Cmd.WaitDelay` (0.5 s) bounds waiting for pipes held by background children. When that triggers, the captured output is kept and the group is killed.
  - `ShellTimeout` is a package variable (60 s).
- **`math`:** `round` is `math.Round` (half away from zero); `floor` and `ceil` are the same-named functions.
  - `format(x, d)` takes the exact decimal expansion of the float (`big.Float.Text('f', 1100)`), then rounds half away from zero. Go's `strconv` rounds half-even, which would make `format(-0.5, 0)` give `"-0"`.
  - Display uses `strconv.FormatFloat(f, 'g', 15, 64)`. Whole numbers below 1e21 are then re-rendered with `'f'`.

## CLI capability resolution

- `ResolveCaps(profile, CapFlags)` builds one ordered list of allow/deny operations: profile, caps files (in order, each file's lines in order), `--caps`, `--no-caps`. It applies them to a `CapTable` (`name → scopes`).
  - Allows add scopes.
  - `deny N` deletes the capability (`remove(N)`).
  - `deny N:S` removes one scope (`remove(N, S)`); the capability goes when its last scope does.
- Operations are validated as they are parsed: unknown names, a scope on a capability that takes none, or a missing scope where one is required are startup errors. Directory scopes are made absolute with symlinks resolved; allowed ones must be existing directories.
- `CapTable.Build(it)` creates the capability functions (`it.NewCapability`). `NewCapability` normalises directory scopes itself too, so embedding hosts can pass relative or symlinked paths.

## `RegisterGo` (package `host`)

`host.RegisterGo(caps, name, fn)` adds a Go function to a capability table.

- **Arity:** the function's parameter count, checked like any native. Variadic functions and non-functions register a capability that returns a failure explaining why.
- **Arguments (`sloppToGo`):**
  - `nil` → the zero value;
  - number → any int, uint or float kind. Integers must be whole and unsigned ints non-negative, otherwise it's a failure;
  - string → string kinds; boolean → bool;
  - list → slices (element-wise);
  - record → `map[string]T`;
  - anything → `interface{}`, using natural types: exact numbers as `int64` (or `*big.Int` when out of `int64` range), `float64`, `string`, `bool`, `[]interface{}`, `map[string]interface{}`, `nil`.

  Functions can't be passed to Go, and failures never reach Go: the travel rule returns them first.
- **Results (`goToSlopp`):** `()` → `nil`; `(T)` → converted; `(error)` → `nil` or a failure `name: err`; `(T, error)` → a failure if the error is non-nil. Go maps become records with sorted keys, since Go maps have no order. Unsupported types (channels, structs, …) become a failure, never a panic.
- **Panics** in the Go function are recovered and become the failure `name: panic: …`.

## REPL line editing

- On a terminal (stdin and stdout both TTYs), the REPL uses `golang.org/x/term`'s `Terminal`. That gives arrow keys, Home/End, 100 lines of history, and the Ctrl-A/E/K/U/W/L bindings. Piped input goes through a plain `bufio.Reader`, so tests and `slopp repl < file` are unchanged.
- The terminal is put in raw mode only during `ReadLine`, so script output and `@input` behave normally between prompts.
- `x/term` treats Ctrl-C like Ctrl-D and keeps the half-typed line. `ctrlCReader` rewrites each Ctrl-C byte into BEL plus Enter. The `AutoCompleteCallback` sees BEL, clears the line and flags a cancel, and `RunREPL` then drops the pending multi-line buffer.
- Some ptys report a 0×0 size; the editor falls back to 80×24, otherwise it would wrap after every character.

## Standard library

- **Modules are Slopp.** `std/*.slopp` are embedded (`//go:embed std/*.slopp`) and loaded by `resolveImport` for `std:<name>` paths, which need the scope `import:std:` (`stdScope`; `normScope` and `NewCapability` keep it as is instead of making it a folder). Their cache key is `std:<name>` with a fixed stamp. A module file is never read from disk, so an installed `slopp` can't be changed by editing files.
- **Bare names.** `isBareImport` (no `/`, `\\` or `.`) sends the path to `it.ImportRoot`. The CLI sets the root from `--import-root` (made absolute, symlinks resolved, must be a folder) and adds `import:<root>` to the table's defaults, so `--no-caps=import` still removes it. Bind-all's pre-run read uses the same `resolveImport`.
- **Inheritance.** `@import(path)` passes `inheritedTable(importer's caps)`: a copy of the whole table (`ImportCaps` `all`/""), the `SafeCapabilities` part plus an `import` limited to `std:` (`safe`; the narrowed `import` is built once per interpreter so the cache key stays stable), or nothing (`none`). `@eval` keeps `tableArg`'s empty default.
- **Set operations** in `std/collections.slopp` group seen values in a record keyed by `canon(v)` (type-tagged text equal values always share; records with sorted keys) and compare with `==` inside a group. `unique(range(0, 100000))` takes about 0.7 s.
- **`@sleep`** waits on a timer, `it.Done` (host cancellation, a `StopError`) and, when `it.SleepInterrupt` is set (the CLI), on SIGINT for the length of the sleep only, which exits with code 130. Outside a sleep, Ctrl-C keeps Go's default behaviour.
- **`@fs.glob`** splits the pattern on `/`, takes the leading segments without `*?[` as the base (checked against the scope like any path), walks it with `filepath.WalkDir` (no symlink following) and matches the remaining segments with `path.Match`, where `**` matches any number of segments. Results keep the walk's order (a folder, then its contents).
- **YAML** goes through `yaml.Node` so map order is kept; scalars use their resolved tag (`!!int`/`!!float` → number, `!!timestamp` stays text). Encoding builds nodes with explicit tags, so text like `"30"` comes out quoted.
- **Time** uses its own tokenizer for `YYYY MM DD HH mm ss` rather than Go layouts, so literal digits in a format can't be misread. Parsing checks the fields round-trip through `time.Date` (`2024-02-30` is a failure).


## Additional Go runtime notes

- **Seeded random.** Number `i` of a sequence is `splitmix64(seed ^ splitmix64(i))` scaled to [0, 1), so `start` is O(1). A number seed hashes its float bits; a string seed uses FNV-1a. A sequence is a handle (`handles.go`); its counter is guarded by the handle's mutex, so tasks sharing one get distinct numbers.

## I/O runtime notes (reference host)

These are Go implementation choices, not language rules (the normative rules are in `SPEC.md` §8, `spec/caps/fs.md`, `spec/caps/proc.md`, `spec/caps/http.md` and `spec/caps/network.md`).

- **Processes at script end.** `killAttachedProcs` sends `SIGTERM` to each still-running attached process's group (`Setpgid`), waits up to `procKillGrace` (2 s) for them to exit, then sends `SIGKILL` to the group and waits up to another 2 s for each to be reaped. Detached processes (`Setsid`) are untouched. The same 2 s grace bounds waiting for captured-output pipes after the child exits and for the stdin writer goroutine.
- **Captured tail.** `procTailBytes = 1 MiB` per stream; earlier bytes are dropped and `clipped` is set.
- **HTTP transport.** `net/http` with one pooled `http.Transport` per kind (`sharedHTTPTransport`): `Proxy: nil`, a dialer that resolves the host, refuses private addresses (unless `Interp.AllowPrivateHTTP`, used by tests only) and dials the checked IP. The transport does not enable HTTP/2 (`ForceAttemptHTTP2` is off), so the reference client speaks HTTP/1.1 only. No cookie jar is configured, so cookies are never stored; Go's client drops `Authorization` and `Cookie` when a redirect changes the host (Go's domain rule also treats subdomains as the same host) and keeps them on the same host. TLS uses Go's default verification.
- **Gzip.** `@http.request` uses the plain transport (`DisableCompression: false`): when the script's `headers` have no `Accept-Encoding`, Go adds `Accept-Encoding: gzip` and decodes a gzip response; when the script sets the header (Go sees any `Accept-Encoding`), Go neither adds nor decodes, so the body is exact as received. `@http.open` and `@http.download` use the no-gzip transport (`DisableCompression: true`): no `Accept-Encoding` is added and no decoding happens.
- **Response headers.** Go canonicalizes header keys on the wire; `responseHeadersRecord` lowercases them, sorts the record keys and joins repeated values with `", "` (with `"\n"` for `set-cookie`). Request headers go through `http.Header.Set`, so names are canonicalized and matched case-insensitively; `parseReqHeaders` rejects two entries whose lowercased names collide.
- **Redirects.** `CheckRedirect` caps the chain at 10 hops, re-checks each target against the host scopes, refuses https→http and refuses a redirect into a private address other than the first request's exact host:port. Go itself rewrites 301/302/303 to GET without a body and preserves method/body on 307/308. For a stream body, `@http.open` and `@http.request` wrap `CheckRedirect` to return `http.ErrUseLastResponse` on 307/308, so the 3xx (and its body) is returned unfollowed.
- **Download files.** `@http.download` writes `<path>.part`, locks with `<path>.part.lock` (created `O_EXCL`, holding the pid, removed on return) and saves the validator (first non-empty of `ETag`, `Last-Modified`) in `<path>.part.meta` (mode 0600) for the next resume's `If-Range`; the sidecar is removed on success and on a sha256 mismatch. The stall timer is an `AfterFunc` reset after every read, started before the request. On success the part is fsynced, renamed over the target and the meta sidecar removed. Failure messages are `http.download: …` as the spec requires.
- **End of run.** The host stops attached processes, finishes streams (failing unclosed write streams on success), reports un-waited process host errors (`procErrors`), removes `@fs.tempdir` folders unless kept, and closes pooled HTTP idle connections (`closeHTTPIdle`).

## Conformance API (reference implementation)

`ConformanceResultsWithClaim(dir, claim)` (nil claim = default; empty non-nil = core) and `RunConformanceClaim(dir, out, claim)` mirror the CLI `--conformance` flag; each `ConformanceResult` carries its parsed `Requires` and `Skipped` reason. `ConformanceResults`/`RunConformance` use the default claim. `ValidateClaim(claim)` enforces the same token check. Tests without a `.requires` sidecar fall back to `#: families` header directives.
