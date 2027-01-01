# Reference implementation host tests (non-normative)

These host-level tests were moved out of the portable definition. They describe the Go reference implementation's fixtures, servers, goroutines, pty, race and timing checks; they are not part of the language definition. Host-failure tests match the Slopp prefix and failure kind, never the operating system's or driver's wording (`CONFORMANCE.md` §5).


## From spec/caps/db.md


- **Databases:** a Go test opens a SQLite file in a temp folder granted with `db.open:<dir>`, writes from 20 tasks at once (each row arrives), reads it back from a second `@db.open`, and checks that a `@timeout` cancels a slow query (a recursive CTE); `--caps=db.open:ftp://x` is a startup error; no profile grants `db.open`. When `SLOPP_TEST_POSTGRES` holds a postgres URL, the same test runs `25f`'s statements against it (with `$1` placeholders, `returning id`, real booleans and a timestamp column).


## From spec/caps/http.md


- **`@http.request`:**
  - method, headers and body reach the server; `std:fetch`'s `get_json`/`post_json` round-trip JSON;
  - private IPs are blocked;
  - the host is checked again on every redirect;
  - the result is `{status, body, headers}`;
  - a non-2xx status is not a failure.

  Because loopback is blocked, the test server needs an injectable resolver or dialer.
- **Round-57 I/O contract:** `@http.request` decodes gzip only when the script did not set `Accept-Encoding` (a script-set header returns the body exactly as received); `@http.open`/`@http.download` never send `Accept-Encoding` and never decode; a stream body on a 307/308 returns the 3xx unfollowed with no replay, while a non-stream body is replayed with the method preserved (`io57_test.go`).


## From spec/caps/proc.md


- **Streams and commits:** `@proc.wait` returns a failed write-stream commit as a failure; a detached process given a write-mode stream fails at start and leaves the stream unowned; a process stream given as `stdin`/`stdout`/`stderr` is spent (`io57_test.go`, `procstreams_test.go`).


## From spec/caps/serve.md


- **Serving:** a Go test runs a script serving on `http.serve:0` with a real port: requests get the right responses; 30 concurrent requests that update a store all count; a body over `max_body` gets 413, invalid UTF-8 400; a handler over its `timeout` gets 503; `@print` lines carry `[rN]` (none with `--log=plain`) and `--access-log` logs each request; `@http.stop` from a handler ends the program with exit 0 after the response is sent; `--caps=http.serve:abc` is a startup error; no profile grants `http.serve`.


## From spec/caps/store.md


- **Stores:** 50 tasks each run `@store.update(s, "n", n -> n + 1, 0)` 20 times on one store, and the result is 1000; 20 tasks call `@store.cached` on one missing key with an `f` that sleeps, and `f` runs once; `--caps=store.get` is a startup error; `--no-caps=store` removes `store` and `store.default`.


## From spec/caps/system.md


- **`@shell`:** the wall-clock timeout holds even when the command leaves a background child holding the pipe open (`sleep 4 & echo started`).
- **`@sleep`:** a long sleep ends as soon as the host cancels the run (the CLI cancels on Ctrl-C).


## From spec/caps/ws.md


- **WebSockets:** a Go test serves a `std:router` chat on a free port and connects three clients with `@ws.connect` from the same script (private addresses allowed for the test). It checks that a broadcast reaches both members of a room, each connection keeps its own state across messages in order, `@ws.close` from the server ends the client's `@ws.receive` with "ws n is closed" and a later send fails the same way, a failing `message` is logged with the request id and closes only that connection, `close` runs for every connection with the final state (its output prefixed by the request id), `@http.stop` closes the remaining connections and the program ends. `ws.room` is in safe and `ws.connect` in no profile; `--caps=ws.send` is a startup error (a handle operation).


## From spec/host/cli.md


