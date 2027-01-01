Slopp spec --- `std:path`
========================

Part of the Slopp spec (`../../SPEC.md`, §8 "Standard library"). Core module (`SPEC.md` §8): every conforming implementation provides it. The module is plain Slopp; its source (`impl/slopp/std/path.slopp`) is the reference implementation.

-   `std:path`: `join(parts)` (a list), `basename`, `dirname`, `stem`, `expand` (replaces a leading `~` or `~/` with `$HOME`; needs the optional `env:HOME` grant from the `system` family, so it fails under profiles that do not grant `env`), `normalize` (collapses `//`, `.` and `..` segments; absolute paths keep their root); forward slashes only.
