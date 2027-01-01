Slopp spec --- `std:cli`
=======================

Part of the Slopp spec (`../../SPEC.md`, §8 "Standard library"). Core module (`SPEC.md` §8): every conforming implementation provides it. The module is plain Slopp; its source (`impl/slopp/std/cli.slopp`) is the reference implementation.

-   `std:cli`: `parse_args(argv, spec, description)`; `spec` is `{name: {type, default, help, short}}` with `type` `"string"` (default), `"number"` or `"bool"`; flags `--name=value`, `--name value`, `--flag` (bools), and a one-letter `short` alias `-n value`/`-n=value`; positional arguments under `positional`; `--` ends the flags (the rest of `argv` becomes positional); an unknown flag, a bad number, or `--help` → a failure whose message is the usage text.
-   `run(f, {name = ""})` calls `f()`; on a failure it prints `name: message` (or just the message without `name`) to stderr and exits 1; `@exit` inside `f` keeps its code.
-   `commands(argv, spec, description, {default, usage})` dispatches `argv[0]` to `spec[command].run(args)`; `help` or `--help` prints the usage and returns `nil`; an empty `argv` runs the `default` command if named, else fails with the usage; an unknown command fails with `unknown command: X` plus the usage. An explicit `usage` overrides the generated command list.

Error messages: failures carry the usage text.

Conformance tests
-----------------

Same format as `../../CONFORMANCE.md`.

#### `24f_cli.slopp`
```elixir
cli = @import("std:cli")
spec = {name: {help: "who to greet"}, times: {type: "number", default: 1, help: "how many"}, loud: {type: "bool", help: "shout"}}
@print(cli.parse_args(["--name=Ana", "--times", "3", "--loud", "extra"], spec, "Greets people"))
@print(cli.parse_args([], spec, "Greets people"))
@print(failed?(cli.parse_args(["--bogus"], spec, "Greets people")))
@print(failed?(cli.parse_args(["--times=x"], spec, "Greets people")))
usage = message!(cli.parse_args(["--help"], spec, "Greets people"))
@print(starts_with?(usage, "Greets people"))
@print(contains?(usage, "--times"))
```

#### `24f_cli.expected`
```text
{name: "Ana", times: 3, loud: true, positional: ["extra"]}
{name: nil, times: 1, loud: false, positional: []}
true
true
true
true
```

What it checks: values come back in the spec's order, then `positional`; a missing flag gets its default (`nil` without one, `false` for a bool); `--help` and bad input are failures carrying the usage text.
