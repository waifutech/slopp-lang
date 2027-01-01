# Slopp capabilities

Back to the [README](../README.md) · [Command line](CLI.md) · [Built-ins](BUILTINS.md) · [Standard library](STDLIB.md) · [Specification](../SPEC.md)

A **capability** is something the host (the `slopp` program, or an app embedding Slopp) provides, as opposed to the language itself. An `@` call asks the host to do something and return a value. Only capabilities reach outside the program: printing, files, processes, the network, environment variables, shared state and loading other modules. Some capabilities are pure host helpers (for example `@json.parse`, `@hash.sha256`); they have no side effects and are still capabilities because the host provides them and a test or another host can replace them. `@` names a host-provided function: it does not by itself mean "has an effect" or "needs a grant". A function can call capabilities inside it, including library functions.

Effect, determinism, repeat and given invariants for every capability are pinned in [spec/caps/00-model.md](../spec/caps/00-model.md).

Capabilities are named `@name`:

```elixir
text = @fs.load("data.csv")
```

`@name` resolves to the host function or fails with `unknown capability: name`. `caps()` returns the capability names in the resolved table, sorted.

Keep four things distinct: a **grant** is an allow entry (name and scope) in a profile, caps file, `--caps` or `#: needs` header; a **table entry** is a grantable capability function in the resolved table that `caps()` lists and `@name` can call; a **derived operation** is a function that rides on existing grants, is never in `caps()`, and is never granted or denied by name (`@fs.open`, `@fs.patch`, `@fs.copy`, `@fs.hash`, `@http.open`, `@http.download`, `@proc.start`); a **handle operation** belongs to a handle's family and needs no grant (`@stream.read`, `@proc.wait`, `@http.stop`, `@db.query`, `@ws.send`, `@store.get`). `slopp caps` prints the resolved capability table with scopes, including derived operations enabled by the current grants. A script gets only the capabilities granted to it; a script cannot grant itself anything, including through a shebang line. A capability that was never granted behaves exactly like one that does not exist, so a script cannot probe for or grant itself access; the thing to check is the resolved table, not whether `@` appears in the source. Normative definitions are in [SPEC.md](../SPEC.md) §8–§9 and the family files under [`spec/`](../spec/).

## Tiers and claims

Every conforming implementation provides the core. Optional capability families, subfeatures and host features are provided only where an implementation claims them.

| Tier | Family | Capabilities | Subfeatures | Spec |
| --- | --- | --- | --- | --- |
| core | — | language, builtins, `caps()` | — | [SPEC.md](../SPEC.md) §1–§7 |
| core | — | `@print`, `@import`, `@exit` | — | [SPEC.md](../SPEC.md) §8 |
| core | `json`, `bytes`, `base64`, `hash` | `@json.*`, `@bytes.*`, `@base64.*`, `@hash.*` | — | [spec/caps/pure.md](../spec/caps/pure.md) |
| optional | `yaml` | `@yaml.*` | — | [spec/caps/pure.md](../spec/caps/pure.md) |
| optional | `regex` | `@regex.*`; `matches` in `std:test` | — | [spec/caps/pure.md](../spec/caps/pure.md) |
| optional | `math` | `@math.*` | — | [spec/caps/pure.md](../spec/caps/pure.md) |
| optional | `time` | `@time.*` | — | [spec/caps/pure.md](../spec/caps/pure.md) |
| optional | `random` | `@random`, `@random.seeded`, `@random.next` | — | [spec/caps/random.md](../spec/caps/random.md) |
| optional | `fs` | `@fs.*`, `@stream.*` on handles from `@fs.open`, `std:lines` | — | [spec/caps/fs.md](../spec/caps/fs.md) |
| optional | `http` | `@http.request`, `@http.open`, `@http.download`, `std:fetch` | `http.serve` (experimental) | [spec/caps/http.md](../spec/caps/http.md), [spec/caps/serve.md](../spec/caps/serve.md) |
| optional | `ws` (experimental) | `@ws.connect`, `@ws.room`, `@ws.*` operations | — | [spec/caps/ws.md](../spec/caps/ws.md) |
| optional | `net` (experimental) | `@net.connect` | — | [spec/caps/net.md](../spec/caps/net.md), [spec/caps/network.md](../spec/caps/network.md) |
| optional | `db` (experimental) | `@db.open`, `@db.query`, `@db.exec`, `@db.transaction`, `@db.close` | — | [spec/caps/db.md](../spec/caps/db.md) |
| optional | `store` | `@store`, `@store.default`, `@store.*` operations | — | [spec/caps/store.md](../spec/caps/store.md) |
| optional | `proc` | `@shell`, `@proc.*`, `@proc.stdout`/`stderr`/`stdin` pipes | `proc.sh` | [spec/caps/proc.md](../spec/caps/proc.md) |
| optional | `system` | `@args`, `@script`, `@input`, `@env`, `@sleep`, `@now`, `@uuid` | — | [spec/caps/system.md](../spec/caps/system.md) |
| optional | `tasks` | `@timeout`, `@parallel` | — | [SPEC.md](../SPEC.md) §6 |
| optional | `meta` | `@meta.*` | — | [SPEC.md](../SPEC.md) §8 |
| optional | `debug` (experimental) | `@debug.*` | — | [SPEC.md](../SPEC.md) §8 |
| optional | `eval` | `@eval` | — | [spec/caps/system.md](../spec/caps/system.md) |

The core standard modules are `std:cli`, `std:collections`, `std:csv`, `std:path`, `std:query`, `std:strings` and `std:test`; `std:test` lacks the `matches` matcher without the `regex` family. Three modules belong to optional features: `std:fetch` (`http`), `std:lines` (`fs`) and `std:router` (`http.serve`). See [spec/std/](../spec/std/).

Experimental: `ws`, `db`, `net`, the `http.serve` subfeature (`@http.serve`, `@http.stop`, `@http.address`, `std:router`) and `debug` may change before the first stable release. Remote imports (`gh:`/`git:` and `slopp.lock`) are experimental too. They are provided and tested where claimed, but are not part of the stable surface.

