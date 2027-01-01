Slopp spec --- Random numbers: `random`
======================================

Part of the Slopp spec (`../../SPEC.md`): the capability mechanism, grants, profiles and handles are defined there (§5, §8, §9). This is the optional `random` family (`SPEC.md` §8 tiers).

| Capability | Args | Returns | Scope | Default |
| --- | --- | --- | --- | --- |
| `@random` | 0 | number `[0,1)` | none | opt-in |
| `@random.seeded` | 1--2 | handle `<random n>` | none | `safe` |
| `@random.next` | 1 | number `[0,1)` | none (a handle operation: needs no grant) | always |

-   Random sequences: `@random()` is a number from the default source. `@random.seeded(seed, start = 0)` starts a sequence and returns a handle (`<random 1>`); `start` (a whole number, 0 or more) skips ahead by that many draws. A sequence is deterministic within one implementation: the same seed and `start` give the same numbers in the same build, and replaying a run with a logged seed works there. The generator algorithm is not specified, so two conforming implementations need not produce the same numbers for a seed, and tests check replay within one implementation only (`23h`). `@random.next(s)` returns the next number of `s`; anything but a sequence → failure "@random.next needs a sequence from @random.seeded, got a string". `@random(x)` with an argument → failure "@random takes no arguments; for a sequence use @random.next(s)". No `reset`: the same seed replays. A sequence lives as long as something refers to it; a module imported once shares its sequences with every importer that receives them. Several tasks using one sequence each get distinct numbers, in an order that depends on timing.

Error messages: "@random takes no arguments; for a sequence use @random.next(s)".

Conformance tests
-----------------

Same format as `../../CONFORMANCE.md`.

#### `23h_random.slopp`
```elixir
#: caps random, random.seeded
s = @random.seeded(42)
a = [@random.next(s), @random.next(s), @random.next(s)]
t = @random.seeded(42)
b = [@random.next(t), @random.next(t), @random.next(t)]
@print(a == b)
@print(all?(a, x -> x >= 0 and x < 1))
u = @random.seeded(42, 2)
@print(@random.next(u) == nth(a, 2))
@print([s, t, u])
@print([handle?(s), string?(s), s == t])
@print(message!(@random.next("random#1")))
@print(message!(@random(s)))
@print(message!(@random.done(s)))
x = @random()
@print(x >= 0 and x < 1)
@print(caps() |> filter(c -> starts_with?(c, "random")))
```

#### `23h_random.expected`
```text
true
true
true
[<random 1>, <random 2>, <random 3>]
[true, false, false]
@random.next needs a sequence from @random.seeded, got a string
@random takes no arguments; for a sequence use @random.next(s)
unknown capability: random.done
true
["random", "random.seeded"]
```

What it checks: the same seed replays; `start` skips ahead; sequences are handles (distinct, numbered in creation order); `@random.next` refuses anything else; `@random(s)` and `@random.done` fail as unknown capabilities; `random.next` is never in the table. Exact random values are not pinned and need not agree across implementations.
