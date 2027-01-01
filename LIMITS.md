# Slopp limits

Non-normative. Slopp is a 0.3.0 draft; `SPEC.md` and `spec/` define the
language, and the README states the release status. This page records what the
project does **not** promise, so a review can start from honest boundaries.

## Trust and security

- **Grants are a review aid, not a sandbox.** `@` capabilities are enforced by
  the Slopp runtime, but a granted capability has the host's authority; a
  granted `shell`/`exec:`/`fs` scope can do what your user can do in that scope.
- **No per-function effect completeness guarantee.** `#: needs` is a
  file-level ceiling; `@` calls are visible at call sites, but the implementation
  does not prove a function's effect signature, and callbacks/dynamic imports/
  `@eval` can reach capabilities indirectly.
- **No security audit or formal verification.** The interpreter, checker,
  tests and specification are not formally proved sound. Remote packages are
  trust-on-first-use git pins in `slopp.lock`; the lock pins trees, not behaviour.
- **Binary/package escape hatches are not implemented yet.** There is no mapped
  package binary runner or package-grant machinery in this draft; local package
  installs are user-managed.
- **Secrets are not marked values.** Diagnostics redact known URL/userinfo
  shapes, but a secret you print or pass into a failure can appear in output;
  grants do not stop a readable file from containing secrets.
- **Remote imports are experimental.** Default remote capability is `safe`;
  an explicit table bypasses that cap by design. `slopp check` warns; nothing
  makes a remote repo trustworthy.

## Language and static checks

- **No static types.** Dynamic values, no type checker; errors are found by
  static pre-run checks, `check`, and running tests. Record fields and JSON
  shapes are checked at use time (missing fields fail).
- **No pattern matching.** `match` is reserved; there are no user algebraic
  data types or exhaustiveness checks (beyond `if` arm ordering).
- **No effect inference/directives yet.** `check --effects` and checked effect
  directives are backlog work, not language features.
- **No tail-call optimization.** Deep recursion stops with "depth budget
  exceeded"; use `loop` or the list combinators.
- **Exact integers are unbounded in principle but capped at 4300 digits** for
  text/integer conversions (DoS guard); arithmetic with integers and floats
  fails when the integer cannot be represented exactly as a float.
- **No decimal type.** Floats are binary64; money/decimal arithmetic needs an
  explicit convention or a package.
- **Legacy/comma `if` forms** are accepted by the parser and rewritten by
  `slopp fmt`; `?>` is the canonical arm separator. Removing the comma form is
  backlog.
- **Failure kinds are one shape.** A failure carries text and diagnostic
  location/stack, not structured payloads or categories.

## Runtime and performance

- **Tree-walking interpreter, no native compiler.** Heavy numeric, image,
  video, ML or large-data work is not the target; package binaries are the
  planned escape hatch, not implemented here.
- **Step budget and memory caps.** The default run budget is 10,000,000 steps;
  large files need `--max-steps` or chunking (`std:csv` has measured limits in
  `docs/STDLIB.md`). Values such as `bytes` and text are capped (64 MiB per
  value; larger streams work in chunks).
- **No mutable arrays/tensors/shared memory.** Values are immutable; big data
  passes through streams, files, or a native process.
- **Process I/O is POSIX-focused.** `@proc`/`@shell` and process streams are
  not supported on Windows in this draft; `@http.serve`/`ws`/`db`/`net` and
  remote imports are experimental.
- **Concurrency:** `@parallel` tasks are host tasks sharing the caller's step
  budget; there is no long-lived actor/channel runtime or preemptive scheduler.

## Platform and installation

- **Go 1.22+ is needed to build from source only**; the built `slopp` binary is
  standalone. Release binaries are built by the GitHub release workflow; the
  source tree is the normative artifact. Release `.sha256` files come from the
  same origin as the archives: they catch corrupt downloads, not a compromised
  release. There is no signing or build attestation yet.
- **No Windows-native process support**; Windows CI runs language/core tests
  but process tests are skipped where POSIX tools are needed. macOS/Linux
  release binaries are the main tested path.
- **No package registry or project/bundle manager.** Packages are source
  imports (`gh:`/`git:`/local paths) with `slopp.lock`; standard modules are
  built in. All capability families are compiled into the reference binary;
  there are no lean/optional-family build tags yet.
- **Experimental families:** `ws`, `db`, `net`, `http.serve`/`std:router`,
  `debug`, and remote imports may change without notice; their APIs are not
  stable draft surfaces.

## Evidence and documentation

- **Conformance covers the core and documented capability families**, but there
  are known portable coverage gaps (network/stream/process/remote-import
  behavior is partly host-tested only). Edge behavior outside the spec is
  reference-defined, not promised.
- **The README and docs are explanatory, not the definition.** Where they
  differ, `SPEC.md` and `spec/` win; `reference/GO.md` is non-normative.
- **No claim of human readability results.** The project targets reviewable
  scripts and small surfaces; that is a design goal, not a measured guarantee.
