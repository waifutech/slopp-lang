Slopp spec --- Stores: `store`
=============================

Part of the Slopp spec (`../../SPEC.md`): the capability mechanism, grants, profiles and handles are defined there (§5, §8, §9). This is the optional `store` family (`SPEC.md` §8 tiers); `@store` and `@store.default` are in the `safe` profile.

| Capability | Args | Returns | Scope | Default |
| --- | --- | --- | --- | --- |
| `@store` | 0--1 | handle `<store n>` | none | `safe` |
| `@store.default` | 0 | the default store | none | `safe` |
| `@store.get` `.set` `.delete` `.update` `.clear` `.keys` `.cached` | see below | | none (handle operations) | always |

-   Stores: a store is an in-memory key-value table held by a handle (`<store 1>`), for state shared across calls and tasks. `@store()` / `@store(options)` makes a new one; `@store.default()` returns the interpreter's one shared store, the same handle every time (it has the default limits and takes no options: `@store.default({max: 5})` → failure "the default store can't be configured; make your own with @store({...})"). Libraries should make their own store: the default one is a key space shared by everything holding `store.default`. Operations, all handle operations taking the store first:
    -   `@store.get(s, key, default = nil)`: the value, or `default` when the key is missing or expired.
    -   `@store.set(s, key, value, options = {})`: stores `value` and returns it; options `{ttl}`.
    -   `@store.delete(s, key)`: removes the key (missing is fine); returns `nil`.
    -   `@store.update(s, key, f, default)`: `f(current)` (`current` is `default` when missing) becomes the new value, which it returns; atomic across tasks. It is optimistic: if another task changed the key while `f` ran, `f` runs again with the new value; after 100 tries, failure "update on key visits gave up after 100 tries". `f` may run more than once, so it should have no side effects. When `f` returns a failure, nothing is stored and the failure is the result.
    -   `@store.clear(s)`: removes every key; returns `nil`.
    -   `@store.keys(s)`: the live keys, sorted.
    -   `@store.cached(s, key, ttl, f)`: the stored value if the key is live; otherwise `f()`, stored with `ttl` (seconds, or `nil` for no expiry) and returned. While several tasks miss the same key, `f` runs once and the others wait for its result. A failure from `f` is returned and not stored.

    Keys are text, else failure "store keys are text, got a number". Values are data or handles: a function anywhere inside a value → failure "a store can't hold functions". Values are copied compactly when stored (a slice of a big list doesn't keep the big list alive). Options of `@store`: `max` (entries; default 10,000; `nil` for no limit): when a `set` goes over, the least recently used entry (by `get`, `set`, `update` or `cached`) is dropped. `ttl` (seconds, default for every key; `nil` for none) and a per-key `ttl` in `set` (overrides it): an expired key behaves as missing. `max_bytes` (default `nil`): estimated size of the stored values (text: its bytes; numbers, booleans, `nil`, handles: 8; lists and records: the sum of their parts plus 8 per item); least recently used entries are dropped to stay under it; a single value bigger than the limit → failure "value too big for this store (2400 bytes, limit 1000)". `max` and `max_bytes` must be positive whole numbers or `nil`, `ttl` a positive number or `nil`, else failure "store needs max as a positive whole number or nil" (likewise for each); an unknown option → failure "store: unknown option size (use max, ttl, max_bytes)". Expired keys are removed a few at a time on writes and when read; there is no background sweeper. A store with no `ttl` is a deterministic in-process handle; any `ttl`, or `@store.cached` with a TTL, reads the clock and is nondeterministic. LRU eviction under `max` is deterministic given the access order, not under `@parallel`. `@store.cached(key, f)` is a combinator: its effects are those of `f`. Stores never close; a store is freed when nothing refers to it.

Error messages: "@store.get needs a store from @store(), got a string"; "store keys are text, got a number"; "update on key visits gave up after 100 tries"; "value too big for this store (2400 bytes, limit 1000)".

Conformance tests
-----------------

Same format as `../../CONFORMANCE.md`.

#### `25c_store.slopp`
```elixir
#: caps store, store.default, sleep
s = @store()
@print(s)
@print(@store.get(s, "a"))
@print(@store.get(s, "a", 0))
@print(@store.set(s, "a", [1, 2]))
@print(@store.get(s, "a"))
@print(@store.update(s, "visits", n -> n + 1, 0))
@print(s |> @store.update("visits", n -> n + 1, 0))
@print(@store.keys(s))
@store.delete(s, "a")
@store.delete(s, "nope")
@print(@store.keys(s))
calls = @store()
slow = () -> {
  @store.update(calls, "n", n -> n + 1, 0)
  "computed"
}
@print(@store.cached(s, "page", 60, slow))
@print(@store.cached(s, "page", 60, slow))
@print(@store.get(calls, "n"))
@print(message!(@store.cached(s, "bad", 60, () -> fail("no"))))
@print(@store.get(s, "bad", "not stored"))
@print(message!(@store.update(s, "visits", n -> fail("stop"), 0)))
@print(@store.get(s, "visits"))
@store.clear(s)
@print(@store.keys(s))

small = @store({max: 2})
@store.set(small, "a", 1)
@store.set(small, "b", 2)
@store.get(small, "a")
@store.set(small, "c", 3)
@print(@store.keys(small))

short = @store({ttl: 0.05})
@store.set(short, "x", 1)
@store.set(short, "y", 2, {ttl: 60})
@sleep(0.1)
@print([@store.get(short, "x"), @store.get(short, "y")])

tiny = @store({max_bytes: 10})
@print(message!(@store.set(tiny, "k", "this text is too long")))

@print(@store.default() == @store.default())
@print(@store.default() == s)
@print(message!(@store.default({max: 5})))
@print(message!(@store.set(s, 1, "x")))
@print(message!(@store.set(s, "f", [x -> x])))
@print(@store.set(s, "h", {seq: s}) |> keys)
@print(message!(@store.get("s", "a")))
@print(message!(@store({max: 0})))
@print(message!(@store({size: 3})))
@print(message!(s.get))
```

#### `25c_store.expected`
```text
<store 1>
nil
0
[1, 2]
[1, 2]
1
2
["a", "visits"]
["visits"]
computed
computed
1
no
not stored
stop
2
[]
["a", "c"]
[nil, 2]
value too big for this store (21 bytes, limit 10)
true
false
the default store can't be configured; make your own with @store({...})
store keys are text, got a number
a store can't hold functions
["seq"]
@store.get needs a store from @store(), got a string
store needs max as a positive whole number or nil
store: unknown option size (use max, ttl, max_bytes)
s.get: a handle has no fields; call its operations as capabilities, e.g. @store.get(s, "key")
```

What it checks: get with and without a default, set returning its value, update (atomic, returns the new value, in a pipe, a failing `f` stores nothing), delete, keys sorted, clear; `cached` runs `f` once and doesn't store failures; `max` drops the least recently used entry (`a` was read after `b`); store and per-key `ttl`; `max_bytes`; the default store is one handle and takes no options; keys must be text; functions can't be stored but handles can; bad arguments and options fail.
