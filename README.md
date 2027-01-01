# Slopp

A predictable, forward-flowing scripting language, reviewable by a nosy meatbag in one or two passes.

No mutable values, no reassigns, no classes, no exceptions, no ambient power, no static types, no `for`/`while`, no async, no macros.

Vibe-designed, vibe-coded, vibe-documented. Mysterious: no living being knows exactly how it works. Is an LLM writing this doc? Who knows.

```elixir
# @ = a capability: the host provides it and may withhold it
config = @fs.load("config.json") |> @json.parse

# an import gets your capability table unless you pass one; {} = no powers
strings = @import("std:strings", {})

# outside @ calls, the language only computes, no side effects
label = (name, role) -> {
  fail("missing name") if empty?(name)

  "{name} ({role})"
}

# each |> feeds the next call's first argument
names = config.users
  |> filter(u -> u.enabled)
  |> map(u -> label(u.name, u.role))

# `_` is a hole: a placeholder for an argument. get(_, "name") creates a new
# function waiting for that argument; functions are not curried.
config.users |> map(get(_, "name")) |> join(", ") |> @print

@print(strings.capitalize(join(names, ", ")))
@print(get_or(config, "subtitle", "no subtitle"))

# values are immutable: set returns a new record, leaving config untouched
quiet = set(config, "title", "quiet")
@print("{config.title} / {quiet.title}")

# if takes any number of condition ?> value arms, then a default
parse_count = s -> if(
  empty?(s) ?> fail("empty input"),
  s == "none" ?> 0,
  @json.parse(s).count,
)

@print(parse_count('{"count": 3}'))
@print(parse_count("none"))

# A failure is a value. Passing one to a call skips the call and returns it
# unchanged; functions ending in ! receive it and run normally.
@print(parse_count("") |> otherwise!(0))
@print(message!(parse_count("")))
```

With `config.json`:

```json
{"title": "demo", "users": [{"name": "ana", "role": "admin", "enabled": true}, {"name": "bob", "role": "user", "enabled": false}]}
```

```sh
slopp --profile=safe demo.slopp   # fails: unknown capability: fs.load
slopp demo.slopp                  # runs with the shell default
```

<details>
<summary>Output</summary>

```text
ana, bob
Ana (admin)
no subtitle
demo / quiet
3
0
0
empty input
```

</details>

Next: [Cheatsheet](docs/CHEATSHEET.md) · [Style guide](docs/STYLE.md)

## Install

Release binary (Linux/macOS, checksum-verified; same-origin checksum detects corrupt downloads, not a signed build; no Go needed):
```sh
curl -fsSL https://raw.githubusercontent.com/waifutech/slopp-lang/main/scripts/install.sh | sh
```

Windows: download the `slopp-windows-x86_64.zip` and `.sha256` assets from
[Releases](https://github.com/waifutech/slopp-lang/releases), verify the hash,
and put `slopp.exe` on `PATH`.

Source build (Go 1.22+):
```sh
git clone https://github.com/waifutech/slopp-lang; cd slopp-lang/impl/slopp; go install -ldflags '-X main.profile=shell' ./cmd/slopp
```

Building needs Go 1.22+; the `slopp` binary is standalone after that. Keep `$(go env GOPATH)/bin` on `PATH` (on Windows, `%USERPROFILE%\go\bin` by default).

The installer's default profile is `shell`: local and remote Slopp code runs with your user rights.

<sub>Remote packages themselves get only `safe` unless the script passes them a table, e.g. `@import("gh:owner/repo@v1", caps())` (your whole table; fine for a trusted quick run, narrow it otherwise). Build with `-X main.profile=safe` for a narrower default.</sub>

Reference: [Cheatsheet](docs/CHEATSHEET.md) · [Style guide](docs/STYLE.md) · [Built-ins](docs/BUILTINS.md) · [Capabilities](docs/CAPABILITIES.md) · [Stdlib](docs/STDLIB.md) · [CLI](docs/CLI.md) · [IO](docs/IO.md)

Normative: [SPEC.md](SPEC.md) · [spec/](spec/) · [CONFORMANCE.md](CONFORMANCE.md)

Agent guide: [AGENTS.md](AGENTS.md) · [Limits](LIMITS.md) · [Claims and evidence](CLAIMS.md)

`ws`, `db`, `net`, `http.serve`/`std:router`, `debug` and remote imports are experimental; their APIs may change.

<sub>MIT · 0.3.0-draft — breaking changes expected, never audited. Grants are a review aid, not a sandbox. No Windows processes yet.</sub>
