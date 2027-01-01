Slopp spec --- Files: `fs.*`
===========================

Part of the Slopp spec (`../../SPEC.md`): the capability mechanism, grants, profiles and handles are defined there (§5, §8, §9). This is the optional `fs` family (`SPEC.md` §8 tiers); `std:lines` belongs to it.

| Capability | Args | Returns | Scope | Default |
| --- | --- | --- | --- | --- |
| `@fs.load` | 1--2 | string or bytes | directory (required) | opt-in |
| `@fs.save` | 2--3 | `nil` | directory (required), write-only | opt-in |
| `@fs.list` | 1 | list of names | directory (required) | opt-in |
| `@fs.delete` | 1--2 | `nil` | directory (required) | opt-in |
| `@fs.glob` / `@fs.walk` | 1 / 1 | list of paths | directory (required) | opt-in |
| `@fs.stat` | 1 | record or `nil` | directory (required) | opt-in |
| `@fs.utimes` | 2 | `nil` | directory (required) | opt-in |
| `@fs.tempdir` / `@fs.temp` | 0--1 / 0--1 | absolute path | `fs.temp` | opt-in |
| `@fs.patch` / `@fs.copy` / `@fs.hash` | 3 / 2--3 / 1--2 | `nil` / `{bytes}` / string (hex) | `fs.load` + `fs.save` as applicable | opt-in |
| `@fs.open` | 1--2 | stream handle | `fs.load` (read) / `fs.save` (write, append) | opt-in |

-   `@fs.stat(path)` returns `{size, mtime, dir, blocks}` (`mtime` Unix seconds; `blocks` 512-byte blocks on Unix, 0 elsewhere), or `nil` if absent. `@fs.utimes(path, seconds)` sets modification time. `@fs.tempdir([{prefix, keep}])` returns an absolute private folder (random name, mode 0700) removed at script end unless `keep`. Granting `fs.temp` adds `@fs.tempdir`/`@fs.temp` to the table and is not a grant of `fs.load`, `fs.save` or `fs.delete`: it also lets `@fs.load`, `@fs.save`, `@fs.delete`, `@fs.open`, `@fs.patch`, `@fs.hash` and `@fs.copy` operate only inside folders created by `@fs.tempdir` during the run; paths elsewhere still need their own grants, and `fs.list`, `fs.glob`, `fs.walk`, `fs.stat` and `fs.utimes` still need theirs.
-   Options and alias: `@fs.load(path[, {raw, offset, length}])` reads text, or bytes with `raw: true` (`offset`/`length` select a byte range and need `raw`; past EOF is a short read). `@fs.save(path, text[, {append, mkdir}])` writes atomically by default; `append: true` appends in place and `mkdir: true` creates missing folders. `@fs.temp` is a callable alias for `@fs.tempdir`; both come from the `fs.temp` grant.
-   `@fs.patch(path, offset, bytes)` overwrites in place without extending and returns `nil` (`fs.save`); `@fs.copy(from, to, {offset, length, append})` copies host-side to `{bytes}` (atomic unless `append`; `fs.load` + `fs.save`); `@fs.hash(path, {algorithm: "sha256"|"md5", offset, length})` returns lowercase hex, streamed (`fs.load`). `@fs.open(path[, {mode}])` returns a stream handle: `mode` is `"read"` (the default when no options are given), `"write"` or `"append"` (`fs.load` for read, `fs.save` for write/append). A `mode` that is not one of those three strings, a non-text `mode`, or an unknown option is a failure (`fs.open: mode must be "read", "write" or "append"`). A `"read"` open of a file that is a folder fails.
-   `@fs.list(dir)`: names sorted byte-wise; subdirectories included with a trailing `/`; hidden files included; no `.`/`..`; not recursive. `@fs.delete(path[, {missing_ok}])`: one file, permanent; a directory → failure ("is a directory"). A missing path is a failure by default, not `nil`; `{missing_ok: true}` returns `nil` when it is absent (explicit `rm -f` style; unknown options and non-boolean values fail). When a rerun must tolerate absence, either pass `missing_ok: true` or check `@fs.stat` first instead of swallowing errors with `otherwise!`. Failures: out of scope, not found / not a directory, permission. A host failure is pinned by its Slopp prefix and kind, not by the operating system's wording: the message starts with the capability name (`fs.load: …`) and says what kind of failure it is (out of scope, not found / not a directory / is a directory, permission); host tests and docs match that prefix and kind, never the OS text.

