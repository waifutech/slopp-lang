Slopp spec --- Process and shell family (optional, POSIX)
======================================================

Part of the Slopp spec (`../../SPEC.md`). This family is optional and
POSIX-oriented (`SPEC.md` §8 tiers): an implementation without POSIX process
support omits the family. A `--caps` or caps-file grant naming a capability of
an absent family or subfeature is rejected at startup (`slopp: --caps: shell is not available (this
implementation does not provide the proc family)`), and calls without the
family fail as unknown capabilities. A valid core implementation need not
provide it. The `proc.sh` subfeature is the POSIX shell command language: the
`shell` grant and the string form of `@shell` need it; a build without a POSIX
`sh` omits the subfeature, rejects the `shell` grant at startup, and still
runs argv lists with `exec:<program>` grants.

| Capability | Args | Returns | Scope | Default |
| --- | --- | --- | --- | --- |
| `@shell` | 1--2 | `{stdout, stderr, code}` | `exec:<program>` for argv; `shell` for a string | opt-in |
| `@proc.start` | 1--2 | process handle | `exec:<program>` (or `shell`; derived operation, never granted by name) | opt-in |
| `@proc.wait` | 1--2 | process record | handle operation (no grant) | n/a |
| `@proc.kill` | 1--2 | `nil` | handle operation (no grant) | n/a |
| `@proc.stdout` / `@proc.stderr` / `@proc.stdin` | 1 | readable/writable stream handle | handle operation (no grant) | n/a |

`@shell(cmd[, dir_or_options])` runs in the current directory, or in `dir`,
and returns `stdout`, `stderr` and exit `code`. An argv list runs `argv[0]`
directly with no command interpreter; how the program is found is
implementation-defined and documented. A string `cmd` is the POSIX shell
command language, equivalent to running `["sh", "-c", cmd]` with the same
working directory, environment, timeout, stream capture and exit status; it
requires a POSIX `sh` on the host and an implementation without one refuses
that form predictably. String commands require the `shell` grant; argv
commands require `exec:<program>` (or `shell`). A non-zero exit `code` is a
record field, not a failure.

Options (second argument, in place of `dir`): `cwd` (working folder path),
`env` (record merged over the inherited environment; text values, `nil`
unsets, keys `[A-Za-z_][A-Za-z0-9_]*`, no NUL), `timeout` (seconds; default
60), `stdin` (text or bytes), `raw: true` (stdout/stderr as bytes instead of
text; text output replaces invalid UTF-8). Unknown options fail.

Program grants: `exec:<program>` matches a bare name on `PATH` at call time
(`argv[0] == "git"`), or an absolute path after cleaning (`argv[0]` with a
relative slash is made absolute against the working directory). Symlinks are
not resolved; `exec:git` and `exec:/usr/bin/git` differ. `shell` implies every
`exec:` grant; `exec:` never implies `shell`. Child processes run with the
caller's user rights and are not restricted by script capability scopes;
granting a shell/interpreter is equivalent to granting `shell`.

`@proc.start(argv, options)` starts a program without waiting and returns a
process handle `<proc N>`. Options: `cwd`, `env` (record merged over the
inherited environment; `nil` unsets), `stdin` (text, bytes or stream),
`stdout`/`stderr` (`nil` captured tail, file path requiring `fs.save`,
`{pipe: true}` live pipe, or writable stream; same handle merges streams),
`detached` (outlive the script; rejects pipes and write-mode streams; file
paths and append/read streams allowed), `raw: true` (bytes in `wait` output).
When `stdin` is text or bytes the host writes it to the child's input; a
broken pipe (the child exited without reading it all) is not a failure.
The child gets its own process group where supported. At most 256 attached
processes may exist. `nil` capture keeps the last 1 MiB of each stream;
`clipped` is `true` when earlier bytes were dropped.

