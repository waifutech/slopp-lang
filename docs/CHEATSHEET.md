# Slopp cheat sheet

One page for writing Slopp. Exact rules: [SPEC.md](../SPEC.md). Every builtin: [BUILTINS.md](BUILTINS.md). Every capability: [CAPABILITIES.md](CAPABILITIES.md). Style: [STYLE.md](STYLE.md). I/O model: [IO.md](IO.md).

## Values and names

```elixir
price = 12.5                              # a name never changes
qty = 3
total = price * qty                       # 37.5
@print("Total: {total}")                  # Total: 37.5
@print('raw {text}')                      # raw {text}: single quotes don't interpolate
@print(empty?([]))                        # true: [], {}, "", empty bytes and nil
@print(empty?(nil))                       # true

xs = [10, 20, 30]                         # xs[0] is 10; no negative indexes
user = {name: "Ana", age: 30}             # user.name, user["name"]
@print(get_or(user, "email", "none"))     # none: default when missing or nil
@print(get_or({a: nil}, "a", "fallback")) # fallback
@print(get_or(["a", "b"], 5, "anon"))     # anon
older = {...user, age: 31}                # a new record; user is unchanged
more = [...xs, 40]                        # [10, 20, 30, 40]
[first, ...rest] = xs
@print("{first} {length(rest)}")          # 10 2
```

A missing field or key is a failure (`user.email`, `get(user, "email")`); `get_or` is the read that may find nothing. `0`, `false`, a function and a handle are not empty: `empty?(0)` fails.

## Functions and choices

```elixir
add = (a, b = 1) -> a + b
@print(add(2))                            # 3

size = n -> if(
  n > 100 ?> "huge",
  n > 10 ?> "big",
  "small",
)

@print(size(50))                          # big

label = u -> {
  return("anon") if empty?(u.name)        # a guard exits on one condition
  fail("no role") if not(has_keys?(u, ["role"]))

  "{u.name} ({u.role})"                   # the last line is the result
}

@print(label({name: "Ana", role: "admin"})) # Ana (admin)
@print(loop(1, n -> n * 2, n -> n > 100)) # 128: loop(start, step, done)
```

`if(c ?> a, c2 ?> b, default)` is the conditional form; arms are lazy, the first true wins. Comma pairs (`if(c, a, b)`) are accepted and rewritten to `?>` by `slopp fmt`. `return(v) if cond` and `fail(msg) if cond` are postfix guards at statement start. There is no `unless`.

## Pipes and holes

```elixir
orders = [{who: "ana", total: 30}, {who: "bo", total: 12}, {who: "ana", total: 20}]
@print(orders |> filter(o -> o.total > 15) |> map(o -> o.who) |> join(", ")) # ana, ana
@print(map([1, 2, 3], max(_, 2)))         # [2, 2, 3]: _ is a hole; max(_, 2) is a function
```

Builtins take their data first, so `xs |> map(f)` is `map(xs, f)`. A pipe inserts its value in the first argument (or into a `_` hole).

## Failures

A failure is a value. A call with a failed argument does not run: it returns that failure unchanged. The failure keeps travelling through ordinary calls until a `!`-named function or a type predicate receives it; only `!` handlers and type predicates (`failed?`, `nil?`, …) run with a failure.

```elixir
n = num("abc")
@print(failed?(n))                        # true
@print(n |> otherwise!(0))                # 0
@print(message!(n))                       # num: "abc" is not a number

safe_div = (a, b) -> if(b == 0 ?> fail("can't divide by zero"), a / b)
@print(safe_div(4, 2))                    # 2
@print(failures([safe_div(1, 0), 2]))     # [Error(can't divide by zero)]
```

An unhandled failure at top level stops with its message, location, call stack and exit 1. `@print(x, {stderr: true})` writes a normal line to stderr; `@exit(code)` stops with your code.

## Capabilities and grants

An `@` call is a capability: the host provides it and may withhold it. Pure host helpers such as `@json.parse` and `@hash.sha256` are still `@`; effects only happen through `@`. A script gets exactly the resolved profile + flags; `caps()` lists it. `@print` is core and `safe`.