- **`slopp -e` / `--eval`:**
  - `slopp -e '1 + 2'` prints `3`, exit 0;
  - `slopp -e '@print("hi")'` prints `hi` only (the `nil` result isn't printed);
  - `slopp -e 'x = 5; @print(x * 2)'` prints `10`;
  - `slopp -e '1 / 0'` exits 1 with `division by zero` on stderr;
  - `slopp --profile=none -e '@fs.load("x")'` reports `unknown capability: fs.load`;
  - `slopp -e '@print(@args())' a b` prints `["a", "b"]`.
- **Debug prompt on a terminal:** with a pty, it uses the REPL's line editing.
- **REPL line editing** in a pty: Left/Right and typing mid-line edit the line; Up recalls the previous line; Ctrl-C drops a half-typed (also multi-line) entry and the next entry runs normally; Ctrl-D on an empty line exits 0.
- **Exit codes:** an unknown flag, a bad caps file or a missing scope exits 2; a static error exits 1.
- **`slopp caps --available`:** one line per supported capability, sorted, with scope syntax (`fs.load:<dir>`, `http.request:<host[:port]>`, `env:<NAME>`) and a description; combined with other arguments it is a usage error (exit 2).
- **REPL `exit`:** granted by default; `--no-caps=exit` removes it.
- **REPL commands:** `:caps` prints the same lines as `slopp caps` with the same flags (`--profile=none --caps=print repl` gives `exit` and `print`); `:help` lists `:help`, `:caps`, `:reset` and `:quit`; a `:` line inside a half-typed entry is part of the entry; end of input right after a command exits 0.
- **`slopp check`:** a clean file prints `file: ok` and exits 0, also when it uses an ungranted capability (a warning naming the `--caps` to add); an unknown `@fs.read` exits 1 and is reported with its line and column, even when the file also has a static error (both are reported); a syntax error exits 1 without capability reports; several files are checked in one run and the exit code is the worst; nothing is run (a `@print` in the file prints nothing); `slopp check` alone exits 2.
- **`slopp test`:** finds `*.test.slopp` under a directory; runs each named test separately and reports `ok`/`FAIL` with the failure's message and line; a failing test doesn't stop the next; a file with a syntax error, or ending in something other than a record, is `the file didn't load` and the others still run; a value that isn't a no-parameter function fails as its own test; `--run=` filters by name; a capability that isn't granted fails the test, a fake passed to `@import` stands in for it, `--caps` grants the real one; `@json.parse` and the other `safe` capabilities are available; exit codes 0 and 1 as above, 1 for no test files.


## From CONFORMANCE.md §5


These belong to the definition of done and are written as Go tests by the implementer:

- **`@exit(2)`:** an embedding host receives a distinguished exit result carrying code 2, and the process isn't killed.
- **`RegisterGo`:**
  - round-trips `map[string]interface{}` and `[]interface{}`;
  - `(T, error)` with a non-nil error becomes a failure;
  - a panic becomes a failure.
- **CLI:**
  - `--no-caps` wins over everything;
  - `slopp caps` and `slopp caps --file` print the resolved table;
  - a scope on a capability that takes none, or a missing scope where one is required, is a startup error;
  - a shebang script runs with the profile's table.
- **Budgets:** an infinite `loop` hits the step budget, and the message lists the most-run lines.
- **Capability prefixes:** `--no-caps=bogus` is a startup error; `--no-caps=debug` removes every `debug.*`; `--caps=random.next` and `--no-caps=random.next` are startup errors (exit 2) saying handle operations need no grant.
- **Profiles:** a plain build defaults to `safe`, whose table is exactly the §9 list; `--profile=sandbox` gives the sandbox table; a bad profile name exits 2; a binary built with `-ldflags "-X main.profile=shell"` uses `shell` without the flag, and `slopp --version` reports the default profile.
- **Tasks:** a Go test runs a script defining a function, then calls it from 50 goroutines at once (each a task) under `-race`, with correct results; a host cancels a running task (`@sleep(30)` or a long `loop`) and it stops with "stopped by the host"; two tasks importing one module at the same time run it once.
- **`@parallel`:** items share the caller's step budget: a Go test sets a budget that one looping item fits in and four don't, and the four stop with "step budget exceeded"; an item calling `@exit(3)` exits with 3 and cancels the others (a sibling sleeping 30 s doesn't delay it); `safe` lacks `parallel`, `sandbox` has it.
- **Doc examples:** every example in the `BUILTINS.md` tables runs (profile `safe`) and prints the listed result.
- **Imports and capabilities:** `--import-caps=safe` gives an import `print` but not `fs.load`; `--import-caps=none` gives it nothing; `@eval` gets an empty table under every setting; an explicit table always wins.
- **Import root:** with `--import-root=<dir>`, `@import("textlib")` loads `<dir>/textlib.slopp` and a library there can import another bare name; the root is granted to `import`, and `--no-caps=import` removes it.

* * * * *