Subfeatures: `http.serve` covers `@http.serve`, `@http.stop`, `@http.address` and `std:router`; `proc.sh` is the POSIX shell command language part of `proc`, needed by the `shell` grant and the string form of `@shell`. A claim for a family covers its subfeatures, and a subfeature can be claimed alone. Without `proc.sh`, a `shell` grant is rejected at startup and `@shell` still runs argv lists with `exec:<program>` grants.

An implementation declares its optional families, subfeatures and host features as **claims** (bare tokens such as `fs http proc`, `http.serve`, `host:cli`, `host:repl`, `host:fmt`, `host:import`). Core is implicit. The conformance runner uses claims to decide which tests apply; see [CONFORMANCE.md](../CONFORMANCE.md) §1a.

Handle operations (for example `@random.next`, `@store.get`, `@ws.send`, `@db.query`, `@proc.wait`, `@http.stop`, `@stream.read`) are never in the capability table and need no grant; they belong to the family that created the handle.

## Absent families

Implementations differ in which optional families they provide, so the rules below keep one command line predictable across binaries: a profile still works, a grant naming something the binary lacks is refused up front.

- A profile quietly drops names belonging to a family or subfeature the implementation does not provide, with no error or warning.
- A `--caps` or caps-file grant naming a capability of an absent family or subfeature is a startup error (exit 2): `slopp: --caps: yaml.parse is not available (this implementation does not provide the yaml family)`. A caps-file line is refused the same way, prefixed by its source.
- `--no-caps` or a `deny` line for an absent family is not an error.
- A call to an absent capability fails like any unknown name: `unknown capability: <name>`.
- An absent family's standard modules are absent with it; importing one fails as an unknown module (`no such std module: fetch`). `std:test` lacks `matches` without `regex`.
- The conformance suite skips tests whose family, subfeature or host feature is outside the claims.

See [SPEC.md](../SPEC.md) §8.

## Profiles

A profile is a starting set of capabilities. `--profile=<name>` selects one. Without the flag, each binary has a default profile fixed when it is built: `safe` for a plain build, `shell` for the official installer. `slopp --version` shows the default. Installing with `SLOPP_PROFILE=sandbox` (or `none`) makes the installer default stricter.

The installer chooses `shell` so the first script you try can do useful things, at the cost that every script run without flags can run commands; a build or install defaulting to `safe` trades that convenience for a stricter default when scripts come from elsewhere. However it is set, the default applies to every script without flags, shebang scripts included.

| Profile | Grants |
| --- | --- |
| `none` | nothing (tests and embedding) |
| `safe` | the baseline profile that touches nothing outside the script: `print`, `args`, `input`, `script`, `json.*`, `yaml.*`, `regex.*`, `base64.*`, `hash.*`, `bytes.*`, `math.*`, `time.*`, `meta.*`, `random.seeded`, `store`, `store.default`, `ws.room`, `import:std:` |
| `sandbox` | `safe`, plus `fs.load` on the current directory, `timeout` and `parallel` |
| `shell` | `sandbox`, plus `shell`, `eval`, `fs.temp`, `import` on the current directory, and `import:git:` |

Notes:

- `safe` does not include `random`, `now`, `timeout` or `parallel`: their results, or the order of their output, differ between runs. `safe` is a grant profile, not a purity promise: `time.*` with `{local: true}` reads the host timezone/clock, and `store` TTL/`@store.cached` TTL read the clock; the same script and input give the same output only when those options are not used.
- `shell` does not include `http.request` or `http.serve`.
- No profile includes `fs.save`, `fs.list`, `fs.delete`, `fs.glob`, `fs.walk`, `fs.stat`, `fs.utimes`, `env`, `http.request`, `http.serve`, `db.open`, `ws.connect`, `net.connect`, `now`, `random`, `uuid`, `sleep`, `exit` or `debug.*`; grant those by name.
- A profile is a list of names, not a guarantee that they exist: names from absent families or subfeatures are dropped quietly from the resolved table.
- The REPL is also granted `exit`, applied right after the profile, so an interactive session can end with a chosen code; `--no-caps=exit` removes it.

Normative resolution rules are in [SPEC.md](../SPEC.md) §9; CLI flags are in [spec/host/cli.md](../spec/host/cli.md).

## Granting and removing

```sh
slopp --profile=sandbox --caps=now,random script.slopp
slopp --caps=fs.load:data,fs.save:out script.slopp
slopp --profile=shell --no-caps=shell script.slopp
slopp --profile=sandbox --caps=now caps
slopp caps --available
```

Resolution order:

1. the profile;
2. caps files, in the order given;
3. `--caps`;
4. `--no-caps`, which always wins.

Within a caps file, lines apply in order. Grants are exact names; the only implied coverage is `shell` over every `exec:<program>`, `fs.temp` enabling `fs.load`/`fs.save`/`fs.delete`/`fs.tempdir` inside temp folders, `--import-root` granting `import:<dir>`, and derived operations riding on their prerequisite grants. `caps()` lists the grantable table entries; `slopp caps` shows the resolved table including enabled derived operations. Removal works by prefix on dot boundaries: `--no-caps=random` removes `random` and every `random.*`, and `--no-caps=fs` removes every `fs.*`. `--no-caps=fs.load:./tmp` removes one scope. A prefix naming no capability is a startup error; denying a family the implementation does not provide is not. Granting or denying a handle operation is a startup error. Giving a scope to a capability that takes none, or leaving out a required scope, is a startup error.

### Caps files

Pass a caps file with `--caps-file=<path>` (repeatable):

```text
# report.caps
allow fs.load:./data, fs.save:./out
allow http.request:api.example.com
deny input
```

Each line is `allow <list>` or `deny <list>`, using the same list syntax as `--caps`; `#` starts a comment. Parse errors are startup errors.

`slopp caps` prints the capability table the flags would resolve; `slopp caps --file=<path>` applies a caps file too; `slopp caps --available` lists every capability the binary supports with its scope syntax, whichever is granted.

## Scopes

Some capabilities require a scope that says what they may touch.

