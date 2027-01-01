Slopp spec --- System: `args`, `input`, `env`, `eval`, `now`, `sleep`, `uuid`
==============================================================================

Part of the Slopp spec (`../../SPEC.md`): the capability mechanism, grants, profiles and handles are defined there (§5, §8, §9). `@args`, `@script`, `@input`, `@env`, `@sleep`, `@now` and `@uuid` are the optional `system` family; `@eval` is the separate optional `eval` family (`SPEC.md` §8 tiers). `@shell` and the process family are in `proc.md`.

| Capability | Args | Returns | Scope | Default |
| --- | --- | --- | --- | --- |
| `@args` | 0 | list of strings | none | `safe` |
| `@script` | 0 | `{path, dir, cwd}` or failure | none | `safe` |
| `@eval` | 1--2 | value | none; eval'd code gets explicit table (empty default) | opt-in (granted by `shell`) |
| `@input` | 0--1 | string or `nil` | none | `safe` |
| `@now` | 0 | number (Unix sec) | none | opt-in |
| `@sleep` | 1 | `nil` | none | opt-in |
| `@uuid` | 0 | string | none | opt-in |
| `@env` | 1--2 | string or `nil` | variable name (required) | opt-in |

-   `@input()` reads the next line typed or piped in (`nil` at end of input). `@input({all: true})` reads all remaining stdin as one string. Unknown options fail; `all` must be true or false.

-   `@env(name[, {default}])` returns the variable's value, or `default` when given, or `nil` if unset. Reading a name outside the granted variable scopes is a failure; unknown options fail.

-   `@sleep(seconds)`: blocks that long (fractions allowed), returns `nil`; no upper limit (the host may bound it); steps don't count while sleeping; negative, `NaN` or infinite → failure; Ctrl-C stops it at once.

-   `@uuid()` → a random v4 UUID, lowercase, hyphenated.

-   `@args()` → the script's arguments. `@script()` → `{path, dir, cwd}` of the running script (`cwd` is current working directory; failure in `-e` or REPL).

Error messages: "sleep needs a non-negative number of seconds".

Conformance tests
-----------------

Same format as `../../CONFORMANCE.md`.

#### `24i_sleep_uuid.slopp`
```elixir
#: caps sleep, uuid
@print(@sleep(0.01))
@print(failed?(@sleep(-1)))
u = @uuid()
@print(length(u))
@print(u == lower(u))
@print(@regex.match(u, '^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$'))
@print(@uuid() != u)
```

#### `24i_sleep_uuid.expected`
```text
nil
true
36
true
true
true
```
