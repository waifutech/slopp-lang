Slopp spec --- Pure capabilities: `json`, `yaml`, `regex`, `base64`, `hash`, `bytes`, `math`, `time`
==================================================================================================

Deterministic means within one implementation; math precision and the seeded-random algorithm may differ across conforming implementations.

Part of the Slopp spec (`../../SPEC.md`): the capability mechanism, grants, profiles and handles are defined there (§5, §8, §9), and §8 tiers splits this file: `json`, `bytes`, `base64` and `hash` are core (every conforming implementation provides them); `yaml`, `regex`, `math` and `time` are optional families, provided where an implementation claims them.

| Capability | Args | Returns | Scope | Tier | Default |
| --- | --- | --- | --- | --- | --- |
| `@json.parse` / `@json.encode` | 1 / 1--2 | value / string | none | core | `safe` |
| `@yaml.parse` / `@yaml.encode` | 1 | value / string | none | optional | `safe` |
| `@regex.match` / `@regex.replace` / `@regex.find` / `@regex.find_all` | 2 / 3 / 2 / 2 | bool / string / match record or nil / list | none | optional | `safe` |
| `@base64.encode` / `@base64.decode` | 1 | string | none | core | `safe` |
| `@hash.sha256` / `@hash.md5` | 1 | string (hex) | none | core | `safe` |
| `@hash.hmac` / `@hash.equal?` | 2--3 / 2 | string or bytes / bool | none | core | `safe` |
| `@bytes.read_num` / `@bytes.write_num` | 3--4 / 4--5 | number / bytes | none | core | `safe` |
| `@math.sqrt` / `@math.sin` / `@math.cos` / `@math.log` / `@math.pi` / `@math.e` | 1 (`pi`, `e`: 0) | number | none | optional | `safe` |
| `@time.parse` / `@time.format` | 1--2 / 1--3 | number / string | none | optional | `safe` |

Bytes helpers (pure, no grant): `@bytes.from_text` / `to_text` (strict UTF-8; `{lossy:true}` replaces maximal invalid subparts per WHATWG), `from_base64` / `to_base64` (`{url:true}` URL-safe; CR/LF ignored on decode; other stray chars fail), `from_hex` / `to_hex`, `of(list)` / `to_list(b)` (0..255; `to_list` capped at 1 MiB), `slice(b, from, to)` (half-open, bad ranges fail), `concat(list)`, `find(b, needle, {from})` (index or nil), `at(b, i)` (0-based, no negatives), `starts_with?(b, prefix)`. Bytes values are immutable, equality is content, display is `<bytes N>` (size only); `bytes?(b)` tests; `@bytes.to_text` fails on invalid UTF-8 unless `lossy`; bytes never coerce into text/JSON/YAML/CSV; one value is capped at 64 MiB; creating bytes/text over 64 KiB charges step budget `1 + ceil(n / 64 KiB)`. `@bytes.read_num`/`write_num` rules are above.

`@regex.match/replace/find/find_all` (the optional `regex` family): patterns use RE2 syntax. The normative subset is literals and escapes, `.`, character classes (`[...]`, ranges, negation, `\d \w \s` and their negations), anchors `^ $`, alternation `|`, capturing `(...)` and non-capturing `(?:...)` groups, greedy quantifiers `* + ? {n} {n,} {n,m}`. Matching takes the leftmost match and runs in time linear in the input (no backtracking). Lookahead, lookbehind and backreferences are not RE2 and are a bad pattern (a failure), never a different meaning; other RE2 syntax (inline flags, named groups, Unicode classes) may be supported and then behaves as RE2 defines it, but only the subset above is required — the conformance tests and `std:test`'s `matches` use only it. A pattern that does not parse is a failure. `find` returns `{text,start,end,groups}` or `nil`, `start`/`end` are positions in Unicode code points, unmatched groups are `nil`; `find_all` returns a list.

-   `@hash.hmac(key, data, {algorithm, raw})`: key/data are text or bytes; `algorithm` is `sha256` (default), `sha1` or `sha512`; `{raw: true}` returns bytes instead of lowercase hex. `@hash.equal?(a, b)` is a constant-time comparison of two texts or two bytes, returning `true`/`false`.
-   `@bytes.read_num(b, offset, {type, endian})` and `@bytes.write_num(b, offset, n, {type, endian})`: `type` is required (`u8 u16 u32 u64 i8 i16 i32 i64 f16 bf16 f32 f64`); `endian` (`little`, `big`, `native`) is required for widths above one byte and ignored for `u8`/`i8`. The range must already exist; the result is the number or the patched bytes. Integer types read as exact Slopp integers (full `u64`/`i64` range, including values beyond 2^53) and accept exact integers in the full `u64`/`i64` range; out-of-range values and finite floats rounding to infinity are failures. f16/bf16 round nearest-even and preserve NaN/infinity.

-   `@json.parse(text)`: integer tokens become exact Slopp integers (arbitrary precision); decimal and exponent tokens become float64 numbers. `@json.encode(v[, {indent}])`: default output is compact (`{"a":1,"b":[true,null]}`), keys in insertion order; `indent` (whole number 0--16) pretty-prints with each item on its own line; unknown options fail.

