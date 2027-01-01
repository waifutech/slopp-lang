Slopp spec --- `std:fetch`
=========================

Part of the Slopp spec (`../../SPEC.md`, §8 "Standard library"). `std:fetch` belongs to the optional `http` family and exists only where that family is claimed. The module is plain Slopp; its source (`impl/slopp/std/fetch.slopp`) is the reference implementation.

-   `std:fetch`: `get_json(url)`, `post_json(url, value)` over `@http.request`.