| Scope kind | Capabilities | Example |
| --- | --- | --- |
| directory | `fs.load`, `fs.save` (write-only), `fs.list`, `fs.delete`, `fs.glob`, `fs.walk`, `fs.stat`, `fs.utimes`, `fs.open` (read via `fs.load`, write/append via `fs.save`), `fs.patch` (`fs.save`), `fs.copy` (`fs.load` + `fs.save`), `fs.hash` (`fs.load`), `db.open` (SQLite files), `import` | `fs.load:./data`, `fs.save:out`, `db.open:data`, `import:./lib` |
| `fs.temp` | `@fs.tempdir`, `@fs.temp` | `--caps=fs.temp` |
| host and port | `http.request`, `http.open` (same grant), `http.download` (`http.request` on every hop plus `fs.save` on the target), `ws.connect`, `net.connect` (exact host and explicit port) | `http.request:api.example.com`, `http.request:localhost:8080`, `net.connect:localhost:6379` |
| server address and port | `http.serve` | `http.serve:8080`, `http.serve:0.0.0.0:8080` |
| program | `exec:<program>`, `shell` | `exec:git`, `exec:/usr/bin/git`, `shell` |
| variable name | `env` | `env:HOME` |
| standard module | `import:std:` | `import:std:` |
| remote package | `import:gh:<owner>/<repo>`, `import:gh:<owner>/`, `import:git:` | `import:gh:ana/csvx` |
| database server | `db.open:postgres://<host>[:<port>]` | `db.open:postgres://db.example.com` |

A capability can have several scopes: `--caps=env:HOME,env:USER`.

`fs.temp` adds `@fs.tempdir`/`@fs.temp` and lets `@fs.load`, `@fs.save`, `@fs.delete`, `@fs.open`, `@fs.patch`, `@fs.hash` and `@fs.copy` operate inside folders created by `@fs.tempdir` during the run; it is not a grant of `fs.load`, `fs.save` or `fs.delete` generally, and `fs.list`, `fs.glob`, `fs.walk`, `fs.stat` and `fs.utimes` still need their own grants.

Network scope grammar (`host` is a DNS name, IPv4 literal, `[IPv6]` or `*`; `port` is a number or `*`) and private-address rules are in [spec/caps/network.md](../spec/caps/network.md).

## Capability reference

Optional settings are passed in a trailing options record after the required arguments: `@print(x, {stderr: true})`, `@fs.save(path, text, {append: true})`, `@shell(cmd, {cwd, env, timeout, stdin})`. Unknown options fail. Unless a family file says otherwise, failures name the capability prefix and a kind rather than host-specific wording.

### Core

