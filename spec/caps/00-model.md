Slopp capability effect invariants
==================================

Part of the Slopp spec (`../../SPEC.md`), normative where it defines what a capability may do. The other `spec/caps/*.md` files define arguments, returns, scopes and profiles; this file pins the **effect**, **determinism**, **repeat** and **given** invariants used by review and future checkers.

Columns:

- **Effect:** `none`; `read(location)`; `write(location; mode)`; `net(location; method)`; `proc`; `out`; `control`; `handle(kind)`; `db`; `load`. `location` names the argument (path, host, directory, clock, stdin, invocation). A value in parentheses is the wrapper's guarantee; `opaque` means the payload or result is not inspectable (SQL, command text, remote server, dynamic code). Effects listed in the same order as the capability cell apply to those operations in order.
- **Determinism:** `det` = same inputs and same stated world state give the same result/effect within one implementation (cross-implementation math precision and seeded random algorithms are not promised); `ambient` = reads invocation/environment state (args, env, cwd, stdin, local time zone); `nondet` = clock, randomness, timing, network, process, database or other external state; `given` = depends on the passed function/code/table.
- **Repeat:** writes only: `ok` (same arguments produce the same final state), `fails` (a second identical call fails), `unknown` (payload/state decides), or a conditional stated in the cell. Non-writes use `—`. `ok` is not an atomicity or outside-interference guarantee.
- **Given:** functions/code/tables whose effects are included: a callback passed to `@parallel`/`@timeout`/`@store.cached`, eval'd code bounded by its table, or a module bounded by its import table; otherwise `—`.
- **World model:** reads and writes assume no outside interference between calls; `fs` paths are lexical (symlinks, hard links, case-insensitive file systems and `..` may alias); stdout/stderr are not part of rerun-state, but are still effects. `safe` is a grant profile, not purity or unconditional determinism: `safe` includes `store`, `input`, `args`, `script`, `random.seeded`, `ws.room` and `meta.*`; `time.*` with `{local: true}`, and `store` TTL/`@store.cached` TTL read the host clock/timezone. `pure` means no capability effects and deterministic.
- **Payload opacity:** an operation can have a known wrapper effect and an `opaque` payload. `@db.query`/`.exec` may read or write whatever the SQL does; `@shell`/`exec:` may do anything a process can; `@http.*` depends on the server; `@net.connect` carries arbitrary bytes; `@eval` runs opaque code bounded by its table. Mark these `opaque`, never `none`.

Core and host
-------------

| Capability | Effect | Determinism | Repeat | Given |
| --- | --- | --- | --- | --- |
| `@print` | out (stdout/stderr) | det | — | — |
| `@import` | load (source read; literal path) | ambient (source) | — | module effects bounded by its table; dynamic path `unknown` |
| `@exit` | control | det | — | — |
| `@timeout` | given + timing | nondet (timing) | — | `f`'s effects; may time out |
| `@parallel` | given + concurrency | given; nondet if items/handles race | — | item effects; alias rule applies |
| `@meta.type` | none | det | — | — |
| `@meta.number_kind` | none | det | — | — |
| `@meta.frames` / `current_frame` / `caller_frame` / `bindings` / `source` / `defined?` | read (call context) | ambient | — | — |
| `@meta.value` | read (call context; opaque value) | ambient | — | — |
| `@debug.pause` / `breakpoint` / `value` / `bindings` / `source` | control (debugger; opaque) | nondet (host interaction) | — | — |
| `@stream.read` | handle(stream); read | det (stream/world state) | state advances | — |
| `@stream.write` | handle(stream); write | det (stream/world state) | state advances; repeat-sensitive | — |
| `@stream.close` | handle(stream); control | det (world) | idempotent | — |
| `@stream.discard` | handle(stream); control | det (world) | idempotent; refused for pipes/socket output | — |
| `@stream.copy` | handle(stream); read + write | det (stream/world state) | state advances | — |

Pure families (`json`, `yaml`, `regex`, `base64`, `hash`, `bytes`, `math`, `time`)
----------------------------------------------------------------------------------

