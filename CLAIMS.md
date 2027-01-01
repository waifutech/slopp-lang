# Slopp claims and evidence

Non-normative. Each release-facing claim below points to the check or test
that backs it and to its boundary. If a claim has no test, it says so instead
of pretending. Run `go test ./...` and `slopp --conformance` from
`impl/slopp` to repeat the evidence.

| Claim | Evidence | Boundary / caveat |
| --- | --- | --- |
| The core language follows `SPEC.md` and `spec/`. | `go test ./...`; `slopp --conformance`; `.github/workflows/ci.yml` (Go 1.22 minimum plus stable on Ubuntu, macOS, Windows). | Portable suite is evidence, not a soundness proof; implementation-defined areas are not pinned. `CONFORMANCE.md` lists coverage; some network/stream/process/remote-import behavior is host-tested only. |
| Numbers are exact integers or float64; integer syntax, `num`, JSON/YAML integers, DB columns and `@bytes` integer reads stay exact. | `TestExactIntegerBoundaries`, `TestDBValueExactInteger`, conformance tests `32a_exact_ints` and `32b_number_kinds`, `TestBytesU64I64`. | No decimal type; conversion caps 4300 digits; mixed int/float arithmetic fails when the integer is not exactly representable as a float; `/` is always float. |
| Values are immutable; `set` returns a new record/list. | Conformance tests `01_values`, `03_lists`, `04_records`; `docs/STDLIB.md` examples. | No mutable data structures; no copy-on-write contract (allocation behavior is implementation-defined). |
| Failures are values; a failed argument skips an ordinary call, while `!` handlers/type predicates receive it. | Conformance `06_failures`, `16a`–`16i`; `TestNonFinalExpressionStatements`, `TestREPLBindingFailureNotice`; SPEC §5 travel rule. | One failure shape (text + diagnostic location/stack); no structured failure kinds; top-level unhandled failure exits 1. |
| Effects/capabilities are explicit at call sites and grants bound them; remote imports default to `safe`. | `TestCapabilityModelHeaders`, `TestCapabilityModelRows`, `TestImportListTables`, `TestRemoteGrantAndHeaderRules`, `TestRemoteTransitiveAndHeaderless`, conformance `31a`–`31e`; `slopp check` warnings. | No per-function effect completeness guarantee and no dynamic sandbox; `#: needs` is a file-level ceiling; a child process or granted `shell` has host authority. |
| The standard library and portable conformance suite are implemented and exercised. | `go test ./...`; `TestStdlibDocExamples`, `TestConformance`, `docs_test.go`; `go run ./cmd/slopp --conformance` (155 tests at draft time). | 155 is the count at this snapshot, not a permanent contract; some optional families/network/process behavior is experimental or host-only. |
| `slopp fmt` produces canonical layout for the standard library and repository examples. | `go run ./cmd/slopp fmt --check std` in CI; `TestFormatRepository`, `TestDocExamplesFormatted`, `TestArmCanonicalFormatting`. | Layout rules are reference-defined where `spec/host/fmt.md` leaves choices; fmt rewrites only equivalent forms (comma `if` → `?>`, single-arm exit guards → postfix, a discarded `nil` default dropped). |
| `slopp check` catches static errors and warns about ungranted capabilities and unlocked remote imports. | `TestCheckCommand`, `TestUnusedCallBindings`, `TestNonFinalExpressionStatements`, `TestCheckRemoteImportTableWarning`, `TestCheckImportEffectsWarning`. | Scope validity is not checked statically (depends on runtime paths/values); warnings are not failures. |
| The reference implementation builds with Go 1.22+ and produces a standalone binary. | CI `minimum-go` job with Go 1.22.x; `go test ./...`; clean-clone smoke on macOS and Windows; README install/source commands. | Runtime Go dependency: none after build; source build requires Go and `$(go env GOPATH)/bin` on PATH (or a full path). |
| Release artifacts include checksums and are installable without Go. | `.github/workflows/release.yml` builds archives + `.sha256`; `scripts/install.sh` verifies the checksum and installs `slopp`. | Checksums are downloaded from the same origin as the archives: they detect corruption, not a swapped binary; no signing/attestation yet. Linux/macOS shell installer; Windows uses the zip asset manually (no PowerShell installer yet); binaries are built with the default `shell` profile. |
| `std:test` supports fake capability entries (`fake_http`, `fake_now`, `fake_fs`) and matchers. | `spec/std/test.md` conformance test `24m_test_fakes`; `TestConformance/24m`; existing `24l_test_matchers`. | `fake_http`/`fake_now`/`fake_fs` each return one table-entry function; `fake_fs` matches exact path strings and ignores options. Fakes cover only the listed entries and do not sandbox a real capability or fake `http.open`/streams. |

## Explicit non-claims

- **Not a sandbox, not a security boundary against malicious code** — see
  `LIMITS.md`.
- **No static type/effect completeness guarantee**, no formal verification,
  no native compiler, no TCO, no decimal type, no Windows process support.
- **Experimental families** (`ws`, `db`, `net`, `http.serve`/`std:router`,
  `debug`, remote imports) are not stable release promises.
- **No human-readability study**; "reviewable in one or two passes" is a design
  goal, not a measured claim.
