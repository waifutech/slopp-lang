# Slopp style guide

A reviewer should see every effect and every exit in one scan. `slopp fmt` owns layout; `slopp check` owns correctness (grants, names, statement rules); this guide owns structure, naming and habits. Use only documented forms; the normative definition is [SPEC.md](../SPEC.md).

## The rule

Put the route at the top and the noise at the edges. Keep effects on the route where a reader can find them, helpers below computing values, and failures travelling to the top unless handled where something can act on them.

## Shape

- A tiny script that runs top to bottom stays linear at top level — no ceremony `main`.
- A script with helpers goes: imports → constants → `main` → helpers grouped under `# --- section ---` comments → one call to `main()` at the end.
- Libraries define; entry scripts run. A library ends with one export record and has no effects at top level. An entry script parses arguments, runs the route and lets failures reach the top. No file does both.
- Header: purpose, usage, then `#: needs` with each grant once and as narrow as works (exact folder, host or program). Core capabilities (`@print`, `@import`, `@exit`, `json.*`, `bytes.*`, `base64.*`, `hash.*`) are provided by every implementation and stay present whenever the resolved table holds them; listing them changes nothing. `slopp check` enforces the header; `slopp tree` shows it.

## Effects stay on the route

`@` calls reach the host. Keep effectful capabilities (files, processes, network, environment, shared state) in `main` or the route functions so every external action is visible in one place. Helpers compute; pure `@` helpers (`@json.parse`, `@hash.sha256`, `@math.sqrt`, `@time.format`) can sit wherever they read best.

## Failures

- Let failures reach the top: they print their message, location and call stack to stderr and exit 1.
- Handle a failure only where you can act on it. Do not wrap every call in `otherwise!` or turn a failure into a silent default on something that should have worked. A mid-chain `otherwise!` catches only the earlier stages; if that scope is not obvious, name the value before it.
- Exits are flat postfix guards at statement start: `fail("expected … got …") if cond` and `return(value) if cond`. `slopp fmt` prints single-arm exit guards that way. Effects stay prefix inside `if`. A used `if` needs all arms (a default); a multi-arm `if` is for choices decidable up front. `slopp fmt` keeps a one-line `if(c ?> a, b)` only when neither branch contains a comma, a nested `if`, or a lambda; otherwise it lays the parts one per line with the default on its own line.
- Error messages say what was expected, what was got, and where (file, id, URL, key) so the next person can fix it without reproducing it.

## Data flows forward

- Use as many pipe stages as the work needs. Put one stage per line once the chain wraps or runs past about three stages. Name a step when it has a domain meaning, is reused, or needs handling, not because the chain got long. Keep `@` effects at the start or end of a chain, and keep `f(g(x))` when it is obvious. Never bend a call into a pipe when the value is not its natural first argument.
- Resolve defaults once at the edge with `@env(name, {default})`, `get_or` and `std:path`; do not thread `if(nil?(x) ?> d, x)` through the route.
- Interpolate text with `"{name}: {value}"` instead of `+ str(...)` chains. Never interpolate values into `sql` or `sh`; pass parameters or argv.
- Use `map`, `filter`, `find`, `sort_by` and `group_by` for independent items; use `reduce` only when an item depends on the previous one, and never `reduce` + `append` to build a list.
- Use the standard library before writing a helper (`std:cli`, `std:collections`, `std:strings`, `std:path`, `std:csv`, `std:query`, `std:test`; optional modules exist only where their family or subfeature is provided). Check [BUILTINS](BUILTINS.md) and [STDLIB](STDLIB.md).
- Let the host move big data (`@fs.copy`, `@http.download`, `@stream.*`, `@proc` streams, `std:lines`); do not load large files into values. Bytes are hidden by default (`<bytes N>`); turn them into text only where the data is really text (`@bytes.to_text` is strict unless `{lossy: true}`), and use `@print(x, {bytes: "hex"})` when debugging. A single value is capped at 64 MiB.

## Names and comments

- `snake_case` for functions, values and fields; `UPPER_SNAKE` for top-level constants.
- `?` only on predicates; `!` only on functions that handle failures; effectful functions read as verbs. Never use reserved words as names.
- Comments state contracts and reasons, not what the line already says. `# --- section ---` comments are for navigation only.
- Tag embedded code on the opening line of a multi-line triple string (`'''sql`, `'''json`, `'''yaml`); tags are hints for the host, stripped from the value and ignored by evaluation. Use raw `'''` for code, and never interpolate values into tagged `sql` or `sh`.

## Behavior objects

A behavior object is a plain record of functions, with or without state. The function that constructs one is named in `UpperCamelCase` (`Parser(config)`, `Session(config)`); nothing else uses that case. The capital marks a constructor, not a type: Slopp has no types or classes. The record you get back, and its fields, stay `snake_case` (`p = Parser(cfg)`, `p.parse(x)`). Acronyms are words (`JsonCodec`), not `JSONCodec`; constructors never end in `?` or `!`. A bad configuration is returned as a failure like any call. Keep state in the closure or pass it explicitly (`step(state)` returns the next state); use a handle (`@store`) only when state must be shared. Compose with spread (`{...Base(c), extra: f}`); there are no hierarchies.

