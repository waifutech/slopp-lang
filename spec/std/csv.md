Slopp spec --- `std:csv`
=======================

Part of the Slopp spec (`../../SPEC.md`, §8 "Standard library"). Core module (`SPEC.md` §8): every conforming implementation provides it. The module is plain Slopp; its source (`impl/slopp/std/csv.slopp`) is the reference implementation.

-   `std:csv`: `parse(s, delimiter = ",")` → records from the header row (required; every field text; a row of the wrong length → failure); `encode(rows, delimiter = ",")`.