-   YAML (the optional `yaml` family): `@yaml.parse(s)` reads the YAML 1.2 core schema subset: block and flow mappings and sequences, plain and quoted scalars typed by the core schema (`null`/`~`/empty → `nil`, `true`/`false`, decimal integers → exact integers and decimal floats → float64 numbers, everything else text — dates and times stay text); comments, and `---`/`...` document markers; mappings → records with key order kept. Several documents → failure. Anchors, aliases, tags, block scalars (`|`, `>`) and merge keys are outside the subset: an implementation may support them as YAML 1.2 defines or fail; they are not portable. `@yaml.encode(v)` writes keys in record order with no final newline and produces JSON-shaped output: block mappings and block sequences whose scalars are JSON scalars (double-quoted strings with JSON escapes, plain numbers, `true`/`false`/`null`) — no anchors, tags, aliases or block scalars. Test `24g` pins `{a: 1}` → `a: 1`; spacing and quoting elsewhere are reference-defined as long as the output parses back to the same value. Everything else about YAML outside these points is reference-defined. `@base64.decode`: a result that isn't valid text → failure. `@hash.sha256`/`@hash.md5` hash the UTF-8 bytes; lowercase hex.

-   `@math.sqrt/sin/cos/log(x)`; `@math.pi()`, `@math.e()` (constants are zero-argument calls). `sqrt` of a negative and `log` of a non-positive → failure.

-   Time (the optional `time` family): a time is a number of Unix seconds (what `@now()` returns). `@time.format(t, fmt = ISO[, {local, utc_offset}])` and `@time.parse(s, fmt = ISO)`; ISO is `YYYY-MM-DDTHH:mm:ssZ`. The format tokens are exactly `YYYY`, `MM`, `DD`, `HH`, `mm` and `ss` — Slopp's own tokens, not `strftime` or host layout directives — and every other character in `fmt` is literal text, so `"DD.MM.YYYY HH:mm:ss"` (test `24g`) formats `02.01.1970 01:01:01`. UTC by default; `{local: true}` uses local time (ambient: reads the host time zone/time-zone database) and `{utc_offset: minutes}` a fixed offset (deterministic). A string that does not match the format → failure.

Test `24g` exercises core (`@base64`, `@hash`) and optional (`yaml`, `math`, `time`) capabilities in one program, so its requirement tokens include all of them and it is skipped when any is absent; `26a` and `26b` are core (`SPEC.md` §12).

Conformance tests
-----------------

Same format as `../../CONFORMANCE.md`.

#### `24g_pure_caps.slopp`
```elixir
r = @yaml.parse("name: Ana\ntags: [a, b]\nage: 30\nnote: null")
@print(r)
@print(@yaml.encode({a: 1}))
@print(@yaml.parse(@yaml.encode(r)) == r)
@print(@base64.encode("hi!"))
@print(@base64.decode("aGkh"))
@print(failed?(@base64.decode("//79")))
@print(@hash.sha256("abc"))
@print(@hash.md5("abc"))
@print(@math.sqrt(16))
@print(failed?(@math.sqrt(-1)))
@print(round(@math.pi() * 100))
@print(@math.cos(0))
@print(@math.log(@math.e()))
@print(@time.format(0))
@print(@time.format(86400 + 3661, "DD.MM.YYYY HH:mm:ss"))
@print(@time.parse("1970-01-02T00:00:00Z"))
@print(@time.parse("02.01.1970", "DD.MM.YYYY"))
@print(failed?(@time.parse("nope")))
```

#### `24g_pure_caps.expected`
```text
{name: "Ana", tags: ["a", "b"], age: 30, note: nil}
a: 1
true
aGkh
hi!
true
ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad
900150983cd24fb0d6963f7d28e17f72
4
true
314
1
1
1970-01-01T00:00:00Z
02.01.1970 01:01:01
86400
86400
true
```

What it checks: the pure capabilities are in the default `safe` profile; `@yaml.encode` drops the final newline; time is Unix seconds in UTC.

#### `26a_hash_bytes.slopp`
```elixir
@print(@hash.hmac("key", "The quick brown fox jumps over the lazy dog"))
@print(@bytes.to_base64(@hash.hmac("key", "The quick brown fox jumps over the lazy dog", {raw: true})))
@print(@hash.hmac("key", "abc", {algorithm: "sha1"}))
@print(str(@hash.equal?("abc", "abc")) + " " + str(@hash.equal?("abc", "abd")))
b = @bytes.from_hex("0000000000000000")
@print(@bytes.to_hex(@bytes.write_num(b, 0, 9007199254740991, {type: "u64", endian: "little"})))
@print(str(@bytes.read_num(@bytes.write_num(b, 0, -1, {type: "i64", endian: "little"}), 0, {type: "i64", endian: "little"})))
```

#### `26a_hash_bytes.expected`
```text
f7bc83f430538424b13298e6aa6fb143ef4d59a14946175997479dbc2d1a3cd8
97yD9DBThCSxMpjmqm+xQ+9NWaFJRhdZl0edvC0aPNg=
4fd0b215276ef12f2b3e4c8ecac2811498b656fc
true false
ffffffffffff1f00
-1
```

What it checks: HMAC SHA-256/SHA-1 and raw base64, constant-time equality, u64/i64 little-endian read/write.

#### `26b_bytes_helpers.slopp`
```elixir
b = @bytes.from_text("abc")
@print(length(b))
@print(@bytes.to_text(b))
@print(@bytes.to_hex(b))
@print(@bytes.to_base64(b))
@print(@bytes.at(b, 1))
@print(@bytes.starts_with?(b, @bytes.from_text("ab")))
@print(@bytes.find(b, @bytes.from_text("bc")))
@print(@bytes.to_list(@bytes.of([1, 2, 255])))
@print(@bytes.to_text(@bytes.slice(b, 1, 3)))
@print(@bytes.to_text(@bytes.concat([@bytes.from_text("x"), @bytes.from_text("y")])))
```

#### `26b_bytes_helpers.expected`
```text
3
abc
616263
YWJj
98
true
1
[1, 2, 255]
bc
xy
```

What it checks: bytes creation, length/display, hex/base64, indexing, prefix/find, list round-trip, slicing and concat.
