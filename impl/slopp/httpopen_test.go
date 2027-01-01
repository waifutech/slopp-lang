package slopp

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func httpCaps(t *testing.T, it *Interp, host string, dir string) map[string]Value {
	tbl := CapTable{"http.request": {host}, "print": nil, "bytes.to_text": nil, "bytes.from_text": nil, "bytes.from_hex": nil, "sleep": nil, "shell": nil, "fs.load": nil, "fs.save": nil}
	if dir != "" {
		tbl["fs.load"] = []string{dir}
		tbl["fs.save"] = []string{dir}
	} else {
		delete(tbl, "fs.load")
		delete(tbl, "fs.save")
	}
	return buildCaps(t, it, tbl)
}

func newHTTPServer(t *testing.T) *httptest.Server {
	payload := []byte("hello world")
	mux := http.NewServeMux()
	mux.HandleFunc("/data", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Multi", "a")
		w.Header().Add("X-Multi", "b")
		w.Header().Add("Set-Cookie", "a=1; Expires=Wed, 21 Oct 2026 07:28:00 GMT")
		w.Header().Add("Set-Cookie", "b=2; Expires=Thu, 22 Oct 2026 07:28:00 GMT")
		w.Write(payload)
	})
	mux.HandleFunc("/missing", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", 404)
	})
	mux.HandleFunc("/empty", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(204)
	})
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "%s cl=%s te=%s body=%s", r.Method, r.Header.Get("Content-Length"), strings.Join(r.TransferEncoding, ","), string(b))
	})
	mux.HandleFunc("/r302", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/echo", http.StatusFound)
	})
	mux.HandleFunc("/r307", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/echo", http.StatusTemporaryRedirect)
	})
	mux.HandleFunc("/drip", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "10")
		w.Write([]byte("abc"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		time.Sleep(1200 * time.Millisecond)
		w.Write([]byte("defghij"))
	})
	mux.HandleFunc("/fast", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("abcdef"))
	})
	mux.HandleFunc("/truncated", func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "no hijack", 500)
			return
		}
		conn, buf, err := hj.Hijack()
		if err != nil {
			return
		}
		buf.WriteString("HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\nshort")
		buf.Flush()
		conn.Close()
	})
	mux.HandleFunc("/chunktrunc", func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "no hijack", 500)
			return
		}
		conn, buf, err := hj.Hijack()
		if err != nil {
			return
		}
		buf.WriteString("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n5\r\nshort\r\n")
		buf.Flush()
		conn.Close()
	})
	mux.HandleFunc("/early", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", 413)
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		io.CopyN(w, zeroReader{}, (64<<20)+1024)
	})
	return httptest.NewServer(mux)
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	return len(p), nil
}