**Streams given to a process.** A readable stream handle passed as `stdin`,
or a writable stream handle passed as `stdout`/`stderr`, is spent: ownership
transfers to the process, and later script use fails
`<stream N> was given to <proc M>`. Validation is all-or-nothing: a rejected
`@proc.start` spawns nothing, moves no ownership and leaves the stream usable.
A stream `stdin` hands its descriptor to the child at the stream's current
position. A `write`-mode stream given as `stdout`/`stderr` is written directly
by the child and commits atomically when the process exits with code 0 and no
host-side failure (the temp is fsynced and renamed over the target). If the
process exits non-zero, is killed by a signal, or recorded a host-side
failure, the write stream is discarded: its temp is removed and the target is
untouched. An `append` stream writes in place and keeps what was written
whatever the exit. A commit failure (fsync or rename) makes the `@proc.wait`
result a failure, `<proc N>: committing <stream S> failed: …`; this is the
one exception to "a wait never fails" (the wait record has no error field, and
a non-zero exit or signal is only a record field). A script that ends without
waiting still fails at script end with the same message when a commit failed;
a commit failure is never silent. A detached process cannot be given pipes or
a write-mode stream: `@proc.start` fails before starting
(`proc.start: a detached process can't use pipes or write-mode streams
(append and read streams are fine)`), and the stream stays unowned. Giving a
write stream as `stdin` or a read stream as `stdout`/`stderr` is refused.

**Attached processes at script end.** At script end every still-running
attached process is asked to stop (a termination request) and, after a host
grace period, forcibly terminated; script end waits until those processes have
ended or been forcibly ended. Detached processes are not touched; they outlive
the script. At a successful script end the order is: stop attached processes,
finish write streams (commit, or fail an unclosed one), report any host-side
process failure recorded during the run, then remove temp folders created by
`@fs.tempdir` unless `keep: true`.

`@proc.wait(p[, {timeout}])` blocks until exit, or polls with `timeout: 0`;
a timeout returns the record with `running: true` and does not kill. The
record has `{running, code, signal, pid, stdout, stderr, clipped}`; `code` is
`nil` while running or killed by signal; `signal` is `"TERM"`, `"KILL"`,
`"PIPE"`, ... or `nil`; `code` is raw (never 128 + signal); non-zero exit is a
field, never a failure (the one exception is a failed write-stream commit
above, which the wait returns as a failure). A timed wait is always allowed. An untimed wait fails
deterministically while any of the process's own pipes is open and not at
EOF; piped streams must be drained/closed first. Piping both stdout and
stderr is refused unless `allow_both_pipes: true`; otherwise drain both. A
script ending without waiting still fails if the process recorded a host-side
failure. `@proc.kill(p, signal = "TERM")` is `nil` even if already ended;
supported signals include TERM, KILL, INT, HUP.

`{pipe: true}` streams are real OS pipes: `@proc.stdout(p)`/`@proc.stderr(p)`
return the readable handle (same on every call; fails if not piped);
`@proc.stdin(p)` returns the writable handle (close sends EOF; writing after
process end fails "process has ended (broken pipe)"; discard is refused).
Pipe EOF is permanent; passing one process's pipe as another's stdin splices
them without host copying. Detached processes cannot use pipes or write-mode
streams (append and read streams are fine).

Optional-family platform note: POSIX process groups, signals and `/bin/sh`
are reference-platform facilities; an implementation may limit or omit this
family (including the `proc.sh` subfeature) and must report that predictably.

Host failures of the process family are pinned by the Slopp prefix and kind,
not the operating system's wording: `@shell` failures start with `shell:` and
`@proc.*` failures start with the capability name (`proc.start: …`), followed
by the kind (not granted, timed out, not found, cannot start, process has
ended, bad option); host tests and docs match that prefix and kind, never the
raw OS text.

#### `29_proc_shell.slopp`
```elixir
#: families proc
#: caps shell
@print(@shell(["printf", "hi"]).stdout)
@print(@shell("printf hi | tr i o").stdout)
@print(@shell(["sh", "-c", "exit 7"]).code)
```

#### `29_proc_shell.expected`
```text
hi
ho
7
```

What it checks: argv form runs directly, string form uses the POSIX shell command language, and exit status is returned as a code field rather than a failure.