```sh
slopp report.slopp                                  # default profile as built; --version shows it
slopp --caps=fs.load:data,fs.save:out report.slopp  # read ./data, write ./out
slopp --caps=http.request:api.example.com app.slopp
slopp check report.slopp                            # parse/static errors, ungranted capabilities
slopp fmt                                           # layout every *.slopp here
slopp caps                                          # print the resolved capability table
```

| Want to | Write | Grant |
| --- | --- | --- |
| read / write files | `@fs.load(path[, {raw, offset, length}])`, `@fs.save(path, text[, {append, mkdir}])`, `@fs.stat(path)`, `@fs.utimes(path, seconds)`, `@fs.delete(path[, {missing_ok}])`, `@fs.tempdir()` | `fs.load:<dir>`, `fs.save:<dir>`, `fs.stat:<dir>`, `fs.utimes:<dir>`, `fs.delete:<dir>`, `fs.temp` |
| list files | `@fs.list(dir)`, `@fs.glob(pattern)`, `@fs.walk(dir)` | `fs.list:<dir>`, `fs.glob:<dir>`, `fs.walk:<dir>` |
| files, bytes and streams | `@fs.patch`, `@fs.copy`, `@fs.hash`, `@fs.open`; `@stream.read/write/close/discard/copy`; `@http.download` | ride on `fs.load` / `fs.save`; download adds `http.request` |
| data helpers | `@json.parse/encode`, `@yaml.parse/encode`, `@regex.match/replace/find/find_all`, `@base64.encode/decode`, `@hash.sha256/md5/hmac/equal`, `@math.*`, `@time.*`, `@bytes.*` | core: `json`, `bytes`, `base64`, `hash`; optional: `yaml`, `regex`, `math`, `time` — all `safe` |
| call HTTP | `@http.request(method, url[, {headers, body, timeout, raw, form, files}])`, `@http.open(method, url[, {headers, body, stall}])` | `http.request:<host>` |
| run a command / process | `@shell(cmd[, opts])`, `@proc.start(argv[, opts])`, `@proc.wait(p[, {timeout}])`, `@proc.kill(p[, signal])` | `shell` for a string command; `exec:<program>` for argv |
| environment, time, random | `@env(name[, {default}])`, `@now()`, `@sleep(seconds)`, `@random()`, `@random.seeded(seed)`, `@random.next(s)`, `@uuid()` | `env:<name>`, `now`, `sleep`, `random`, `uuid` (`random.seeded` is `safe`) |
| time limit / concurrent | `@timeout(seconds, f)`, `@parallel([() -> a, () -> b])` | `timeout`, `parallel` (in `sandbox` / `shell`) |
| shared state | `@store()`, `@store.default()`, `@store.get/set/update/delete/clear/keys/cached` | `store` (`safe`) |
| print / input / args | `@print(x[, {stderr, newline, bytes}])`, `@input([{all: true}])`, `@args()`, `@script()` | `print` core; `input`/`args`/`script` `safe` |
| server, database, sockets | `@http.serve`, `@http.stop`, `@http.address`, `@db.open/query/exec/transaction/close`, `@ws.*`, `@net.connect` | see [CAPABILITIES.md](CAPABILITIES.md) |

A handle (`<store 1>`, `<db 1>`, `<server 1>`) is used through capabilities that take it first: `@store.get(s, key)`, not `s.get(key)`. Holding it is the permission.

## Modules and packages

```elixir
str = @import("std:strings", {})           # {} = no powers at all
{ ... } = @import("std:collections")       # bind every export
{ total } = @import("./lib/report.slopp")  # your table, capped by its #: needs header
semver = @import("gh:owner/semver@v1.2")   # pinned in slopp.lock; needs import:gh:owner/semver
```

`@import(path)` gives the module your capability table; pass a record or a list of held capability names to replace it (`{}` or `[]` = no powers; `caps()` = your whole table). A module's last value is its export. A local module may start with `#: needs fs.load:data` — a ceiling and a requirement; `slopp check` verifies it and `slopp tree` shows the graph. Remote imports (`gh:` / `git:`) are pinned in `slopp.lock`; `slopp update` bumps them. Standard modules: `collections`, `strings`, `path`, `csv`, `query`, `cli`, `test`, plus optional `lines`, `fetch`, `router`.

## Big files

