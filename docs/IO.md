# Slopp I/O model

Back to the [README](../README.md) · [Capabilities](CAPABILITIES.md) · [Command line](CLI.md) · [Built-ins](BUILTINS.md) · [Standard library](STDLIB.md) · [Specification](../SPEC.md)

One page for bytes, files, streams, processes, network connections and HTTP. This is a **non-normative overview**, not a source of rules: the definition lives in [SPEC.md](../SPEC.md) §5–§9 and the family files under [`spec/caps/`](../spec/caps/), and every claim below links to its normative home there. Details that belong only to the Go reference host are marked **reference host** and are documented in [reference/GO.md](../reference/GO.md). If this page and the spec disagree, the spec wins.

## 1. Values, handles, spent handles

- **Values never change.** Text, numbers, `bytes`, records, lists and functions are immutable. `bytes` is content (not a view): no indexing or slicing, no `+`; compare with `==`; display is `<bytes N>` (size only), and `@print(x, {bytes: "hex" | "base64" | "none"})` chooses how bytes inside `x` are shown. Creating bytes or text over 64 KiB charges step budget `1 + ceil(n / 64 KiB)`. See [SPEC.md](../SPEC.md) §5 and [spec/caps/pure.md](../spec/caps/pure.md).
- **Handles are references to the outside world.** Kinds are `random`, `store`, `server`, `db`, `transaction`, `ws`, `room`, `stream` and `proc`, displayed as `<kind n>`. Operations on a handle take the handle first (`@stream.read(s)`, `@proc.wait(p)`); holding the handle is the permission, so handle operations need no grant. Handles are not data: encoding, spreading or destructuring one fails. Handle operations belong to the family that created the handle.
- **A handle passed to a consuming operation is spent.** Passing a readable stream as an HTTP request body or as a process's `stdin`, or a writable stream as `stdout`/`stderr`, transfers ownership: later use fails (`<stream 1> was given to <proc 2>` or to `@http.open`/`@http.request`). Validation is all-or-nothing: a rejected call spawns or moves nothing. Socket streams from `@net.connect` cannot be handed to `@proc.start` yet; use `@stream.copy`. See [spec/caps/proc.md](../spec/caps/proc.md), [spec/caps/http.md](../spec/caps/http.md) and [spec/caps/net.md](../spec/caps/net.md).
- Streams have one direction fixed at open (`read`, `write`, `append`). There is no seek; random access is `@fs.load` with `offset`/`length` or `@fs.patch`. Stream operations are in [SPEC.md](../SPEC.md) §8 and [spec/caps/fs.md](../spec/caps/fs.md).
- **Duplex is a stream pair.** A resource you both read and write appears as two one-direction streams: process pipes (`@proc.stdout`/`@proc.stdin`) and network connections from `@net.connect` (`{input, output, peer}`). Closing the write stream sends end-of-input to the other side (TCP FIN / TLS `close_notify`); closing the read stream stops reading; closing both releases the connection. Each stream follows the usual ownership and close-at-end rules, except socket streams close quietly at script end (there is no write-stream commit) and `@stream.discard(output)` is refused. See [spec/caps/net.md](../spec/caps/net.md) and [spec/caps/proc.md](../spec/caps/proc.md).
- Files vs pipes: file read EOF is not sticky (a file that grows can be read again); pipe, socket and HTTP-body EOF are permanent. Clean EOF returns empty bytes; later reads keep returning empty bytes. Only `@stream.close`/`@stream.discard`, a stall or a truncation make later reads fail. See [SPEC.md](../SPEC.md) §8.

## 2. Moving bytes: the one-call forms and what they equal

| one call | equals | notes |
|---|---|---|
| `@fs.load(path, {raw, offset, length})` | — | whole file or byte range; past EOF is a short read, empty means EOF |
| `@fs.save(path, data, {append, mkdir})` | write stream + write + close | atomic (temp + fsync + rename) unless `append` |
| `@fs.copy(from, to, {offset, length, append})` | read stream + write stream + `@stream.copy` + close | atomic unless `append`; host-side; returns `{bytes}` |
| `@fs.patch(path, offset, bytes)` | — | in place, never extends; not atomic |
| `@fs.hash(path, {algorithm, offset, length})` | read stream + hash | streamed; `sha256` or `md5`, lowercase hex |
| `@http.download(url, path, {headers, resume, timeout, stall, sha256})` | `@http.open` + write stream + close, with `.part`, `.part.lock` and Range/206 resume | streams to `path.part`, checks optional `sha256`, renames over `path`; leaves the part on non-2xx |
| `@http.request(method, url, {body, headers, timeout, raw, form, files})` | `@http.open` + read the whole body (max 64 MiB) | buffered text or bytes; `raw: true` for bytes |
| `@stream.copy(src, dst, {length})` | — | read stream → write stream, host-side; returns `{bytes}` |

