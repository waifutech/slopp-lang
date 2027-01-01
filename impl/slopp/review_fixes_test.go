package slopp

import (
	"compress/gzip"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDownloadIfRange(t *testing.T) {
	payload := make([]byte, 200)
	for i := range payload {
		payload[i] = byte(i)
	}
	var currentETag atomic.Value
	currentETag.Store(`"v2"`)
	var gotIfRange atomic.Value
	var gotRange atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		et := currentETag.Load().(string)
		w.Header().Set("ETag", et)
		ir := r.Header.Get("If-Range")
		gotIfRange.Store(ir)
		rn := r.Header.Get("Range")
		gotRange.Store(rn)
		if strings.HasPrefix(rn, "bytes=") && ir == et {
			st := 0
			fmt.Sscanf(strings.TrimSuffix(strings.TrimPrefix(rn, "bytes="), "-"), "%d", &st)
			if st >= len(payload) {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(payload)))
				w.WriteHeader(416)
				return
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", st, len(payload)-1, len(payload)))
			w.WriteHeader(206)
			w.Write(payload[st:])
			return
		}
		w.Write(payload)
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	dir := t.TempDir()
	var runSeq int32
	run := func(meta, afterETag string) string {
		seq := atomic.AddInt32(&runSeq, 1)
		target := filepath.Join(dir, fmt.Sprintf("f-%d.bin", seq))
		os.WriteFile(target+".part", payload[:50], 0o644)
		if meta != "" {
			os.WriteFile(target+".part.meta", []byte(meta+"\n"), 0o600)
		}
		currentETag.Store(afterETag)
		it := NewInterp(2_000_000, 100)
		it.AllowPrivateHTTP = true
		caps := buildCaps(t, it, CapTable{"http.request": {host}, "fs.save": {dir}, "print": nil})
		src := strings.ReplaceAll(`r = @http.download("SRV/f", "TGT", {resume: true})
@print(str(r.status) + " " + str(r.bytes) + " " + str(r.resumed))`, "SRV", srv.URL)
		src = strings.ReplaceAll(src, "TGT", target)
		out, err := runWith(t, it, caps, src)
		if err != nil {
			t.Fatal(err)
		}
		if _, serr := os.Stat(target + ".part.meta"); serr == nil {
			t.Fatal("meta sidecar must be removed after completion")
		}
		data, _ := os.ReadFile(target)
		if string(data) != string(payload) {
			t.Fatalf("content mismatch after %s", afterETag)
		}
		return strings.TrimSpace(out)
	}
	// Remote file changed since the part was written: If-Range is sent,
	// the server answers 200 with the whole new body, and we restart.
	out := run(`"v1"`, `"v2"`)
	if out != "200 200 false" {
		t.Fatalf("changed remote: %q", out)
	}
	if gotIfRange.Load().(string) != `"v1"` || gotRange.Load().(string) != "bytes=50-" {
		t.Fatalf("headers: if-range=%q range=%q", gotIfRange.Load(), gotRange.Load())
	}
	// Same remote: If-Range matches, the server answers 206 and we append.
	out = run(`"v2"`, `"v2"`)
	if out != "206 200 true" {
		t.Fatalf("same remote: %q", out)
	}
}

func TestHTTPTransportFdFlat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	dir := t.TempDir()
	_ = dir
	fdCount := func() int {
		ents, err := os.ReadDir("/dev/fd")
		if err != nil {
			t.Skipf("cannot list /dev/fd: %v", err)
		}
		return len(ents)
	}
	it := NewInterp(20_000_000, 100)
	it.AllowPrivateHTTP = true
	caps := buildCaps(t, it, CapTable{"http.request": {host}, "print": nil})
	// warm the transport once
	if _, err := runWith(t, it, caps, strings.ReplaceAll(`@http.request("GET", "SRV/ok")`, "SRV", srv.URL)); err != nil {
		t.Fatal(err)
	}
	before := fdCount()
	src := strings.ReplaceAll(`
n = loop(0, n -> {
  if(n < 1200, { @http.request("GET", "SRV/ok"); n + 1 }, n)
}, n -> n >= 1200)
@print(str(n))
`, "SRV", srv.URL)
	out, err := runWith(t, it, caps, src)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "1200" {
		t.Fatalf("out %q", out)
	}
	after := fdCount()
	if after-before > 20 {
		t.Fatalf("fd count grew by %d over 1200 requests (%d -> %d): connections are leaking", after-before, before, after)
	}
}

