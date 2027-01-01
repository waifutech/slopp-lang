Slopp language definition (working name)
========================================

This document defines the Slopp language and its host contract. It is
implementation-independent: any implementation that satisfies this
specification and the portable conformance suite is a conforming
implementation. Implementation language, runtime, OS, package layout and
internal data structures are not part of the definition.

Where this specification is silent or marks behavior implementation-defined,
implementations may differ. Behavior that is relied on by the conformance
suite is part of the definition; everything else is a reference choice.
Reference-implementation details live in `reference/GO.md`, which is
non-normative.

Language modules and capability families are specified under `spec/` (§8,
§9). Behavioral pins are in `spec/core/behavior.md`. The portable conformance suite is defined by `CONFORMANCE.md` and the
fenced tests in the spec files; all normative tests are `.slopp` programs.

Niche: a small expression language for safe glue code. The mental model is named formulas, like a spreadsheet.

Guiding principle: minimise what a reader has to learn. Add a form only if it reduces that load; otherwise reuse what exists. Implementation effort is not the criterion.

Layers: Slopp0 (prefix primitive, exact arity, the failure rule) and Slopp1 (infix sugar, interpolation, holes, the fuller builtin set). The layering is internal; users write Slopp1; a second implementation must implement the sugar too, and the conformance suite tests the surface syntax.

This specification does not require a particular implementation language or platform. Every conforming implementation provides the core; optional capability families and host features are named in §8 and are provided only where an implementation claims them, and an implementation must report an absent family predictably (§8). Where this spec is silent, behavior is not defined; implementations may choose the simplest consistent option, and reference choices are recorded in `reference/GO.md`.

* * * * *

1\. Constructs
--------------

Seven core constructs, plus special forms and surface sugar.

| # | Construct | Syntax | Semantics |
| --- | --- | --- | --- |
| 1 | Binding | `x = expr` | Immutable. `=` declaration only; `==` equality. |
| 2 | Function | `x -> e` / `(a, b) -> e` / `() -> e` / `(a, b = 10) -> e` | Exact arity, or a range with trailing defaults. No currying. |
| 3 | Brace form | `{ key: v }` / `{ statements }` | Record iff empty, or begins with `...`, an identifier followed by `}`/`,`/`:`, or a string followed by `:` (leading newlines skipped); block otherwise. `{ name }` is shorthand for `{ name: name }`. Spread: `{ ...r, k: v }`. Newline-separated; block must end with an expression. |
| 4 | List | `[a, b, c]` | Ordered; `first`/`rest`/`nth`; `map`/`filter`/`reduce`. Spread: `[...xs, x]`. |
| 5 | Pipe | `x \|> f` | Source rewrite (§6). |
| 6 | Capability | `@name` | Something the host provides and may withhold. Look up in the capability table; failure on miss. |
| 7 | Destructuring | `{ f, g: h, ...rest } = v` / `{ ... } = @import("p")` / `[a, _, ...rest] = xs` | Statement. Records: an absent key → the field's default (`{email = nil}`) when one is written, else a failure ("no field \"x\" in record; did you mean …?; it has: […]") ; a key holding `nil` is present; non-record → failure. Lists: by position; too few items → failure; extra items ignored; `_` skips one. Flat only. `...rest` collects the remaining fields or items; `{ ... }` binds every field of a module (§6). The same list and record patterns work as function parameters: `([k, v]) -> e`, `({name, age}) -> e` (§7, pattern parameters). |

Special forms:  `if` takes condition/value arms with `?>` as the canonical arm separator and an optional last default — `if(c ?> a, b)` (value used), `if(c ?> action)` (statement only, value discarded), and `if(c1 ?> v1, c2 ?> v2, default)` (multi-arm; default may be omitted only where the value is discarded). Comma-pair style `if(c, a, b)` / `if(c1, v1, c2, v2, default)` is accepted by the parser and `slopp fmt` rewrites it to `?>`; mixing styles in one `if` is a parse error. `match` is reserved. `and(a, b)` (2, lazy), `or(a, b)` (2, lazy), `return(v)` (1 arg; statement position only — a statement in a function body block, or a branch of an `if` that is itself in statement position; not a value; see §5). `if`/`and`/`or`/`return` are never values --- using one as an argument, binding, pipe stage, or partial is a parse error that suggests a lambda (for `return`: write `return(v)` on its own line or as a branch of a statement `if`): *"and can't be passed as a value; write `(a, b) -> a and b` or use `all?`."*

Calls may splat a list into arguments: `f(...xs)`.

Not in the language:  `match`, loops, classes, assignment, mutation, nested destructuring, async, macros, package manager, currying, `!` alone as a token, `do`, `|` (only `|>`), `.`-method calls, bare `-> e`.

* * * * *

2\. Lexer
---------

Tokens: end of input, identifier, number, string, `true`, `false`, `nil`, `...`, `(`, `)`, `{`, `}`, `[`, `]`, `,`, `;`, `:`, `=`, `==`, `!=`, `->`, `|>`, `@`, `.`, `+`, `-`, `*`, `/`, `<`, `>`, `<=`, `>=`, `_`, and newline.

-   `#` = comment to EOL (shebangs work). A line whose first non-blank characters are `#:` is a header directive, not a comment (§8).

-   `"..."` = interpolating string; `'...'` = raw string (JSON lives here). Triple strings `'''`/`"""` are multi-line, raw/interpolating respectively; on a multi-line triple string a single lowercase tag `[a-z][a-z0-9_+.-]*` may directly follow the opening delimiter and before the newline (e.g. `'''sql`), is stripped from the value, kept with the string for tools, and ignored by evaluation; no other text may follow the opening delimiter on a multi-line triple string; one-line triple strings are unchanged; `check` warns unknown tags and `.sql`/`.sh` interpolation, and errors on invalid raw `.json`/`.yaml`. Escapes `\'`, `\"`, `\\`, `\n`, `\r`, `\t`; the non-delimiting quote needs no escape. Any other escape is a lex error in a double-quoted string; in a single-quoted string it is kept as written (`'\d+'` is the three characters `\d+`), so regex patterns need no doubling. Unterminated → lex error.

-   Interpolation (double quotes only): `{expr}` where `expr` is a valid Slopp expression; evaluates its literal pieces and expressions left to right and concatenates them as text with `str(expr)` for each expression (not defined through `+`). Interpolating bytes fails with a hint to use `@bytes.to_text` or `@bytes.to_hex`. `\{` is a literal brace. A `{` followed by anything that isn't a valid expression start is a parse error.

-   `->` one token; `|>` one token; `?>` one token, an arm separator only inside `if(...)`, requiring spaces on both sides and a lex error otherwise; lone `|` → lex error.

-   `...` one token, used for spread, splat, rest and bind-all. `..` and `....` are lex errors.

-   `==` is the equality token, `!=` inequality, `=` the declaration `=`, and `<=`/`>=` comparisons. `!=` wins over identifier-final `!`: when the lexer sees `!`, it checks the next char; if `=`, emit `!=`; else it's an identifier-final `!`. `!` never stands alone.

-   Identifiers: letter, then letters/digits/`_`; may end in `?` or `!` (not in middle; `x?!`/`x!?` are lex errors). Dots are allowed only in capability names after `@` --- `@fs.load` is `@` then an identifier that may contain dots; a bare `a.b` is field access (`.`), not a dotted identifier.

-   `_` is its own token, not an identifier. `_` marks a slot you don't name: in a call it is the slot a piped or partial value fills (`max(_, 15)`); in destructuring it is a slot you skip (`[a, _, c] = xs`).

-   No negative number literals.  `-` is an operator; `-x` desugars to `-(x)`.

-   Newlines: a newline is suppressed only when the innermost open bracket is `(` or `[`. Inside `{` it is always emitted; the parser decides (record → whitespace, block → separator; see §3). This makes `map(o -> {\n ... \n})` parse.

-   `true`/`false`/`nil` reserved.

-   Parser errors name tokens readably.

* * * * *

3\. Parser
----------

The parser turns source text into a sequence of statements.

Newline handling --- the innermost enclosing bracket decides.

-   Inside `()`, `[]`, and record braces → a newline is whitespace.

-   Inside block braces → a newline separates statements.

-   At the top level → a newline separates statements.

-   Continuation rule (applies everywhere, top level and blocks): a statement continues after a line ending in `=`, `->`, an operator, or `|>`, and onto a line starting with `|>` or a binary-only operator (`+ * / mod == != < > <= >= and or`) --- not `-` (the one operator that can be unary).

-   `;` is optional.

Statement forms: destructuring (`{ pattern } = expr` or `[pattern] = expr`, recognised at statement start when the matching `}`/`]` is followed by `=`, before brace disambiguation), binding (`IDENT = expr`, not `==`), else an expression. A pattern is either fields (`name`, `key: name`) with an optional final `...rest`, or a lone `...` (bind-all; §6). `{ ... }` anywhere other than before `=` is a parse error: "spread needs a value: write {...r}". A list pattern is names, `_` (skip; may repeat) and an optional final `...rest`; `[...]` without a name, a nested `[`/`{`, and `...rest` not last are parse errors. Bindings and destructures are statements, evaluated for their effect.

Expression layers (lowest to highest):