| Capability | Effect | Determinism | Repeat | Given |
| --- | --- | --- | --- | --- |
| `@json.parse` / `@json.encode` | none | det | — | — |
| `@yaml.parse` / `@yaml.encode` | none | det | — | — |
| `@regex.match` / `replace` / `find` / `find_all` | none | det | — | — |
| `@base64.encode` / `@base64.decode` | none | det | — | — |
| `@hash.sha256` / `md5` / `equal?` / `hmac` (hmac algorithms: `sha256`, `sha1`, `sha512`) | none | det | — | — |
| `@bytes.*` | none | det | — | — |
| `@math.sqrt` / `sin` / `cos` / `log` / `pi` / `e` | none | det | — | — |
| `@time.parse` | none | det | — | — |
| `@time.format` | none | det (UTC/default or fixed `utc_offset`); ambient with `{local: true}` | — | — |

Files (`fs`)
------------

| Capability | Effect | Determinism | Repeat | Given |
| --- | --- | --- | --- | --- |
| `@fs.load` | read (path) | det (world) | — | — |
| `@fs.save` | write (path; overwrite-atomic by default; append if `append`; `mkdir` creates parents) | det (world) | overwrite `ok`; append repeat-sensitive | — |
| `@fs.list` | read (dir) | det (world) | — | — |
| `@fs.delete` | write (path; delete) | det (world) | `fails` by default; `ok` with `{missing_ok: true}` | — |
| `@fs.glob` / `@fs.walk` | read (dir) | det (world) | — | — |
| `@fs.stat` | read (path) | det (world) | — | — |
| `@fs.utimes` | write (path; metadata overwrite) | det (world) | ok | — |
| `@fs.tempdir` / `@fs.temp` | write (dir; create private random name) | nondet (path) | creates a new dir each call | — |
| `@fs.patch` | write (path; patch, non-atomic) | det (world) | ok (same offset/bytes) | — |
| `@fs.copy` | read (from) + write (to; overwrite-atomic or append) | det (world) | overwrite `ok`; append repeat-sensitive | — |
| `@fs.hash` | read (path) | det (world) | — | — |
| `@fs.open` | handle(stream); read or write (path) | det (world) | — | — |

Network and servers (`http`, `http.serve`, `ws`, `net`)
--------------------------------------------------------

| Capability | Effect | Determinism | Repeat | Given |
| --- | --- | --- | --- | --- |
| `@http.request` | net (host; method; redirects; response) | nondet (server) | assumed per RFC 9110 method | — |
| `@http.open` | net (host; method) + handle(stream) | nondet (server) | assumed per method; stream body not replayable | — |
| `@http.download` | net (GET; host; redirects) + write (path; atomic overwrite; `.part`, sidecars, lock) | nondet (server) | GET assumed per RFC 9110; `sha256` pins content | — |
| `@http.serve` | net (serve addr; concurrent handlers) + handle(server) | nondet | — | handler effects; concurrency/aliases |
| `@http.stop` / `@http.address` | handle(server); control / read | ambient (runtime) | unknown | — |
| `@ws.connect` | net (host, port; duplex) + handle(ws) | nondet | unknown | — |
| `@ws.room` | handle(room) | det (single-task); unknown under `@parallel` | — | — |
| `@ws.send` / `receive` / `close` / `join` / `leave` / `broadcast` / `members` | handle(ws/room); net/out/state | nondet (peer/order); room reads det single-task | unknown | — |
| `@net.connect` | net (host, port; raw duplex) + handle(stream) | nondet | unknown | — |

Database (`db`)
---------------

| Capability | Effect | Determinism | Repeat | Given |
| --- | --- | --- | --- | --- |
| `@db.open` | load (SQLite path) or net (Postgres host) + handle(db) | det (local SQLite world) / nondet (Postgres) | — | — |
| `@db.query` | db (read/write possible; SQL opaque) + handle(db) | nondet (db state/SQL) | unknown | — |
| `@db.exec` | db (write possible; SQL opaque) + handle(db) | nondet (db state/SQL) | unknown | — |
| `@db.transaction` | db (commit/rollback; SQL opaque) + handle(db) | nondet | unknown | `f`'s effects |
| `@db.close` | handle(db); control | det (world) | unknown | — |

Store and random (`store`, `random`)
------------------------------------