```elixir
lines = @import("std:lines")
s = @fs.open("events.jsonl")               # "read" mode is the default
n = lines.fold(s, 0, (acc, line) -> acc + 1)
@stream.close(s)

url = "https://example.com/model.bin"
@http.download(url, "model.bin", {resume: true})
@fs.delete("old.log", {missing_ok: true})
```

`std:lines.fold(stream, init, step)` reads a stream in 1 MiB chunks without loading the file. A write stream must be closed (or discarded); an unclosed write fails at script end. `@fs.stat(p)` returns `nil` when a path is absent; `@fs.delete` fails on a missing path unless `{missing_ok: true}`.

## Tests

Put tests in `report.test.slopp` next to `report.slopp`; end the file with a record of named tests. Run with `slopp test` (`--run=text` filters by name).

```elixir
{ total } = @import("./report.slopp")
fake_http = (method, url, opts) -> {status: 200, headers: {}, body: "[]"}

# a table replaces the module's whole capability table: list everything it needs
app = @import("./app.slopp", {"http.request": fake_http, "json.parse": @json.parse})

{
  "empty list totals 0": () -> expect(total([]), 0),
  "skips refunds": () -> expect(total([{total: 5, status: "refunded"}]), 0),
}
```

`expect(actual, expected)` names the first difference. Matchers from `t = @import("std:test")`: `t.any`, `t.number`, `t.text`, `t.boolean`, `t.list`, `t.record`, `t.contains`, `t.matches`, `t.close`, `t.partial({...})`, `t.each(m)`, `t.one_of([...])`; `t.fails!(x, "part")` checks an expected failure. A test file gets `safe` plus `import` for the current directory and each test path; anything outside needs a fake.

## Builtins at a glance

Builtins need no grant, work in every Slopp, and take their data first: `xs |> map(f)` is `map(xs, f)`. Operators are functions too: `+(1, 2)` is `1 + 2`.

- **Lists:** `map filter reduce length empty? sum count find find_index any? all? first second third last rest nth take drop take_while range append insert remove_at set concat zip sort sort_by min max min_by max_by group_by apply`
- **Text:** `str num split join replace slice trim upper lower lines contains? starts_with? ends_with?`
- **Records:** `keys values pairs from_pairs get get_or set merge without has_keys?`
- **Numbers:** `round floor ceil abs format min max int float div`
- **Types (only these receive failures):** `failed? nil? number? string? bool? bytes? list? record? function? handle?`
- **Emptiness:** `empty?` is `true` for `[]`, `{}`, `""`, empty bytes and `nil`; `false` for other values; numbers, booleans, functions and handles fail
- **Failures and control:** `fail otherwise! message! failures successes check expect loop if and or not caps` (reserved: `if`, `and`, `or`, `return(v)`, `fail`, `true`, `false`, `nil`, `match`; `if`/`and`/`or`/`return` are never values)

## Coming from Python or JS

| You might write | Write instead |
| --- | --- |
| `x = x + 1` (again in the same scope) | a new name: `x2 = x + 1` |
| `xs[0] = 5`, `user.age = 31` | `set(xs, 0, 5)`, `{...user, age: 31}` |
| `for x in xs:` / `while` | `map`, `filter`, `reduce`, `loop` |
| `if c: ... else: ...` | `if(c ?> a, b)` or `if(c1 ?> v1, c2 ?> v2, default)` |
| `try` / `catch` | failures are values: `otherwise!`, `failed?`, `message!` |
| `print(x)`, `open(f)` | `@print(x)`, `@fs.load(f)` (capabilities need `@` and a grant) |
| `xs.map(f)`, `s.upper()` | `map(xs, f)`, `upper(s)`; data first makes pipes work: `xs \|> map(f)` |
| `len(xs)` | `length(xs)` |
| `f"{x}"`, `` `${x}` `` | `"{x}"` |
| `r"\d{4}"`, `/\d{4}/` | `'\d{4}'` (single quotes; in `"..."`, `{4}` is interpolation) |
| `null`, `None`, `undefined` | `nil` |
| `===`, `!x`, `&&`, `\|\|` | `==`, `not(x)`, `and`, `or` |
| `x => x * 2`, `lambda x: x * 2` | `x -> x * 2` |