func TestHTTPOpenGzipExact(t *testing.T) {
	body := "plain payload for compression test"
	var openAE, reqAE atomic.Value
	mux := http.NewServeMux()
	mk := func(dst *atomic.Value) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			ae := r.Header.Get("Accept-Encoding")
			dst.Store(ae)
			if strings.Contains(ae, "gzip") {
				w.Header().Set("Content-Encoding", "gzip")
				gz := gzip.NewWriter(w)
				gz.Write([]byte(body))
				gz.Close()
				return
			}
			w.Write([]byte(body))
		}
	}
	mux.HandleFunc("/plain", mk(&reqAE))
	mux.HandleFunc("/open", mk(&openAE))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	it := NewInterp(2_000_000, 100)
	it.AllowPrivateHTTP = true
	caps := buildCaps(t, it, CapTable{"http.request": {host}, "print": nil, "bytes.to_text": nil})
	src := strings.ReplaceAll(`
r = @http.open("GET", "SRV/open")
@print(@bytes.to_text(@stream.read(r.body)))
@stream.close(r.body)
q = @http.request("GET", "SRV/plain")
@print(q.body)
`, "SRV", srv.URL)
	out, err := runWith(t, it, caps, src)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out, body) != 2 {
		t.Fatalf("bodies: %q", out)
	}
	// Go's client adds Accept-Encoding: gzip for @http.request, but
	// @http.open must not send it (bytes exact).
	if got := openAE.Load().(string); got != "" {
		t.Fatalf("@http.open sent Accept-Encoding %q", got)
	}
	if got := reqAE.Load().(string); got != "gzip" {
		t.Fatalf("@http.request Accept-Encoding %q", got)
	}
}

func TestHTTPOpenUnreadBodyClosesConnection(t *testing.T) {
	closed := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte("first chunk"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-r.Context().Done():
			close(closed)
		case <-time.After(3 * time.Second):
		}
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	it := NewInterp(2_000_000, 100)
	it.AllowPrivateHTTP = true
	caps := buildCaps(t, it, CapTable{"http.request": {host}, "print": nil})
	src := strings.ReplaceAll(`r = @http.open("GET", "SRV/stream")
@print(str(r.status))`, "SRV", srv.URL)
	if _, err := runWith(t, it, caps, src); err != nil {
		t.Fatal(err)
	}
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not see the connection close after script end closed the unread body")
	}
}

