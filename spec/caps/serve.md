Slopp spec --- Serving: `http.serve`, `std:router`
=================================================

Part of the Slopp spec (`../../SPEC.md`): the capability mechanism, grants, profiles and handles are defined there (§5, §8, §9). `http.serve` is a subfeature of the optional `http` family (`SPEC.md` §8 tiers): it covers `@http.serve`, `@http.stop`, `@http.address` and `std:router` (reference implementation `impl/slopp/std/router.slopp`). A build that does not claim the subfeature rejects the `http.serve:<port>` grant at startup as for an absent family.

| Capability | Args | Returns | Scope | Default |
| --- | --- | --- | --- | --- |
| `@http.serve` | 2--3 | handle `<server n>` | `http.serve:<port>` or `http.serve:<address>:<port>` (required) | opt-in |
| `@http.stop` / `@http.address` | 1 | `nil` / `"127.0.0.1:8080"` | none (handle operations) | always |

Serving: `@http.serve(port, handler, options = {})` starts an HTTP server and returns a handle (`<server 1>`) at once. It needs the grant `http.serve:<port>`, which listens on localhost (127.0.0.1) only, or `http.serve:<address>:<port>` (`http.serve:0.0.0.0:8080` for every interface, as containers need); the script passes only the port, and the grant for that port decides the address. Port `0` (grant `http.serve:0`) takes any free port. `http.serve` is in no profile. On start the runtime writes to stderr `serving http://127.0.0.1:8080 (this computer only; to accept other computers, grant http.serve:0.0.0.0:8080); Ctrl-C to stop`. `@http.address(server)` is the address actually listened on (`"127.0.0.1:8080"`); `@http.stop(server)` stops accepting requests, lets those in flight finish for up to 10 seconds, then cancels them; it returns `nil` at once, stopping twice does nothing, and `@http.address` of a stopped server is a failure "server 1 is stopped". When the script's last line finishes, the program keeps running while any server runs; it ends when the last one is stopped, or on Ctrl-C, which stops every server the same way (exit code 130; a second Ctrl-C quits at once).

-   `handler` is a function taking the request, or `{http: f, ws: {"/path": {open, message, close}}}` (either part may be left out; see `ws.md`). Each request runs `handler(req)` as its own task, with its own step and depth budgets, under a time limit, without the debugger.
-   The request: `{id, method, path, query, raw_query, headers, body, remote, params}`. `id` numbers requests from `"r1"`; `method` is uppercase; `path` is decoded, without the query; `query` is parsed by `std:query`'s rules; `raw_query` is the text after `?` or `""`; `headers` has lowercase names, sorted, repeated headers joined with `, ` (cookies stay raw in `headers.cookie`), and includes `host`; `body` is text; `remote` is the client's `host:port`; `params` is `{}` (routing fills it). No automatic JSON: `@json.parse(req.body)`.
-   The response: text (a 200), or a record with any of `status` (a whole number 100–599; default 200), `headers` (a record of text) and `body` (text; default `""`). `content-type` defaults to `text/plain; charset=utf-8`. Anything else, an unknown field, or a failure from the handler, is answered `500` with the body `internal server error`, and the message is logged to stderr: `[r3] 500 GET /boom: kaboom (at line 9, col 23)`. `@exit` inside a handler is a 500 too (logged "@exit can't end the program from a request; use @http.stop(server)"); a budget overrun is a 500 with its message.
-   Before the handler runs: a body over `max_body` → `413`; a body that isn't valid UTF-8 → `400`; more than `max_requests` requests at once → `503` "server busy". A handler running longer than `timeout` is cancelled and answered `503` "request timed out" (logged). Options: `max_body` (bytes, default 1,000,000), `timeout` (seconds, default 30), `max_requests` (default 100); bad values → failure "http.serve needs max_body as a positive whole number" (likewise each); unknown option → failure "http.serve: unknown option size (use max_body, timeout, max_requests)".
-   Output: while serving, each line a request's task prints (including from its `@parallel` items) starts with its id, `[r12] saving Ana`, and so do log lines; `--log=plain` turns the prefixes off. `@print` goes to stdout, the log to stderr. `--access-log` adds a log line per request: `[r12] GET /users/1 200 12ms`.
-   Routing: `std:router`'s `routes(table)` takes a record from route to handler and returns a handler. A route is `"METHOD /path"` or `"/path"` (any method). A segment `:name` matches one segment, given in `req.params.name`; a final `*` matches the rest (zero or more segments), given in `req.params.rest` joined with `/`. Empty segments are ignored (`/a//b/` is `/a/b`). Among the routes matching the path and method, the most specific wins, whatever their order: segment by segment, a fixed segment beats `:name`, which beats `*`. No route matching the path → `{status: 404, body: "not found"}`; routes matching the path but not the method → `{status: 405, headers: {allow: "GET, POST"}, body: "method not allowed"}`. The handler gets `{...req, params}`. `routes` fails for a malformed route ("routes: bad route \"get /x\"; write \"GET /path\" or \"/path\""), a `*` not last, a `:` without a name, a value that isn't a function, a WebSocket route with a method or a `:`/`*` segment ("routes: WebSocket route \"GET /chat\" needs a fixed path and no method, like \"/chat\""), and two routes with the same shape whose methods are equal or either is any ("routes: \"GET /u/:id\" and \"/u/:name\" overlap").

