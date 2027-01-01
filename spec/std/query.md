Slopp spec --- `std:query`
=========================

Part of the Slopp spec (`../../SPEC.md`, §8 "Standard library"). Core module (`SPEC.md` §8): every conforming implementation provides it. The module is plain Slopp; its source (`impl/slopp/std/query.slopp`) is the reference implementation.

-   `std:query`: `parse(s)` → a record, URL-decoded; a leading `?` optional; a repeated key → a list; a key without `=` → `""`.

Conformance tests
-----------------

Same format as `../../CONFORMANCE.md`.

#### `24e_path_csv_query.slopp`
```elixir
path = @import("std:path")
@print(path.join(["data", "2024", "x.csv"]))
@print(path.join(["a/", "/b"]))
@print(path.basename("data/x.csv"))
@print(path.dirname("data/x.csv"))
@print(path.dirname("x.csv"))
@print(path.stem("data/x.tar.gz"))
csv = @import("std:csv")
text = join(['name,note', 'Ana,"hi, there"', 'Bo,"say ""yo"""'], "\n")
rows = csv.parse(text)
@print(rows)
@print(csv.encode(rows))
@print(csv.encode(rows) == text)
@print(csv.parse("a;b\n1;2", ";"))
@print(failed?(csv.parse("a,b\n1")))
query = @import("std:query")
@print(query.parse("?a=1&b=hello%20world&a=2&flag"))
```

#### `24e_path_csv_query.expected`
```text
data/2024/x.csv
a/b
x.csv
data
.
x.tar
[{name: "Ana", note: "hi, there"}, {name: "Bo", note: "say \"yo\""}]
name,note
Ana,"hi, there"
Bo,"say ""yo"""
true
[{a: "1", b: "2"}]
true
{a: ["1", "2"], b: "hello world", flag: ""}
```

What it checks: `csv.encode` quotes only fields that need it and adds no final newline, so it round-trips; fields stay text.