func TestStepChargeTable(t *testing.T) {
	dir := t.TempDir()
	small := filepath.Join(dir, "small.txt")
	big := filepath.Join(dir, "big.txt")
	os.WriteFile(small, []byte("abc"), 0o644)
	os.WriteFile(big, []byte(strings.Repeat("a", 131072)), 0o644)
	smallRaw := filepath.Join(dir, "small.bin")
	bigRaw := filepath.Join(dir, "big.bin")
	os.WriteFile(smallRaw, []byte("abc"), 0o644)
	os.WriteFile(bigRaw, []byte(strings.Repeat("a", 131072)), 0o644)
	steps := func(script string) int {
		it := NewInterp(20_000_000, 100)
		caps := buildCaps(t, it, CapTable{"fs.load": {dir}, "bytes.from_text": nil, "bytes.to_text": nil, "bytes.from_hex": nil, "bytes.to_hex": nil, "bytes.from_base64": nil, "bytes.to_base64": nil, "shell": nil, "print": nil})
		if _, err := runWith(t, it, caps, script); err != nil {
			t.Fatalf("script: %v\n%s", err, script)
		}
		return it.steps
	}
	expectCharge := func(n int) int {
		if n <= 65536 {
			return 0
		}
		return 1 + (n+65535)/65536
	}
	b131 := 131072
	hexBig := strings.Repeat("61", 131072) // hex of 131072 bytes of "a"
	b64Big := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 131072)))
	cases := []struct {
		name      string
		small     string
		big       string
		wantDelta int
	}{
		{"fs.load text", `@fs.load("SMALL")`, strings.ReplaceAll(`@fs.load("BIG")`, "BIG", big), expectCharge(b131)},
		{"fs.load raw", strings.ReplaceAll(`@fs.load("SMALL", {raw: true})`, "SMALL", smallRaw), strings.ReplaceAll(`@fs.load("BIG", {raw: true})`, "BIG", bigRaw), expectCharge(b131)},
		{"bytes.to_hex", `@bytes.to_hex(@bytes.from_hex("616263"))`, `@bytes.to_hex(@bytes.from_hex("` + hexBig + `"))`, expectCharge(b131) + expectCharge(2*b131)},
		{"bytes.from_text", `@bytes.from_text("abc")`, `@bytes.from_text("` + strings.Repeat("a", 131072) + `")`, expectCharge(b131)},
		{"bytes.from_hex", `@bytes.from_hex("616263")`, `@bytes.from_hex("` + hexBig + `")`, expectCharge(b131)},
		{"bytes.to_base64", `@bytes.to_base64(@bytes.from_hex("616263"))`, `@bytes.to_base64(@bytes.from_hex("` + hexBig + `"))`, expectCharge(b131) + expectCharge(len(b64Big))},
		{"bytes.from_base64", `@bytes.from_base64("YWJj")`, `@bytes.from_base64("` + b64Big + `")`, expectCharge(b131)},
		{"bytes.to_text", `@bytes.to_text(@bytes.from_hex("616263"))`, `@bytes.to_text(@bytes.from_hex("` + hexBig + `"))`, expectCharge(b131) * 2},
		{"shell stdout", `@shell(["sh", "-c", "printf abc"])`, `@shell(["sh", "-c", "head -c 131072 /dev/zero | tr '\\0' a"])`, expectCharge(b131)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			smallScript := tc.small
			if tc.name == "fs.load text" {
				smallScript = strings.ReplaceAll(smallScript, "SMALL", small)
			}
			d := steps(tc.big) - steps(smallScript)
			if d != tc.wantDelta {
				t.Fatalf("steps delta %d, want %d (charge)", d, tc.wantDelta)
			}
		})
	}
}

func TestHTTPOpen2GBFlatMemory(t *testing.T) {
	if os.Getenv("SLOPP_BIG_TESTS") == "" {
		t.Skip("set SLOPP_BIG_TESTS=1 for the 2 GB streaming stress test")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", int64(2)<<30))
		io.CopyN(w, zeroReader{}, int64(2)<<30)
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	it := NewInterp(200_000_000, 100)
	it.AllowPrivateHTTP = true
	caps := buildCaps(t, it, CapTable{"http.request": {host}, "print": nil})
	src := strings.ReplaceAll(`
r = @http.open("GET", "SRV/big")
body = r.body
st = loop({n: 0, done: false}, s -> if(s.done, s, {
  b = @stream.read(body, {max: 1048576})
  if(length(b) == 0, {n: s.n, done: true}, {n: s.n + length(b), done: false})
}), s -> s.done)
@print(str(st.n))
@stream.close(body)
`, "SRV", srv.URL)
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	out, err := runWith(t, it, caps, src)
	if err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&m1)
	if strings.TrimSpace(out) != fmt.Sprintf("%d", int64(2)<<30) {
		t.Fatalf("bytes read %q", out)
	}
	if m1.HeapAlloc > m0.HeapAlloc+(256<<20) {
		t.Fatalf("heap grew from %d to %d", m0.HeapAlloc, m1.HeapAlloc)
	}
}
