//go:build unix

package slopp

import (
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// Round-57 pins: @proc.wait reports a failed write-stream commit as a
// failure, and a detached process refuses a write-mode stream at start
// (before anything is spawned or ownership moves).
func TestProcWaitCommitFailureAndDetachedWriteStream(t *testing.T) {
	dir := t.TempDir()
	tdir := filepath.Join(dir, "targetdir")
	os.Mkdir(tdir, 0o755)
	out := filepath.Join(dir, "out.bin")
	it := NewInterp(3_000_000, 100)
	src := strings.ReplaceAll(`
w = @fs.open("TDIR", {mode: "write"})
p = @proc.start(["true"], {stdout: w})
r = @proc.wait(p)
@print(str(failed?(r)))
@print(message!(r))
`, "TDIR", tdir)
	outStr, err := runWith(t, it, procStreamCaps(t, it, dir), src)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(outStr, "true\n<proc 1>: committing <stream 1> failed: cannot write ") {
		t.Fatalf("wait commit failure: %q", outStr)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".slopp-stream-*")); len(left) != 0 {
		t.Fatalf("temp left after failed commit: %v", left)
	}

	it2 := NewInterp(3_000_000, 100)
	src2 := strings.ReplaceAll(`
w = @fs.open("OUT", {mode: "write"})
@print(message!(@proc.start(["true"], {stdout: w, detached: true})))
@print(str(@stream.discard(w)))
`, "OUT", out)
	outStr, err = runWith(t, it2, procStreamCaps(t, it2, dir), src2)
	if err != nil {
		t.Fatal(err)
	}
	want := "proc.start: a detached process can't use pipes or write-mode streams (append and read streams are fine)\nnil\n"
	if outStr != want {
		t.Fatalf("detached write stream: got %q want %q", outStr, want)
	}
	if _, serr := os.Stat(out); serr == nil {
		t.Fatal("detached start must not commit the refused write stream")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".slopp-stream-*")); len(left) != 0 {
		t.Fatalf("temp left after discarded refused stream: %v", left)
	}
}

// Round-57 pin: @http.request with a stream body does not replay it across a
// 307/308; the 3xx response is returned unfollowed. A non-stream body is
// replayed with the method preserved.
func TestHTTPRequestStreamBody307(t *testing.T) {
	var echoHits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/r307":
			http.Redirect(w, r, "/echo", http.StatusTemporaryRedirect)
		case "/r308":
			http.Redirect(w, r, "/echo", http.StatusPermanentRedirect)
		case "/echo":
			atomic.AddInt32(&echoHits, 1)
			b, _ := io.ReadAll(r.Body)
			fmt.Fprintf(w, "%s %s %s", r.Method, r.Header.Get("Content-Type"), string(b))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	dir := t.TempDir()
	in := filepath.Join(dir, "in.bin")
	os.WriteFile(in, []byte("payload"), 0o644)
	it := NewInterp(3_000_000, 100)
	it.AllowPrivateHTTP = true
	src := strings.ReplaceAll(`
r = @fs.open("IN", {mode: "read"})
p = @http.request("POST", "SRV/r307", {body: r})
@print(str(p.status))
@print(message!(@stream.read(r)))
q = @fs.open("IN", {mode: "read"})
g = @http.request("POST", "SRV/r308", {body: q})
@print(str(g.status))
t = @http.request("POST", "SRV/r307", {body: "text body"})
@print(str(t.status) + " " + t.body)
`, "SRV", srv.URL)
	src = strings.ReplaceAll(src, "IN", in)
	out, err := runWith(t, it, httpCaps(t, it, host, dir), src)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"307\n",
		"<stream 1> was given to @http.request",
		"308",
		"200 POST text/plain; charset=utf-8 text body",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	// Only the non-stream 307 request may have followed the redirect.
	if hits := atomic.LoadInt32(&echoHits); hits != 1 {
		t.Fatalf("redirect target hit %d times, want 1 (stream bodies must not be replayed)", hits)
	}
}

// Round-57 pin: @http.request negotiates and decodes gzip only when the
// script did not set Accept-Encoding. When the script sets it, the response
// body is returned exactly as received. @http.open never adds it and never
// decodes.
func TestHTTPRequestGzipContract(t *testing.T) {
	payload := "plain payload for compression test"
	var plainAE, scriptAE, openAE atomic.Value
	gzBody := func() []byte {
		var b strings.Builder
		zw := gzip.NewWriter(&b)
		zw.Write([]byte(payload))
		zw.Close()
		return []byte(b.String())
	}()
	mk := func(dst *atomic.Value) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			ae := r.Header.Get("Accept-Encoding")
			dst.Store(ae)
			if strings.Contains(ae, "gzip") {
				w.Header().Set("Content-Encoding", "gzip")
				w.Write(gzBody)
				return
			}
			w.Write([]byte(payload))
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/plain", mk(&plainAE))
	mux.HandleFunc("/script", mk(&scriptAE))
	mux.HandleFunc("/open", mk(&openAE))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	it := NewInterp(3_000_000, 100)
	it.AllowPrivateHTTP = true
	caps := buildCaps(t, it, CapTable{
		"http.request": {host}, "print": nil, "bytes.to_text": nil, "bytes.to_hex": nil,
	})
	src := strings.ReplaceAll(`
r = @http.request("GET", "SRV/plain")
@print(r.body)
s = @http.request("GET", "SRV/script", {headers: {"accept-encoding": "gzip"}, raw: true})
@print(str(length(s.body) > 0))
@print(str(starts_with?(@bytes.to_hex(s.body), "1f8b")))
o = @http.open("GET", "SRV/open")
ob = @stream.read(o.body)
@stream.close(o.body)
@print(str(starts_with?(@bytes.to_hex(ob), "1f8b")))
@print(@bytes.to_text(ob))
`, "SRV", srv.URL)
	out, err := runWith(t, it, caps, src)
	if err != nil {
		t.Fatal(err)
	}
	want := payload + "\ntrue\ntrue\nfalse\n" + payload + "\n"
	if out != want {
		t.Fatalf("gzip contract: got %q\nwant %q", out, want)
	}
	if got := plainAE.Load().(string); got != "gzip" {
		t.Fatalf("@http.request without Accept-Encoding sent %q", got)
	}
	if got := scriptAE.Load().(string); got != "gzip" {
		t.Fatalf("@http.request with script Accept-Encoding sent %q", got)
	}
	if got := openAE.Load().(string); got != "" {
		t.Fatalf("@http.open sent Accept-Encoding %q", got)
	}
}