Write streams (`@fs.open(path, {mode: "write"})`; `mode` defaults to `"read"`, and an unknown mode fails) write to a hidden temp next to the target; `@stream.close` commits (fsync, then rename). `@stream.discard` drops the temp. Append writes in place. Unclosed **write** streams at a successful end fail the script loudly (`stream to … was not closed; the file was not written`); unclosed readers close quietly. The runtime tracks open streams rather than relying on GC timing, so a forgotten close is not silenced by collection. See [SPEC.md](../SPEC.md) §8 and [spec/caps/fs.md](../spec/caps/fs.md).

## 3. Caps (one table)

| what | limit | why |
|---|---|---|
| `bytes` value | 64 MiB | memory per value |
| `@http.request` response | 64 MiB, failure over | same cap; use `@http.open`/`@http.download` for more |
| `@fs.load` whole file/range | 64 MiB (bytes); streaming via `@fs.open` / `std:lines` | one value cap |
| `@stream.read` `max` | default 1 MiB, max 16 MiB | one read chunk; short reads are normal |
| process captured `stdout`/`stderr` tail | 1 MiB each (`clipped` when dropped) | you always keep the end |
| open streams (files, pipes, HTTP bodies, sockets) | 256 | resource budget |
| attached processes (not detached) | 256 | process budget |
| `@http.request` total time | 30 s default, `{timeout}` to change | buffered call |
| `@http.download` `stall` | 60 s default, per wait | no progress = abort, part kept |
| `@http.open` `stall` | 60 s default, per wait | same |
| `@net.connect` connect `timeout` | 30 s default | connection setup |
| `@net.connect` `stall` | 60 s default, read/write inactivity | dead peer = failure |

Step charging: a host operation that creates text or bytes larger than 64 KiB charges `1 + ceil(n / 64 KiB)` steps at the creation site. Exact step counts are implementation-defined ([SPEC.md](../SPEC.md) §6). See [spec/caps/pure.md](../spec/caps/pure.md), [spec/caps/fs.md](../spec/caps/fs.md), [spec/caps/http.md](../spec/caps/http.md), [spec/caps/net.md](../spec/caps/net.md) and [spec/caps/proc.md](../spec/caps/proc.md).

## 4. Timeouts and stalls

| op | `timeout` | `stall` |
|---|---|---|
| `@http.request` | total wall time, default 30 s | — |
| `@http.download` | total wall time, optional | default 60 s; abort and **keep `.part`** for `resume` |
| `@http.open` | — (one would kill long streams) | default 60 s, **per wait only while the host is blocked**; script pauses never stall |
| `@net.connect` | connect timeout, default 30 s | default 60 s read/write inactivity |

A stall before response headers fails `@http.open`; mid-body it fails `@stream.read` and closes the handle. `@http.download` with `resume: true` sends `Range` and appends only when the server confirms the same resource at the part's size (a 206 whose `Content-Range` starts there); when a validator was saved it sends `If-Range`, so a changed remote answers 200 and restarts cleanly instead of splicing two versions. Network failures start with the capability name and state the kind rather than the transport or OS wording. See [spec/caps/http.md](../spec/caps/http.md), [spec/caps/net.md](../spec/caps/net.md) and [spec/caps/network.md](../spec/caps/network.md).

## 5. The four failure rules (all loud)

1. **Truncation is a failure, not EOF.** A body shorter than Content-Length (or a chunked body missing its terminator) fails the read: `<stream 1>: body truncated: got 5 of 100 bytes`. See [spec/caps/http.md](../spec/caps/http.md).
2. **Commit failures are failures.** A transferred write stream commits only when its process exits 0 with no host-side failure; a failed fsync/rename makes `@proc.wait` return a failure (`<proc 1>: committing <stream 1> failed: cannot write …`), and a script that ends without waiting still fails at the end. An unwaited commit failure is never silent. This is the one exception to "wait never fails". See [spec/caps/proc.md](../spec/caps/proc.md).
3. **An unclosed write stream fails at a successful end** (above); the runtime never relies on GC timing. See [SPEC.md](../SPEC.md) §8.
4. **A stall fails, it does not hang.** Per-wait deadline as in the table above; see [spec/caps/http.md](../spec/caps/http.md) and [spec/caps/net.md](../spec/caps/net.md).

Failure values travel like any other (`failed?`, `message!`, `otherwise!`). A non-zero exit code of a process is not a failure by itself: it is a record field, and by rule it discards a transferred `write` stream (an `append` stream keeps what was written). See [SPEC.md](../SPEC.md) §5 and [spec/caps/proc.md](../spec/caps/proc.md).

