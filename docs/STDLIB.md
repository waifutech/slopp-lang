# Slopp standard library

The standard library is a set of modules written in plain Slopp and supplied by the implementation, so a program needs no files or package install to use them. Load one with `@import("std:<name>")`. A module gets the capabilities of the script that imports it, like any import.

There are two ways to use a module:

```elixir
user = {name: "Ana", email: "ana@example.com", age: 30}

{ ... } = @import("std:collections")       # every name, used directly
@print(pick(user, ["name", "email"]))

path = @import("std:path")                 # one record, used with a dot
@print(path.join(["data", "2024", "sales.csv"]))
```

`collections` and `strings` export no built-in's name and are used with bind-all (`{ ... } = @import("std:collections")`). The others are used as records (`path = @import("std:path")`, `path.join(...)`) and may reuse a built-in's name.

Things that need the host, such as JSON, YAML, hashing, math, time or HTTP, are capabilities, not modules: call `@yaml.parse(text)` or `@math.sqrt(x)` directly. See [SPEC.md](../SPEC.md) §8 and `spec/caps/`.

Core modules are always available; optional modules exist only where their family or subfeature is claimed. Importing an absent module fails as an unknown module.

| Module | Tier / dependency | Spec |
| --- | --- | --- |
| `std:collections` | core | [`spec/std/collections.md`](../spec/std/collections.md) |
| `std:strings` | core | [`spec/std/strings.md`](../spec/std/strings.md) |
| `std:path` | core | [`spec/std/path.md`](../spec/std/path.md) |
| `std:csv` | core | [`spec/std/csv.md`](../spec/std/csv.md) |
| `std:query` | core | [`spec/std/query.md`](../spec/std/query.md) |
| `std:cli` | core | [`spec/std/cli.md`](../spec/std/cli.md) |
| `std:test` | core (`matches` needs the optional `regex` family) | [`spec/std/test.md`](../spec/std/test.md) |
| `std:lines` | optional: `fs` family | [`spec/std/lines.md`](../spec/std/lines.md) |
| `std:fetch` | optional: `http` family (needs `http.request` for the host) | [`spec/std/fetch.md`](../spec/std/fetch.md) |
| `std:router` | optional: `http.serve` subfeature | [`spec/caps/serve.md`](../spec/caps/serve.md) |

## `std:collections`

### Records

| Function | What it does | Example | Result |
| --- | --- | --- | --- |
| `pick(r, keys)` | a record with only these fields, in this order (a missing one is a failure) | `pick({a: 1, b: 2, c: 3}, ["c", "a"])` | `{c: 3, a: 1}` |
| `sort_keys(r)` | the same fields, sorted by name | `sort_keys({b: 1, a: 2})` | `{a: 2, b: 1}` |
| `invert(r)` | swap names and values (values must be text or numbers, without repeats) | `invert({a: "x", b: "y"})` | `{x: "a", y: "b"}` |
| `get_in(r, path)`, `get_in(r, path, default)` | a field inside nested records, or `default` (else `nil`) if any step is missing | `get_in({db: {port: 5432}}, ["db", "port"])` | `5432` |
| `set_in(r, path, value)` | a copy with a nested field set; missing levels are created; a non-record level is a failure | `set_in({}, ["db", "port"], 1)` | `{db: {port: 1}}` |
| `deep_merge(r1, r2)` | merge nested records; for anything else `r2` wins | `deep_merge({a: {x: 1, y: 2}}, {a: {y: 3}})` | `{a: {x: 1, y: 3}}` |
| `map_values(r, f)` | apply `f` to every value | `map_values({a: 1, b: 2}, n -> n * 10)` | `{a: 10, b: 20}` |

### Grouping and indexing

| Function | What it does | Example | Result |
| --- | --- | --- | --- |
| `index_by(xs, key)` | a record from `key(x)` to the item; two items with the same key are a failure | `index_by([{id: 1}, {id: 2}], u -> u.id)` | `{"1": {id: 1}, "2": {id: 2}}` |
| `index_by(xs, key, resolve)` | the same, and `resolve(existing, new)` decides what to keep for a repeated key | `index_by(["ant", "bee", "ape"], w -> slice(w, 0, 1), keep_last)` | `{a: "ape", b: "bee"}` |
| `keep_first`, `keep_last` | ready-made `resolve` functions | `index_by(["ant", "bee", "ape"], w -> slice(w, 0, 1), keep_first)` | `{a: "ant", b: "bee"}` |
| `count_by(xs, f)` | how many items give each `f(x)` | `count_by(["a", "bb", "cc"], length)` | `{"1": 1, "2": 2}` |
| `frequencies(xs)` | how many times each item appears | `frequencies(["a", "b", "a"])` | `{a: 2, b: 1}` |