| Capability | Effect | Determinism | Repeat | Given |
| --- | --- | --- | --- | --- |
| `@store` / `@store.default` | handle(store); shared state | det without TTL; nondet with TTL | — | — |
| `@store.get` / `keys` | handle(store); read state | det without TTL; nondet with TTL | — | — |
| `@store.set` / `delete` / `clear` | handle(store); write state | det without TTL; nondet with TTL | unknown (TTL/LRU order state-dependent) | — |
| `@store.update` | handle(store); write state | det without TTL; nondet with TTL | unknown | `f`'s effects |
| `@store.cached` | handle(store); state read/write + `f` | det without TTL; nondet with TTL | repeat-sensitive (miss/expiry) | `f`'s effects |
| `@random` | none (default source state) | nondet | — | — |
| `@random.seeded` | handle(random) | det (within one implementation) | — | — |
| `@random.next` | handle(random); state advance | det (within one implementation) | state advances; repeat-sensitive | — |

Processes and system (`proc`, `system`, `eval`)
-----------------------------------------------

| Capability | Effect | Determinism | Repeat | Given |
| --- | --- | --- | --- | --- |
| `@shell` | proc (exec) + out (captured stdout/stderr) + opaque process effects | nondet | unknown | — |
| `@proc.start` | proc (launch) + handle(proc) + opaque process effects | nondet | unknown | — |
| `@proc.wait` | handle(proc); read/wait | nondet (timing/child) | unknown | — |
| `@proc.kill` | handle(proc); control | det (world) | unknown | — |
| `@proc.stdout` / `stderr` / `stdin` | handle(stream) | det (stream/world state) | state advances | — |
| `@args` | read (argv) | ambient | — | — |
| `@script` | read (script path/cwd) | ambient | — | — |
| `@input` | read (stdin; consumes position) | ambient | state advances | — |
| `@now` | read (clock) | nondet | — | — |
| `@sleep` | none (time only) | nondet (timing) | — | — |
| `@uuid` | none (random source) | nondet | — | — |
| `@env` | read (env) | ambient | — | — |
| `@eval` | given (table-bound code) | given | — | eval'd code effects bounded by its table; opaque code is `unknown` |

Notes: `@time.*` with computed options is treated as ambient; `@store.cached`/`@store` with TTL reads the clock; `@fs.save`/`@fs.copy` `mkdir` and download `.part`/sidecars/lock files are writes outside the named target; `@http.*` methods are known when literal, otherwise `unknown`; `@import` and `@eval` effects are bounded by their supplied table, but module loading/eval itself is a `load`/given effect; handle operations count as effects even though they need no grant.

Conformance tests
-----------------

Same format as `../../CONFORMANCE.md`.

#### `31a_needs_ceiling.slopp`
```elixir
#: profile safe
#: needs print
@print(failed?(@args()))
@print(failed?(@fs.load("x")))
```

#### `31a_needs_ceiling.expected`
```text
true
true
```

#### `31b_needs_missing.slopp`
```elixir
#: profile sandbox
#: needs now
@print("never")
```

#### `31b_needs_missing.error`
```text
exit: 1
requires now
```

#### `fixtures/needs_print.slopp`
```elixir
#: needs print
@print("inside")
7
```

#### `31c_needs_empty_import.slopp`
```elixir
#: profile sandbox
#: caps import:fixtures
@print(failed?(@import("fixtures/needs_print.slopp", {})))
```

#### `31c_needs_empty_import.expected`
```text
true
```

#### `31d_needs_caps_exec.slopp`
```elixir
#: profile none
#: caps print, exec:ls
#: needs print, exec:ls
@print(any?(caps(), c -> c == "exec"))
@print(any?(caps(), c -> c == "shell"))
@print(failed?(@shell("echo hi")))
```

#### `31d_needs_caps_exec.expected`
```text
true
true
true
```

#### `31e_needs_nothing.slopp`
```elixir
#: profile safe
#: needs nothing
@print(failed?(@args()))
@print(@json.parse("1"))
```

#### `31e_needs_nothing.expected`
```text
true
1
```

What it checks: a header is a ceiling and never adds what the script table lacks; a missing header grant fails before the script runs; `{}` passes an empty table even to a header requiring `print` (core entries are not injected into an empty table); `caps()` under `exec:` includes the `exec` and derived `shell` entries while a string `@shell` still needs the `shell` grant; `#: needs nothing` removes non-core grants but keeps the core entries the table already had.