1.  Expressions --- lambda (`x -> e`, `(a,b) -> e`, `() -> e`, `(a, b = expr) -> e`, `([k, v], {name}) -> e`) and pipe (`|>`). A `(` starts a lambda when the next token is `)`, `[`, `{`, or a name followed by `,` `)` `=`, and the matching `)` is followed by `->`. A pattern parameter always needs the parentheses: `[k, v] -> e` is a parse error, "a pattern parameter needs parentheses" (raised when a list or record literal is followed by `->`). Defaults are trailing only (`(a = 1, b)` is a parse error: "defaults must be trailing"); a lone parameter with a default needs parentheses: `(a = 1) -> a`.

2.  Infix --- precedence-climbing (§4).

3.  Atoms --- literals, idents, `@`, lists, braces, parens, calls, `.` and `[]` postfix.

Atoms: literals; an identifier, then a call if `(` follows; `@` then one capability name (may contain dots; no `@()`, no `@(expr)`); `[` list; `{` brace (disambiguation); `(` then an expression, `)` and a call if `(` follows; `_` a hole (valid only as a whole, direct argument of a call).

-   Unary `-`: `-` with no left operand followed by `(` (spaces allowed) is the prefix call `-(...)`: `-(10, 4)` is `6` and `-(1, 2) * 3` is `-3`. Otherwise `-` is unary minus, which binds tighter than binary operators and looser than `.`, `[]` and calls: `-x.y` is `-(x.y)`, `-f(2)` is `-(f(2))`, and `-(r).y` is `(-(r)).y` (a failure if `r` is not a number).

-   Call arguments may be `...expr` (splat; §6). Splat into `if`/`and`/`or` is a parse error. List elements may be `...expr` (spread).

-   Operator tokens in atom position (prefix use) --- `+ - * / < > <= >= == !=` --- stand for the operator as a function, called if `(` follows.

-   `f(x)(y)` is legal:  `f(x)(y)` is `(f(x))(y)`. The inner call must return a function, or the outer call is `"cannot call non-function"`. "No currying" means `f(x)` with too few args is an arity error, not a partial; `f(x)(y)` where `f(x)` returns a function is fine.

-   `.` postfix: `.` works after any expression: `f(x).total`, `a.b.c`, `r.f(4)` is `(r.f)(4)` (field access then call; allowed). `.` binds tighter than any infix operator; `|>` binds looser than all infix.

-   `[]` postfix (indexing): `xs[i]`, `r["user-agent"]`, chaining with `.` and calls (`rows[0].name`, `f(x)[1]`, `r.a["b"][2]`). It is indexing only when `[` touches the expression before it (no space). With a space on the same line it is a parse error, "write xs[...] without a space: with a space, [ starts a new list"; at the start of a line `[` starts a new statement as before. The index is any expression (newlines inside are whitespace). Teaching parse errors: `xs[]` → "xs[] needs an index: xs[0] for a list, xs[\"name\"] for a record"; a slice `xs[a:b]`, `xs[a:]`, `xs[:b]` → "Slopp has no slices: write take(drop(xs, 1), 2) (for text, slice(s, start, end))", with the call worked out from the bounds (`drop(xs, a)`, `take(xs, b)`; literal numbers are subtracted, names give `b - a`); a statement `xs[0] = v` → "lists and records can't be changed; make a new one: xs2 = set(xs, key, value)"; a statement `r.a = v` → "records can't be changed; make a new one: r2 = {...r, a: ...}".

-   Holes (§6): `_` is valid only as a whole, direct argument of a call --- `round(_, 2)` is a partial; `_ * 2` and `_.age` are parse errors that suggest a lambda. Several holes fill left to right. The other arguments are evaluated once, when the partial is created. A partial inherits the callee's `!` property. At most one hole per pipe stage.

Brace disambiguation: skip leading newlines; then `{}` → empty record; a brace starting with `...`, with an identifier followed by `}`, `,` or `:`, or with a string followed by `:` → record; else block. Braces make a record when empty, starting with `...`, or their first entry is `name`, `name,`, `name:` or `"key":`; anything else is a block. `{x}` is the record `{x: x}`; to yield `x`, write `x` (a one-name block is `{x;}`). Record fields: `key: value`, `"key": value`, `name` (shorthand for `name: name`; also `name,`), or `...expr` (spread). A block holds bindings (`IDENT = expr`) and expressions, newline-separated, and must end with an expression; a binding-only block is a parse error. `{ ident }` is a record; a block returning a single name is written `{ ident; }` or just `ident`. As the whole body of a lambda, `{ ident }` is a static error (it is the shorthand record, not a block); write `-> ident` to return the value or `-> {ident: ident}` to return a record. `{ {a:1} }` = block containing a record.

Infix parsing: precedence-climbing, levels in §4. Left-associative except comparisons (all non-associative: `a < b < c` is a parse error). `and`/`or` desugar to the lazy special form. All other operators desugar directly to the builtin, not by name lookup --- shadowing `mod` cannot change what `a mod b` means.

Call nodes remember they were written infix, so error messages and traces show the form the user wrote.

Pins: lambda body extends as far right as possible; `.` tighter than all infix; `|>` looser than all infix; reserved symbols (`if and or return fail true false nil match`) not bindable / not record keys; trailing commas allowed. `?>` is an arm separator only inside `if(...)`, requires spaces on both sides, and is a lex error otherwise. Syntax nodes carry source line and column positions.

* * * * *

4\. Infix operators
-------------------

| Level | Operators | Notes |
| --- | --- | --- |
| 1 (highest) | `*`  `/`  `mod` | left |
| 2 | `+`  `-` | left |
| 3 | `==`  `!=`  `<`  `>`  `<=`  `>=` | non-associative (`a < b < c` parse error) |
| 4 | `and` | lazy |
| 5 (lowest) | `or` | lazy |

Desugars to the builtin directly (not name lookup). No new operators, no overloading, no assignment operators. Prefix forms remain valid and are the primitive. `.` binds tighter; `|>` binds looser. `-` takes 1 or 2 args; unary `-x` desugars to `-(x)`, while `-(...)` is a prefix call (§3).

Style rule: infix is preferred over prefix (`a + b`, not `+(a, b)`). Prefix is the primitive; infix is the documented default.

* * * * *

5\. Values, failures, equality, toString
----------------------------------------

Values: number, string, boolean, bytes, list, record, function, `nil`, failure, handle. A function may have trailing default parameters; its arity is then a range.

A number is either an exact integer or a float. Integer syntax (digits, no dot or exponent), `num(s)` of an integer string, JSON/YAML integer tokens, DB integer columns and `@bytes` integer reads produce exact integers; they have arbitrary precision (no 2^53 boundary, no overflow wrap). A dot or an exponent (`1.5`, `1e3`, `1e-3`) produces a float (IEEE-754 double), as do `float(x)` and the math functions. So the rule is: a dot or an exponent means approximate. `num(s)` gives a float for dot/exponent strings and an exact integer for integer strings.

Arithmetic: integer `+ - * mod` stays exact; `div(a, b)` is floored integer division paired with `mod`; `/` is always float division. An integer combined with a float in `+ - * / mod` converts to float only when the integer is exactly representable as float, otherwise that operation fails (`integer ... can't be represented exactly as a float`). Comparisons and `==` compare exact numeric values across integers and floats (`1 == 1.0`). `round`, `floor`, `ceil` return exact integers; `abs` preserves the kind. `int(x)` converts a whole number to an exact integer (a failure if not whole); `float(x)` explicitly converts to float (may round). Number text and JSON/YAML output keep exact integers; floats use the usual formatting. `@meta.type` is `"number"` for both; `@meta.number_kind(x)` returns `"int"` or `"float"` for diagnostics. Every number-to-text/integer path caps digit length at 4300.

A string is a sequence of Unicode code points: lengths, positions and slices count code points (not UTF-16 units, not grapheme clusters). Where the host turns bytes into text and the bytes are not valid UTF-8, decoding is lossy: each maximal invalid subpart becomes U+FFFD (the replacement rule of the WHATWG Encoding Standard); `@bytes.to_text` stays strict unless `lossy` is given.

Handles: a handle is an opaque reference to something the runtime owns (in this version: a seeded random sequence, a store, a server, a database, a transaction, a WebSocket connection, a room, a stream or a process). It has a kind (`random`, `store`, `server`, `db`, `transaction`, `ws`, `room`, `stream`, `proc`) and a number, counted per kind from 1 for each interpreter. Rules:

-   Operations on a handle are capabilities that take it first (`@random.next(s)`), and they need no grant: holding the handle is the permission (only creating one needs a grant). They work in pipes and with holes like any capability. Field access on a handle (`s.next`) is a failure: "s.next: a handle has no fields; call its operations as capabilities, e.g. @random.next(s)".
-   Equality is by identity: a handle equals itself and nothing else.
-   Display: `<random 1>`; `str` gives the same text; `@meta.type` → `"handle"`; `handle?(x)` is the predicate.
-   A handle is not data: `@json.encode`, `@yaml.encode`, `keys`, `values`, `pairs`, spreading and destructuring it are failures ("json.encode: cannot encode a handle", the usual "keys needs a record, got a handle", "cannot spread a handle into a record"). It may sit inside lists and records; set operations in `std:collections` compare it by identity.
-   A handle is freed when nothing refers to it; scripts never release one by hand. Running servers, attached processes and open streams are held by the host until stopped, closed or the script ends; the garbage collector never ends them.
-   Passing a handle to an import, in a table or in any value, hands over what it can do.

