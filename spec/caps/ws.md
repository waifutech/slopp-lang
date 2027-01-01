Slopp spec --- WebSockets: `ws.*`
================================

Part of the Slopp spec (`../../SPEC.md`): the capability mechanism, grants, profiles and handles are defined there (§5, §8, §9). This is the optional `ws` family (`SPEC.md` §8 tiers); `ws.room` is in the `safe` profile, `ws.connect` is opt-in.

| Capability | Args | Returns | Scope | Default |
| --- | --- | --- | --- | --- |
| `@ws.connect` | 1--2 | handle `<ws n>` | exact host + port, as `http.request` (required); private IPs blocked | opt-in |
| `@ws.room` | 0 | handle `<room n>` | none | safe |
| `@ws.send` `.receive` `.close` `.join` `.leave` `.broadcast` `.members` | see below | | none (handle operations) | always |

-   WebSockets on the server: an entry `ws: {"/chat": {open, message, close}}` in the handler (or, with `std:router`, a route `"/chat": {ws: {open, message, close}}`, which makes `routes` return `{http, ws}`) accepts WebSocket connections on that exact path; a plain request there gets `426`. For each connection the runtime calls `open(conn)` or `open(conn, req)` (optional; default state `nil`), whose result is the first state; then, for each message in arrival order, `message(conn, msg, state)`, whose result is the next state (like `reduce`); and when the connection ends, `close(conn, state)` (optional). `message` is required. Each call is its own task with the server's `timeout` and a fresh budget, and the connection's request id. A call that fails or stops logs `[r4] WebSocket /chat: <message>`, closes the connection (status 1011), and still calls `close`. Wrong shapes fail when the server starts ("http.serve: message of WebSocket route /chat must be (conn, msg, state) -> state"; unknown field → "... has an unknown field x (use open, message, close)"). Messages over `max_body` close the connection; binary messages close it (logged; binary messages are not supported). Connections don't count toward `max_requests`. `@http.stop` closes every connection (1001 "server stopping"), whose `close` functions still run within the drain.
-   WebSocket operations (handle operations; `conn` is a `<ws n>` handle): `@ws.send(conn, text)` sends a text message (non-text → failure "ws.send needs text (use @json.encode for data), got a record"; not a connection → "@ws.send needs a connection from @ws.connect or a WebSocket route, got a room"); `@ws.close(conn)` closes it (twice does nothing); using a closed connection → failure "ws 3 is closed". Rooms: `@ws.room()` (cap `ws.room`, in safe) makes an empty room `<room 1>`; `@ws.join(conn, room)`, `@ws.leave(conn, room)`; `@ws.broadcast(room, text)` sends to every member at once and returns how many there were (non-text → failure "ws.broadcast needs text (use @json.encode for data), got a record"); `@ws.members(room)` is that count. A closed connection leaves its rooms; a failed send closes that connection only.
-   WebSocket client: `@ws.connect(url, options = {})` (grant like `http.request`: the exact host and port, private addresses blocked) opens a connection to a `ws://` or `wss://` URL and returns `<ws n>`; `options` may have `headers`. `@ws.receive(conn)` waits for the next message and returns it as text; a closed connection → failure "ws 3 is closed". Wrap it in `@timeout` to wait a limited time (a timed-out receive closes the connection). `@ws.send` and `@ws.close` work as above. `@ws.receive` on a server connection fails ("ws.receive: the server reads this connection; its messages go to the route's message function"). Errors: "ws.connect: \"http://x\" is not a ws:// or wss:// URL"; "ws.connect: example.com is not an allowed host"; network failures start with `ws.connect:` and state the kind (refused, timed out, TLS/certificate), never pinned to raw OS wording.

Error messages: "ws 3 is closed"; "ws.send needs text (use @json.encode for data), got a record"; "ws.broadcast needs text (use @json.encode for data), got a record"; "http.serve: message of WebSocket route /chat must be (conn, msg, state) -> state".

Conformance tests
-----------------

Same format as `../../CONFORMANCE.md`.

#### `25g_ws.slopp`
```elixir
#: caps ws.room, ws.connect:example.com, http.serve:0, import:std:
router = @import("std:router")
room = @ws.room()
@print(room)
@print(@ws.members(room))
@print(@ws.broadcast(room, "nobody hears this"))
@print(message!(@ws.broadcast(room, {a: 1})))
@print(message!(@ws.send(room, "hi")))
@print(message!(@ws.join("conn", room)))
@print(message!(@ws.connect("http://example.com/")))
@print(message!(@ws.connect("ws://other.com/")))
@print(message!(@ws.receive(nil)))
app = router.Routes({
  "GET /": req -> "home",
  "/chat": {ws: {open: conn -> 0, message: (conn, msg, n) -> n + 1}},
})
@print(app.ws)
@print(app.http({method: "GET", path: "/", query: {}, headers: {}, body: ""}))
@print(message!(router.Routes({"GET /chat": {ws: {message: (c, m, s) -> s}}})))
@print(message!(router.Routes({"/rooms/:id": {ws: {message: (c, m, s) -> s}}})))
@print(message!(@http.serve(0, {ws: {"/chat": {message: msg -> msg}}})))
@print(message!(@http.serve(0, {ws: {"/chat": {open: c -> 1}}})))
@print(message!(@http.serve(0, {ws: {"/chat": {message: (c, m, s) -> s, closing: c -> nil}}})))
@print(message!(@http.serve(0, {ws: {"chat": {message: (c, m, s) -> s}}})))
@print(message!(@http.serve(0, {html: req -> "x"})))
```

#### `25g_ws.expected`
```text
<room 1>
0
0
ws.broadcast needs text (use @json.encode for data), got a record
@ws.send needs a connection from @ws.connect or a WebSocket route, got a room
@ws.join needs a connection from @ws.connect or a WebSocket route, got a string
ws.connect: "http://example.com/" is not a ws:// or wss:// URL
ws.connect: other.com is not an allowed host
@ws.receive needs a connection from @ws.connect or a WebSocket route, got nil
{"/chat": {open: <function>, message: <function>}}
home
routes: WebSocket route "GET /chat" needs a fixed path and no method, like "/chat"
routes: WebSocket route "/rooms/:id" needs a fixed path and no method, like "/chat"
http.serve: message of WebSocket route /chat must be (conn, msg, state) -> state
http.serve: WebSocket route /chat needs a message function
http.serve: WebSocket route /chat has an unknown field closing (use open, message, close)
http.serve: WebSocket route "chat" needs a fixed path starting with /
http.serve: unknown handler part html (use http, ws)
```

What it checks: rooms as handles (an empty room has no members, broadcasting to it reaches nobody); argument checks on every operation; `ws.connect`'s URL scheme and grant; `std:router` turning a `ws` route into `{http, ws}` while the HTTP part still routes; route shape errors from `routes` and from `@http.serve`. Live connections are covered by host tests (CONFORMANCE.md §5).