-   `@fs.glob(pattern)`: `*`, `?`, `[...]`, and `**` (any number of folders, including none); no braces. Sorted byte-wise; `*` matches hidden files; folders end in `/`; symlinks not followed; paths as written relative to the pattern, each checked against the scope; case-sensitive; no match → `[]`. `@fs.walk(dir)`: every path under `dir`, recursive, sorted byte-wise, relative to `dir`, folders end in `/`, hidden included, symlinks not followed.

Conformance tests
-----------------

Same format as `../../CONFORMANCE.md`.

#### `23g_fs.slopp`
```elixir
#: caps fs.list:fixtures/listdir, fs.save:fixtures/scratch, fs.delete:fixtures/scratch
@print(@fs.list("fixtures/listdir"))
@print(failed?(@fs.list("fixtures")))
@print(failed?(@fs.list("fixtures/listdir/a.txt")))
@print(@fs.save("fixtures/scratch/tmp.txt", "x"))
@print(@fs.delete("fixtures/scratch/tmp.txt"))
@print(failed?(@fs.delete("fixtures/scratch/tmp.txt")))
@print(@fs.delete("fixtures/scratch/missing.txt", {missing_ok: true}))
@print(failed?(@fs.delete("fixtures/scratch/missing.txt", {missing_ok: false})))
@print(failed?(@fs.delete("fixtures/hello.txt")))
@print(failed?(@fs.delete("fixtures/scratch/keep")))
```

#### `23g_fs.expected`
```text
[".hidden.txt", "a.txt", "b.txt", "sub/"]
true
true
nil
nil
true
nil
true
true
true
```

What it checks: names are sorted, with dotfiles and a trailing `/` on directories; listing out of scope or a file fails; deleting twice, out of scope, or a directory fails; `missing_ok: true` makes a missing file a `nil` result while `missing_ok: false` keeps the failure.

#### `24h_fs_glob_walk.slopp`
```elixir
#: caps fs.glob:fixtures/globdir, fs.walk:fixtures/globdir
@print(@fs.glob("fixtures/globdir/*.csv"))
@print(@fs.glob("fixtures/globdir/**/*.csv"))
@print(@fs.glob("fixtures/globdir/*"))
@print(@fs.glob("fixtures/globdir/*.png"))
@print(@fs.walk("fixtures/globdir"))
@print(failed?(@fs.glob("fixtures/*.txt")))
```

#### `24h_fs_glob_walk.expected`
```text
["fixtures/globdir/.hidden.csv", "fixtures/globdir/b.csv"]
["fixtures/globdir/.hidden.csv", "fixtures/globdir/b.csv", "fixtures/globdir/sub/c.csv", "fixtures/globdir/sub/deep/d.csv"]
["fixtures/globdir/.hidden.csv", "fixtures/globdir/a.txt", "fixtures/globdir/b.csv", "fixtures/globdir/sub/"]
[]
[".hidden.csv", "a.txt", "b.csv", "sub/", "sub/c.csv", "sub/deep/", "sub/deep/d.csv"]
true
```

What it checks: `**` matches zero or more folders; `*` matches hidden files; folders end in `/`; a pattern outside the granted folder is a failure.

#### `24i_fs_open_mode.slopp`
```elixir
#: caps fs.load:fixtures, fs.save:fixtures/scratch
r = @fs.open("fixtures/hello.txt")
@print(trim(@bytes.to_text(@stream.read(r))))
@stream.close(r)
@print(message!(@fs.open("fixtures/hello.txt", {mode: "rw"})))
@print(message!(@fs.open("fixtures/hello.txt", {mode: true})))
@print(message!(@fs.open("fixtures/hello.txt", {mode: "read", extra: 1})))
```

#### `24i_fs_open_mode.expected`
```text
hello
fs.open: mode must be "read", "write" or "append"
fs.open: mode must be "read", "write" or "append"
fs.open: unknown option extra (use mode)
```

What it checks: `@fs.open(path)` defaults to `"read"`; a mode other than `"read"`, `"write"` or `"append"` (including a non-string) fails; an unknown option fails.
