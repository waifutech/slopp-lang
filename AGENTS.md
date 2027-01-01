# Slopp agent guide

A single-file orientation for coding agents. `SPEC.md` and `spec/` are the
normative definition; reference docs are linked from the README. Slopp is a
0.3.0 draft: run `slopp check` before claiming something is valid, and read
`LIMITS.md` before promising safety or completeness.

## Rules in one minute

- Values are immutable. `x = expr` binds a name; it does not reassign. `set`
  returns a new record/list.
- No classes, no `for`/`while`, no `try`/`catch`, no exceptions, no `async`,
  no macros. Use `map`/`filter`/`reduce`/`loop`; failures are values.
- Functions are first-class lambdas: `(a, b) -> a + b`, blocks end in a value.
- Side effects are capability calls written `@name`, e.g. `@print`, `@fs.load`,
  `@http.request`. Capabilities can be withheld; a missing grant fails when
  called. Pass imports a capability table (`{}` = no powers).
- A failure is a value. Passing one to an ordinary call skips that call and
  returns the same failure; functions whose name ends in `!` receive failures
  and run normally. `fail("msg")` creates a failure.
- Integer-looking numbers are exact integers; a dot or exponent (`1.5`,
  `1e3`) is a float. Mixing an integer with a float fails when the integer is
  not exactly representable as a float. Use `div(a, b)`/`mod` for integer
  division/remainder; `/` is float division.
- Literals: `'raw string'` (no interpolation), `"text {expr}"` (interpolation;
  escape braces as `\{`), lists `[...]`, records `{a: 1, "b": 2}`, spread
  `{...base, x: 1}`, `nil`, `true`, `false`.
- Pipes: `x |> f(a)` is `f(x, a)`; `x |> f(a, _)` fills the hole, so the
  value goes first unless a hole is given. `_` is only a whole, direct
  argument of a call; functions are not curried.
- `if` takes any number of `condition ?> value` arms plus a default:
  `if(c ?> a, d ?> b, default)`. A value-used `if` needs a default.
  Postfix exit guards: `fail("...") if cond`; `return(v)` is a statement only.

## Commands

```sh
slopp path/to/script.slopp        # run (installed binary defaults to shell profile)
slopp --profile=safe script.slopp # narrower profile; safe has no fs/network/process
slopp check script.slopp          # parse + static checks + capability warnings
slopp fmt script.slopp            # canonical layout ("-" or path)
slopp test path                   # run *.test.slopp files
slopp tree script.slopp           # import graph, headers, tables, lock state
slopp caps                        # resolved capability table
slopp --conformance               # portable conformance suite
slopp --version
```

Run `go run ./cmd/slopp ...` inside `impl/slopp` if you built from source and
did not install. A source build defaults to `safe` unless built with
`-ldflags '-X main.profile=shell'`; the release installer and README source
command set `shell`.

## Files, headers, and imports

- A file may start with `#: needs ...` to declare a capability ceiling and
  requirement, e.g. `#: needs print, fs.load:data`. A header cannot create a
  grant, so the run's grants still bound it; if the runner lacks any listed
  grant, the script stops before running (an import fails).
- `@import("std:strings")` imports a standard module. `@import("./lib.slopp")`
  gets the importer's whole capability table; pass a second argument (a record
  or a list of capability names) to narrow it. `{}` passes no powers.
- Remote imports (`gh:`/`git:`) are recorded in `slopp.lock` next to the entry
  script; a remote module without an explicit table is capped to `safe`.
  Trusted quick start: `@import("gh:owner/repo@v1", caps())`; for untrusted
  code pass the narrowest list that works. `@eval` needs the `eval` grant
  (in `shell`).
- Imports are cached by `(path, table)`; a cached module runs again when its
  file's size or modification time changed (SPEC §8). `@eval("...")` evaluates
  source with an empty table unless you pass one, and needs the `eval` grant.

## Failures and tests

- `failed?(x)` tests; `otherwise!(x, fallback)` recovers; `message!(x)` reads
  the message; `failures`/`successes` split lists. `fail` is a reserved word
  but still callable. A failure inside a list stays an item; builtins that
  read items return it.
- A `!` function must bind to a `!` name (`safe! = x -> otherwise!(x, 0)`);
  a `!` value cannot bind to a plain name and vice versa.
- Test files are `*.test.slopp`; their last expression is a record of named
  zero-argument functions. A test passes on any non-failure result; use
  `expect(actual, expected)` and `t = @import("std:test")` matchers
  (`t.partial`, `t.each`, `t.close`, `t.fails!`, ...). Tests run with `safe`
  plus import access; swap external capabilities by passing a fake table to
  `@import` (`std:test` has `fake_http`, `fake_now`, `fake_fs`).
- Unused `=` bindings whose RHS is a call are static errors (partials,
  destructuring and bind-all are exempt); non-final expression statements
  must be calls, `if`, or `return`/`fail` guards. In the
  REPL and debug prompt these two hygiene checks are relaxed.

## Common mistakes agents make

- Writing `x = new_value` expecting reassignment. Use a new name, `set`, or a
  recursive/`loop` binding.
- Reaching for `for`, `while`, `try`/`catch`, classes, methods, or currying;
  none exist. Use combinators, guards, records of functions, and holes.
- `_` inside an expression (`_ * 2`, `_.field`) or more than one `_` in one
  pipe stage is a parse error. Write a lambda or split the pipe.
- A lambda body `{ x }` is a static error (one-name record shorthand is not a
  block); write `-> x` to return it, or `{x: x}` for the record.
- A value-used `if` without a default, an unused call binding, or a discarded
  non-final expression is a static error, not a warning.
- Assuming a missing record field is `nil`; it is a failure. Use `get_or` when
  absent is allowed. Text is not indexable; use `slice(s, i, i + 1)`.
- Forgetting a capability grant (`@fs.load` needs `fs.load:<dir>`,
  `@http.request` needs `http.request:<host>`, `@shell` needs `shell`/`exec:`).
  `slopp check` warns about ungranted literal calls; remote modules default to
  `safe`.
- Treating `return(v)` as a value, or putting it outside a function/statement
  position. It is a statement form; a block's last expression is its value.
- Floating-point assumptions: `0.1 + 0.2 == 0.3` is false; compare rounded
  values. `@json.parse("")` fails; pipe through `otherwise!`/`message!`.
- Claiming safety: grants are a review aid, not a sandbox; no formal effect
  completeness, no TCO, no Windows processes, experimental families may
  change. See `LIMITS.md`.

## Feedback

If syntax is confusing, a diagnostic is misleading, a standard helper is
missing, or you confidently wrote something Slopp rejected, report the exact
snippet and `slopp check`/run output in an issue. Concrete agent mistakes are
how the agent guide and error hints improve.