| Capability | Args | Returns | Scope / default | Reference |
| --- | --- | --- | --- | --- |
| `@print(x[, {stderr, newline, bytes}])` | 1–2 | `nil` | none; `safe` | [SPEC.md](../SPEC.md) §8 |
| `@import(path[, table])` | 1–2 | module value | `import:` scope; core `std:` + runner modules; optional `host:import` | [Imports](#imports-and-needs) |
| `@exit([code])` | 0–1 | host-level stop | none; opt-in (REPL adds `exit`) | [SPEC.md](../SPEC.md) §8 |
| `@json.parse(text)`, `@json.encode(v[, {indent}])` | 1, 1–2 | value, text | none; `safe` | [spec/caps/pure.md](../spec/caps/pure.md) |
| `@base64.encode(text)`, `@base64.decode(text)` | 1 | text | none; `safe` | [spec/caps/pure.md](../spec/caps/pure.md) |
| `@hash.sha256`, `@hash.md5`, `@hash.hmac`, `@hash.equal?` | 1, 1, 2–3, 2 | hex/bytes/bool | none; `safe` | [spec/caps/pure.md](../spec/caps/pure.md) |
| `@bytes.*` | 1–5 | bytes/number/list/bool | none; `safe` | [spec/caps/pure.md](../spec/caps/pure.md) |

`caps()` is a builtin, not a capability; it lists the resolved capability table.

Core details:

- `@json.encode` is compact by default with keys in insertion order; `{indent}` (0–16) pretty-prints each item on its own line.
- `@json.parse` reads integer tokens as exact Slopp integers (no size limit) and decimal/exponent tokens as floats. `@yaml.parse` and DB integer columns use the same rule.
- `@hash.hmac(key, data[, {algorithm, raw}])`: `algorithm` is `sha256` (default), `sha1` or `sha512`; `{raw: true}` returns bytes instead of lowercase hex. `@hash.equal?(a, b)` compares two texts or two bytes in constant time.
- `@bytes.*` helpers: `from_text` / `to_text` (`{lossy: true}`), `from_base64` / `to_base64` (`{url: true}`), `from_hex` / `to_hex`, `of(list)` / `to_list(b)`, `slice(b, from, to)`, `concat(list)`, `find(b, needle, {from})`, `at(b, i)`, `starts_with?(b, prefix)`, `read_num(b, offset, {type, endian})` and `write_num(b, offset, n, {type, endian})`. Bytes are immutable, compare by content and display as `<bytes N>` (size only), so binary content does not leak into logs by accident; `bytes?(b)` tests for one. To tell two same-size values apart, print a digest such as `@hash.sha256(b)` — but do not log digests of low-entropy secrets, which can be recovered by guessing. One value is capped at 64 MiB; creating bytes or text over 64 KiB charges step budget `1 + ceil(n / 64 KiB)`.
- `@bytes.read_num` / `write_num`: `type` is required (`u8 u16 u32 u64 i8 i16 i32 i64 f16 bf16 f32 f64`); `endian` (`little`, `big`, `native`) is required for widths above one byte and ignored for `u8`/`i8`. Out-of-range whole numbers and finite floats rounding to infinity fail; `u64`/`i64` cover the full 64-bit range as exact integers.

### Optional pure families

All take no scope and are in the `safe` profile when provided.

| Family | Capabilities | Notes | Reference |
| --- | --- | --- | --- |
| `yaml` | `@yaml.parse(text)`, `@yaml.encode(value)` | YAML 1.2 core schema subset; mappings become records in order; dates stay text; encode writes keys in record order with no final newline | [spec/caps/pure.md](../spec/caps/pure.md) |
| `regex` | `@regex.match(text, pattern)`, `@regex.replace`, `@regex.find`, `@regex.find_all` | RE2 syntax; `find` returns `{text, start, end, groups}` or `nil`; positions count Unicode code points; `find_all` returns a list | [spec/caps/pure.md](../spec/caps/pure.md) |
| `math` | `@math.sqrt`, `@math.sin`, `@math.cos`, `@math.log`, `@math.pi()`, `@math.e()` | one argument, except the constants; `sqrt` of a negative and `log` of a non-positive fail | [spec/caps/pure.md](../spec/caps/pure.md) |
| `time` | `@time.format(t[, fmt, {local, utc_offset}])`, `@time.parse(text[, fmt])` | Unix seconds; UTC default; tokens `YYYY MM DD HH mm ss`; ISO format `YYYY-MM-DDTHH:mm:ssZ` | [spec/caps/pure.md](../spec/caps/pure.md) |

### Files (`fs`)

| Capability | Args | Returns | Scope | Default |
| --- | --- | --- | --- | --- |
| `@fs.load(path[, {raw, offset, length}])` | 1–2 | string or bytes | directory | opt-in; `sandbox` grants the current directory |
| `@fs.save(path, text[, {append, mkdir}])` | 2–3 | `nil` | directory (write-only) | opt-in |
| `@fs.list(folder)` | 1 | sorted names (byte-wise) | directory | opt-in |
| `@fs.delete(path[, {missing_ok: true}])` | 1–2 | `nil` (missing path fails unless `missing_ok: true`) | directory | opt-in |
| `@fs.glob(pattern)`, `@fs.walk(folder)` | 1 | sorted paths (byte-wise) | directory | opt-in |
| `@fs.stat(path)`, `@fs.utimes(path, seconds)` | 1, 2 | record or `nil`, `nil` | directory | opt-in |
| `@fs.tempdir([{prefix, keep}])`, `@fs.temp` | 0–1 | absolute path | `fs.temp` | opt-in; `shell` grants `fs.temp` |
| `@fs.patch(path, offset, bytes)` | 3 | `nil` | `fs.save` | opt-in |
| `@fs.copy(from, to[, {offset, length, append}])` | 2–3 | `{bytes}` | `fs.load` + `fs.save` | opt-in |
| `@fs.hash(path[, {algorithm, offset, length}])` | 1–2 | lowercase hex | `fs.load` | opt-in |
| `@fs.open(path[, {mode: "read"\\|"write"\\|"append"}])` | 1–2 | stream handle | `fs.load` (read) / `fs.save` (write, append) | opt-in |

- `@fs.load` reads text, or bytes with `raw: true`; `offset`/`length` select a byte range and need `raw`; past EOF is a short read. `@fs.save` writes atomically by default; `append: true` appends in place and `mkdir: true` creates missing folders.
- `@fs.stat` returns `{size, mtime, dir, blocks}` (`mtime` Unix seconds; `blocks` 512-byte blocks on Unix, 0 elsewhere), or `nil` if absent. `@fs.utimes` sets the modification time.
- `@fs.tempdir` returns an absolute private folder (random name, mode 0700) removed at script end unless `keep: true`. `@fs.temp` is an alias.
- `@fs.glob` supports `*`, `?`, `[...]` and `**`; no braces. `@fs.walk` returns every path under the folder, relative to it; folders end in `/`; hidden files are included; symlinks are not followed.
- `@fs.delete` deletes one file permanently; a directory fails; a missing file fails unless `{missing_ok: true}` is passed.
- `@fs.patch` overwrites in place without extending and returns `nil`; `@fs.copy` copies host-side; `@fs.hash` uses `sha256` or `md5`; `@fs.open` returns a stream handle.

See [spec/caps/fs.md](../spec/caps/fs.md) and [Streams](#streams).

### HTTP (`http`, `http.serve` experimental)

| Capability | Args | Returns | Scope | Default |
| --- | --- | --- | --- | --- |
| `@http.request(method, url[, options])` | 2–3 | `{status, body, headers}` | exact host + port, re-checked on redirect | opt-in |
| `@http.open(method, url[, options])` | 2–3 | `{status, headers, body}` with stream body | same grant as `http.request` | opt-in |
| `@http.download(url, path[, options])` | 2–3 | `{status, bytes, resumed}` | `http.request` every hop + `fs.save` on target | opt-in |
| `@http.serve(port, handler[, options])` | 2–3 | `<server n>` handle | `http.serve:<port>` or `http.serve:<address>:<port>` | opt-in; no profile |
| `@http.stop(server)`, `@http.address(server)` | 1 | `nil`, address text | handle operations | always |

- `@http.request` options: `{body, headers, timeout, raw, form, files}`. `timeout` defaults to 30 seconds; responses over 64 MiB fail. `body` may be text, bytes or a readable stream; a stream body transfers ownership and is not replayed on a 307/308 redirect (the 3xx is returned unfollowed). `form` and `files` send `multipart/form-data`; file paths must be covered by `fs.load`. `raw: true` returns bytes; otherwise text replaces invalid UTF-8. Non-2xx responses are not failures; header names are lowercase and repeated values are joined `, ` except `set-cookie` with newlines. `@http.request` adds `Accept-Encoding: gzip` and decodes gzip only when the script did not set `Accept-Encoding`. See [spec/caps/http.md](../spec/caps/http.md) and [spec/caps/network.md](../spec/caps/network.md).
- `@http.open` options: `{headers, body, stall}`. It streams the response body as a readable stream handle; no temp file or tail; `stall` defaults to 60 seconds and is a per-wait deadline, so a script that pauses between reads never stalls; there is no total timeout (one would cut off a long stream that is still making progress); a truncated body is a failure; closing before EOF closes the connection; 307/308 cannot replay a stream body (the 3xx is returned unfollowed). It never adds `Accept-Encoding` and never decodes content encoding.
- `@http.download` options: `{headers, resume, timeout, stall, sha256}`. It streams to `path.part`, checks optional `sha256` over the whole file (a mismatch fails and deletes the part), renames over `path`, resumes with `Range`/206 validation and `If-Range` from a saved validator, and uses a `.part.lock` against concurrent downloads; validator sidecar files may exist next to the part and are removed on success. See [spec/caps/http.md](../spec/caps/http.md).
- `@http.serve` options: `{max_body, timeout, max_requests}`. It listens on loopback unless granted an address (`0.0.0.0` or `[::]` for external), so serving is not exposed to the network until a grant says so; port `0` takes any free port. `handler` receives `{id, method, path, query, raw_query, headers, body, remote, params}` and returns text or `{status, headers, body}`. `@http.stop` stops accepting and lets in-flight requests finish for up to 10 seconds.
- `http.serve` is a subfeature of `http`. `std:router` belongs to it; `std:fetch` wraps `@http.request`.

See [spec/caps/http.md](../spec/caps/http.md), [spec/caps/serve.md](../spec/caps/serve.md), [spec/std/fetch.md](../spec/std/fetch.md) and [Network rules](#network-rules). Fixture mode for servers is described in [spec/host/cli.md](../spec/host/cli.md): `--serve-requests=<file>` runs the script without opening a port, sends each request in the file (separated by `---` lines) to the first server, and prints `> METHOD /path`, handler output, `< STATUS`, response headers and body.

### WebSockets (`ws`, experimental)

| Capability | Args | Returns | Scope / default |
| --- | --- | --- | --- |
| `@ws.connect(url[, {headers}])` | 1–2 | `<ws n>` handle | exact host + port, private addresses blocked; opt-in |
| `@ws.room()` | 0 | `<room n>` handle | none; `safe` |
| `@ws.send`, `@ws.receive`, `@ws.close`, `@ws.join`, `@ws.leave`, `@ws.broadcast`, `@ws.members` | see below | text/count/nil | handle operations; always |

- Server WebSockets live under `@http.serve` or `std:router`: a `ws: {"/chat": {open, message, close}}` entry. `open(conn[, req])` returns the connection state; `message(conn, msg, state)` is required and returns the next state; `close(conn, state)` is optional.
- `@ws.send(conn, text)` and `@ws.broadcast(room, text)` take text; encode data with `@json.encode`. `@ws.receive(conn)` waits for the next client message. `@ws.room()` makes a room; `@ws.join`, `@ws.leave`, `@ws.broadcast` and `@ws.members` manage rooms. A closed connection fails as `ws N is closed`.

See [spec/caps/ws.md](../spec/caps/ws.md).

### Network (`net`, experimental)

| Capability | Args | Returns | Scope / default |
| --- | --- | --- | --- |
| `@net.connect(host, port[, {timeout, stall, tls}])` | 2–3 | `{input, output, peer}` | `net.connect:<host>:<port>` exact host and explicit port; opt-in; no profile |

`@net.connect` is experimental. It opens a TCP connection, optionally wrapped in TLS, and returns a readable `input` stream, a writable `output` stream and the connected numeric `peer` (`ip:port` or `[v6]:port`). Options: `timeout` (connect, default 30 seconds), `stall` (read/write inactivity, default 60 seconds), `tls` (default false). TLS verifies the certificate against host trust roots and sets SNI; there is no insecure option, because a connection asked to be encrypted should never quietly become unverified. Socket streams are ordinary stream handles; `@stream.close(output)` half-closes the send side; `@stream.discard(output)` is refused.

The rest of `net.*` and `@net` (including `net.serve`) are reserved; a reserved grant fails at startup. No profile includes `net.connect` and no other network grant implies it.

See [spec/caps/net.md](../spec/caps/net.md) and [spec/caps/network.md](../spec/caps/network.md).

### Databases (`db`, experimental)

| Capability | Args | Returns | Scope / default |
| --- | --- | --- | --- |
| `@db.open(target)` | 1 | `<db n>` handle | `db.open:<dir>` for SQLite files or `db.open:postgres://<host>[:<port>]`; opt-in |
| `@db.query(db, sql[, params])`, `@db.exec(db, sql[, params])`, `@db.transaction(db, f)`, `@db.close(db)` | see below | rows / `{changed, last_id}` / value / `nil` | handle operations; always |

`@db.open` connects over a pool. `target` is a SQLite file path (created if missing), `":memory:"` (private in-memory SQLite) or `postgres://user:***@host[:port]/name` (also `postgresql://`). SQLite is the portable part of the family; Postgres support is optional. `@db.query` returns rows as records with columns in query order; `params` fill `?` (SQLite) or `$1`, `$2` (Postgres) and are text, numbers, booleans or `nil`; always pass values through `params` rather than building SQL text, so data is never parsed as SQL. `@db.exec` returns `{changed, last_id}` (`last_id` may be `nil`). `@db.transaction(db, f)` calls `f(tx)` with a transaction handle; returning a value commits, returning a failure or stopping rolls back; after `f` returns, using `tx` fails. `@db.close` closes the pool; closing twice does nothing. Database errors are failures whose messages start with `db.<op>:`.

See [spec/caps/db.md](../spec/caps/db.md).

### Stores (`store`)

| Capability | Args | Returns | Scope / default |
| --- | --- | --- | --- |
| `@store(options)`, `@store()`, `@store.default()` | 0–1, 0, 0 | `<store n>` handle | none; `safe` |
| `@store.get(s, key[, default])`, `.set`, `.delete`, `.update`, `.clear`, `.keys`, `.cached` | see below | value/list/nil | handle operations; always |

A store is an in-memory key-value table under a handle, shared across calls and tasks. Operations:

- `@store.get(s, key[, default])` returns the value or `default` (`nil` if omitted) when missing or expired.
- `@store.set(s, key, value[, {ttl}])` stores and returns the value; `ttl` is in seconds.
- `@store.delete(s, key)` removes the key; `@store.clear(s)` removes every key; `@store.keys(s)` returns live keys sorted.
- `@store.update(s, key, f, default)` atomically replaces the value with `f(current)` (`current` is `default` when missing) and returns it; `f` may run more than once on contention; a failure from `f` stores nothing.
- `@store.cached(s, key, ttl, f)` returns the stored value, or stores and returns `f()` for `ttl` seconds (`nil` forever); concurrent misses run `f` once; failures are not stored.

Options of `@store`: `max` (entries, default 10,000, `nil` unlimited), `ttl` (default seconds for every key) and `max_bytes` (estimated stored size). Least recently used entries are dropped when limits are exceeded. Keys are text; values are data or handles, never functions. `@store.default()` is one shared handle per interpreter and takes no options; a library should make its own store with `@store()` so its keys do not collide with other code's.

See [spec/caps/store.md](../spec/caps/store.md).

### Processes and shell (`proc`)

| Capability | Args | Returns | Scope / default |
| --- | --- | --- | --- |
| `@shell(cmd[, dir_or_options])` | 1–2 | `{stdout, stderr, code}` | `shell` for a string command; `exec:<program>` for argv; opt-in, `shell` profile grants `shell` |
| `@proc.start(argv[, options])` | 1–2 | `<proc n>` handle | `exec:<program>` or `shell` (derived operation; never granted by name) |
| `@proc.wait(p[, {timeout}])`, `@proc.kill(p[, signal])` | 1–2 | record, `nil` | handle operations; always |
| `@proc.stdout(p)`, `@proc.stderr(p)`, `@proc.stdin(p)` | 1 | readable/writable stream handle | handle operations; always |

- `@shell` runs a string command with the POSIX shell command language (equivalent to `["sh", "-c", cmd]`, requires the `proc.sh` subfeature) or an argv list directly without a command interpreter. A non-zero exit `code` is a record field, not a failure. Options: `cwd`, `env` (record merged over the inherited environment; text values, `nil` unsets), `timeout` (seconds, default 60), `stdin` (text or bytes), `raw: true` (bytes instead of text).
- Program grants: `exec:<program>` matches a bare name on `PATH` at call time (`argv[0] == "git"`) or an absolute path after cleaning; relative paths containing `/` are made absolute against the working directory. Symlinks are not resolved; `exec:git` and `exec:/usr/bin/git` differ. `shell` implies every `exec:` grant; `exec:` never implies `shell`. Children run with the caller's user rights, and Slopp grants govern only calls the script makes: they do not extend into a child process, so granting a shell or interpreter is equivalent to granting `shell`.
- `@proc.start` options: `cwd`, `env`, `stdin` (text, bytes or stream), `stdout`/`stderr` (`nil` captured tail, a file path requiring `fs.save`, `{pipe: true}` for a live pipe, or a writable stream; the same handle merges both streams), `detached` (outlives the script; rejects pipes and write-mode streams — append and read streams are fine), `raw: true` (bytes in `wait` output) and `allow_both_pipes: true` (required to pipe both stdout and stderr). At most 256 attached processes may exist. Processes are POSIX-oriented; an implementation without POSIX process support omits the family. See [spec/caps/proc.md](../spec/caps/proc.md).
- `@proc.wait(p)` blocks until exit; `{timeout: seconds}` waits at most that long and returns `running: true` on timeout without killing; `timeout: 0` polls. The record has `{running, code, signal, pid, stdout, stderr, clipped}`. `@proc.kill(p, signal)` defaults to `"TERM"`; supported signals include `TERM`, `KILL`, `INT`, `HUP`.
- `{pipe: true}` gives a real OS pipe; `@proc.stdout(p)`/`@proc.stderr(p)` return the readable handle and `@proc.stdin(p)` the writable handle. Passing one process's pipe as another's stdin splices them without host copying. An untimed wait fails while any of the process's own pipes is open and not at EOF.

See [spec/caps/proc.md](../spec/caps/proc.md).

### System (`system`, `eval`)

| Capability | Args | Returns | Scope / default |
| --- | --- | --- | --- |
| `@args()` | 0 | list of strings | none; `safe` |
| `@script()` | 0 | `{path, dir, cwd}` or failure | none; `safe` |
| `@input([{all: true}])` | 0–1 | string or `nil` | none; `safe` |
| `@env(name[, {default}])` | 1–2 | string or `nil` | `env:<name>`; opt-in |
| `@now()` | 0 | Unix seconds number | none; opt-in |
| `@sleep(seconds)` | 1 | `nil` | none; opt-in |
| `@uuid()` | 0 | lowercase v4 UUID string | none; opt-in |
| `@eval(code[, table])` | 1–2 | value | none; opt-in (`shell` grants `eval`); separate `eval` family |

`@args()` returns arguments after the script name. `@script()` fails in `-e` and the REPL. `@input()` reads the next line without its newline, or `nil` at end of input; `{all: true}` reads all remaining stdin. `@env` reads one granted variable; unknown options fail. `@sleep` accepts fractions and fails on negative, NaN or infinite values; Ctrl-C stops it. `@eval` runs source text; it gets an empty capability table by default, regardless of `--import-caps`, and a passed table replaces it.

See [spec/caps/system.md](../spec/caps/system.md).

### Tasks (`tasks`)

| Capability | Args | Returns | Scope / default |
| --- | --- | --- | --- |
| `@timeout(seconds, f)` | 2 | `f()` result or failure `timed out after Ns` | none; opt-in (`sandbox` and `shell` grant it) |
| `@parallel(fs[, {max}])` | 1–2 | list of results in order | none; opt-in (`sandbox` and `shell` grant it) |

`@timeout` runs `f()` under a deadline; the work stops at its next check, and side effects already done stay done. Nested timeouts use the earliest deadline. `@parallel` calls each function in `fs` with no arguments, each as its own task; failures appear in place and other items continue. At most 16 run at once; `{max: 4}` changes it and `{max: nil}` removes the limit. Items share the caller's step budget and cancellation. A host-level stop in one item cancels the others. Items run without the debugger.

See [SPEC.md](../SPEC.md) §6 and §8.

### Meta and debug (`meta`, `debug`)

`@meta.*` is optional, read-only and in the `safe` profile:

| Capability | Returns |
| --- | --- |
| `@meta.type(v)` | `"number"`, `"string"`, `"bool"`, `"nil"`, `"list"`, `"record"`, `"function"`, `"failure"`, `"handle"` or `"bytes"` (receives failures) |
| `@meta.number_kind(v)` | `"int"` or `"float"` for a number (diagnostic; both are the `number` type) |
| `@meta.frames()` | call stack as `[{function, line, col}, ...]`, current frame first; top-level frame is `<top>` |
| `@meta.current_frame()`, `@meta.caller_frame()` | `frames()[0]`, `frames()[1]` (caller at top level is a failure) |
| `@meta.bindings()` | names in scope where the call is written, sorted, builtins excluded |
| `@meta.value(name)`, `@meta.defined?(name)` | a visible binding's value / whether it is defined |
| `@meta.source(name)` | source text of an `=` binding's right-hand side |

`@debug.*` is optional and in no profile: `@debug.pause()` pauses the script and hands control to the host; `@debug.breakpoint(line)` pauses each later arrival at that line; `@debug.value(name[, depth])`, `@debug.bindings([depth])` and `@debug.source(name[, depth])` read any frame, where `depth` indexes `@meta.frames()` (default 0). In the CLI the pause opens the debug prompt; see [Command line](CLI.md#debugging-experimental).

See [SPEC.md](../SPEC.md) §8.

## Handles

A handle is an opaque reference to something the runtime owns. Kinds are `random`, `store`, `server`, `db`, `transaction`, `ws`, `room`, `stream` and `proc`, numbered per kind from 1 for each interpreter and displayed as `<kind n>`.

- Handle operations are capabilities taking the handle first (for example `@random.next(s)`, `@store.get(s, key)`, `@ws.send(conn, text)`). They need no grant: holding the handle is the permission, and only creating one needs a grant. They work in pipes and with holes.
- Field access on a handle is a failure (`s.next` suggests the capability form).
- Equality is by identity: a handle equals itself and nothing else. `handle?(x)` is the predicate; `@meta.type` returns `"handle"`.
- Handles are not data: JSON/YAML encoding, `keys`/`values`/`pairs`, spreading and destructuring a handle fail. A handle may sit inside lists and records.
- A handle is freed when nothing refers to it; scripts do not close most handles by hand. Passing a handle to an import or in a table hands over what it can do.

See [SPEC.md](../SPEC.md) §5.

## Streams

`@fs.open(path[, {mode: "read"|"write"|"append"}])` returns a stream handle; `mode` defaults to `"read"` and any other value fails.

| Operation | Meaning |
| --- | --- |
| `@stream.read(s[, {max}])` → bytes | next chunk; `max` defaults to 1 MiB, capped at 16 MiB; a short read is normal; empty bytes means EOF; EOF is not sticky on files |
| `@stream.write(s, b)` → `nil` | writes all of `b` or fails |
| `@stream.close(s)` → `nil` | idempotent; for a `write` stream this commits the temp file (fsync, then rename over the target); for `append` and `read` it closes |
| `@stream.discard(s)` → `nil` | drops a write stream's temp or closes a reader; idempotent; refused for pipes and socket output |
| `@stream.copy(src, dst[, {length}])` → `{bytes}` | host-side copy from a read stream to a write stream; optional `length` bounds it |

- `write` mode writes a hidden temp file in the target's folder; until `@stream.close` the target is untouched. GC, failure or script end discards the temp, so an interrupted write never leaves a half-written target; an unclosed write stream when the script would otherwise end successfully fails the run (`stream to … was not closed; the file was not written`), so a forgotten `close` is loud. Unclosed readers close silently.
- `append` writes in place. Wrong direction, use after close and opening the 257th stream are failures.
- `@stream.*` belongs to whichever family created the stream (`fs`, `net`, `proc`, `http`). Pipes and sockets have their own close/discard rules; see [proc.md](../spec/caps/proc.md) and [net.md](../spec/caps/net.md).

See [SPEC.md](../SPEC.md) §8 and [spec/caps/fs.md](../spec/caps/fs.md).

## Imports and `#: needs`

`@import` loads a module and returns its last expression. Core `@import` loads `std:` modules and modules supplied by the runner or host by path, with no filesystem required. Importing filesystem paths, bare names from `--import-root` and remote packages is the optional `host:import` host feature.

```elixir
lib = @import("lib/math.slopp")
@print(lib.square(4))
```

| Path form | Resolution | Scope |
| --- | --- | --- |
| `std:<name>` | standard module built in or supplied by the runner, never from disk | `import:std:` |
| bare name (no `/`, no `.`) | `<root>/<name>.slopp` from `--import-root`; without a root, a failure | `import:<dir>` |
| relative or other path | relative to the importing file (`-e` and the REPL: the current directory) | `import:<dir>` |
| `gh:owner/repo@ref[#path]` | `main.slopp` (or `#path`) from `github.com` at the required `ref` | `import:gh:<owner>/<repo>` or `import:gh:<owner>/` |
| `git:<url>@ref[#path]` | `main.slopp` (or `#path`) from any URL `git` can fetch at the required `ref` | `import:git:` |

- The last line of the imported file is the result. Each file runs once per `(path, table)`; a file that has changed on disk runs again, which lets a REPL session pick up edits. A cycle is a failure.
- `@import(path)` gives the module the importer's whole capability table unless a second argument is passed. Local code is trusted to inherit what the importer holds; pass a table to narrow it when the file is not yours. `@import(path, table)` passes exactly `table`: a record mapping names to functions, or a list of capability names resolved against the importer's current table (`caps()` passes the whole current table; `["print", "fs.load"]` passes those entries; `[]` equals `{}`). A list can only name table entries the importer holds; an unheld or unknown name, or a derived operation named on its own, fails. A script can pass only capabilities it holds, so a table narrows access. `--import-caps=all|safe|none` changes the default (`all` is the default; `safe` passes only the importer's `safe`-profile capabilities; `none` passes nothing). `@eval(code)` always defaults to an empty table, whatever the flag, because the code is text, often built from data, and so is never trusted by default; `@eval(code, table)` accepts the same record or list.
- Remote paths must be literal strings; the `ref` is required and the path after `#` defaults to `main.slopp`. Remote packages are resolved with `git`; the reference implementation caches them under `$SLOPP_CACHE_DIR` or the user cache directory (see [reference/GO.md](../reference/GO.md)). Symlinks in a package are refused and relative imports inside a package cannot climb out of its tree.

### `#: needs` — what a file needs

A file may start, after blank lines and `#` comments, with `#: needs` lines in the same syntax as `--caps`:

```elixir
#: needs shell, env:HOME, http.request:api.example.com
```

- A `#: needs` header is a requirement and a ceiling. Let *G* be the table the file is given and *H* the header grants: the file runs with **G ∩ (H ∪ core)** — each grant in *H* keeps *G*'s entry at the narrower scope, and core entries already in *G* (the core capabilities `@print`, `@import`, `@exit`, `json.*`, `bytes.*`, `base64.*`, `hash.*`) pass through unchanged. The header never adds anything *G* lacks; a missing grant stops a script or makes `@import` fail. Core capabilities are provided by every implementation, but they are still table entries: availability follows *G*, so a `none` profile or `@import(path, {})` has none. `#: needs nothing` means *H* is empty: it removes every non-core grant and leaves only the core entries *G* already has. Scopes in a header resolve like the matching command-line grant: `fs`/`db` folder scopes against the current directory (`--caps` and calls use the same base); `import` scopes against the file's folder. Scopes need not exist when granted; paths are checked when used. Ordinary scripts and modules may use only `#: needs`; the test-runner headers (`#: profile`, `#: caps`, `#: no-caps`, `#: max-steps`, `#: requests`, `#: families`) belong to the conformance runner and are rejected elsewhere.
- A local import whose header asks for something the importer lacks fails with a failure value; a remote module's header bounds its capabilities as described below.
- `slopp check` reads the header without running the file, and `slopp tree` shows it.

### Remote packages and `slopp.lock`

- Grants: `--caps=import:gh:<owner>/<repo>` (that repo), `import:gh:<owner>/` (that owner), or `import:git:` (any git package). The `shell` profile includes `import:git:`; `safe` and `sandbox` do not. `--no-caps=import` removes all import grants.
- `slopp.lock` next to the entry script pins every remote import on one line as `<source>@<ref> <commit> <tree>`. It is written on the first resolve (trust-on-first-use); later runs use the locked commit even if the tag moved, so what runs cannot change under you, and a changed tree is always an error. `--locked` never writes the lock and fails on an unpinned remote import, which is what CI wants; lock changes show up in diffs. `slopp update <script> [<source>@<ref>]` re-resolves and rewrites entries.
- A remote module without an explicit table is capped to the `safe` profile: a headerless remote module gets `G ∩ safe`; with a header it gets `G ∩ safe ∩ (H ∪ core)`. A remote `#: needs shell` therefore fails unless the importer passes an explicit table. An explicit table — a record or a list such as `@import(path, ["shell"])` — bypasses the `safe` cap, but the module's own `#: needs` header still narrows it. Passing `caps()` or a list/record containing a shell-equivalent capability (for example `shell`, `exec`, `eval`, `fs.save`, or a remote `import`) is an explicit opt-in; `slopp check` warns on it. Its own package folder is importable for relative imports; importing another repository needs an `import:` grant whose scope reaches it, and every repository used is recorded in `slopp.lock` — the lock is also the allowlist a reviewer reads.
- `slopp check` warns on each literal remote import that is not in `slopp.lock`, without fetching; `slopp tree <script>` prints the static import graph with each file's `#: needs` header, remote specs, the table each import received (`default`, `caps()`, list or record) and lock state.

See [SPEC.md](../SPEC.md) §8 and [spec/host/cli.md](../spec/host/cli.md).

## Network rules

Shared by `http.request`, `http.open`, `http.download`, `http.serve`, `ws.connect` and `net.connect`; normative text is in [spec/caps/network.md](../spec/caps/network.md).

- Scope grammar: `host` is a DNS name, IPv4 literal, `[IPv6]` or `*`; `port` is a number or `*`. Wildcard scopes are reserved and rejected at startup: every grant names its host, so a reviewer can see every host a script may reach, and `net.connect` requires an explicit port.
- `http.request:<host>[:<port>]`, `http.open` and `ws.connect` imply ports 80/443 when the port is omitted. `http.serve:<port>` binds loopback; `http.serve:<addr>:<port>` binds that address (`0.0.0.0` or `[::]` means external); port `0` takes any free port.
- Private-address rule: loopback (127.0.0.0/8, `::1`), private (10/8, 172.16/12, 192.168/16, fc00::/7), carrier-grade NAT (100.64/10), link-local (169.254/16 including 169.254.169.254, and fe80::/10), unspecified, multicast and broadcast addresses are reachable only through a grant naming that exact address or hostname with an explicit port. An implied port does not permit a private address. Names are resolved once; mixed public/private answers are refused; the checked address is the one connected to. This is where local admin ports, cloud metadata services and other tenants live, so a public name that merely happens to resolve there is not enough.
- Redirects: at most 10 hops; each target is checked against the grant (a granted public host can redirect elsewhere), `https` to `http` is refused; a redirect to a private address is not followed unless the same exact-host/explicit-port rule holds. Sensitive URL query values (`token`, `key`, `secret`, `sig`, `signature`, `password`, `auth`) and URL userinfo are redacted as `***` in failure messages.
- Network grants are never part of a profile and no network grant implies another. Raw sockets, ICMP, broadcast/multicast sending and abstract Unix sockets are not provided.
- Reserved `net.*` names other than `net.connect`, and `@net.serve`, fail at startup as reserved and not implemented yet.

## Host features

Host features are not capability families; they are optional contracts for the host binary and are declared in claims.

| Token | Contract |
| --- | --- |
| `host:cli` | command-line flags, exit codes, `check`, `test`, `caps`, `--conformance`, fixture mode, debug prompt ([spec/host/cli.md](../spec/host/cli.md)) |
| `host:repl` | interactive prompt ([spec/host/cli.md](../spec/host/cli.md)) |
| `host:fmt` | formatter ([spec/host/fmt.md](../spec/host/fmt.md)) |
| `host:import` | filesystem imports, bare-root resolution, remote `gh:`/`git:` imports and `slopp.lock` ([spec/host/cli.md](../spec/host/cli.md)) |

The runner contract for hosts and embedding interfaces is in [spec/host/runner.md](../spec/host/runner.md). An implementation may be core-only through an embedding API or expose a CLI with fewer commands and flags; a `host:cli` implementation reports a command or flag it lacks as a usage error.