func TestHTTPOpenBasic(t *testing.T) {
	srv := newHTTPServer(t)
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	it := NewInterp(3_000_000, 200)
	it.AllowPrivateHTTP = true
	src := strings.ReplaceAll(`
r = @http.open("GET", "SRV/data")
@print(str(r.status) + " " + r.headers["x-multi"] + " |" + r.headers["set-cookie"])
b = r.body
@print(str(b == r.body))
@print(@bytes.to_text(@stream.read(b, {max: 100})))
@print(str(length(@stream.read(b))))
@print(str(length(@stream.read(b))))
@print(str(@stream.close(b)))
s = @http.open("GET", "SRV/data")
@stream.read(s.body, {max: 3})
@stream.close(s.body)
@print(message!(@stream.read(s.body)))
@print(str(@stream.close(s.body)))
m = @http.open("GET", "SRV/missing")
@print(str(m.status) + " " + @bytes.to_text(@stream.read(m.body)))
@stream.close(m.body)
e = @http.open("GET", "SRV/empty")
@print(str(e.status) + " " + str(length(@stream.read(e.body))))
h = @http.open("HEAD", "SRV/data")
@print(str(h.status) + " " + str(length(@stream.read(h.body))))
@stream.close(h.body)
`, "SRV", srv.URL)
	out, err := runWith(t, it, httpCaps(t, it, host, ""), src)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"200 a, b |a=1; Expires=Wed, 21 Oct 2026 07:28:00 GMT\nb=2; Expires=Thu, 22 Oct 2026 07:28:00 GMT",
		"true",
		"hello world",
		"0",
		"stream.read: the stream is closed",
		"nil",
		"404 not found",
		"204 0",
		"200 0",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestHTTPOpenRedirects(t *testing.T) {
	srv := newHTTPServer(t)
	defer srv.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("other")) }))
	defer other.Close()
	muxHost := strings.TrimPrefix(srv.URL, "http://")
	dir := t.TempDir()
	in := filepath.Join(dir, "in.bin")
	os.WriteFile(in, []byte("payload"), 0o644)
	it := NewInterp(3_000_000, 200)
	it.AllowPrivateHTTP = true
	// POST 302 -> GET, body dropped
	src1 := strings.ReplaceAll(`
r = @http.open("POST", "SRV/r302", {body: "payload"})
@print(str(r.status) + " " + @bytes.to_text(@stream.read(r.body)))
@stream.close(r.body)
`, "SRV", srv.URL)
	out, err := runWith(t, it, httpCaps(t, it, muxHost, dir), src1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "200 GET cl= te= body=") {
		t.Fatalf("302 POST->GET: %q", out)
	}
	// stream body 302: follows, source given away
	it2 := NewInterp(3_000_000, 200)
	it2.AllowPrivateHTTP = true
	src2 := strings.ReplaceAll(`
r = @fs.open("IN", {mode: "read"})
p = @http.open("POST", "SRV/r302", {body: r})
@print(str(p.status) + " " + @bytes.to_text(@stream.read(p.body)))
@stream.close(p.body)
q = @fs.open("IN", {mode: "read"})
g = @http.open("POST", "SRV/r307", {body: q})
@print(str(g.status) + " " + @bytes.to_text(@stream.read(g.body)))
@stream.close(g.body)
@print(message!(@stream.read(q)))
`, "SRV", srv.URL)
	src2 = strings.ReplaceAll(src2, "IN", in)
	out, err = runWith(t, it2, httpCaps(t, it2, muxHost, dir), src2)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"200 GET cl= te= body=", "307 ", "<stream 3> was given to @http.open"} {
		if !strings.Contains(out, want) {
			t.Fatalf("redirect stream: missing %q in %q", want, out)
		}
	}
	// redirect to a host without a grant
	it3 := NewInterp(3_000_000, 200)
	it3.AllowPrivateHTTP = true
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/x", http.StatusFound)
	}))
	defer bad.Close()
	src3 := strings.ReplaceAll(`r = @http.open("GET", "SRV/go")
@print(str(r.status))`, "SRV", bad.URL)
	if _, err := runWith(t, it3, httpCaps(t, it3, strings.TrimPrefix(bad.URL, "http://"), ""), src3); err == nil || !strings.Contains(err.Error(), "outside the allowed hosts") {
		t.Fatalf("bad redirect: %v", err)
	}
}

