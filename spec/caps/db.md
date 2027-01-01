Slopp spec --- Databases: `db.*`
===============================

Part of the Slopp spec (`../../SPEC.md`): the capability mechanism, grants, profiles and handles are defined there (§5, §8, §9). This is the optional `db` family (`SPEC.md` §8 tiers). SQLite is the portable part of the family; Postgres support is optional and no profile includes `db.open`.

| Capability | Args | Returns | Scope | Default |
| --- | --- | --- | --- | --- |
| `@db.open` | 1 | handle `<db n>` | `db.open:<dir>` (SQLite files inside) or `db.open:postgres://<host>[:<port>]` (required) | opt-in |
| `@db.query` `.exec` `.transaction` `.close` | see below | | none (handle operations) | always |

-   Databases: `@db.open(target)` connects and returns a handle (`<db 1>`) over a connection pool. `target` is `"postgres://user:password@host:5432/name"` (or `postgresql://`), `":memory:"` (a private in-memory SQLite database), or a path to a SQLite file (created if missing). Grants: `db.open:<dir>` allows SQLite files inside the folder (and `:memory:`); `db.open:postgres://host[:port]` allows that Postgres server (port 5432 by default). A target outside the grants → failure "db.open: ../x.db is outside the allowed folders (grant db.open:<folder>)" / "db.open: example.com:5432 is not an allowed database host (grant db.open:postgres://example.com:5432)"; a failed connection → failure "db.open: cannot connect: ..." (passwords are never shown). `db.open` is in no profile. Operations, all handle operations:
    -   `@db.query(db, sql, params = [])`: the rows as a list of records, columns in the query's order. `params` is a list filling the placeholders (`?` in SQLite, `$1`, `$2` in Postgres); each must be text, a number (a whole number is sent as an integer), a boolean or `nil`, else failure "db.query: parameter 1 must be text, a number, a boolean or nil, got a list". Type mapping is reference-defined except where the conformance test pins it: column values come back as numbers, text, booleans or `nil`; dates and times as ISO text (`2024-05-01T13:00:00Z`); in SQLite a column declared `BOOLEAN` reads 0/1 as `false`/`true`; binary columns → failure; integer columns and `last_id` come back as exact Slopp integers (64-bit); whole-number parameters beyond 64-bit fail instead of rounding. Each row costs one step. Other database engines and their column types are outside the portable family.
    -   `@db.exec(db, sql, params = [])`: for statements that return no rows; returns `{changed, last_id}` (`last_id` is `nil` where the database doesn't report one, as in Postgres: use `returning id` with `@db.query`).
    -   `@db.transaction(db, f)`: calls `f(tx)` with a transaction handle (`<transaction 2>`), usable with `@db.query` and `@db.exec`. When `f` returns a value, the transaction is committed and the value returned; when `f` returns a failure or stops, it is rolled back (and the failure returned, or the stop passed on). After `f` returns, using `tx` is a failure "transaction 2 has ended". `@db.transaction(tx, ...)` → failure "db.transaction: a transaction can't start inside another; use tx directly". Statements on one transaction run one at a time.
    -   `@db.close(db)`: closes the pool; using `db` afterwards → failure "db 1 is closed"; closing twice does nothing. A database that nothing refers to is closed when freed.

    Database errors are failures, handled like any failure; their message starts with the operation (`db.exec: …`, `db.query: …`, `db.open: …`) followed by the driver's error text. A host/driver failure is pinned by that Slopp prefix and kind, not the driver's wording (for example, tests match `db.exec:` and `db.query:` prefixes, never SQLite's exact message). Queries run under the task's cancellation (a `@timeout` cancels a slow query).

Error messages: "db 1 is closed"; "transaction 2 has ended"; "db.open: ../x.db is outside the allowed folders (grant db.open:<folder>)"; "db.query: parameter 1 must be text, a number, a boolean or nil, got a list".

Conformance tests
-----------------

Same format as `../../CONFORMANCE.md`.

#### `25f_db.slopp`
```elixir
#: caps db.open:., timeout
db = @db.open(":memory:")
@print(db)
@db.exec(db, "create table users (id integer primary key, name text not null, age real, admin boolean)")
@print(@db.exec(db, "insert into users (name, age, admin) values (?, ?, ?)", ["Ana", 30, true]))
@print(@db.exec(db, "insert into users (name, age) values (?, ?)", ["Bo", 2.5]))
@print(@db.query(db, "select * from users order by id"))
@print(@db.query(db, "select name from users where age > ?", [10]))
@print(db |> @db.query("select count(*) as n from users"))
notnull = @db.exec(db, "insert into users (age) values (1)")
@print(failed?(notnull))
@print(starts_with?(message!(notnull), "db.exec:"))
nocol = @db.query(db, "select nope from users")
@print(failed?(nocol))
@print(starts_with?(message!(nocol), "db.query:"))
undone = @db.transaction(db, tx -> {
  @db.exec(tx, "insert into users (name) values ('Cy')")
  fail("changed my mind")
})
@print(message!(undone))
kept = @db.transaction(db, tx -> {
  @db.exec(tx, "insert into users (name) values ('Di')")
  {tx: tx, names: @db.query(tx, "select name from users order by id")}
})
@print(kept.names)
@print(message!(@db.query(kept.tx, "select 1")))
@print(message!(@db.transaction(kept.tx, tx -> 1)))
@print(message!(@db.query(db, "select ?", [[1]])))
@print(message!(@db.query("db", "select 1")))
@print(message!(@db.open("../outside.db")))
@print(message!(@db.open("postgres://u:secret@example.com/app")))
@db.close(db)
@db.close(db)
@print(message!(@db.query(db, "select 1")))
@print(message!(db.query))
```

#### `25f_db.expected`
```text
<db 1>
{changed: 1, last_id: 1}
{changed: 1, last_id: 2}
[{id: 1, name: "Ana", age: 30, admin: true}, {id: 2, name: "Bo", age: 2.5, admin: nil}]
[{name: "Ana"}]
[{n: 2}]
true
true
true
true
changed my mind
[{name: "Ana"}, {name: "Bo"}, {name: "Di"}]
transaction 2 has ended
db.transaction: a transaction can't start inside another; use tx directly
db.query: parameter 1 must be text, a number, a boolean or nil, got a list
@db.query needs a database from @db.open (or a transaction), got a string
db.open: ../outside.db is outside the allowed folders (grant db.open:<folder>)
db.open: example.com:5432 is not an allowed database host (grant db.open:postgres://example.com:5432)
db 1 is closed
db.query: a handle has no fields; call its operations as capabilities, e.g. @db.query(db, "select 1")
```

What it checks: opening an in-memory SQLite database; `exec` reports changes and the new id; `query` returns records with numbers, text, booleans (from a `BOOLEAN` column) and `nil`, with parameters and in a pipe; database errors are failures whose messages carry the `db.exec:`/`db.query:` prefix (checked by prefix, not driver wording); a transaction that returns a failure is rolled back and one that returns a value is committed; a transaction handle that escaped is ended; nested transactions, bad parameters and handles fail; targets outside the grants fail without showing the password; closing twice is fine and a closed database fails.