## 6. Processes and pipes

- `stdout`/`stderr`: `nil` = captured tail (**reference host**: keeps the last 1 MiB each, `clipped` when dropped); a path = file (`fs.save`); `{pipe: true}` = live OS pipe (`@proc.stdout(p)` / `@proc.stderr(p)` read stream, no tail, EOF permanent); a writable stream handle = written directly (ownership transfers; `write` commits at exit 0 and is discarded on a non-zero exit, signal or host-side failure; `append` keeps what was written). The same handle for both merges the streams. See [spec/caps/proc.md](../spec/caps/proc.md).
- `stdin`: text/bytes (host writer, EPIPE quiet), a readable stream handle (its descriptor is handed to the child at the stream's current position), or `{pipe: true}` → `@proc.stdin(p)` write stream (`close` sends EOF; `discard` on a pipe fails; write after exit fails `process has ended (broken pipe)`). Passing one process's pipe as another's stdin splices them without host copying. Socket streams cannot be handed to a process yet. See [spec/caps/proc.md](../spec/caps/proc.md).
- **Piping both `stdout` and `stderr` is refused** by default: a child blocked on a full unread pipe never exits. Drain both in `@parallel` tasks and opt in with `{allow_both_pipes: true}`, or send one to a file path / merge with `sh -c '… 2>&1'`. See [spec/caps/proc.md](../spec/caps/proc.md).
- An untimed `@proc.wait(p)` fails deterministically while any of the process's own pipe streams is still open and not at EOF (whether or not the process has exited); read pipes to EOF or close them first. A timed wait always polls (`{timeout: n}`, with `timeout: 0` polling and returning `running: true` on timeout without killing). See [spec/caps/proc.md](../spec/caps/proc.md).
- Records: `@proc.wait` → `{running, code, signal, pid, stdout, stderr, clipped}` (no error field: host failures are failure values, and the one failure a wait itself returns is a failed write-stream commit above). `code` is raw (`nil` while running or killed by signal); `signal` is `"TERM"`, `"KILL"`, `"PIPE"`, … or `nil`; a non-zero exit never fails the call. `@proc.kill(p, signal)` defaults to `"TERM"`. See [spec/caps/proc.md](../spec/caps/proc.md).
- `detached: true` cannot use pipes or write-mode streams (append and read streams are fine); at script end still-running attached processes are asked to stop, forced after a host grace period, and script end waits for them, while detached processes outlive the script (**reference host**: TERM, 2 s, KILL, then up to 2 s to reap; see [reference/GO.md](../reference/GO.md)). `@shell` runs argv lists directly or a string through the POSIX shell command language (`proc.sh` subfeature) and returns `{stdout, stderr, code}`. See [spec/caps/proc.md](../spec/caps/proc.md).

See [spec/caps/proc.md](../spec/caps/proc.md) and [spec/caps/net.md](../spec/caps/net.md).

## 7. HTTP streaming

- `@http.open(method, url, {headers, body, stall})` → `{status, headers, body}`; non-2xx is not a failure and its body is readable; `body` is a readable stream (pipe-like). Closing before EOF closes the connection; a truncated body is a failure. There is no total timeout. See [spec/caps/http.md](../spec/caps/http.md).
- Headers: lowercase keys, repeated values joined `", "` except `set-cookie` joined `"\n"`. Request header names are case-insensitive; duplicates differing only in case fail. See [spec/caps/http.md](../spec/caps/http.md).
- Redirects: ≤ 10 hops, per-hop grant check, `https`→`http` refused, private-address redirect guard; 301/302/303 become GET with no body; 307/308 preserve the method and body, and with a stream body are not followed (the 3xx is returned unfollowed with its body stream). `Authorization` and `Cookie` are not carried to a different host; there is no proxy and no cookie jar. See [spec/caps/network.md](../spec/caps/network.md).
- Request bodies may be read streams (ownership transfers to `@http.open` / `@http.request`). File streams send Content-Length = remaining bytes; pipes send chunked; an explicit `content-length` is honoured (mismatch fails). See [spec/caps/http.md](../spec/caps/http.md).
- Compression: `@http.open` and `@http.download` never send `Accept-Encoding` and never decode (bytes are exact; send `Accept-Encoding: gzip` yourself for raw gzip). `@http.request` sends `Accept-Encoding: gzip` and decodes gzip only when the script did not set `Accept-Encoding`; when the script sets it, the body is returned as received. Other encodings are never decoded. (**reference host**: HTTP/1.1 only, always verifies TLS; see [reference/GO.md](../reference/GO.md).) See [spec/caps/http.md](../spec/caps/http.md).
- `@http.download` keeps `.part` and its saved validator on stall/failure and resumes with `Range`/`If-Range`, appending only on a 206 that confirms the same resource; a `sha256` mismatch fails and deletes the part; `timeout` is total, `stall` default 60 s; `.part.lock` guards against concurrent downloads; validator sidecar files may exist next to the part and are removed on success (**reference host**: `<path>.part.meta`; see [reference/GO.md](../reference/GO.md)). See [spec/caps/http.md](../spec/caps/http.md).
- `@http.serve` (optional `http.serve` subfeature) returns a `<server n>` handle; requests run as separate tasks with their own budgets. See [spec/caps/serve.md](../spec/caps/serve.md).

See [spec/caps/http.md](../spec/caps/http.md) and [spec/caps/network.md](../spec/caps/network.md).

## 8. Host text is lossy; explicit conversion is strict

Text produced by the host (shell output, process captured output, `@http.request` text bodies, headers) decodes bytes with WHATWG lossy UTF-8 replacement (each maximal invalid subpart becomes U+FFFD). Explicit conversion `@bytes.to_text(b)` **fails** on invalid UTF-8; pass `{lossy: true}` to opt into the same replacement. JSON/YAML/CSV encoding of `bytes` fails with a hint to convert first: bytes never coerce into text or those formats. Process and HTTP `raw: true` options return bytes when exact bytes are needed. See [SPEC.md](../SPEC.md) §5 and [spec/caps/pure.md](../spec/caps/pure.md).

## 9. Grants and tiers

Slopp has a mandatory core (the language and builtins, `@print`, `@import`, `@exit`, the `json`, `bytes`, `base64` and `hash` families, and the core `std:` modules) and optional capability families (`fs`, `http`, `http.serve`, `ws`, `net`, `db`, `store`, `proc`, `system`, `tasks`, `meta`, `debug`, `eval`, and the optional pure families) that an implementation provides only where it claims them. `caps()` returns the resolved capability table, not a grantable list; `slopp caps --available` lists what the binary supports with its scope syntax. A grant naming an absent family is a startup error; profiles quietly drop names the binary lacks; a call to an absent capability fails as unknown. See [SPEC.md](../SPEC.md) §8–§9 and [CAPABILITIES.md](CAPABILITIES.md).

Operations that ride on an existing grant appear only as functions: `@proc.start` with `shell` or `exec:<program>`; `@fs.open`/`@fs.patch`/`@fs.hash`/`@fs.copy` with `fs.load`/`fs.save`; `@http.open` with `http.request`; `@http.download` with `http.request` on every hop plus `fs.save` on the target; `@net.connect` with its own `net.connect:<host>:<port>` grant (exact host and explicit port; no profile includes it). Handle operations such as `@stream.read`, `@proc.wait` or `@http.stop` are never granted or denied: granting one is a startup error. File scopes are checked when a path is opened; `fs.temp` permits operations only inside folders created by `@fs.tempdir` during the run. Passing a derived name to `--caps` is rejected. Network scopes follow the shared grammar and private-address rules in [spec/caps/network.md](../spec/caps/network.md); normative grant and resolution rules are in [SPEC.md](../SPEC.md) §9 and [spec/host/cli.md](../spec/host/cli.md).

## 10. Cleanup

No `try/finally`: bind the result (a failure is a value, so binding it does not abort), clean up, then carry it on:

```slopp
r = step()
cleanup()
r
```

- Cleanup lives in the caller that receives the failure, never inside a function that can be cancelled: a lambda cancelled by `@timeout`, or a `@parallel` task cancelled when a sibling stops the run, runs no cleanup step after the call where it stopped (there is no unwinding; see [SPEC.md](../SPEC.md) §6). Host kills skip everything.
- End-of-script order: stop attached processes → commit or fail write streams → report any host-side process failure → remove temp folders (`@fs.tempdir`, unless `keep: true`). Detached processes outlive this; a detached process writing into a temp folder loses it at script end (`keep: true` keeps it). See [spec/caps/proc.md](../spec/caps/proc.md) and [spec/caps/fs.md](../spec/caps/fs.md).
- Runtime-owned resources clean themselves: unclosed write streams fail at a successful end, unclosed readers and socket streams close quietly, attached processes are stopped (see above). (**reference host**: pooled HTTP idle connections are closed at the end; see [reference/GO.md](../reference/GO.md).) See [SPEC.md](../SPEC.md) §8.

See [SPEC.md](../SPEC.md) §6 and [spec/caps/fs.md](../spec/caps/fs.md).
