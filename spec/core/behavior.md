# Slopp spec --- Behavioral pins

Part of the Slopp spec (`../../SPEC.md`).

## Behavioral pins

These rules pin observable behavior relied on by the conformance suite. They
supplement `SPEC.md`, `spec/caps/`, `spec/std/` and `spec/host/`; canonical
grammar, semantics, capability contracts, module contracts and host behavior
live in those files, and the pointers here are not restatements of them.
Precedence follows `SPEC.md` §12: where explicit normative prose and a test
disagree, the prose wins and the test must be fixed; where prose is silent or
ambiguous, the test defines the expected behavior until the prose is clarified;
behavior covered by neither is not defined.

- **P1. Display of strings.** Strings print raw at the top level, in `print` and in interpolation. Inside lists and records they are quoted (`"..."`, with `\"`, `\\`, `\n`, `\t` escaped). Record keys print bare if they are identifiers (and not reserved words, per `SPEC.md` §3), otherwise quoted: `{"a b": 1}`, `{"1": [1]}`, `{"if": 1}`.
- **P2. Failures** display as `Error(msg)` everywhere, including inside lists. `msg` is raw.
- **P3. Unary `-` and prefix call.** `-` with no left operand followed by `(` (spaces allowed) is a prefix call of `-`, not unary minus: `-(10, 4)` is `6`, `-(1, 2) * 3` is `-3`, and `-(r).y` is `(-(r)).y` (a failure if `r` is not a number). Otherwise unary `-` binds tighter than every binary operator and looser than `.`, `[]` and calls: `-5 + 3` is `-2`; `-x.y` is `-(x.y)`; `-f(2)` is `-(f(2))`. See `SPEC.md` §3.
- **P4. Literals hold failures.** List and record literals keep failures as elements, like bindings do, except that spreading a failure into a record fails the whole record literal (`SPEC.md` §6).
- **P5. A failed destructure** (right-hand side not a record) behaves like a failed expression statement: it fails the enclosing block, or stops the script at top level.
- **P6. Calling a failure** returns that same failure, so `@fs.load("x")` under `none` reports `unknown capability: fs.load`.
- **P7. Lambdas bound to `!` names are handlers.** `safe! = x -> otherwise!(x, 0)` receives failures. A plain-named wrapper is legal but never receives them.
- **P8. Braces in strings.** A `}` outside interpolation is a literal character. The only brace escape is `\{`.
- **P9. Arity messages.**
  - Static, on direct calls by name (holes and pipe-inserted values count): `add needs 2 arguments, got 1; to make a partial, write add(1, _)` / `add needs 2 arguments, got 3`.
  - Runtime, when a builtin or a function calls a function value: `map called add with 1 argument, but it needs 2`. The caller is the builtin or the function whose body makes the call. At the top level there is no caller, so the static wording is used.
