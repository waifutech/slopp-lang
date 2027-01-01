# Slopp built-in functions

Built-ins are always available, need no permission, never touch the outside world, and work the same in every Slopp. They are kept small: what most scripts need. Printing, arguments and everything else the host provides are capabilities (`@print`, `@args()`); more helpers live in the [standard library](STDLIB.md). Every built-in takes **its data first**, so it works in a pipe: `xs |> map(f)` is `map(xs, f)`.

Naming:
- a name ending in `?` answers yes or no;
- a name ending in `!` handles failures (see [Failures](#failures)).

Operators are functions too: `+(1, 2)` is `1 + 2`, and one can be passed as a value, as in `reduce(xs, 0, +)`. Infix is the usual form; prefix calls remain valid.

See the [Slopp specification](../SPEC.md) (§7) for the normative definition. Back to the [standard library](STDLIB.md).

## Math

| Function | What it does | Example | Result |
| --- | --- | --- | --- |
| `a + b` | add, or join two strings | `"ab" + "c"` | `abc` |
| `a - b`, `-a` | subtract, negate | `-(10, 4)` | `6` |
| `a * b` | multiply | `2 * -3` | `-6` |
| `a / b` | divide (dividing by 0 is a failure) | `10 / 4` | `2.5` |
| `a mod b` | remainder, with the sign of `b` | `-7 mod 3` | `2` |
| `round(x)` | nearest exact integer, .5 away from zero | `round(-2.5)` | `-3` |
| `floor(x)` | round down | `floor(-1.5)` | `-2` |
| `ceil(x)` | round up | `ceil(1.1)` | `2` |
| `abs(x)` | distance from 0 | `abs(-3)` | `3` |
| `format(x, digits)` | text with exactly `digits` decimals | `format(2, 3)` | `2.000` |
| `int(x)` | a whole number as an exact integer (a failure if not whole) | `int(3.0)` | `3` |
| `float(x)` | an explicit float conversion (may round) | `float(3)` | `3` |
| `div(a, b)` | floored integer division, paired with `mod` | `div(-7, 2)` | `-4` |

Numbers are either exact integers or floats: integer literals, integer tokens, `num("12")` and integer arithmetic stay exact with no size limit; a dot or exponent (`1.5`, `1e3`) means float. `/` is always float; `div`/`mod` are exact on integers; mixing an integer with a float fails if it can't be represented exactly as a float. Integers print all digits; floats print with up to 15 significant digits: `1 / 3` prints `0.333333333333333`, and `0.1 + 0.2` prints `0.3`. Because of binary floating point, `0.1 + 0.2 == 0.3` is `false`, so compare rounded values (`round`, `format`).

## Comparison and logic

| Function | What it does | Example | Result |
| --- | --- | --- | --- |
| `a == b`, `a != b` | equal / not equal (lists and records compare by content) | `{a: 1, b: 2} == {b: 2, a: 1}` | `true` |
| `< > <= >=` | order two numbers or two strings | `"apple" < "banana"` | `true` |
| `a and b` | both true (`b` is checked only if needed) | `true and false` | `false` |
| `a or b` | either true (`b` is checked only if needed) | `false or true` | `true` |
| `not(x)` | flip true/false | `not(true)` | `false` |
| `if(c ?> a, b)` | `a` if `c` is true, else `b` (only one side runs); as a statement `if(c ?> action)` discards the value | `if(2 > 1 ?> "yes", "no")` | `yes` |
| `if(c1 ?> a, c2 ?> b, …, d)` | the value after the first true condition, else the last value `d` (only that one runs) | `if(1 > 2 ?> "a", 2 > 1 ?> "b", "c")` | `b` |

Comparisons don't chain: write `a < b and b < c`, not `a < b < c` (a parse error). `if`, `and` and `or` can't be passed as values; write a function instead, e.g. `(a, b) -> a and b`. The comma-pair form `if(c, a, b)` is accepted and `slopp fmt` rewrites it to `?>`.

## Lists

| Function | What it does | Example | Result |
| --- | --- | --- | --- |
| `length(xs)` | number of items (also characters of a string, bytes of a bytes value, keys of a record) | `length([1, 2, 3])` | `3` |
| `empty?(v)` | is it an empty list, string, record or bytes, or `nil` (wrong kinds fail) | `empty?({})` | `true` |
| `first(xs)`, `second`, `third`, `last` | one item (a failure if there aren't enough) | `last([1, 2, 3])` | `3` |
| `nth(xs, i)` | item at position `i`, counting from 0; same as `xs[i]` | `nth([5, 6, 7], 1)` | `6` |
| `rest(xs)` | everything but the first | `rest([1, 2, 3])` | `[2, 3]` |
| `take(xs, n)` | the first `n` items (a negative count is a failure; an oversized count clamps) | `take([1, 2, 3], 2)` | `[1, 2]` |
| `drop(xs, n)` | all but the first `n` items (same count rules as `take`) | `drop([1, 2, 3], 2)` | `[3]` |
| `append(xs, x)` | add one item at the end | `append([1, 2], 3)` | `[1, 2, 3]` |
| `insert(xs, i, x)` | add one item at position `i` (`i` can be the length: at the end) | `insert([1, 3], 1, 2)` | `[1, 2, 3]` |
| `remove_at(xs, i)` | remove the item at position `i` | `remove_at([1, 2, 3], 0)` | `[2, 3]` |
| `set(xs, i, x)` | replace the item at position `i` | `set([1, 2, 3], 1, 9)` | `[1, 9, 3]` |
| `concat(xs, ys)` | join two lists | `concat([1], [2, 3])` | `[1, 2, 3]` |
| `range(a, b)` | numbers from `a` up to, not including, `b` | `range(0, 4)` | `[0, 1, 2, 3]` |
| `zip(xs, ys)` | pair items up (stops at the shorter list) | `zip([1, 2, 3], ["a", "b"])` | `[[1, "a"], [2, "b"]]` |
| `sum(xs)` | add up numbers (`sum([])` is 0) | `sum([1, 2, 3])` | `6` |
| `min(xs)`, `max(xs)` | smallest / largest (empty is a failure) | `max([3, 9, 4])` | `9` |
| `min(a, b)`, `max(a, b)` | the smaller / larger of two numbers or two texts | `min(3, 1)` | `1` |

To pull items out into names, write `[a, b] = xs`. `_` skips an item, `...rest` collects what's left (`[first, ...others] = xs`), and extra items are ignored. A list with fewer items than the pattern is a failure, just like `first([])`. List patterns also work as function parameters: `([k, v]) -> ...`.

### Lists with a function

| Function | What it does | Example | Result |
| --- | --- | --- | --- |
| `map(xs, f)` | apply `f` to every item | `map([1, 2, 3], x -> x * 10)` | `[10, 20, 30]` |
| `filter(xs, test)` | keep items that pass | `filter([1, 2, 3, 4], x -> x > 2)` | `[3, 4]` |
| `reduce(xs, start, f)` | combine items one by one | `reduce([1, 2, 3], 0, (total, x) -> total + x)` | `6` |
| `count(xs, test)` | how many pass | `count([1, 2, 3, 4], x -> x > 2)` | `2` |
| `find(xs, test)` | first item that passes, or `nil` | `find([1, 2, 3], x -> x > 1)` | `2` |
| `find_index(xs, test)` | position of the first item that passes, or `nil` | `find_index([5, 6, 7], x -> x > 5)` | `1` |
| `apply(xs, f)` | call `f` with the list's items as its arguments, like `f(...xs)` | `apply([2, 3], (a, b) -> a * b)` | `6` |
| `any?(xs, test)` | does any pass? | `any?([1, 2, 3], x -> x > 2)` | `true` |
| `all?(xs, test)` | do all pass? | `all?([1, 2, 3], x -> x > 2)` | `false` |
| `take_while(xs, test)` | items from the start while they pass | `take_while([1, 2, 5, 1], x -> x < 3)` | `[1, 2]` |
| `sort(xs, before)` | sort; `before(a, b)` says if `a` comes first | `sort([3, 1, 2], (a, b) -> a < b)` | `[1, 2, 3]` |
| `sort_by(xs, key)` | sort by a computed key, smallest first | `sort_by(["ccc", "a", "bb"], s -> length(s))` | `["a", "bb", "ccc"]` |
| `min_by(xs, key)`, `max_by` | item with the smallest / largest key | `max_by(["a", "ccc", "bb"], s -> length(s))` | `ccc` |
| `group_by(xs, key)` | record of lists, keyed by the key as text | `group_by([1, 2, 3, 4], x -> x mod 2)` | `{"1": [1, 3], "0": [2, 4]}` |

Sorting is stable: items with equal keys keep their order. To sort largest first, negate the key: `sort_by(orders, o -> -o.total)`. A comparator or predicate must return a boolean; any other result is a failure.

## Text

| Function | What it does | Example | Result |
| --- | --- | --- | --- |
| `str(x)` | any value as text | `str(42) + "!"` | `42!` |
| `num(s)` | text as a number: integer strings become exact integers, dot/exponent strings become floats (a failure if it isn't a number) | `num("3.5") + 1` | `4.5` |
| `split(s, sep)` | cut into a list; with `""`, the characters | `split("a,b,c", ",")` | `["a", "b", "c"]` |
| `join(xs, sep)` | glue a list together (`sep` defaults to `""`; non-strings go through `str`) | `join([1, 2, 3], "-")` | `1-2-3` |
| `replace(s, from, to)` | replace every occurrence (an empty `from` is a failure) | `replace("a-b-c", "-", "+")` | `a+b+c` |
| `slice(s, start, end)` | characters from `start` up to, not including, `end` (`end` defaults to the end) | `slice("abcdef", 1, 4)` | `bcd` |
| `trim(s)` | remove surrounding spaces | `trim("  hi  ")` | `hi` |
| `upper(s)`, `lower(s)` | change case | `upper("abc")` | `ABC` |
| `lines(s)` | split into lines | `lines("a\nb\n")` | `["a", "b"]` |
| `contains?(s, part)` | does `s` contain `part`? | `contains?("hello", "ell")` | `true` |
| `starts_with?(s, p)`, `ends_with?(s, p)` | does `s` start / end with `p`? | `ends_with?("report.csv", ".csv")` | `true` |

Text in double quotes can include values: `"Hi {name}, you are {age}"`. Write `\{` for a literal brace. Single-quoted text is taken as is, which suits JSON: `'{"a": 1}'`. Lengths and positions count Unicode code points.

## Records

| Function | What it does | Example | Result |
| --- | --- | --- | --- |
| `r.key` | a field; a failure if the key is missing | `{a: 1}.a` | `1` |
| `get(r, "key")` | a field by name; a missing key is a failure (same as `r["key"]`) | `get({a: 1}, "a")` | `1` |
| `get_or(r, "key", default)` | a field, or `default` if missing or `nil`; with a list: `get_or(xs, i, default)` is item `i` or `default` when out of range | `get_or({a: 1}, "b", 0)` | `0` |
| `set(r, "key", v)` | a copy with one field set | `set({a: 1}, "b", 2)` | `{a: 1, b: 2}` |
| `merge(r1, r2)` | a copy with `r2`'s fields on top | `merge({a: 1, b: 2}, {b: 3})` | `{a: 1, b: 3}` |
| `without(r, "key")`, `without(r, keys)` | a copy without a field, or without several | `without({a: 1, b: 2, c: 3}, ["a", "c"])` | `{b: 2}` |
| `keys(r)` | field names, in order | `keys({a: 1, b: 2})` | `["a", "b"]` |
| `pairs(r)` | `[key, value]` pairs, in order | `pairs({a: 1, b: 2})` | `[["a", 1], ["b", 2]]` |
| `from_pairs(xs)` | a record from `[key, value]` pairs (keys through `str`) | `from_pairs([["x", 1], ["y", 2]])` | `{x: 1, y: 2}` |
| `values(r)` | field values, in order | `values({a: 1, b: 2})` | `[1, 2]` |
| `has_keys?(r, names)` | are all these fields present? (non-record is `false`) | `has_keys?({a: 1}, ["a", "b"])` | `false` |

Records never change; `set`, `merge` and `without` return new ones. `{...r, b: 3}` is a shorter `merge`. To pull fields out into names, write `{name, age: years} = user`; `{id, ...rest} = user` also collects the other fields into `rest`. An absent field uses the pattern's default when written (`{email = nil}`), else is a failure; a key holding `nil` is present.

`get` fails on a missing key so a misspelled field name stops where it is read instead of turning into `nil` that fails later; `get_or` is the form for fields that may be absent. A key holding `nil` is present, so `get` returns `nil` for it while `get_or` falls back to the default.

## Checking types

These predicates are total and are the only non-`!` built-ins that receive a failure instead of passing it on.

| Function | True for | Example | Result |
| --- | --- | --- | --- |
| `failed?(x)` | a failure | `failed?(1 / 0)` | `true` |
| `nil?(x)` | `nil` | `nil?(get_or({a: 1}, "b", nil))` | `true` |
| `number?(x)` | a number | `number?("5")` | `false` |
| `string?(x)` | text | `string?("5")` | `true` |
| `bytes?(x)` | bytes value | `bytes?(@bytes.from_hex("00"))` | `true` |
| `bool?(x)` | `true` or `false` | `bool?(1 < 2)` | `true` |
| `list?(x)` | a list | `list?([1])` | `true` |
| `record?(x)` | a record | `record?({})` | `true` |
| `function?(x)` | a function | `function?(x -> x)` | `true` |
| `handle?(x)` | a handle (a runtime-owned value such as a random sequence, store, server, database, WebSocket, room, stream or process) | `handle?(1)` | `false` |

`record?(failure)` is `false`. A list or record can hold failures as items; display shows an item as `Error(msg)`.

## Failures

A failure means "this couldn't be done". It passes through every function except those ending in `!` (and the type checks above). If it reaches the top of the script, the script stops with the message and its location. A `!` value must bind to a `!` name; a mismatch in either direction is a static error at `=`.

| Function | What it does | Example | Result |
| --- | --- | --- | --- |
| `fail(message)` | make a failure (reserved word: cannot be bound or used as a record key; stays a callable builtin) | `message!(fail("no stock"))` | `no stock` |
| `otherwise!(x, fallback)` | `x`, or `fallback` if `x` failed (`fallback` is evaluated eagerly) | `otherwise!(num("x"), 0)` | `0` |
| `message!(x)` | the text of a failure (a failure if `x` isn't one) | `message!(1 / 0)` | `division by zero` |
| `failures(xs)` | only the failed items | `map(failures([1, fail("a"), 2]), message!)` | `["a"]` |
| `successes(xs)` | only the good items | `successes([1, fail("a"), 2])` | `[1, 2]` |
| `check(c, message)` | `nil` if `c` is true, else a failure | `message!(check(1 > 2, "too small"))` | `too small` |
| `expect(actual, expected)` | `nil` if equal, else a failure saying where they differ; a function in `expected` is a matcher ([`std:test`](STDLIB.md#stdtest)) | `message!(expect({a: [1, 2]}, {a: [1, 3]}))` | `a[1]: expected 3, got 2` |

Pipe style works too: `num(input) |> otherwise!(0)`. Your own handler must also have a `!` name: `report! = r -> if(failed?(r) ?> "problem: {message!(r)}", "ok")`. A failed argument to `expect` short-circuits the call and returns the failure (it is not a `!` handler).

## Repeating

| Function | What it does | Example | Result |
| --- | --- | --- | --- |
| `loop(start, step, done)` | apply `step` until `done` is true (`done` is checked first) | `loop(1, n -> n * 2, n -> n > 100)` | `128` |

Keep several values in a record: `loop({i: 0, total: 0}, s -> {i: s.i + 1, total: s.total + s.i}, s -> s.i == 5)` gives `{i: 5, total: 10}`.

## Capabilities

| Function | What it does |
| --- | --- |
| `caps()` | the names of the capabilities this script was granted |

`@print` is a core capability; `@args()` belongs to the optional `system` family. Capabilities are not built-ins: they are supplied by the host, may be gated, and are grouped into core and optional families (see [SPEC.md](../SPEC.md) §8 and `spec/caps/`).
