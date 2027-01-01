Slopp spec --- Network connections: `net.connect` (experimental)
================================================================

Part of the Slopp spec (`../../SPEC.md`); shared scope and private-address
rules are in `network.md`. This is the optional `net` family (`SPEC.md`
§8 tiers), experimental: no profile includes `net.connect`.

| Capability | Args | Returns | Scope | Default |
| --- | --- | --- | --- | --- |
| `@net.connect` | 2--3 | `{input, output, peer}` stream record | `net.connect:<host>:<port>` (exact host, explicit port) | opt-in |

`@net.connect(host, port, options = {})` opens a TCP connection (optionally
TLS) and returns a pair of stream handles: `input` (readable) and `output`
(writable), plus `peer` as the connected numeric address and port (`ip:port`
or `[v6]:port`).

Options: `timeout` (connect timeout in seconds, default 30), `stall` (read /
write inactivity timeout in seconds, default 60), `tls` (boolean, default
false). TLS is always verified against the host's trust roots; there is no
option to disable verification or skip the hostname check. The connection is
established once, with DNS resolved once and the checked address pinned.

Grant: `--caps=net.connect:<host>:<port>`; exact host and explicit port. No
profile includes it; no other network grant implies it and it implies none.
`host` may be a DNS name, IPv4 literal, `localhost`, or bracketed IPv6.
Missing grant fails with `net.connect: <host>:<port> is not granted; run with
--caps=net.connect:<host>:<port>`. Reserved wildcards/`net.*` names follow
`network.md`.

Private destinations follow the shared rule: an exact `net.connect` grant
permits a hostname that resolves privately; mixed public/private answers are
refused; the checked IP is the connection target.

Stream semantics: `input` is a read stream; `output` is a write stream.
`@stream.close(output)` half-closes the send side (TCP FIN or TLS
close_notify); `@stream.close(input)` stops reading; closing both closes the
connection. Script end closes socket streams quietly (nothing to commit).
`@stream.discard(output)` is refused. Socket streams cannot be handed to
`@proc.start` yet; use `@stream.copy`. Connection/TLS failures are failure
values; `peer` is reported only after a successful connection. A host failure
is pinned by its Slopp prefix and kind, not the operating system's or driver's
wording: it starts with `net.connect:` and states the kind (connecting timed
out, cannot resolve, refused the connection, TLS handshake timed out, TLS
failed with a certificate kind); host tests and docs match that prefix and
kind, never the raw resolver or TLS text.

`@net.serve` and other `@net.*` are reserved for post-draft; wildcard scopes
are rejected as reserved.

Conformance tests
-----------------

Same format as `../../CONFORMANCE.md`. No profile includes `net.connect`, so
calling it under the default profile fails as an unknown capability; a grant
for another host or port fails with the "is not granted" message. Both checks
stop before any DNS lookup or socket is opened, so they need no network.

#### `30d_net_connect_unavailable.slopp`
```elixir
#: families net
@print(failed?(@net.connect("example.com", 443)))
@print(message!(@net.connect("example.com", 443)))
```

#### `30d_net_connect_unavailable.expected`
```text
true
unknown capability: net.connect
```

#### `30e_net_connect_grant.slopp`
```elixir
#: families net
#: caps net.connect:other.example:443
@print(failed?(@net.connect("example.com", 443)))
@print(message!(@net.connect("example.com", 443)))
@print(failed?(@net.connect("example.com", 0)))
@print(failed?(@net.connect("", 443)))
```

#### `30e_net_connect_grant.expected`
```text
true
net.connect: example.com:443 is not granted; run with --caps=net.connect:example.com:443
true
true
```

What it checks: with no `net.connect` grant the capability is unknown; with a
grant for another host the call fails with the exact "is not granted" message
naming the grant to add; a bad port and an empty host fail before any
connection is attempted. Live connections and streams are covered by host tests (CONFORMANCE.md §5).
