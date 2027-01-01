Slopp spec --- Shared network policy
====================================

Part of the Slopp spec (`../../SPEC.md`); `http.request`, `ws.connect`,
`http.serve` and `net.connect` link here rather than restating these rules.

Network grants share one scope grammar: `host` is a DNS name, an IPv4 literal,
`[IPv6]`, or `*`; `port` is a number or `*`. `http.request:<host>[:<port>]`
and `ws.connect:<host>[:<port>]` use the original grammar (ports 80/443 are
implied when omitted). `http.serve:<port>` binds loopback;
`http.serve:<addr>:<port>` binds that address, where `0.0.0.0` or `[::]`
means external; port `0` means any free port.

`net.connect:<host>:<port>` requires exact host and explicit port (see
`net.md`). The rest of `net.*` and `@net` (including
`net.serve:[<addr>:]<port>`) are reserved and not implemented.
`--caps=net.serve:...` or another reserved `net.*` name fails with
"reserved and not implemented yet". `*` hosts and ports are reserved: every
grant must name its host, and a wildcard scope is rejected as reserved for a
later version.

Private-address rule: loopback (127.0.0.0/8, ::1), private (10/8, 172.16/12,
192.168/16, fc00::/7), carrier-grade NAT (100.64/10), link-local
(169.254/16, including 169.254.169.254, and fe80::/10), unspecified,
multicast and broadcast addresses are reachable only through a grant that
names that exact address or hostname with an explicit port. An implied port
(for example `http.request:api.example.com` meaning 80/443) does not permit a
private address; write `http.request:api.example.com:8080`. A wildcard never
covers them. Names are resolved once; mixed public/private answers are
refused; the checked address is the one connected to.

Redirects follow the same rules per hop: at most 10 hops; each target is
checked against the grant; https -> http is refused; a redirect to a private
address is not followed unless the same exact-host/explicit-port rule holds.
301, 302 and 303 turn a non-GET/HEAD request into GET and drop the body (a GET
or HEAD stays as it is); 307 and 308 preserve the method and body. A body
that is a stream handle cannot be replayed: on a 307 or 308 the redirect is
not followed and the 3xx response is returned as it is (for `@http.open` its
body is readable as usual; for `@http.request` its body is returned buffered).
Redirects never carry `Authorization` or `Cookie` headers to a different host;
on the same host they are kept. There is no proxy and no cookie jar: cookies
are never stored or sent automatically, and only a script's own `Cookie`
header is sent. TLS certificates are always verified.
Sensitive URL query values (token, key, secret, sig, signature, password,
auth) and URL userinfo are redacted as `***` in failure messages.

Conformance tests for each family live in that family's spec file; they apply
according to the families the implementation claims (`SPEC.md` §8,
`CONFORMANCE.md` §1a).

Scope validation is checked at startup, before any script runs, and needs no
server (`30a`--`30c`); `@net.connect` tests are in `net.md`.

#### `30a_net_scope_wildcard.slopp`
```elixir
#: caps http.request:*
@print("not reached")
```

#### `30a_net_scope_wildcard.error`
```text
exit: 2
slopp: --caps: wildcard scopes are reserved for a later version
```

#### `30b_net_reserved_name.slopp`
```elixir
#: caps net.serve:8080
@print("not reached")
```

#### `30b_net_reserved_name.error`
```text
exit: 2
slopp: --caps: net.serve is reserved and not implemented yet
```

#### `30c_net_connect_explicit_port.slopp`
```elixir
#: caps net.connect:example.com
@print("not reached")
```

#### `30c_net_connect_explicit_port.error`
```text
exit: 2
slopp: --caps: net.connect:example.com needs an explicit port
```

What it checks: a wildcard scope is rejected as reserved, a reserved `net.*`
grant is rejected as not implemented yet, and `net.connect` needs an explicit
port in its grant.
