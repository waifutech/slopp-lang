Slopp spec --- `std:strings`
===========================

Part of the Slopp spec (`../../SPEC.md`, §8 "Standard library"). Core module (`SPEC.md` §8): every conforming implementation provides it. The module is plain Slopp; its source (`impl/slopp/std/strings.slopp`) is the reference implementation.

-   `std:strings`: `pad_start(s, n, ch = " ")`, `pad_end` (a `ch` of other than one code point → failure); `capitalize`; `camel_case`, `kebab_case`, `snake_case`, `start_case` (acronyms are words: `"HTTPServer"` → `http_server`); `repeat(s, n)` (negative → failure); `index_of`, `last_index_of` (`nil` when absent); `trim_start`, `trim_end`; `occurrences(s, sub)` (non-overlapping; empty `sub` → failure). Positions count Unicode code points (`SPEC.md` §5).

Conformance tests
-----------------

Same format as `../../CONFORMANCE.md`.

#### `24d_strings.slopp`
```elixir
{ ... } = @import("std:strings")
@print(pad_start("7", 3, "0"))
@print("[" + pad_end("ab", 4) + "]")
@print(failed?(pad_start("7", 3, "00")))
@print(pad_start("long", 2))
@print(capitalize("hELLO"))
@print(camel_case("foo-bar_baz"))
@print(kebab_case("fooBar"))
@print(snake_case("HTTPServer"))
@print(start_case("foo-bar"))
@print(repeat("ab", 3))
@print(failed?(repeat("a", -1)))
@print(index_of("banana", "an"))
@print(last_index_of("banana", "an"))
@print(index_of("banana", "x"))
@print(index_of("héllo", "l"))
@print(trim_start("  a  ") + "|")
@print("|" + trim_end("  a  "))
@print(occurrences("aaaa", "aa"))
@print(failed?(occurrences("a", "")))
```

#### `24d_strings.expected`
```text
007
[ab  ]
true
long
Hello
fooBarBaz
foo-bar
http_server
Foo Bar
ababab
true
1
3
nil
2
a  |
|  a
2
true
```
