Slopp spec --- `std:lines`
==========================

Part of the Slopp spec (`../../SPEC.md`); standard-library modules are plain
Slopp source supplied by the implementation (reference implementation:
`impl/slopp/std/lines.slopp`). `std:lines` belongs to the optional `fs` family
(`SPEC.md` §8) and exists only where stream handles from `@fs.open` do: it reads a stream as lines without loading it all and never
closes the stream.

`fold(stream, init, step, options = {}) -> value` reads the stream in 1 MiB
chunks, splits on newlines, carries a partial last line across chunks, strips
one trailing `\r` from each complete line, passes empty lines through, and
yields a final unterminated line. It calls `step(acc, line)` for each line
and returns the final accumulator. `step` may call `fail`, which propagates.
The caller opens and closes the stream.

Options: `max_line` (positive integer, default 1 MiB) is the maximum line
length in bytes; a longer line fails with
`std:lines: line <n> is longer than <max_line> bytes; raise max_line`.
`lossy` (boolean, default false) selects strict UTF-8 decoding; `true`
replaces each maximal invalid subpart with U+FFFD (the WHATWG replacement
rule, `SPEC.md` §5). Invalid options fail with
`std:lines: max_line needs a positive number` or
`std:lines: lossy needs true or false`. The module exports `fold`; it uses
only language builtins and inherited capabilities, and does not construct
lines in memory beyond one line plus the current chunk.

JSONL use: `@json.parse(line)` in `step`. Very large files may need the host's
step-budget control (see `spec/host/cli.md`).

Example:
```elixir
lines = @import("std:lines")
s = @fs.open("data.txt", {mode: "read"})
n = lines.fold(s, 0, (acc, line) -> if(contains?(line, "[ERROR]") ?> acc + 1, acc))
@stream.close(s)
```

#### `fixtures/lines/data.txt`
```text
a
b

c
```

#### `28_lines_fold.slopp`
```elixir
#: caps fs.load:fixtures/lines
lines = @import("std:lines")
s = @fs.open("fixtures/lines/data.txt", {mode: "read"})
@print(lines.fold(s, [], (acc, line) -> append(acc, line)))
@stream.close(s)
```

#### `28_lines_fold.expected`
```text
["a", "b", "", "c"]
```

What it checks: `std:lines.fold` strips CR/newlines, preserves blank lines and a final line, and does not close the caller's stream.