Failures (the only control-flow value):

-   One kind of failure, and it's a value. No signals; no `Stop`, `signal?`, `kind`, `payload`. `return(v)` ends the current function early with a normal value: `fail`'s success twin, statement position only (see §5).

-   The travel rule: a call with a failed argument returns that failure without running, unless the function value is a `!`-handler. Only type predicates receive failures:  `failed?`, `nil?`, `number?`, `string?`, `bool?`, `list?`, `record?`, `function?`, `handle?`, `bytes?`. All other names --- including `?`-names like `contains?`, `any?`, `all?`, `has_keys?`, `starts_with?`, `ends_with?` --- short-circuit. Operators, pipes, and field access follow the same rule.

-   The `!` property belongs to the function value, fixed at definition. The binding name's suffix must match for `!`: a `!` value binds to a `!` name; a non-`!` value does not bind to a `!` name. Mismatch in either direction is a hard error at `=` bindings. `?` is a naming convention (a `?` name should return a boolean; not enforced). The "safe wrapper" idiom is a lambda bound to a `!` name: `safe! = (x) -> otherwise!(x, 0)` (a lambda bound directly to a `!` name is a `!`-handler; a plain-named wrapper never receives failures).

-   The binding rule is a static check on `=` bindings. It does not track values through parameters, record fields, or lists. A `!` function passed as a value keeps its property (the receiving call receives failures); the receiving name is a hint, not a guarantee.

-   Builtins:  `fail("text")` creates a failure; `failed?(x)` is it a failure; `otherwise!(x, fallback)` returns `x` or the fallback (fallback is eager); `message!(x)` returns the failure's text (failure if `x` isn't a failure); `failures(xs)` / `successes(xs)` split a list of results.

-   Failures inside lists: a list (or record) can hold failures as items (`map` keeps going and stores each result). A builtin that reads items as data returns the first failed item as it is, with its own message, line and call stack, instead of a message about the list: `sum`, `min(xs)`, `max(xs)`, `join`, and `from_pairs` (a failed pair or key; a failed value is stored like any value). Builtins that call a function on each item already do this through the travel rule (`filter`, `reduce`, `find`, `sort_by`, ...). Display (`str`, interpolation, `@print` of a list) shows the item as `Error(msg)`.

-   A failure carries text only in v1.

-   A bare top-level expression that fails stops the script: message with line, column, and call stack; exit code 1. `@print(failure)` stops the script the same way; to display a failure, write `"{message!(x)}"`. The REPL shows `Error(msg)` and carries on.

-   Error messages teach the rule:  *"total failed: division by zero (line 3). To handle it, pass it to a `!` function, e.g. `total |> otherwise!(0)`."*

-   Reading a missing field or key (`r.k`, `r["k"]`, `get(r, key)`) is a failure: "no field \"x\" in record; did you mean …?; it has: […]" (or "no key ..." for dynamic reads); a key holding `nil` is present. `get_or(r, key, default)` is the only read that may find nothing (it also treats a `nil` field as missing and takes a list index); destructuring field defaults also cover absent fields.

-   Absence rule: "nothing found" is `nil`; "an impossible request" is a failure. `find` no match → `nil`; `first` of empty → failure; `nth` out of range → failure; `get` missing key → failure (`get_or` gives the default); `@fs.load` missing file → failure.

-   Display: a failure displays as `Error(msg)`. The type is "failure"; the constructor is `fail`; the display is `Error(msg)`.

Equality (`==`): total on non-failure values; a failed argument short-circuits, so `==` returns the failure. Numbers/strings/bools native; `nil`↔`nil`; functions and handles by identity; lists recursive same-length; records same length with every key of one present in the other and values equal (order irrelevant); else `false`.

`toString`: a number prints with at most 15 significant digits — the value rounded to 15 significant digits with trailing zeros dropped, so `0.1 + 0.2` prints `0.3`, `1 / 3` prints `0.333333333333333` and `2 / 3` prints `0.666666666666667`; whole numbers below 1e21 print in full, others use exponent form (`1e+21`, `1e-07`), and overflow prints `infinity`/`-infinity`. The rules are in `spec/core/behavior.md` and the conformance vectors there and in tests `01`, `18` pin examples; a conforming implementation matches the rules and those vectors, not any host library's float formatting. The value is exact internally; `format(x, digits)` is the explicit-precision escape hatch. Strings raw; bools `true`/`false`; `nil`; `Error(msg)` for failures; lists `[a, b]`; records `{k: v}` in insertion order; functions `<function name>` (binding name captured at `=`); capability functions `<capability name>`; handles `<kind n>` (`<random 1>`). No other tags/IDs/addresses.

`+` adds two numbers or concatenates two strings; any other combination is a failure: "+ needs two numbers or two strings, got a number and a string; use str(x) or num(s), or interpolation \"{x}\"". The hint from `; use …` on is shown only when one side is a string. It is not defined for lists (use `concat`), records (spread), bytes (`@bytes.concat`), booleans or nil. Integer `+` stays exact; mixed integer/float follows the rule in §5. Decimal numbers are deferred.

* * * * *

6\. Evaluator
-------------