func TestHTTPOpenStallAndTruncation(t *testing.T) {
	srv := newHTTPServer(t)
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	it := NewInterp(3_000_000, 200)
	it.AllowPrivateHTTP = true
	src := strings.ReplaceAll(`
r = @http.open("GET", "SRV/drip", {stall: 0.2})
b = r.body
@print(@bytes.to_text(@stream.read(b, {max: 100})))
@print(message!(@stream.read(b)))
@print(message!(@stream.read(b)))
f = @http.open("GET", "SRV/fast", {stall: 0.2})
fb = f.body
@print(@bytes.to_text(@stream.read(fb, {max: 3})))
@sleep(0.35)
@print(@bytes.to_text(@stream.read(fb, {max: 10})))
@print(str(length(@stream.read(fb))))
@stream.close(fb)
t = @http.open("GET", "SRV/truncated")
@print(@bytes.to_text(@stream.read(t.body)))
@print(message!(@stream.read(t.body)))
@print(message!(@stream.read(t.body)))
c = @http.open("GET", "SRV/chunktrunc")
@print(@bytes.to_text(@stream.read(c.body)))
@print(message!(@stream.read(c.body)))
`, "SRV", srv.URL)
	out, err := runWith(t, it, httpCaps(t, it, host, ""), src)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"abc",
		"stalled: no bytes for 0.2s after 3 bytes",
		"stream.read: the stream is closed",
		"abc",
		"def",
		"0",
		"short",
		"body truncated: got 5 of 100 bytes",
		"body truncated: got 5 bytes",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestHTTPOpenRequestBodyStreams(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses proc.start and sh")
	}
	srv := newHTTPServer(t)
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	dir := t.TempDir()
	in := filepath.Join(dir, "in.bin")
	os.WriteFile(in, []byte("0123456789"), 0o644)
	big := filepath.Join(dir, "big.bin")
	os.WriteFile(big, make([]byte, 1<<20), 0o644)
	it := NewInterp(5_000_000, 300)
	it.AllowPrivateHTTP = true
	src := strings.ReplaceAll(`
r = @fs.open("IN", {mode: "read"})
@stream.read(r, {max: 4})
p = @http.open("POST", "SRV/echo", {body: r})
@print(str(p.status) + " " + @bytes.to_text(@stream.read(p.body)))
@stream.close(p.body)
@print(message!(@stream.read(r)))
c = @proc.start(["sh", "-c", "printf abc"], {stdout: {pipe: true}})
src = @proc.stdout(c)
q = @http.request("POST", "SRV/echo", {body: src})
@print(q.body)
@print(message!(@stream.read(src)))
@proc.wait(c)
bad = @fs.open("IN", {mode: "read"})
@print(message!(@http.request("POST", "SRV/echo", {body: bad, headers: {"content-length": "3"}})))
bk = @fs.open("BIG", {mode: "read"})
e = @http.open("POST", "SRV/early", {body: bk})
@print(str(e.status) + " " + @bytes.to_text(@stream.read(e.body)))
@stream.close(e.body)
@print(message!(@http.open("GET", "SRV/data", {headers: {"X-A": "1", "x-a": "2"}})))
@print(message!(@http.open("GET", "SRV/data", {headers: {"content-length": "x"}})))
`, "SRV", srv.URL)
	src = strings.ReplaceAll(src, "IN", in)
	src = strings.ReplaceAll(src, "BIG", big)
	out, err := runWith(t, it, httpCaps(t, it, host, dir), src)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"200 POST cl=6 te= body=456789",
		"<stream 1> was given to @http.open",
		"POST cl= te=chunked body=abc",
		"<stream 3> was given to @http.request",
		"does not match the body stream",
		"413 no",
		"duplicate header x-a (X-A and x-a)",
		"content-length must be a whole number of bytes",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}

func TestHTTPRequestOverCapAndRedirectPolicy(t *testing.T) {
	srv := newHTTPServer(t)
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	it := NewInterp(5_000_000, 200)
	it.AllowPrivateHTTP = true
	src := strings.ReplaceAll(`r = @http.request("GET", "SRV/big")
@print(str(length(r.body)))`, "SRV", srv.URL)
	_, err := runWith(t, it, httpCaps(t, it, host, ""), src)
	if err == nil || !strings.Contains(err.Error(), "response is over 64 MiB; use @http.open or @http.download") {
		t.Fatalf("over cap: %v", err)
	}
	// shared redirect policy: https -> http refused
	it2 := NewInterp(1000, 10)
	client := it2.httpClientOpts([]string{"example.test"}, true)
	mk := func(raw string) *http.Request {
		r, _ := http.NewRequest("GET", raw, nil)
		return r
	}
	if e := client.CheckRedirect(mk("http://example.test/b"), []*http.Request{mk("https://example.test/a")}); e == nil || !strings.Contains(e.Error(), "https to http") {
		t.Fatalf("https->http: %v", e)
	}
	if e := client.CheckRedirect(mk("https://example.test/b"), []*http.Request{mk("https://example.test/a")}); e != nil {
		t.Fatalf("https->https: %v", e)
	}
}
