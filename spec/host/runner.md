# Slopp spec --- Runner contract

Part of the Slopp spec (`../SPEC.md`). Every conforming implementation exposes, through its host interface, the ability to run a source program and a module path with an explicit capability table/grant set, and to observe:

- stdout and stderr separately;
- the program result or failure, with the failure message and location/stack information required by the core diagnostics;
- a distinguished host-level exit result carrying the code (`@exit`), without confusing it with a failure;
- startup/usage failures for bad grants, scopes, profiles or unavailable optional capability families, and the implementation's claims (`SPEC.md` §8: which optional families and host features it provides);
- resource-limit stops (step/depth/cancellation) as specified in `SPEC.md`.

The interface may be a CLI, an embedding API, or another host; `cli.md` defines the optional CLI surface. A host that exposes `slopp test`/`--conformance` runs the portable conformance suite and reports pass/fail with exit status; a claim list uses bare requirement-token names (families, subfeatures and host features such as `host:import`), and an unknown claim token is a usage error rather than a silent skip. Loading modules, resolving `std:` modules, filesystem/remote imports and enforcing grants happen in the runner/host boundary, not in user code.