**No class-based OOP (Simula-style), ever.** No classes, instances, constructors in the class sense, `new`, `this`/`self`, inheritance, prototypes, interfaces/protocols, receiver-bound methods, operator overloading, or mutable instance fields. A behavior object is a plain record of functions; calling a constructor is an ordinary function call. `slopp check` enforces the naming rule: an `UpperCamelCase` binding must be a function (and constructors cannot end in `?` or `!`).

## Secrets

- Do not print headers or environment values: `@print(response.headers)` and `@print(@env("TOKEN"))` leak secrets into logs. Print the one field you need, or a status. A digest is not a safe display for a secret that can be guessed.
- Pass secrets to child processes through `env`, never argv: command-line arguments are visible in the process list.
- `@shell` and `@proc.start` children inherit your environment and full user rights; grants govern only what the script calls. Prefer argv lists with narrow `exec:<program>` grants when you can.
- Error messages redact URL user info and the values of `token`, `key`, `secret`, `sig`, `signature`, `password` and `auth` query parameters, but do not rely on that for custom logs.

## Habits generated code gets wrong

These are the places a generated script usually goes wrong first. They are style, not correctness rules — `slopp check` will not catch them.

| Habit | Do instead |
|---|---|
| `otherwise!` around every call, or a default that hides a real failure | Let the failure reach the top; handle it only where you can act |
| `x = get_or(r, "k", nil)` followed by `nil?(x)` checks | Give `get_or` a real default, or let a missing field fail |
| Guessing an API or writing a helper before looking | Read [BUILTINS](BUILTINS.md), [STDLIB](STDLIB.md), or the `slopp check` hint |
| Rebinding builtin names (`count`, `max`, `min`, `str`, `sum`) | Use fresh descriptive names; keep builtins callable |
| Building a list with `reduce` + `append` | Use `map`, `filter`, `group_by`, `flatten` or `join` |
| Translating a loop or recursion into index juggling | Use `map`, `filter`, `loop` or a named helper |
| `"-" + str(id) + "  " + state` | `"-{id}  {state}"` |
| Deeply nested calls, or an `@` effect in the middle of a chain | A forward pipe; effects at the start or end |
| Omitting `#: needs` or granting `shell` / a broad folder | Write `#: needs` first; grant the exact scope |
| `@import("gh:…", caps())` just to make a remote import work | Pass the narrowest list that works; never hand a remote package `caps()` unless you would run its code by hand |
| `x = @fs.save(p, t)` where `x` is never read | Write the call as a statement so its failure stops the run; use the value or handle it explicitly |
| A bare `x == 5` or `user.email` line, or `ok and @do()` | Use `check(...)` / `fail(...) if not(...)` / `if(ok ?> @do())`; discarded expressions are errors |
| One file that does several unrelated jobs | One file, one job; past roughly 150 lines move helpers into a library |
| Nested partials like `f(g(_, _))` or clever holes | Use holes only in simple calls; name a lambda when a partial gets nested |
| Comments that narrate the next line | State the contract or reason; use section comments for navigation |

## Before finishing

Run `slopp fmt`, `slopp check` and `slopp test` (if there are tests). Make sure grants match what the code uses; `slopp tree` shows a script's `#: needs` headers and import graph. Use only documented built-ins and `std:` helpers — do not guess at an API.

## A script with helpers

```elixir
# greet.slopp: greet people by name.
# usage: slopp greet.slopp [--shout] <names...>
#: needs args
cli = @import("std:cli")

main = () -> {
  o = cli.parse_args(
    @args(),
    {shout: {type: "bool", help: "upper case"}},
    "Greet people",
  )

  fail("name at least one person") if empty?(o.positional)

  clean = o.positional |> map(trim) |> filter(n -> not(empty?(n)))

  return(nil) if empty?(clean)

  clean |> map(greet(_, o.shout)) |> join("\n") |> @print
}

greet = (name, shout) -> {
  text = "Hello, {trim(name)}!"

  if(shout ?> upper(text), text)
}

main()
```

## A tiny script stays linear

```elixir
# listnames.slopp: print the lines of a directory listing that contain a needle.
# usage: slopp --caps=exec:ls listnames.slopp <needle>
#: needs exec:ls, args
argv = @args()

fail("usage: listnames.slopp <needle>") if empty?(argv)

needle = argv[0]

r = @shell(["ls", "-1"])

fail("ls failed: {trim(r.stderr)}") if r.code != 0

lines(r.stdout)
  |> filter(l -> contains?(l, needle))
  |> join("\n")
  |> @print
```