- **P10. Top-level expressions.** In a script, the final top-level expression is evaluated and its value discarded; scripts print only through `@print`. A non-final expression statement must be a call, `if`, or `return`/`fail` guard (a discarded expression is a static error, `SPEC.md` §6). `-e` and the REPL print the final value as described in `spec/host/cli.md`.
- **P11. `message!`** returns the text only, without location.
- **P12. `format(x, d)`** rounds the exact binary value half away from zero, like `round`: `format(-0.5, 0)` is `"-1"`, and `format(2.675, 2)` is `"2.67"` because 2.675 is stored as 2.67499….
- **P13. Key order.** `set` and `merge` keep existing keys in place and append new keys.
- **P14. `@json.encode`** is compact, keys in insertion order: `{"a":1,"b":[true,null]}`.
- **P15. Failures in imported modules.** A failure that would stop an imported (or `@eval`'d) program becomes that `@import` / `@eval` result.
- **P16. REPL prompts** (`> `, and `... ` for continuation lines) are printed only when stdin is a terminal.
- **P17. Exit codes.**
  - `0`: success.
  - `1`: a runtime stop, a parse/static error, or a failed `--conformance`.
  - `2`: a usage or startup error (bad flag, bad caps).
  - `@exit(n)`: `n`.
- **P18. `sort(xs, cmp)`:** `cmp(a, b)` returning `true` means `a` goes before `b`. The sort is stable.
- **P19. Frames.** (`@meta.*` is in the optional `meta` family, `SPEC.md` §8; these observations apply where it is claimed.) The top level is a frame named `<top>`: at top level `@meta.frames()` has one frame `{function: "<top>", line, col}`, and deeper calls list it last. Each frame's `line`/`col` is where it is currently executing. Unnamed functions are named `<function>` in frames, as they print.
- **P20. Runtime splat arity** is a failure value, not a stop. At the top level it uses the static wording (`add needs 2 arguments, got 3`); inside a builtin, the runtime wording of P9.
- **P21. The debug prompt** prints like a piped REPL: no prompts off a terminal, `nil` not printed, failures as `Error(msg)`.

## Additive lexer, parser and evaluation pins

Lexer and parser grammar, brace disambiguation, spread/splat, defaults,
destructuring, bind-all, pattern parameters, application and blocks are
defined in `SPEC.md` §2–§6. The additive pins here are:

### Lexer

- Names are ASCII: a letter, then letters, digits or `_`, with an optional final `?` or `!`; `_x` is an error because names start with a letter.
- Numbers are digits with an optional `.digits` fraction. There is no exponent syntax; `num("1e3")` accepts one. A number directly followed by a letter (`3x`) is an error.

### Parser

- **Line continuation.** `mod = …` at the start of a line is a binding, not a continuation (`mod` is not reserved).
- **Call location.** A call's location is its callee's position: `/(1,0)` reports column 1.

### Evaluation

- **Failure location.** A failure gets its location and a snapshot of the call stack when first created; a native failure without one takes the call's location and stack when it leaves the call. A failure passed along keeps them.
- **Callbacks.**
  - `map` keeps failures returned by the callback as list items (like a list literal), so `failures`/`successes` can split them. It fails as a whole only when the callback can't take one argument, which is the P9 runtime arity message.
  - `filter`, `count`, `find`, `any?`, `all?`, `take_while`, `sort`, `sort_by`, `min_by`, `max_by`, `group_by` and `loop` return the first failure a callback produces.
  - `reduce` stops at the first failure unless its function is a `!`-handler, which receives the failed accumulator.
- **Binding rule at runtime.** The static rule covers lambdas, names and partials. When a binding's value is a function whose `!` property doesn't match the name (e.g. `h = pick()` returning `otherwise!`), it is a runtime error that stops the script. Destructured names are not checked (see `SPEC.md` §6).
- **Top-level stops.** The message names the binding the failure came through when there is one (`total failed: division by zero`). It is followed by the location, the call stack, and the hint `To handle it, pass it to a ! function, e.g. total |> otherwise!(0)`.
- **Partials** take the name of the binding they are bound to (`<function add1>`), otherwise the callee's name.
- **Unknown names** are static errors; a close match is suggested (`did you mean total?`). Reading a name before its binding has run is a runtime error: `y is used before defined`.
- **The `!`-in-default check** looks at calls written directly in the default (not inside a lambda there), by name.

## Additive standard library and builtin pins

Module contracts are in `SPEC.md` §8 and `spec/std/<name>.md`; the builtin set
and signatures are in `SPEC.md` §7. The additive pins here are:

### Standard library

- `csv.parse` drops a carriage return outside quotes. `csv.encode` adds no final newline. See `spec/std/csv.md`.
- `cli.parse_args` returns the spec's fields in order plus `positional`. See `spec/std/cli.md`.
- `query.parse` needs `@base64.decode` (in `safe`) for non-ASCII. See `spec/std/query.md`.

### Builtins

- `< > <= >=`, `min`, `max`, `sort_by`, `min_by` and `max_by` compare two numbers or two strings; mixed types are a failure.
- `length` works on lists, strings (counted in Unicode code points, `SPEC.md` §5), bytes and records (counted in keys).
- `empty?` is `true` for `[]`, `{}`, `""`, empty bytes and `nil`; `false` for non-empty values; numbers, booleans, functions and handles fail (`empty? needs a list, string, record, bytes or nil, got …`). It is not a type predicate; failures travel through it.
- `rest([])` is `[]`.
- `nth`, `take`, `drop`, `range`, `slice` and `format` need whole numbers.
- `num` accepts decimal syntax only (optional `-`, fraction, exponent; surrounding spaces trimmed). `num` of a number returns it.
- `slice` counts Unicode code points, clamps the end, and gives `""` when start > end.
- `lines` drops one trailing newline and strips `\r`; `lines("")` is `[]`.
- `has_keys?` is `false` for a non-record or for a non-string key.
- `get`, `set` and `without` need string keys for records; `get_or` takes a record string key (missing or `nil` gives the default) or a list whole-number index (out of range gives the default).
- `fail(x)` and `check(c, x)` with a non-string message use `str(x)`.
- `sum` needs a list of numbers.
- `format` takes 0 to 100 digits.
- `caps()` returns the granted capability names, sorted. `print` and `args` are capabilities (`@print`, `@args()`, both in `safe`); writing `print(...)` or `args()` is a static error whose message is `print is a capability: write @print(...)` or `args is a capability: write @args()`.
- **Number display.** A number prints with at most 15 significant digits: round the exact value to 15 significant digits, drop trailing zeros, and print. Whole numbers below 1e21 print in full (`1e15` prints `1000000000000000`); exponent form is used below 1e-4 and at 1e21 and above (`1e+21`, `1e-07`). Overflow prints `infinity`/`-infinity`. The rules plus the vectors here and in tests `01` and `18` (`0.1 + 0.2` → `0.3`, `1 / 3` → `0.333333333333333`, `2 / 3` → `0.666666666666667`, `1 / 7` → `0.142857142857143`, `10 / 3` → `3.33333333333333`) define the displayed text; an implementation matches these rules and vectors, not any particular host library's float formatting.

## Additive capabilities and CLI pins

The capability model, profiles, scope syntax, imports, `@meta.*`/`@debug.*`, and
CLI/REPL/debug behavior are defined in `SPEC.md` §8–§9, `spec/caps/`, and
`spec/host/cli.md`. Family files: network scopes and private addresses in
`spec/caps/network.md`; `net.connect` in `spec/caps/net.md`; HTTP client options
and limits in `spec/caps/http.md`; `@fs.*` in `spec/caps/fs.md`; `@shell` and
process capabilities in `spec/caps/proc.md`; `@json.*`, `@yaml.*`, `@regex.*`,
`@base64.*`, `@hash.*`, `@math.*`, `@time.*` in `spec/caps/pure.md`; `@args`,
`@input`, `@env`, `@eval`, `@now`, `@sleep`, `@uuid` in
`spec/caps/system.md`. The additive pins here are:

- **`input()`** strips the trailing newline; at end of input it is `nil` (see `spec/caps/system.md`).
- **`sleep(s)`** otherwise follows `spec/caps/system.md`; Ctrl-C during a sleep exits with code 130.