Error messages: "http.serve: port 8080 is not granted (grant http.serve:8080)"; "server 1 is stopped"; "a handler must return text or {status, headers, body}, got a list"; "routes: \"GET /u/:id\" and \"/u/:name\" overlap".

A host failure (for example a listen error) is pinned by the Slopp prefix and kind, not the OS wording: it starts with `http.serve: …` and states the kind; host tests and docs match that prefix and kind, never the raw OS text.

Conformance tests
-----------------

Same format as `../../CONFORMANCE.md`.

#### `25e_serve.slopp`
```elixir
#: caps http.serve:8080, store, json.parse, json.encode
#: requests fixtures/serve.http
router = @import("std:router")
visits = @store()
show = req -> {
  @print("showing {req.params.id}")
  "user {req.params.id}"
}
create = req -> {
  user = @json.parse(req.body)
  {status: 201, headers: {"content-type": "application/json"}, body: @json.encode({...user, id: 7})}
}
app = router.Routes({
  "GET /": req -> "home",
  "GET /users/:id": show,
  "GET /users/new": req -> "new user form",
  "POST /users": create,
  "/files/*": req -> "file {req.params.rest}",
  "GET /visits": req -> str(@store.update(visits, "n", n -> n + 1, 0)),
  "GET /echo": req -> @json.encode({
    method: req.method, path: req.path, query: req.query,
    agent: get(req.headers, "user-agent"), host: req.headers.host, remote: req.remote, id: req.id})
    + "\nraw query: " + req.raw_query,
  "GET /boom": req -> fail("kaboom"),
  "GET /list": req -> [1, 2],
  "GET /teapot": req -> {status: 418},
})
server = @http.serve(8080, app)
@print(server)
@print(@http.address(server))
@print(message!(@http.serve(9090, app)))
@print(message!(@http.serve(8080, 5)))
@print(message!(@http.serve(8080, app, {size: 1})))
@print(message!(server.port))
```

#### `25e_serve.expected`
```text
<server 1>
127.0.0.1:8080
http.serve: port 9090 is not granted (grant http.serve:9090)
http.serve needs a handler: a function that takes the request, got a number
http.serve: unknown option size (use max_body, timeout, max_requests)
server.port: a handle has no fields; call its operations as capabilities, e.g. @http.address(server)
> GET /
< 200
< content-type: text/plain; charset=utf-8
home
> GET /users/42
[r2] showing 42
< 200
< content-type: text/plain; charset=utf-8
user 42
> GET /users/new
< 200
< content-type: text/plain; charset=utf-8
new user form
> POST /users
< 201
< content-type: application/json
{"name":"Ana","id":7}
> GET /files/docs/a%20b.txt
< 200
< content-type: text/plain; charset=utf-8
file docs/a b.txt
> GET /visits
< 200
< content-type: text/plain; charset=utf-8
1
> GET /visits
< 200
< content-type: text/plain; charset=utf-8
2
> GET /echo?tag=a&tag=b&q=x+y
< 200
< content-type: text/plain; charset=utf-8
{"method":"GET","path":"/echo","query":{"tag":["a","b"],"q":"x y"},"agent":"conformance","host":"localhost","remote":"127.0.0.1:40000","id":"r8"}
raw query: tag=a&tag=b&q=x+y
> DELETE /users
< 405
< allow: POST
< content-type: text/plain; charset=utf-8
method not allowed
> GET /nowhere
< 404
< content-type: text/plain; charset=utf-8
not found
> GET /boom
< 500
< content-type: text/plain; charset=utf-8
internal server error
> GET /list
< 500
< content-type: text/plain; charset=utf-8
internal server error
> GET /teapot
< 418
< content-type: text/plain; charset=utf-8
```

What it checks: the server handle and its address (fixture mode opens no port, and reports the granted address); grant, handler and option errors; routing (fixed beats `:id`, `*` gets the rest, decoded), path parameters, 404 and 405 with `allow`; a JSON body in and out with a custom status and header; state across requests in a store; the request record (method, decoded path, query with a repeated name, raw query, lowercase headers, host, remote, id); request ids on printed lines; a failure and a non-response value become 500s; a status-only record has an empty body.

#### `fixtures/serve.http`
```text
GET /
---
GET /users/42
---
GET /users/new
---
POST /users
content-type: application/json

{"name": "Ana"}
---
GET /files/docs/a%20b.txt
---
GET /visits
---
GET /visits
---
GET /echo?tag=a&tag=b&q=x+y
user-agent: conformance
---
DELETE /users
---
GET /nowhere
---
GET /boom
---
GET /list
---
GET /teapot
```
