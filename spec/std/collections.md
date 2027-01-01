Slopp spec --- `std:collections`
===============================

Part of the Slopp spec (`../../SPEC.md`, §8 "Standard library"). Core module (`SPEC.md` §8): every conforming implementation provides it. The module is plain Slopp; its source (`impl/slopp/std/collections.slopp`) is the reference implementation.

-   `std:collections`: `pick(r, keys)` (missing key → failure "pick: no such key: x"); `sort_keys(r)`; `invert(r)` (values must be strings or numbers); `get_in(r, path, default = nil)`; `set_in(r, path, value)` (creates missing levels; a non-record level → failure); `deep_merge(r1, r2)` (records recursively; anything else `r2` wins); `map_values(r, f)`; `index_by(xs, key_fn)` / `index_by(xs, key_fn, resolve)` (keys `str(key_fn(x))`, first-seen order; without `resolve` a duplicate → failure "index_by: duplicate key: 42"; `resolve(existing, new)` is called in list order on each repeat and its result stored; a failing resolver's failure is the result); `keep_first`, `keep_last`; `chunk(xs, n)` (`n <= 0` → failure); `flatten(xs)` (one level); `unique(xs)`; `partition(xs, p)` → `{yes, no}`; `intersperse(xs, sep)`; `difference`, `intersection`, `union`, `symmetric_difference` (structural `==`, `xs` order, results without duplicates, O(n log n): seen values are grouped by a canonical text that equal values always share, and `==` decides within a group; functions all share one group, so they are compared one by one); `reverse(v)` (list or string); `count_by(xs, f)`, `frequencies(xs)` (keys through `str`, like `group_by`).

Error messages: "index_by: duplicate key: 42"; "pick: no such key: x"; "set_in: cannot set into a non-record".

Conformance tests
-----------------

Same format as `../../CONFORMANCE.md`.

#### `24a_collections_records.slopp`
```elixir
{ ... } = @import("std:collections")
user = {name: "Ana", age: 30, city: "Oslo"}
@print(pick(user, ["city", "name"]))
@print(message!(pick(user, ["zip"])))
@print(sort_keys({b: 1, a: 2}))
@print(invert({a: "x", b: 2}))
cfg = {db: {host: "x", port: 5432}}
@print(get_in(cfg, ["db", "port"]))
@print(get_in(cfg, ["db", "user"]))
@print(get_in(cfg, ["db", "user"], "root"))
@print(get_in(cfg, ["db", "host", "x"], 0))
@print(set_in(cfg, ["db", "port"], 1))
@print(set_in({}, ["a", "b"], 1))
@print(message!(set_in(cfg, ["db", "host", "x"], 1)))
@print(deep_merge({a: {x: 1, y: 2}, l: [1]}, {a: {y: 3}, l: [2]}))
@print(map_values({a: 1, b: 2}, n -> n * 10))
@print(cfg)
```

#### `24a_collections_records.expected`
```text
{city: "Oslo", name: "Ana"}
pick: no such key: zip
{a: 2, b: 1}
{x: "a", "2": "b"}
5432
nil
root
0
{db: {host: "x", port: 1}}
{a: {b: 1}}
set_in: cannot set into a non-record
{a: {x: 1, y: 3}, l: [2]}
{a: 10, b: 20}
{db: {host: "x", port: 5432}}
```

What it checks: record helpers return new records (`cfg` is unchanged); `get_in` falls back to the default at any level; `set_in` creates missing levels; `deep_merge` replaces lists.

#### `24b_collections_lists.slopp`
```elixir
{ ... } = @import("std:collections")
@print(chunk([1, 2, 3, 4, 5], 2))
@print(failed?(chunk([1], 0)))
@print(flatten([[1], [2, [3]], []]))
@print(unique([1, "1", 1, {a: 1, b: 2}, {b: 2, a: 1}, [1], [1]]))
@print(partition([1, 2, 3, 4], n -> n > 2))
@print(intersperse(["a", "b", "c"], "-"))
@print(difference([1, 2, 3], [2]))
@print(intersection([1, 2, 3], [3, 1, 4]))
@print(union([1, 2], [2, 3, "2"]))
@print(symmetric_difference([1, 2, 3], [3, 4]))
@print(reverse([1, 2, 3]))
@print(reverse("abc"))
@print(count_by(["a", "bb", "cc"], length))
@print(frequencies([1, "1", 2]))
f = x -> x
@print(length(unique([f, f, x -> x])))
@print(length(unique(range(0, 20000))))
```

#### `24b_collections_lists.expected`
```text
[[1, 2], [3, 4], [5]]
true
[1, 2, [3]]
[1, "1", {a: 1, b: 2}, [1]]
{yes: [3, 4], no: [1, 2]}
["a", "-", "b", "-", "c"]
[1, 3]
[1, 3]
[1, 2, 3, "2"]
[1, 2, 4]
[3, 2, 1]
cba
{"1": 1, "2": 2}
{"1": 2, "2": 1}
2
20000
```

What it checks: set operations follow `==` (`1` and `"1"` differ, records with reordered fields are equal, a function equals only itself) and stay fast on 20,000 items; `count_by`/`frequencies` go through `str`, so `1` and `"1"` count together.

#### `24c_index_by.slopp`
```elixir
{ ... } = @import("std:collections")
users = [{id: 1, name: "Ana"}, {id: 2, name: "Bo"}, {id: 1, name: "Cy"}]
@print(message!(index_by(users, u -> u.id)))
@print(index_by(take(users, 2), u -> u.id))
@print(index_by(users, u -> u.id, keep_first) |> map_values(u -> u.name))
@print(index_by(users, u -> u.id, keep_last) |> map_values(u -> u.name))
@print(index_by(users, u -> u.id, (a, b) -> {...a, name: a.name + "+" + b.name}) |> map_values(u -> u.name))
@print(group_by(users, u -> u.id) |> map_values(length))
@print(message!(index_by(users, u -> u.id, (a, b) -> fail("clash"))))
```

#### `24c_index_by.expected`
```text
index_by: duplicate key: 1
{"1": {id: 1, name: "Ana"}, "2": {id: 2, name: "Bo"}}
{"1": "Ana", "2": "Bo"}
{"1": "Cy", "2": "Bo"}
{"1": "Ana+Cy", "2": "Bo"}
{"1": 2, "2": 1}
clash
```
