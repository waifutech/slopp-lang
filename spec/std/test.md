Slopp spec --- `std:test`
========================

Part of the Slopp spec (`../../SPEC.md`, §8 "Standard library"). Core module (`SPEC.md` §8): every conforming implementation provides it. The module is plain Slopp; its source (`impl/slopp/std/test.slopp`) is the reference implementation.

-   `std:test`: matchers for `expect` (functions, by the matcher rule in `expect`), `fails!`, and capability-swap fakes. Used as a record: `t = @import("std:test")`.
    -   Kinds: `any` (anything), `number`, `text`, `boolean`, `list`, `record` → "expected a number, got "x"".
    -   `contains(item)`: text containing `item` (text), or a list with an item that matches `item` (a value or a matcher) → "expected text containing "z", got "abc"", "expected a list containing 3, got [1, 2]".
    -   `matches(pattern)`: text matching the pattern (`@regex.match`; this matcher needs the optional `regex` family, `SPEC.md` §8, and exists only where that family is claimed — the rest of `std:test` is core) → "expected text matching "^y", got "x"".
    -   `close(n, tolerance)`: a number within `tolerance` of `n` → "expected 3.14 give or take 0.01, got 3.2".
    -   `partial(fields)`: a record with at least these fields, each matching (other fields are allowed) → "status: expected 201, got 200", "missing: missing, expected 1".
    -   `each(m)`: a list whose every item matches `m` → "[0]: expected a number, got "x"".
    -   `one_of(options)`: matches one of the options (values or matchers) → "expected one of [1, 2], got 4".
    -   `fails!(x, part = "")`: not a matcher (a failed value travels past `expect`); called directly. `nil` when `x` is a failure whose message contains `part`; otherwise a failure: "expected a failure, got 5", "expected a failure mentioning "zzz", got "…"".
    -   `fake_http(routes)`: returns a function suitable for the `"http.request"` import-table entry. `routes` is a list of `{method, url, status = 200, headers = {}, body = ""}` records; method is compared case-insensitively and URL exactly; an unknown route fails `fake_http: no fake route for <method> <url>`. It covers `http.request` only, not `http.open`/streams.
    -   `fake_now(start = 0)`: returns a zero-argument function suitable for the `"now"` table entry, always returning `start`.
    -   `fake_fs(files)`: `files` maps exact path strings to text/bytes; returns a function suitable for the `"fs.load"` table entry. A missing fake path fails `fake_fs: no fake file <path>`. Options are ignored (`{raw: true}` returns the stored value as-is), and `./a.txt` differs from `a.txt`. Read-only: it does not fake `fs.save`, `fs.stat`, streams or other `fs.*` entries; add those to the table manually if needed. Use it as `{"fs.load": t.fake_fs(files)}`.

Error messages: as listed; values are shown as written (strings quoted). Nested matchers report the full path: `expect({body: r}, {body: t.partial({tags: t.each(t.number)})})` → "body.tags[0]: expected a number, got "x"".

Conformance tests
-----------------

Same format as `../../CONFORMANCE.md`.

#### `24l_test_matchers.slopp`
```elixir
#: families regex
t = @import("std:test")
show! = r -> @print(if(failed?(r), message!(r), "ok"))
resp = {status: 200, headers: {a: "b"}, body: '[{"id": 1}]', id: 7, tags: ["x", "y"], price: 3.1416}
show!(expect(resp, {status: 200, headers: t.any, body: t.matches('^\[\{'), id: t.number, tags: t.each(t.text), price: t.close(3.14, 0.01)}))
show!(expect(resp, t.partial({status: 200, id: t.number})))
show!(expect(resp, t.partial({status: 201})))
show!(expect(resp, t.partial({missing: 1})))
show!(expect({body: resp}, {body: t.partial({tags: t.each(t.number)})}))
show!(expect(resp, {status: t.one_of([200, 204]), headers: t.record, body: t.contains("id"), id: 7, tags: t.contains("y"), price: t.number}))
show!(expect(5, t.text))
show!(expect(true, t.boolean))
show!(expect("abc", t.contains("z")))
show!(expect([1, 2], t.contains(3)))
show!(expect([{a: 1}, {a: 2}], t.contains(t.partial({a: 2}))))
show!(expect(3.2, t.close(3.14, 0.01)))
show!(expect("x", t.matches("^y")))
show!(expect(4, t.one_of([1, 2])))
show!(t.fails!(num("abc"), "not a number"))
show!(t.fails!(num("abc"), "zzz"))
show!(t.fails!(5))
show!(t.fails!(fail("x")))
show!(expect([[1, "a"]], t.each(t.each(t.number))))
```

#### `24l_test_matchers.expected`
```text
ok
ok
status: expected 201, got 200
missing: missing, expected 1
body.tags[0]: expected a number, got "x"
ok
expected text, got 5
ok
expected text containing "z", got "abc"
expected a list containing 3, got [1, 2]
ok
expected 3.14 give or take 0.01, got 3.2
expected text matching "^y", got "x"
expected one of [1, 2], got 4
ok
expected a failure mentioning "zzz", got "num: \"abc\" is not a number"
expected a failure, got 5
ok
[0][1]: expected a number, got "a"
```

What it checks: every matcher matching and not matching; matchers inside records and lists, and inside each other (`contains(partial(...))`, `each(each(...))`), with full paths in the messages; `fails!` with and without a message part.

#### `24m_test_fakes.slopp`
```elixir
t = @import("std:test")
http = t.fake_http([{method: "GET", url: "https://x/y", status: 201, body: "ok"}])
@print(str(http("GET", "https://x/y", {}).status) + " " + http("GET", "https://x/y", {}).body)
@print(message!(http("GET", "https://x/z", {})))
now = t.fake_now(12)
@print(str(now()))
fs = t.fake_fs({"a.txt": "hi"})
@print(fs("a.txt"))
@print(message!(fs("missing")))
```

#### `24m_test_fakes.expected`
```text
201 ok
fake_http: no fake route for GET https://x/z
12
hi
fake_fs: no fake file missing
```

What it checks: `fake_http` routes and unknown-route failure, `fake_now`, `fake_fs` load and missing-file failure.