Evaluating an expression in an environment: a binding or destructure evaluates its right-hand side, binds, and yields `nil`; a partial returns a function collecting missing args (applies when full; other args evaluated once at creation; inherits the callee's `!` property); a return evaluates its value and unwinds to the nearest enclosing lambda boundary (a failure value is returned as a failure, so `return(fail("x"))` equals `fail("x")`).

Bindings are immutable. Binding a name twice in the same scope is a static error: `x is already defined on line 1; bindings can't change, so use a new name`. Blocks and lambdas open a new scope and may shadow outer names; a program runs in a child scope of the builtins, so a program may rebind a builtin's name (`mod = …`), while infix operators still mean the builtin.

No currying. A call runs immediately; too few or too many arguments is an error (unless the function's declared arity is a range, like `@shell` 1--2, `-` 1--2, or a user function with defaults). Functions returning functions are written explicitly: `a -> b -> a + b`.

Default arguments: `(a, b = expr) -> body` takes 1 or 2 arguments. An omitted argument's default is evaluated at call time, in the function's scope after the earlier parameters are bound (`(a, b = a + 1)` works). A failing default is a failed argument at the call site, so the failure rule applies: a plain function returns the failure without running the body; a `!`-handler runs, with the failure bound to that parameter (later defaults see it). A default may not call a `!` function (static error, checked by name only: "a default may not call a `!` function; write the call in the body instead"). Holes and pipe insertion fill positions in order; a hole counts as a given argument (`f(1, _)` with `f = (a, b = 10) -> …` is a partial owed `b`).

Postfix guards: `return(v) if c` / `fail(m) if c` at statement start (direct statement of a block or top level; not nested in an arm; never last in a block) desugar to single-arm `if(c ?> return(v))` / `if(c ?> fail(m))`; condition runs to end of statement (newline, `;`, or block `}`), bool/lazy/failure travel unchanged; `return(v) if(ready)` prints as `return(v) if ready`; fmt prints direct single-arm exit guards postfix and rejects `unless` contextually (not reserved). `unless` is not a keyword; use `if not(c)`.
Special forms, in call evaluation before args: `if` takes condition/value arms: `if(c ?> a, b)` (`c` must be boolean; only chosen branch); `if(c1 ?> v1, c2 ?> v2, … default)` (three or more parts) is nested `if(c1 ?> v1, if(c2 ?> v2, … default))`, conditions in order, each must be boolean, first `true` wins, nothing after chosen value runs, failed condition is the result; the default may be omitted only where the value is discarded (`if(c ?> action)` statement, or multi-arm guard where every value exits), otherwise the value-use error "an `if` whose value is used needs a default as its last part: `if(c ?> a, b)`"; non-boolean condition is "if needs true or false as its condition, got a string"; `and(a, b)` / `or(a, b)` (`a` must be boolean; short-circuit; `b` only if needed; `b` must be boolean); `return(v)` ends the nearest enclosing lambda with `v` (the value is evaluated first; a failed value is the result like `fail`); only in statement position — a statement in a function body block, a block nested in statement position, or a branch of an `if` that is itself in statement position — so `f = x -> { if(x < 0 ?> return("neg")); "pos" }` works; a return in a binding, argument, list/record item, field, default expression or `and`/`or` operand is a static syntax error "return(v) can only be a statement: put it on its own line, or as a branch of a statement if; it is not a value"; at script/module/REPL top level it is "return: not inside a function"; a helper's or callback's `return` ends only that lambda; a trailing `return(v)` as the last statement is allowed and equals `v` (`slopp fmt` leaves it as written). `if`/`and`/`or`/`return` are never values.

Application: raise the recursion depth for the call and restore it on return; check the depth limit; the callee must be a function else failure; arity check (exact, or within the range); bind params; evaluate missing defaults; evaluate body. The failure rule: before running, check every arg; if any is a failure and the function value is not a `!`-handler, return the failure without running. (Type predicates receive failures; `!`-handlers receive failures; everything else short-circuits.)

Budgets: step counter on every evaluation and every builtin call; exceed → stop with error "step budget exceeded" and a summary of the most-run lines. How many steps a program takes is implementation-defined; the conformance tests that exercise the budget use coarse margins (a budget far below or above what the program needs) and never pin an exact count. Depth each application; exceed → "depth budget exceeded." Resource limits: an implementation may cap the size of a single value or allocation; for example, `range` with more than 10,000,000 items is a failure (not a step-budget stop).

Tasks: a run of a script, and each concurrent call into it, is a task. Each task has its own step and depth counters, call stack, line counts and import-cycle tracking; the import cache, breakpoints and handle numbering are shared by the interpreter and safe to use from several tasks at once. A host may call functions concurrently (each call is its own task); values are immutable, so tasks share nothing that can change except through handles, whose operations are atomic. A module imported by two tasks at the same moment runs once; the other task waits for its result.

Cancellation: every task runs under a cancellation context and is cancelled promptly — at its next step in the evaluator and inside blocking capabilities (`@sleep`, `@http.request`, `@shell`). No particular step count is specified for the check; "promptly" means the task stops after a bounded amount of further work, not at a pinned step. When the host cancels it, the task stops with a host-level stop ("stopped by the host"), like `@sleep`'s. There is no unwinding: a cancelled task runs no cleanup step after the call where it stopped (`try`/`finally` does not exist); side effects done before then stay done. `@timeout(seconds, f)` runs `f()` under a deadline: its result, or the failure "timed out after 2s" if the deadline passes first; the work inside stops at its next check, and side effects done before then stay done. Nested timeouts: the earliest deadline wins (an inner one can't extend an outer one); when an outer deadline passes, the inner `@timeout` doesn't absorb it, the outer one reports it. `seconds` must be a positive number (fractions allowed) else failure "timeout needs a positive number of seconds"; `f` must be a function that can be called with no arguments, else failure "timeout needs a function that takes no arguments".

Parallel: `@parallel(fs, options = {})` calls each function in the list `fs` with no arguments, each as its own task, at the same time, and returns their results as a list in the same order. A function that returns a failure gives a failure in its place; the others run to the end. At most 16 run at once (the rest wait their turn); `{max: 4}` changes it and `{max: nil}` removes the limit. The items share the step budget of the task that called `@parallel` (they don't get a fresh one each), start at its depth, and run under its cancellation (a `@timeout` around `@parallel` covers every item). If an item stops with a host-level error (a budget overrun, `@exit`, a host stop), the other items are cancelled and `@parallel` stops with that error. Items run without the debugger: `@debug.pause` and breakpoints do nothing inside them. Output from items interleaves by whole lines. Errors: `fs` not a list → failure "parallel needs a list of functions, got a record"; an item that isn't a function taking no arguments → failure "parallel: item 2 is a number, not a function that takes no arguments"; `max` not a positive whole number or `nil` → failure "parallel needs max as a positive whole number or nil"; unknown option → failure "parallel: unknown option limit (use max)". `@parallel([])` is `[]`. `@timeout` and `@parallel` are the optional `tasks` family (§8): a build that does not claim it has neither capability, while the task, cancellation and budget rules above still apply to whatever tasks the host creates.

Pipe --- source rewrite:

-   `x |> f(a)` → `f(x, a)` (insert `x` as the first arg).

-   `x |> f(a, _)` → `f(a, x)` (the `_` is the hole, filled by `x`).

-   `x |> name` → `name(x)` (a bare name is called with `x`).

-   Any other stage → evaluate to a function, call with `x`.

-   When the stage is a call chain, the pipe inserts into the outermost call:  `x |> f(a)(b)` → `f(x, a)(b)`; `x |> r.f(a)` → `r.f(x, a)`.

-   A stage that evaluates to a non-function is a failure `"cannot call non-function"` with the pipe's line/column.

-   A failure from a stage short-circuits the pipe unless the stage's function is a `!`-handler.

Capability: look up the name in the capability table; return the function or `fail("unknown capability: name")`. No throw.

Destructure: RHS must be a record else failure; bind each field to the record's value; an absent key uses the field default (`{email = nil}`) when written, else a failure; `...rest` binds a new record of the remaining fields in their original order (at most one, last); return `nil`.

Pattern parameters: a parameter may be a flat list or record pattern, `([k, v]) -> e`, `(acc, {name, ...rest} = {}) -> e`. The function's arity counts each pattern as one parameter. On a call, the argument (or the default when it's omitted) is destructured exactly as by a statement (`[k, v] = arg`, `{name} = arg`), left to right, before the body runs; a failed match is a failure located at the pattern, with the call in the trace. Rules: every name across all parameters and patterns is distinct ("parameter a appears twice"); `_` and `...rest` work as in statements; `{ ... }` is a parse error ("{ ... } can't be a parameter"); nested patterns are a parse error as in statements; a default sees the plain parameters before it, not names bound by earlier patterns; a `!` function can't have pattern parameters (static error: "a ! function receives failures, so its parameters can't be patterns"), since it receives failures and a pattern can't. A failure argument to a non-`!` function short-circuits the call as usual, so patterns never see failures. The pattern's names are ordinary parameters for `@meta.bindings` and frames; the argument itself has no name.

List destructure: `[a, _, ...rest] = xs`. RHS a failure → that failure (P5); not a list → failure "destructuring needs a list, got a record"; fewer items than pattern positions (names and `_`) → failure "destructuring needs at least 2 items, got 1" (like `first`/`nth`, unlike a missing record field); extra items are ignored; `_` binds nothing; `...rest` binds a list of the remaining items (`[]` when none). Items that are failures are bound as they are. When the RHS is a list literal, a short count is a pre-run error. Destructured names are not subject to the `!` binding check (same as records).

Bind-all: `{ ... } = @import("path")` (optional table argument) binds every field of the module's result as a name. The path must be a literal string; the pre-run check reads the module, whose last expression must be a record literal without spreads, to learn the names; anything else is a pre-run error ("bind-all needs @import with a literal path"). The check reads the module only if the granted `import` scopes allow its path; otherwise it is a pre-run error ("bind-all: no import permission for <path>"), so the check never reads a file the script couldn't import. `{ ... }` stands alone (no other fields, renames or rest). Names written in the file win over bind-all names without error. A name provided by two bind-alls, or by a bind-all and a builtin, is an error only where it's used: "format is ambiguous: it comes from a.slopp and b.slopp; pick one with { format } = @import("a.slopp")".

Spread and splat (shallow; left to right, source order):

-   Records: `{ ...a, k: v, ...b }` applies the parts in order with `merge`, so later wins; key order follows `merge` (P13). A non-record → failure "cannot spread a list into a record" (etc.).

-   Lists: `[a, ...xs, b]` = `concat(concat([a], xs), [b])`; `[...xs, x]` = `append(xs, x)`. A non-list → failure "cannot spread a record into a list" (etc.).

-   A failure being spread: spreading a failure into a record fails the whole record literal (`{...fail("boom"), a: 1}` is that failure); spreading a failure into a list keeps it as an element (`[1, ...fail("boom")]` is `[1, Error(boom)]`).

-   Splat: `f(...xs)` passes the items of `xs` as arguments. The arity is checked on the unpacked count: before the run when `xs` is a list literal, otherwise at runtime. A non-list → failure "cannot splat a non-list". A failed splat argument returns that failure from the call, even when the function is a `!`-handler (a failed splat never becomes an argument). In a pipe the piped value goes first: `x |> f(...ys)` = `f(x, ...ys)`. A hole plus a splat (`f(_, ...xs)`) is a partial; the splat is evaluated when the partial is created.

Field access: `r.k` → the field; a missing field is a failure ("no field \"k\" in record; did you mean …?; it has: […]"), failure if non-record. `get(r, key)` --- dynamic, a missing key is a failure. `r.f(4)` is `(r.f)(4)` (allowed).

Indexing: `x[k]` evaluates `x`, then `k`; a failure in either is the result. A list with a whole number `0 <= i < length` gives the item (like `nth`); a record with text gives the field; a missing key is a failure (so `r["a"]` behaves like `r.a` and `get(r, k)`; `get_or(r, k, default)` is the read that may find nothing). Failures, prefixed with the expression when it can be shown (`xs[5]: …`): out of range → "index 5 is out of range for a list of 3 items"; negative → "negative index -1; Slopp counts from 0, and last(xs) gives the last item"; a non-whole or non-number list index → "a list index is a whole number, got 1.5" / "got a string"; a non-text record key → "a record key is text, got a number"; text → "text can't be indexed; use slice(s, i, i + 1) for one character"; a handle → the handle field message; anything else → "expected a list or record, got nil". Indexing is read-only; there are no negative indexes and no slices.

Failures in blocks: an expression statement whose value is a failure fails the block (the failure propagates out). A binding whose RHS is a failure binds the failure (bindings don't short-circuit; failures short-circuit calls, not bindings). A binding that holds a failure is not itself an error; an unused binding whose RHS evaluates a call is rejected by the unused-call check.

Debugging seams: an evaluation/application trace hook; a step hook at the top of evaluation, before each step is counted; the call stack (function, line, column) is snapshotted into a failure when it is created, and a native failure without a location or stack takes the call's location and a stack snapshot as it leaves the call (a failure passed along keeps them); a step-budget ring buffer (~100 events, summarized on exceed).

* * * * *

7\. Builtins --- pure, ungated, always available
----------------------------------------------

Every builtin takes its data first. `caps()` is a builtin (it lists the capability table, §8); `print` and `args` are capabilities (`@print`, `@args()`), not builtins — `@print` is in the core and `args` in the optional `system` family (§8). A builtin is something most scripts need; anything else the host provides is a capability, pure or not, so the base stays small for every host.

Arithmetic: `+ - * / mod` (`+` adds two numbers or concatenates two strings; mixed/other types → failure, with the message in §5; `- * / mod` numbers; `-` takes 1 or 2 args; `mod` is floored: the result has the sign of the divisor (`-7 mod 3` is `2`, `7 mod -3` is `-2`); `div(a, b)` is floored integer division (`div(-7, 2)` is `-4`, paired with `mod`); a zero divisor is a failure `division by zero`, as for `/`).\
Comparison: `== != < > <= >=`.\
Logic: `not`.\
Lists: `map(xs, f)`, `filter(xs, p)`, `reduce(xs, init, f)`, `first(xs)`, `rest(xs)`, `second(xs)`, `third(xs)`, `last(xs)`, `nth(xs, i)` (0-indexed; out of range → failure), `take(xs, n)` (needs a whole number 0 or more: a negative count is a failure, `take needs a count of 0 or more, got -1`; a count larger than the list clamps to its length), `drop(xs, n)` (same rules: negative → `drop needs a count of 0 or more, got -1`; oversized clamps), `length(xs)`, `range(a, b)` (half-open), `append(xs, x)`, `insert(xs, i, x)` (`0 <= i <= length`; `i = length` appends), `remove_at(xs, i)`, `set(xs, i, v)` (both `0 <= i < length`; a list or record first: `set` on anything else → failure "set needs a record or a list"), `concat(xs, ys)`, `sort(xs, comparator)` (stable; `comparator(a, b)` returning `true` means `a` goes before `b`; a failure or non-boolean comparator result is a failure, `sort needs its comparator to return true or false, got a number`), `sort_by(xs, key_fn)` (stable), `min(xs)`, `max(xs)` (empty → failure), `min(a, b)`, `max(a, b)` (the binary forms; both forms compare two numbers or two strings), `sum(xs)` (empty → `0`), `count(xs, p)`, `min_by(xs, key_fn)`, `max_by(xs, key_fn)` (empty → failure), `find(xs, p)` (first match or `nil`), `find_index(xs, p)` (index of the first match or `nil`; a non-boolean `p` result → failure), `apply(xs, f)` (= `f(...xs)`; data-first for pipes), `any?(xs, p)`, `all?(xs, p)`, `take_while(xs, p)`, `zip(xs, ys)` (truncate to shorter; 2-element lists), `group_by(xs, key_fn)` (record keyed by `str(key)`, first-seen order; `1` and `"1"` both → `"1"`).\
Strings: `str(x)`, `num(s)` (unparseable → failure), `split(s, sep)` (empty sep → the characters, as `length` and `slice` count them: `split("héy", "")` → `["h", "é", "y"]`; `split("", "")` → `[]`), `replace(s, from, to)` (all occurrences; empty from → failure), `slice(s, start, end = length(s))` (half-open; negative → failure; clamps), `join(xs, sep = "")` (non-string items → `str` each), `contains?(s, sub)`, `trim(s)`, `upper(s)`, `lower(s)`, `starts_with?(s, prefix)`, `ends_with?(s, suffix)`, `lines(s)`.\
Emptiness: `empty?(v)` is `true` for `[]`, `{}`, `""`, empty bytes and `nil`; `false` for a non-empty list, string, record or bytes; a number, boolean, function or handle → failure (`empty? needs a list, string, record, bytes or nil, got a number`). Failures travel through it.\
Records: `has_keys?(r, ks)` (total: non-record → `false`), `keys(r)`, `values(r)` (non-record → failure), `set(r, k, v)` (also `set(xs, i, v)` on a list, below), `merge(r1, r2)`, `without(r, k_or_keys)` (a key or a list of keys), `get(r, key)`, `get_or(r, key, default)`, `pairs(r)` (`[[k, v], ...]` in insertion order; non-record → failure), `from_pairs(xs)` (inverse; keys through `str`; order kept; non-list, non-2-element item or duplicate key → failure).\
Predicates (total; only these receive failures): `failed?`, `nil?`, `number?`, `string?`, `bool?`, `list?`, `record?`, `function?`, `handle?`, `bytes?`. `record?(failure)` is `false`.\
Failures: `fail`, `otherwise!`, `message!`, `failures`, `successes`.\
Control: `loop(init, step, done)` (data-first; `done(init)` first; any failure from step/done is returned).\
Math: `round(x)` (1-arg, half away from zero), `floor(x)`, `ceil(x)`, `abs(x)`, `format(x, digits)` (returns string), `int(x)`, `float(x)`, `div(a, b)`. `round`, `floor`, `ceil` return exact integers.\
`check(cond, msg)`: `cond` must be boolean; `false` → failure(msg) with caller location; else `nil`.\
`expect(actual, expected)`: `nil` when `actual == expected`, else a failure describing the first difference, with a path into records and lists: `expected 2, got 3`; `items[1].total: expected 2, got 3`; `b: missing, expected 2`; `z: not expected, got 5`; `expected 3 items, got 2; the first missing one is 3` (lists compare item by item first, then length); a path step is `.name`, `["user-agent"]` for a key that isn't a name, or `[i]`; values are shown as written (strings quoted). A failed `actual` travels through (`expect` is not a `!` function). Matchers: a function anywhere in `expected` (the whole of it, a field, an item, at any depth) is called with the actual value at that place; it returns `nil` or `true` for a match, `false` for a mismatch (`got 2, which doesn't match`), or a failure whose message is the mismatch, prefixed with the path (`body: expected text, got 5`); a message that starts with a path step (`.name`, `[i]`) is joined to the path (`body.tags[0]: …`); any other result is a mismatch, `a matcher returns nil, true, false or a failure, got a string`. Ready-made matchers are in `std:test` (`spec/std/test.md`). For tests (`slopp test`, `spec/host/cli.md`) and for checking data.

Edge-case values:  `first`/`last` of empty → failure; `second`/`third` on short lists → failure; `min`/`max`/`min_by`/`max_by` empty → failure; `sum([])` → `0`; `find` no match → `nil`; `zip` truncates; `join` non-string → `str` each; `round` half away from zero; `format` returns string; `group_by` keyed by `str(key)`, first-seen order, `1` and `"1"` collide to `"1"`; `@import` returns the module's final expression.

Data-first rule: every builtin takes its data first (`map(xs, f)`, `reduce(xs, init, f)`, `loop(init, step, done)`, `sort_by(xs, key_fn)`, `join(xs, sep)`).

Naming:  `?` = returns a boolean (a naming convention, not enforced); `!` = receives failures (a handler; the binding rule enforces it); no suffix = pure or effect obvious.

Not builtins --- capabilities: `@print`, `@args`, `@script`, `@input`, `@fs.load`, `@fs.save`, `@fs.list`, `@fs.delete`, `@fs.glob`, `@fs.walk`, `@fs.stat`, `@fs.utimes`, `@fs.patch`, `@fs.copy`, `@fs.hash`, `@fs.open`, `@fs.temp`, `@fs.tempdir`, `@stream.read`, `@stream.write`, `@stream.close`, `@stream.discard`, `@stream.copy`, `@shell`, `@eval`, `@now`, `@sleep`, `@timeout`, `@random`, `@random.seeded`, `@random.next`, `@uuid`, `@json.*`, `@yaml.*`, `@regex.*`, `@base64.*`, `@hash.*`, `@bytes.*`, `@math.*`, `@time.*`, `@http.request`, `@http.open`, `@http.download`, `@net.connect`, `@ws.*`, `@db.*`, `@env`, `@import`, `@exit`, `@meta.*`, `@debug.*`. Library functions (`pick`, `index_by`, `pad_start`, …) live in `std:` modules (§8). Which of these capabilities are core and which belong to optional families is the tier table in §8.

* * * * *

8\. Capabilities
----------------

A function in the capability table: something the host provides and may withhold. Everything with an effect is a capability; a capability may also be pure (it computes without effects) and is still a capability because the host provides it. `@name` resolves to it or `fail("unknown capability: name")`. `caps()` returns the names in the table. Any capability can be a pipe stage (`x |> @print`); the piped value is its first argument, so this suits capabilities that take their data first.

Contract: declared arity set (e.g. `@shell` 1--2); evaluated values; returns value or failure; no panic/hang/mutation. A failure means failure; `nil` means absence. Host imposes wall-clock timeouts.

Terms used below and in the CLI:

- **Grant**: an allow entry for a capability name and (when the capability is scoped) a scope, written in a profile, a caps file, `--caps`, or a `#: needs` header. A grant is a request; resolution intersects and narrows grants into the table.
- **Table entry**: a capability function present in the resolved table. `caps()` returns the grantable table entry names, sorted; `slopp caps` prints the resolved capability table with scopes, including derived operations enabled by the current grants. An `@name` call resolves to a table entry, or to a derived operation whose prerequisite grants the table holds.
- **Derived operation**: a host function that rides on an existing grant instead of being a grantable table entry. It is enabled by its prerequisite grants, is never in `caps()`, and is never granted or denied by its own name: `@fs.open` (`fs.load` / `fs.save`), `@fs.patch` (`fs.save`), `@fs.copy` (`fs.load` + `fs.save`), `@fs.hash` (`fs.load`), `@http.open` / `@http.download` (`http.request`, plus `fs.save` for download), and `@proc.start` (`shell` or `exec:<program>`). A missing prerequisite fails when the operation is called.
- **Handle operation**: a function on a handle created by a capability (`@stream.read`, `@proc.wait`, `@http.stop`, `@db.query`, `@ws.send`, `@store.get`, ...). It is never a table entry and needs no grant; it belongs to the family that created the handle.

Effect, determinism, repeat and given invariants for every capability are pinned in [spec/caps/00-model.md](spec/caps/00-model.md).

Core capabilities (the ones the language's own rules depend on):

| Capability | Args | Returns | Scope | Default |
| --- | --- | --- | --- | --- |
| `@print` | 1--2 | `nil` | none | `safe` |
| `@import` | 1--2 | value | core: `std:` modules and modules the runner supplies by path (no filesystem required); optional `host:import`: directory (required) for filesystem relative/file paths, bare names from the import root, and remote `gh:`/`git:` imports; modules cached by `(path, table)`; cycles are failures; imported code gets the importer's table unless one is passed | `import:std:` in `safe`; `import:.` in `shell` |
| `@exit` | 0--1 | (host-level stop) | none | opt-in |

The core pure capabilities are `@json.*`, `@bytes.*`, `@base64.*` and `@hash.*` (`spec/caps/pure.md`); the rest of that file is the optional pure families `yaml`, `regex`, `math` and `time`.

### File header: `#: needs`

A *directive* is a line whose first non-blank characters are `#:` (outside a string literal). A file's *header* is its leading region: an optional shebang on line 1, then any mix of blank lines, `#` comments and directives, ending at the first line that is none of these. The only directive allowed in a script or module is `#: needs <list>`, where `<list>` is `nothing` or a comma-separated list of grants in the `--caps` grammar (§9). Several `needs` lines combine as a union; repeating a name is allowed. `nothing` must stand alone and can't be combined with another `needs` line. Before the program runs, each of these is an error: a directive after the header, an unknown directive name, or a test-runner directive (`CONFORMANCE.md`) outside the conformance runner.

A grant in a header covers a requested one when its scope includes the requested scope; `shell` covers every `exec:<program>`. Scopes in a header resolve like the matching command-line grant: `fs` and `db` folder scopes resolve against the current directory (the same as `--caps` and calls); `import` scopes resolve against the folder of the file that holds the header (`-e` source and the REPL: the current directory). A scope does not have to exist when it is granted; paths are checked when used.

Let *G* be the table a file is given: for the entry script, the resolved grants (§9); for `@import(path)`, the importer's table; for `@import(path, table)`, `table`. `@eval` source is code, not a file, and has no header.

If the file has a header *H*:

- every grant in *H* must be covered by *G*;
- the file then runs with **G ∩ (H ∪ core)**: for each grant in *H* it keeps *G*'s table entry at the narrower scope; core table entries already present in *G* pass through unchanged. The header never adds an entry *G* lacks.

If a grant isn't covered: for the entry script it stops before running with an error listing the missing grants; for an import it is a failure, which is the `@import` call's result.

Without a header, a file runs with *G*. A remote import (`gh:`, `git:`) without an explicit table is capped to the `safe` profile: a headerless remote module gets *G* intersected with `safe`, and a remote module with a header gets that capped table narrowed by the header (so a remote `#: needs shell` fails unless the importer passes an explicit table). An explicit table passed to a remote import bypasses the `safe` cap, but the module's header still narrows it.

Core capabilities are provided by every conforming implementation, but they are still table entries: their availability follows *G* (a `none` profile or `@import(path, {})` has none). Core entries already in *G* are unaffected by a header and need not be listed; listing one is allowed and has no effect. `#: needs nothing` means *H* is empty: it removes every non-core grant and leaves only the core entries *G* already has.

### Tiers: the core and optional families

A conforming implementation provides the core and may provide optional capability families. The core is mandatory:

- the language and its builtins (§1--§7), including `caps()`;
- `@print`, `@import` for `std:` modules and for modules its runner/host supplies, and `@exit`;
- the pure families `json` (`@json.*`), `bytes` (`@bytes.*`), `base64` (`@base64.*`) and `hash` (`@hash.*`), in `spec/caps/pure.md`;
- the `std:` modules `std:collections`, `std:strings`, `std:path`, `std:csv`, `std:cli`, `std:query` and `std:test` — the last without the `matches` matcher, which needs the `regex` family.

Everything else a host can provide is an optional family, named by its namespace (the table below). An implementation declares the families it provides as its **claims**, a bare list of the optional tokens it provides: `fs http proc` (subfeatures such as `http.serve` or `proc.sh` when it has only those; a build with no optional family claims nothing). Core is implicit. The conformance suite decides which tests apply from the claims and each test's requirement tokens (`CONFORMANCE.md` §1a: families, subfeatures and the host features below); the `--conformance` runner skips a test whose required family, subfeature or host feature is outside the claim.

| Tier | Family | Capabilities | Subfeatures | File |
| --- | --- | --- | --- | --- |
| core | (language, builtins, `caps()`) | — | — | `SPEC.md` |
| core | — | `@print`, `@import`, `@exit` | — | §8 above |
| core | `json`, `bytes`, `base64`, `hash` | `@json.*`, `@bytes.*`, `@base64.*`, `@hash.*` | — | `spec/caps/pure.md` |
| optional | `yaml` | `@yaml.*` | — | `spec/caps/pure.md` |
| optional | `regex` | `@regex.*`; `matches` in `std:test` | — | `spec/caps/pure.md` |
| optional | `math` | `@math.*` | — | `spec/caps/pure.md` |
| optional | `time` | `@time.*` | — | `spec/caps/pure.md` |
| optional | `random` | `@random`, `@random.seeded`, `@random.next` | — | `spec/caps/random.md` |
| optional | `fs` | `@fs.*`, `@stream.*` on handles from `@fs.open`, `std:lines` | — | `spec/caps/fs.md` |
| optional | `http` | `@http.request`, `@http.open`, `@http.download`, `std:fetch` | `http.serve` | `spec/caps/http.md`, `spec/caps/serve.md` |
| optional | `ws` | `@ws.connect`, `@ws.room`, `@ws.*` operations | — | `spec/caps/ws.md` |
| optional | `net` | `@net.connect` | — | `spec/caps/net.md`, `spec/caps/network.md` |
| optional | `db` | `@db.open`, `@db.query`, `@db.exec`, `@db.transaction`, `@db.close` | — | `spec/caps/db.md` |
| optional | `store` | `@store`, `@store.default`, `@store.*` operations | — | `spec/caps/store.md` |
| optional | `proc` | `@shell`, `@proc.*`, `@proc.stdout`/`stderr`/`stdin` pipes | `proc.sh` | `spec/caps/proc.md` |
| optional | `system` | `@args`, `@script`, `@input`, `@env`, `@sleep`, `@now`, `@uuid` | — | `spec/caps/system.md` |
| optional | `tasks` | `@timeout`, `@parallel` | — | §6 |
| optional | `meta` | `@meta.*` | — | §8 below |
| optional | `debug` | `@debug.*` | — | §8 below |
| optional | `eval` | `@eval` | — | `spec/caps/system.md` |
| optional | (standard modules) | `std:fetch` (`http`), `std:lines` (`fs`), `std:router` (`http.serve`) | — | `spec/std/<name>.md` |

Experimental families and features: `ws`, `db`, `net`, the `http.serve` subfeature (`@http.serve`, `@http.stop`, `@http.address`, `std:router`) and the `debug` family are experimental — their APIs may change before the language's first stable release; they are provided and tested where claimed, but are not part of the stable surface. Remote imports (`import:gh:`, `import:git:` and `slopp.lock`) are also experimental.

Subfeatures: `http.serve` is the server part of the `http` family (`@http.serve`, `@http.stop`, `@http.address`, `std:router`; `spec/caps/serve.md`), and `proc.sh` is the POSIX shell command language part of `proc` (`spec/caps/proc.md`). A claim for a family covers its subfeatures (`http` covers `http.serve`, `proc` covers `proc.sh`), and a subfeature can also be claimed alone. `proc.sh` is what the `shell` grant and the string form of `@shell` need: without it, a `shell` grant is rejected at startup as for an absent family, and `@shell` still runs argv lists with `exec:<program>` grants. A build may lack a subfeature (a client-only `http`, a `proc` without a POSIX `sh`); grants and calls that need the missing subfeature then behave as for an absent family below. Handle operations (for example `@random.next`, `@store.get`, `@ws.send`, `@db.query`, `@proc.wait`, `@http.stop`, `@stream.read`) are never in a table and need no grant: they belong to the family that created the handle. `@stream.*` operations belong to whichever family creates the stream (`fs`, `net`, `proc`, `http`). Each family's file has its table rows, rules, error messages and conformance tests.

Absent families behave predictably:

- A profile quietly drops what the implementation does not provide: names a profile lists that belong to an absent family or subfeature are left out of the resolved table, with no error and no warning (§9).
- A grant through `--caps` or a caps file naming a capability of an absent family or subfeature is a startup error (exit 2): `slopp: --caps: yaml.parse is not available (this implementation does not provide the yaml family)`. A caps-file line is refused the same way, prefixed by its source. `--no-caps` for an absent family is not an error.
- A call to a capability of an absent family fails like any other unknown name, `unknown capability: <name>`, because the name is not in the table. An absent family's standard modules are absent with it: importing one fails as for an unknown module (`no such std module: fetch`) — `std:fetch` with `http`, `std:router` with `http.serve`, `std:lines` with `fs` — and `std:test` lacks the `matches` matcher without `regex`.
- The conformance suite skips the tests of a family, subfeature or host feature outside the claims (§12).

-   `@fs.*`/`@http.request`/`@env`/`@import`  require a scope; scopes on no-scope capabilities are startup errors.

-   `@import(path)` gives the module the importer's whole table: local code is trusted unless you say otherwise. `@import(path, table)` passes exactly `table`: either a record mapping names to function values, or a list of capability names resolved against the importer's current table (`caps()` passes the whole current table; a subset list like `["print", "fs.load"]` passes those entries; `[]` equals `{}`). A list entry must be a table entry the importer holds; an unheld name, an unknown name, or a derived operation named on its own is a failure. A script can only pass capabilities it holds, so passing a table narrows. `--import-caps=all|safe|none` (`spec/host/cli.md`) changes the default: `safe` passes only the importer's capabilities that belong to the `safe` profile, `none` an empty table. `@eval(src)` always defaults to an empty table, whatever the flag: it runs strings, often built from data. `@eval(src, table)` accepts the same record or list.

-   Paths: `std:<name>` loads a standard-library module built in or supplied by the runner, never from disk (scope `import:std:`). A bare name (no `/`, no `.`) loads `<root>/<name>.slopp` from the import root (`--import-root`, `spec/host/cli.md`); with no root set → failure "no import root: use --import-root=dir, or write ./name.slopp". Every other path is relative to the importing file (`-e` and the REPL: the current directory). Bind-all's pre-run read uses the same lookup. Importing `std:` modules and modules supplied by the runner/host by path is the mandatory core part of `@import` (no real filesystem is required); importing files relative to the script, bare names from `--import-root` (`import:<dir>`, `--import-root`) and remote sources (`import:gh:`, `import:git:`, `spec/host/cli.md`) are the optional `host:import` host feature (§8).

-   `@import` cache comparison: two tables are equal if the names match and each capability is the same function value. A cached module is run again when its file has changed since it was cached (modification time or size), so a REPL session picks up edits.

-   `@exit(code)` is a host-level stop, not a process exit: the script sees nothing (it stops immediately); the host sees a distinguished exit result carrying the code; the CLI exits with it; an embedding host decides. The call stack is preserved for diagnostics; pending failures abandoned. `@exit()` stops with code 0. Only a call stops the script: bare `@exit` is the function value, and binding it (`stop = @exit`) is fine. `@exit(fail("x"))` returns the failure (the argument short-circuits per the failure rule); it stops the script only if the failure reaches top level; a binding or `otherwise!` can absorb it.

-   `@meta.*` (the optional `meta` family, §8 tiers; read-only): `@meta.type(v)` → `"number" "string" "bool" "nil" "list" "record" "function" "failure" "handle" "bytes"`, and it receives failures like the type predicates; `@meta.frames()` → the call stack as `[{function, line, col}, ...]`, index 0 the current frame, through to the top-level frame `{function: "<top>", line, col}` last (user functions and lambdas in between; builtins have no frames); at top level `frames()` has just the `<top>` frame; `@meta.current_frame()` = `frames()[0]`; `@meta.caller_frame()` = `frames()[1]` (a function called from the top level sees `<top>` there; at the top level it is a failure); `@meta.bindings()` → the names in scope where the call is written (lexical, as the pre-run check sees them, so names bound later in the same scope are included; builtins excluded), sorted; reading a name that isn't defined yet with `@meta.value` gives the usual "used before defined" failure; `@meta.value(name)` → a visible binding's value (unknown → failure); `@meta.source(name)` → the source text of an `=` binding's right-hand side (bind-all names: their source in the module; parameters, destructured names, builtins → "no source for x"); `@meta.defined?(name)` → boolean.

-   `@debug.*` (the optional `debug` family, §8 tiers): `pause()` pauses the script and hands control to the host (the CLI opens the debug prompt, `spec/host/cli.md`; an embedding host decides); `breakpoint(line)` registers a line in the file where it's written, and each later arrival at that line pauses like `pause()`; `value(name, depth = 0)`, `bindings(depth = 0)`, `source(name, depth = 0)` read any frame, `depth` being the index into `@meta.frames()` (past the stack → failure; depth 0 = the `@meta` answer).

-   `@print(x[, {stderr, newline, bytes}])` writes `toString(x)` to stdout (or stderr with `stderr: true`), with a newline unless `newline: false`, and returns `nil`. Output channels are not part of the state compared for rerun-safety, but `@print` is still an effect: a function that prints is not pure. `bytes` is `"hex"`, `"base64"` or `"none"` and controls how bytes values inside `x` are shown (default `"none"`, i.e. hidden).

-   Standard library: `@import("std:<name>")`. The modules are plain Slopp, built in or otherwise supplied by the runner; they use only the language and the capabilities they inherit (no wrapper modules: a host-backed function is called directly as a capability). The core modules are `std:cli`, `std:collections`, `std:csv`, `std:path`, `std:query`, `std:strings` and `std:test`, each specified in `spec/std/<name>.md`; `std:test` holds the matchers for `expect`, except `matches`, which needs the `regex` family. Three modules belong to optional families and exist only where the family or subfeature is claimed: `std:fetch` wraps `@http.request` (`http`; it works only where the script holds `http.request`, and its coverage is in host tests), `std:lines` streams a read stream (`fs`; `spec/std/lines.md`, test `28_lines_fold`), and `std:router` (`http.serve`; `spec/caps/serve.md`). The module's Slopp source is its reference implementation (in this repository, `impl/slopp/std/<name>.slopp`). `collections` and `strings` export no builtin's name and are meant for bind-all (`{ ... } = @import("std:collections")`); the others are used as records (`path = @import("std:path")`, `path.join(...)`) and may reuse builtin names.

-   Filesystem options and aliases: `@fs.load(path[, {raw, offset, length}])` reads text, or bytes with `raw: true` (`offset`/`length` select a byte range and need `raw`; past EOF is a short read). `@fs.save(path, text[, {append, mkdir}])` writes atomically by default; `append: true` appends in place and `mkdir: true` creates missing folders. `@fs.temp` is a callable alias for `@fs.tempdir`; both come from the `fs.temp` grant. See `spec/caps/fs.md`.

-   Streams: `@fs.open(path[, {mode}])` returns a `<stream n>` handle (kind `stream`), one direction: `mode` is `"read"` (the default), `"write"` or `"append"`; a mode that is not one of these is a failure. There is no seek. Stream operations are handle operations and need no grant (holding the handle is the permission; the path was checked when opened):
    - `@stream.read(s[, {max}])` → bytes: next chunk; `max` defaults to 1 MiB and is capped at 16 MiB; a short read is normal; empty bytes means EOF; EOF is not sticky on files.
    - `@stream.write(s, b)` → nil: writes all of `b` or fails.
    - `@stream.close(s)` → nil: idempotent; for a `write` stream this commits the temp file (fsync, then rename over the target); for `append` and `read` it closes.
    - `@stream.discard(s)` → nil: drops a write stream's temp or closes a reader; idempotent; the explicit way to abandon. A pipe can't be discarded (`@stream.close(s)` sends EOF); socket `discard(output)` is refused.
    - `@stream.copy(src, dst[, {length}])` → `{bytes}`: host-side copy from a read stream to a write stream; optional `length` bounds the copy.
    - `write` mode writes a hidden temp file in the target's folder; until `@stream.close` the target is untouched. GC, failure or script end discards the temp; an unclosed write stream when the script would otherwise end successfully fails the run (`stream to … was not closed; the file was not written`). Unclosed readers close silently. `append` writes in place. Wrong direction, use after close and opening the 257th stream are failures. Moving ownership to a process (`@proc.start` `stdin`/`stdout`/`stderr`), `@http.open` or `@http.request` spends the stream: later use fails `<stream N> was given to <owner>` (see `spec/caps/proc.md` and `spec/caps/http.md`). Clean EOF returns empty bytes; a file's EOF is not sticky, while pipe, socket and HTTP-body EOF are permanent (later reads return empty bytes); only closing/discarding, a stall or a truncation make later reads fail. See `spec/caps/fs.md`, `spec/caps/proc.md` and `spec/caps/net.md` for how streams are created and passed.

Host features are not family capabilities: the command line, the REPL, the formatter and file/remote imports are optional host features specified in `spec/host/` (`spec/host/cli.md`, `spec/host/fmt.md`, `spec/host/runner.md`). `host:import` covers filesystem-backed relative/file imports, bare-root resolution, remote `gh:`/`git:` imports and `slopp.lock`; core `@import` needs only `std:` modules and modules the runner supplies by path. An implementation may be core-only through an embedding API or expose a CLI with fewer commands; the host features it provides are declared with its claims (`host:cli`, `host:repl`, `host:fmt`, `host:import`).

* * * * *

9\. Profiles and resolution
---------------------------

Profiles (`--profile=<none|safe|sandbox|shell>`; without the flag, the default profile fixed when the binary is built: `safe` for a plain build, `shell` for the official installer):

-   `none`: no capabilities (tests, embedding).

-   `safe`: the baseline grant profile that touches nothing outside the script: `print`, `args`, `input`, `script`, `json.*`, `yaml.*`, `regex.*`, `base64.*`, `hash.*`, `bytes.*`, `math.*`, `time.*`, `meta.*`, `random.seeded`, `store`, `store.default`, `ws.room`, `import:std:`. It is a grant profile, not a purity promise: `time.*` with `{local: true}` reads the host timezone and `store` TTL/`@store.cached` TTL read the clock, so the same script and input give the same output only when those options are not used. Not `random`, `now`, `timeout` or `parallel` (their results or ordering differ between runs).

-   `sandbox`: `safe`, plus `fs.load` on the current directory, `timeout` and `parallel`.

-   `shell`: `sandbox`, plus `shell`, `eval`, `fs.temp`, `import` on the current directory, and `import:git:` (git packages). No `http.request` (the user adds `--caps=http.request:host` explicitly) and no `http.serve`.

A profile is a list of capability names, not a guarantee that they exist: names belonging to a family or subfeature this implementation does not provide are dropped quietly from the resolved table (§8), with no error and no warning.

Resolution: profile → caps files (order) → `--caps` → `--no-caps`. Within a file, lines in order. `--no-caps` always wins. `remove(N)` deletes; `remove(N,S)` removes one scope. Removal works by prefix: `--no-caps=random` (or `deny random`) removes `random` and every `random.*`; matching is on dot boundaries; a prefix naming no capability at all is a startup error, while denying a family the implementation does not provide is not. A grant through `--caps` or a caps file naming a capability of an absent family or subfeature is a startup error (§8). Grants are exact names; the only implied coverage is: `shell` covers every `exec:<program>`; `fs.temp` enables `fs.load`, `fs.save`, `fs.delete` and `fs.tempdir` inside temp folders; `--import-root` grants `import:<dir>`; and derived operations ride on their prerequisite grants rather than being separate grants. Handle operations (`random.next`) are never in a table: granting or denying one is a startup error. `fs.save`, `fs.list`, `fs.delete`, `fs.glob`, `fs.walk`, `env`, `http.request`, `now`, `random`, `uuid`, `sleep`, `exit` and `debug.*` are in no profile. `slopp caps --file` prints the resolved table.

Shebang: `#!` is a comment; shebang-run script has the same capabilities as `slopp script.slopp`. Only CLI flags grant; only the invoker types them. Scripts shebang to `slopp`, not wrappers. Trade-off: every script you run without flags, shebang scripts included, gets the default profile. With the installer's `shell` default that includes running shell commands; installing with `SLOPP_PROFILE=sandbox` (or `none`) makes the default stricter. Documentation states this for every installer.

Bad input: scope on a no-scope cap → startup error; missing scope on a scoped cap → startup error; unknown flag → usage + non-zero; caps-file parse error → startup error; a grant naming a family or subfeature this implementation does not provide → startup error (§8).

The command line, the REPL, the debug prompt, remote imports (`gh:`, `git:`), `slopp.lock`, `--locked`, `slopp tree`, `slopp update` and the other host behaviour are in `spec/host/cli.md`.

* * * * *

10\. Diagnostics
----------------

-   Static pre-pass: a name is visible throughout its scope (recursion and forward references work); reading a name before it's defined is a runtime "used before defined" error; unknown names and wrong argument counts to known functions (holes count as arguments) are hard errors; the `!` binding rule: a `!` function value must bind to a `!` name; a non-`!` value must not bind to a `!` name; mismatch is a hard error with a teaching message suggesting the lambda form. `?` is a naming convention, not enforced. An unused `=` binding whose RHS evaluates a call is a hard error (a failure there would be silently ignored); lambdas, pure partials, destructuring/bind-all, REPL/debug-prompt entries and literal `@meta.value`/`@meta.source`/`@meta.defined?`/`@debug.value`/`@debug.source` name lookups are exempt. A non-final expression statement must be a call, an `if`, or a `return`/`fail` guard; any other expression's value would be discarded, so it is a hard error (the final expression of a block/module/function is exempt; REPL/debug-prompt entries are exempt).

-   Shape-naming errors: "expected a record with `total`, got a list".

-   Arity errors name both sides: "map called add with 1 argument, but it needs 2." Ranges are named as ranges: "add needs 1 or 2 arguments, got 3", "f needs 1 to 3 arguments, got 0".

-   Defaults: "defaults must be trailing"; "a default may not call a `!` function; write the call in the body instead".

-   Spread and splat: "cannot spread a list into a record", "cannot splat a non-list", "spread needs a value: write {...r}"; splat arity is checked on the unpacked count.

-   Bind-all: "bind-all needs @import with a literal path"; ambiguity is reported where the name is used, with the one-line fix.

-   Shorthand fields are name uses: an unknown name is an error.

-   Positions (`set` on a list, `insert`, `remove_at`): "insert: index 4 is out of range for a list of 3 items (0 to 3)"; "remove_at: index 0 is out of range for an empty list"; "set: negative index -1; Slopp counts from 0"; a non-whole position → the whole-number failure.

-   Indexing: "index 5 is out of range for a list of 3 items"; "negative index -1; Slopp counts from 0, and last(xs) gives the last item"; "a list index is a whole number, got a string"; "a record key is text, got a number"; "text can't be indexed; use slice(s, i, i + 1) for one character"; parse errors for a spaced `xs [0]`, `xs[]`, slices and assignment through an index or a field, each naming what to write instead.

-   Handles and tasks: "a handle has no fields; call its operations as capabilities, e.g. @random.next(s)"; "json.encode: cannot encode a handle"; "timed out after 2s"; "timeout needs a positive number of seconds"; "timeout needs a function that takes no arguments"; "a store can't hold functions"; "the default store can't be configured; make your own with @store({...})"; "parallel needs a list of functions, got a record"; "parallel: item 2 is a number, not a function that takes no arguments"; "parallel needs max as a positive whole number or nil"; "random.next needs no grant: holding the handle is the permission" (startup error for `--caps=random.next`). Each capability family lists its own messages in its file.

-   Imports: "no import root: use --import-root=dir, or write ./name.slopp".

-   List destructuring: "destructuring needs at least N items, got M"; "destructuring needs a list, got …"; "patterns can't be nested; destructure in two steps"; "...rest needs a name".
-   Pattern parameters: "parameter a appears twice"; "{ ... } can't be a parameter"; "a ! function receives failures, so its parameters can't be patterns".

Not a type system, not a linter, not a static shape checker.

* * * * *

11\. Performance requirement
----------------------------

Not a performance language; O(n²) is unacceptable; O(log n) per operation is acceptable; O(n) per `append`/`set` in a fold is not. Lists and records must not be quadratic on the idiomatic operations (`append`, `set` in a fold). The implementation chooses the backing structure (persistent vector for lists, persistent ordered map for records); the requirement is behavioral, not structural. No dual representations; no O(1) that requires a new visible type.

* * * * *

12\. Conformance suite
----------------------

Conformance is defined by the portable `.slopp` / `.expected` / `.error` tests
embedded in `CONFORMANCE.md` and `spec/**`, and by the runner contract in
`CONFORMANCE.md`. A conforming implementation passes every applicable test.
Which tests apply is decided by the implementation's claims (§8): the core
tests are mandatory for every implementation, and a test whose requirements
name an optional family, a subfeature or a host feature outside the claims is
skipped and reported as skipped (the requirement tokens are defined in `CONFORMANCE.md` §1a). A test may be skipped
only for a family, subfeature or host feature the implementation does not
claim.

The suite covers syntax, infix/interpolation/holes, the failure rule, binding
rules, pipes, newlines, edge cases, number display, imports, exit behaviour,
capability families, file/stdlib behavior, diagnostics, REPL and host
contracts as specified in those documents. Tests are extracted mechanically
from the spec files; generated copies are artifacts, not independent
definitions.

Where prose and a test disagree, the explicit normative prose wins and the
test must be fixed; where prose is silent or ambiguous, the test defines the
expected behavior until the prose is clarified. Behavior covered by neither is
not defined.

13\. Definition of done
-----------------------

A conforming implementation:

- passes all applicable portable conformance tests, with no panic/crash;
- implements the core (§8): the language and builtins, `@print`, `@import` for
  `std:` and runner sources, `@exit`, `caps()`, `@json.*`, `@bytes.*`,
  `@base64.*`, `@hash.*`, the core `std:` modules, profiles and diagnostics;
- provides the optional families, subfeatures and host features it claims and
  declares its claims as a bare token list, e.g. `fs http proc` (§8); reports
  an absent family predictably — profiles drop it quietly, a `--caps` or
  caps-file grant naming it is a startup error, a call fails as unknown — and
  fails predictably for unsupported platform operations;
- renders errors with the specified message/location/stack information;
- supports the host CLI/host contract in `spec/host/cli.md` when it exposes a
  CLI; the CLI, REPL, formatter and file/remote imports are optional host
  features (`spec/host/`).

Reference-implementation acceptance checks (build/vet, host-embedding tests,
concurrency/race tests, pty/terminal checks, exact reference tooling) are
non-normative and live in `reference/GO.md` and the reference implementation's
tests, not in the language definition.

14\. Reference implementation
-----------------------------

The reference implementation and its platform/runtime details are
described in `reference/GO.md`. That document is non-normative: where it
differs from this specification or `spec/`, the definition wins. Other
implementations may make different choices where this specification leaves
behavior implementation-defined.

15\. Extensions
----------------

Features not specified here are not part of the language. Deferred and
rejected design work is maintained outside the normative definition.
