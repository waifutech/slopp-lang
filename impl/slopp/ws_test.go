package slopp

import (
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Host-level checks from CONFORMANCE §5 for WebSockets (async step 7).

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
}

const wsScript = `
router = @import("std:router")
room = @ws.room()
chat = router.Routes({
  "GET /": req -> "hi",
  "/chat": {ws: {
    open: (conn, req) -> {
      @ws.join(conn, room)
      {name: get_or(req.query, "name", "anon"), n: 0}
    },
    message: (conn, msg, st) -> {
      if(
        msg == "count", @ws.send(conn, str(st.n)),
        msg == "bye", @ws.close(conn),
        msg == "boom", fail("bad message"),
        @ws.broadcast(room, "{st.name}: {msg}"))
      {...st, n: st.n + 1}
    },
    close: (conn, st) -> @print("closed {st.name} after {st.n}"),
  }},
})
server = @http.serve(PORT, chat)
a = @ws.connect("ws://127.0.0.1:PORT/chat?name=ana")
b = @ws.connect("ws://127.0.0.1:PORT/chat?name=bo")
loop(0, i -> {
  @sleep(0.01)
  i + 1
}, i -> @ws.members(room) == 2 or i > 200)
@ws.send(a, "hello")
@print("a got " + @ws.receive(a))
@print("b got " + @ws.receive(b))
@ws.send(b, "count")
@print("b count " + @ws.receive(b))
@ws.send(a, "bye")
@print(message!(@ws.receive(a)))
@print(message!(@ws.send(a, "again")))
c = @ws.connect("ws://127.0.0.1:PORT/chat?name=cy")
@ws.send(c, "boom")
@print(message!(@ws.receive(c)))
@print(message!(@ws.receive(server)))
@http.stop(server)
@print(message!(@ws.receive(b)))
`

func TestWebSocketLive(t *testing.T) {
	port := freePort(t)
	it := NewInterp(1_000_000, 1000)
	it.AllowPrivateHTTP = true
	var mu sync.Mutex
	var out []string
	it.Out = func(s string) { mu.Lock(); out = append(out, s); mu.Unlock() }
	var logs []string
	it.Log = func(s string) { mu.Lock(); logs = append(logs, s); mu.Unlock() }
	caps := map[string]Value{}
	for name, scope := range map[string]string{"http.serve": port, "ws.connect": "127.0.0.1:" + port, "import": stdScope,
		"ws.room": "", "print": "", "sleep": ""} {
		var scopes []string
		if scope != "" {
			scopes = []string{scope}
		}
		c, err := it.NewCapability(name, scopes)
		if err != nil {
			t.Fatal(err)
		}
		caps[name] = c
	}
	done := make(chan error, 1)
	go func() {
		_, err := it.RunSource(strings.ReplaceAll(wsScript, "PORT", port), caps, "")
		if err == nil {
			it.WaitServers()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("timed out")
	}
	mu.Lock()
	defer mu.Unlock()
	all := strings.Join(out, "\n")
	t.Logf("output:\n%s\nlog:\n%s", all, strings.Join(logs, "\n"))
	for _, want := range []string{
		"a got ana: hello", "b got ana: hello", "b count 0",
		"closed ana after 2", "closed bo after 1", "closed cy after 0",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("output lacks %q:\n%s\nlog:\n%s", want, all, strings.Join(logs, "\n"))
		}
	}
	closed := 0
	for _, l := range out {
		if strings.HasPrefix(l, "ws ") && strings.HasSuffix(l, " is closed") {
			closed++
		}
	}
	if closed != 4 { // a after bye, send on a, c after boom, b after stop
		t.Errorf("want 4 closed-connection failures, got %d:\n%s", closed, all)
	}
	if !strings.Contains(all, "the server reads this connection") && !strings.Contains(all, "needs a connection") {
		t.Errorf("@ws.receive(server) should fail:\n%s", all)
	}
	if !strings.Contains(strings.Join(logs, "\n"), "bad message") {
		t.Errorf("log lacks the failing message:\n%s", strings.Join(logs, "\n"))
	}
	for _, l := range out {
		if strings.HasPrefix(l, "closed ") {
			t.Errorf("server output without a request id: %q", l)
		}
	}
}

func TestWebSocketGrants(t *testing.T) {
	if _, out, _ := cli("caps"); !strings.Contains(out, "ws.room") || strings.Contains(out, "ws.connect") {
		t.Errorf("safe should grant ws.room only:\n%s", out)
	}
	if code, _, errs := cli("--caps=ws.send", "caps"); code != 2 || !strings.Contains(errs, "needs no grant") {
		t.Errorf("--caps=ws.send: %d %q", code, errs)
	}
}