Keys are text, made with `str` like [`group_by`](BUILTINS.md#lists-with-a-function), so `1` and `"1"` share a key. Keys keep first-seen order. `group_by(xs, f)` (a built-in) keeps every item in a list; `index_by` keeps one.

### Lists

| Function | What it does | Example | Result |
| --- | --- | --- | --- |
| `chunk(xs, n)` | cut into lists of `n` (the last may be shorter; `n <= 0` is a failure) | `chunk([1, 2, 3, 4, 5], 2)` | `[[1, 2], [3, 4], [5]]` |
| `flatten(xs)` | open nested lists, one level | `flatten([[1], [2, [3]]])` | `[1, 2, [3]]` |
| `partition(xs, test)` | `{yes, no}`: the items that pass and the rest | `partition([1, 2, 3, 4], n -> n > 2)` | `{yes: [3, 4], no: [1, 2]}` |
| `intersperse(xs, sep)` | put `sep` between items | `intersperse(["a", "b"], "-")` | `["a", "-", "b"]` |
| `reverse(v)` | a list or text, backwards | `reverse("abc")` | `cba` |

### Sets

These compare with `==` (so `1` and `"1"` differ, records with the same fields in another order are equal, and handles compare by identity), keep the order of the first list, and drop repeats. They stay fast on long lists.

| Function | What it does | Example | Result |
| --- | --- | --- | --- |
| `unique(xs)` | each item once | `unique([1, 2, 1, 3])` | `[1, 2, 3]` |
| `union(xs, ys)` | items in either | `union([1, 2], [2, 3])` | `[1, 2, 3]` |
| `intersection(xs, ys)` | items in both | `intersection([1, 2, 3], [3, 1])` | `[1, 3]` |
| `difference(xs, ys)` | items in `xs` but not `ys` | `difference([1, 2, 3], [2])` | `[1, 3]` |
| `symmetric_difference(xs, ys)` | items in exactly one | `symmetric_difference([1, 2], [2, 3])` | `[1, 3]` |

## `std:strings`

Positions and lengths count Unicode code points, like the built-ins.

| Function | What it does | Example | Result |
| --- | --- | --- | --- |
| `pad_start(s, n)`, `pad_start(s, n, ch)` | add `ch` (default a space) in front up to length `n` | `pad_start("7", 3, "0")` | `007` |
| `pad_end(s, n)`, `pad_end(s, n, ch)` | the same at the end | `pad_end("ab", 4, ".")` | `ab..` |
| `repeat(s, n)` | `s`, `n` times (negative is a failure) | `repeat("ab", 3)` | `ababab` |
| `capitalize(s)` | first letter up, the rest down | `capitalize("hELLO")` | `Hello` |
| `camel_case(s)` | `fooBarBaz` | `camel_case("foo-bar baz")` | `fooBarBaz` |
| `snake_case(s)` | `foo_bar` (an acronym is one word) | `snake_case("HTTPServer")` | `http_server` |
| `kebab_case(s)` | `foo-bar` | `kebab_case("fooBar")` | `foo-bar` |
| `start_case(s)` | `Foo Bar` | `start_case("foo_bar")` | `Foo Bar` |
| `index_of(s, part)` | where `part` first starts, or `nil` | `index_of("banana", "an")` | `1` |
| `last_index_of(s, part)` | where it last starts, or `nil` | `last_index_of("banana", "an")` | `3` |
| `occurrences(s, part)` | how many times it appears (not overlapping; empty `part` is a failure) | `occurrences("banana", "a")` | `3` |
| `trim_start(s)`, `trim_end(s)` | remove spaces at one end | `trim_end("  a  ") == "  a"` | `true` |

## `std:path`

Paths are text with forward slashes, so path handling is the same on every platform.

| Function | What it does | Example | Result |
| --- | --- | --- | --- |
| `path.join(parts)` | join with `/`, without doubling it | `path.join(["data/", "/2024", "x.csv"])` | `data/2024/x.csv` |
| `path.basename(p)` | the last part | `path.basename("data/x.csv")` | `x.csv` |
| `path.dirname(p)` | everything before it (`.` if nothing) | `path.dirname("data/x.csv")` | `data` |
| `path.stem(p)` | the last part without its extension | `path.stem("data/x.tar.gz")` | `x.tar` |
| `path.expand(p)` | replace a leading `~` or `~/` with `$HOME` (needs `env:HOME` for those paths; fails without the `env` grant; other paths pass through) | `path.expand("notes")` | `notes` |
| `path.normalize(p)` | collapse `//`, `.` and `..`; absolute paths keep `/` | `path.normalize("/a//b/../c/./d")` | `/a/c/d` |

## `std:csv`

| Function | What it does | Example | Result |
| --- | --- | --- | --- |
| `csv.parse(text)`, `csv.parse(text, delimiter)` | a list of records, named by the first row; every field is text (CSV has no types, so convert with `num` where you need numbers) | `csv.parse("name,age\nAna,30")` | `[{name: "Ana", age: "30"}]` |
| `csv.encode(rows)`, `csv.encode(rows, delimiter)` | text with a header row; fields with commas, quotes or newlines are quoted; no final newline | `lines(csv.encode([{a: 1, b: "x,y"}]))` | `["a,b", "1,\"x,y\""]` |

Use `num` to turn fields into numbers: `map(rows, r -> {...r, age: num(r.age)})`. A row with more or fewer fields than the header is a failure.

Performance (reference implementation): `csv.parse` takes a fast path for lines without quotes (`split` on the delimiter) and splits quoted lines into chunks on `"` so outside chunks are split by the delimiter and inside chunks are appended whole. Measured on the reference host: a 1 MB file (9,300 rows) took about 1.18 million steps (~0.09 s, ~76 MB allocated); a 5 MB file (44,900 rows) took about 5.7 million steps (~0.34 s, ~367 MB allocated). Both fit the default 10,000,000-step budget.

## `std:query`

| Function | What it does | Example | Result |
| --- | --- | --- | --- |
| `query.parse(text)` | a URL query as a record; `%20` and `+` decoded; a leading `?` optional; a repeated name gives a list; a key without `=` gives `""` | `query.parse("?q=red+shoes&size=9&size=10")` | `{q: "red shoes", size: ["9", "10"]}` |

## `std:cli`

`cli.parse_args(@args(), spec, description)` reads command-line flags described as data:

```elixir
cli = @import("std:cli")

opts = cli.parse_args(@args(), {
  name: {help: "who to greet"},
  times: {type: "number", default: 1, help: "how many times"},
  loud: {type: "bool", help: "shout"},
}, "Greets people")

@print(opts)
```

`slopp greet.slopp --name=Ana --times 2 --loud notes.txt` prints `{name: "Ana", times: 2, loud: true, positional: ["notes.txt"]}`.

- `type` is `"string"` (the default), `"number"` or `"bool"`; `short` gives a one-letter alias (`-n 2`, `-n=2`).
- Write `--name=value` or `--name value`; a bool flag is just `--loud`.
- A flag not given gets its `default`, else `nil` (`false` for a bool).
- Other arguments come back in `positional`; everything after `--` is positional.
- `--help`, an unknown flag or a bad number is a failure whose message is the usage text, so a script stops and shows it.

`cli.run(main, {name: "tool"})` calls `main()`; if it returns a failure, prints `tool: <message>` to stderr and exits 1 (`@exit` keeps its code). `cli.commands(argv, spec, description, {default, usage})` dispatches `argv[0]` to `spec[command].run(args)`: `help`/`--help` prints the usage and returns `nil`; an empty `argv` runs `default` if given, else fails with the usage; an unknown command fails with `unknown command: X` plus the usage; `usage` overrides the generated command list.

## `std:test`

Matchers for [`expect`](BUILTINS.md#failures), for tests. A matcher stands in for a value you can't or don't want to spell out, anywhere inside what you expect:

```elixir
test = @import("std:test")

response = {
  status: 200,
  headers: {a: "b"},
  body: '[{"id": 1}]',
  tags: ["x", "y"],
}

@print(
  expect(response, {
    status: 200,
    headers: test.any,
    body: test.matches('^\['),
    tags: test.each(test.text),
  }),
)
```

A mismatch names the place: `tags[2]: expected text, got 5`.

`std:test` also has capability-swap fakes for tests: `fake_http(routes)` for an `http.request` table entry, `fake_now(start)` for `now`, and `fake_fs(files)` for an `fs.load` entry. Each returns one table-entry function; pass them in the import table; unknown routes/files fail loudly.

The record or list you pass is still compared exactly: plain values must be equal, matchers check their own spot, and a field the actual value has but you didn't list is a mismatch (`id: not expected, got 7`). To ignore fields you don't care about, wrap the record: `expect(response, test.partial({status: 200}))`.

| Function | Matches | Example | Result |
| --- | --- | --- | --- |
| `test.any` | anything | `expect(5, test.any)` | `nil` |
| `test.number`, `test.text`, `test.boolean`, `test.list`, `test.record` | a value of that kind | `message!(expect("5", test.number))` | `expected a number, got "5"` |
| `test.contains(item)` | text containing `item`, or a list with an item that matches it | `message!(expect([1, 2], test.contains(3)))` | `expected a list containing 3, got [1, 2]` |
| `test.matches(pattern)` | text matching the pattern (needs the optional `regex` family) | `expect("x1", test.matches("^x[0-9]$"))` | `nil` |
| `test.close(n, tolerance)` | a number within `tolerance` of `n` | `expect(3.1416, test.close(3.14, 0.01))` | `nil` |
| `test.partial(fields)` | a record with at least these fields (others are fine) | `message!(expect({a: 1, b: 2}, test.partial({a: 2})))` | `a: expected 2, got 1` |
| `test.each(m)` | a list where every item matches `m` | `message!(expect([1, "x"], test.each(test.number)))` | `[1]: expected a number, got "x"` |
| `test.one_of(options)` | any of the options | `message!(expect(4, test.one_of([1, 2])))` | `expected one of [1, 2], got 4` |

Matchers combine: `test.contains(test.partial({id: 7}))` is a list with a record whose `id` is 7. Any function works as a matcher: it gets the value and returns `true` or `nil` to match, `false` or a failure (with its message) not to: `expect(n, x -> check(x > 3, "too small"))`.

`test.fails!(x, part = "")` checks that `x` is a failure whose message contains `part`. It isn't a matcher, because a failure doesn't reach `expect`; call it directly: `test.fails!(num("abc"), "not a number")`.

## `std:lines`

Stream lines or JSONL from an open read stream without loading the whole file, so a file larger than one value can still be handled line by line within the step budget. `lines.fold(stream, init, step, options = {})` reads 1 MiB chunks, splits on newlines, carries a partial last line across chunks, strips a trailing `\r`, passes empty lines through, and yields a final line without a newline; it does not close the stream. Calls `step(acc, line)` for each line and returns the final accumulator; a failure from `step` propagates.

Options: `max_line` (positive integer, default 1 MiB) is the maximum line length in bytes; a longer line fails with its line number. `lossy` (boolean, default `false`) selects strict UTF-8 decoding; `true` replaces invalid bytes with U+FFFD. Very large files may need the host step-budget control (`--max-steps=N`, `0` = unlimited; see [`spec/host/cli.md`](../spec/host/cli.md)).

```elixir
lines = @import("std:lines")
s = @fs.open("data.txt", {mode: "read"})
n = lines.fold(s, 0, (acc, line) -> if(contains?(line, "[ERROR]") ?> acc + 1, acc))
@stream.close(s)
```

JSONL: call `@json.parse(line)` in `step`. `std:lines` belongs to the optional `fs` family.

## `std:fetch`

JSON over HTTP, built on `@http.request`; the script needs `http.request` for the host. It belongs to the optional `http` family.

```elixir
fetch = @import("std:fetch")
user = fetch.get_json("https://api.example.com/users/1")
made = fetch.post_json("https://api.example.com/users", {name: "Ana"})
```

`get_json(url)` and `post_json(url, value)` return parsed JSON (or `nil` for an empty body). Unlike `@http.request`, a status outside 200–299 is a failure here, with the status and body in the message, so a failed request stops the script unless you handle it.

## `std:router`

Sends each web request to a handler by method and path, for [`@http.serve`](../spec/caps/serve.md). It belongs to the optional `http.serve` subfeature (experimental).

```elixir
router = @import("std:router")

app = router.Routes({
  "GET /": req -> "home",
  "GET /users/:id": req -> "user {req.params.id}",
  "POST /users": req -> {status: 201, body: "created"},
  "/files/*": req -> "file {req.params.rest}",
})
```

- A route is `"METHOD /path"`, or just `"/path"` for any method; the method is uppercase.
- `:name` matches one part of the path and gives it to the handler as `req.params.name`. A final `*` matches the rest, as `req.params.rest` (joined with `/`). Empty segments are ignored.
- The order doesn't matter: the most specific route wins. `GET /users/new` beats `GET /users/:id`, which beats `/users/*`.
- No route for the path answers `{status: 404, body: "not found"}`; a route for the path but not the method answers `{status: 405, headers: {allow: "GET, POST"}, body: "method not allowed"}`.
- Two routes that would match the same requests, such as `"GET /users/:id"` and `"GET /users/:name"`, are a failure when you call `routes`; malformed routes, a `*` that isn't last, a `:` without a name, or a handler that isn't a function are failures too.
- A WebSocket route is `"/chat": {ws: {open, message, close}}`: a fixed path, no method.

See [`spec/caps/serve.md`](../spec/caps/serve.md) for the request and response records and serving rules.
