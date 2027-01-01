package slopp

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func buildCaps(t *testing.T, it *Interp, tbl CapTable) map[string]Value {
	t.Helper()
	caps, err := tbl.Build(it)
	if err != nil {
		t.Fatal(err)
	}
	return caps
}

func TestStreamReadWriteAppend(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.bin")
	os.WriteFile(in, []byte{0, 1, 2, 3, 4}, 0o644)
	out := filepath.Join(dir, "out.bin")
	it := NewInterp(2_000_000, 100)
	caps := buildCaps(t, it, CapTable{"fs.load": {dir}, "fs.save": {dir}, "print": nil,
		"bytes.from_hex": nil, "bytes.to_hex": nil, "bytes.from_text": nil})
	src := strings.ReplaceAll(`
f = @fs.open("IN", {mode: "read"})
a = @stream.read(f, {max: 3})
@print(@bytes.to_hex(a))
b = @stream.read(f, {max: 10})
@print(@bytes.to_hex(b))
c = @stream.read(f)
@print(str(length(c)))
@print(message!(@stream.write(f, @bytes.from_hex("00"))))
@stream.close(f)
@print(str(@stream.close(f)))
@print(message!(@stream.read(f)))
w = @fs.open("OUT", {mode: "write"})
@stream.write(w, @bytes.from_hex("00"))
@print(message!(@stream.read(w)))
@stream.close(w)
ap = @fs.open("IN", {mode: "append"})
@stream.write(ap, @bytes.from_hex("ff"))
@stream.close(ap)
r = @fs.open("IN", {mode: "read"})
@print(@bytes.to_hex(@stream.read(r, {max: 100})))
@stream.close(r)
`, "IN", in)
	src = strings.ReplaceAll(src, "OUT", out)
	outBuf, err := runWith(t, it, caps, src)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"000102",
		"0304",
		"0",
		"stream.write needs a writable stream (this one is for reading)",
		"nil",
		"stream.read: the stream is closed",
		"stream.read needs a readable stream (this one is for writing)",
		"0001020304ff",
	}, "\n") + "\n"
	if outBuf != want {
		t.Fatalf("got %q\nwant %q", outBuf, want)
	}
	data, _ := os.ReadFile(out)
	if string(data) != "\x00" {
		t.Fatalf("out %q", data)
	}
	// temp file cleaned up
	left, _ := filepath.Glob(filepath.Join(dir, ".slopp-stream-*"))
	if len(left) != 0 {
		t.Fatalf("temp left: %v", left)
	}
}

func TestStreamEOFNotStickyAndDiscard(t *testing.T) {
	dir := t.TempDir()
	g := filepath.Join(dir, "g.bin")
	os.WriteFile(g, []byte("ab"), 0o644)
	it := NewInterp(2_000_000, 100)
	caps := buildCaps(t, it, CapTable{"fs.load": {dir}, "fs.save": {dir}, "print": nil,
		"bytes.from_hex": nil, "bytes.to_hex": nil, "bytes.from_text": nil, "bytes.to_text": nil})
	drop := filepath.Join(dir, "drop.bin")
	src := strings.ReplaceAll(`
r = @fs.open("G", {mode: "read"})
@print(str(length(@stream.read(r))))
@print(str(length(@stream.read(r))))
ap = @fs.open("G", {mode: "append"})
@stream.write(ap, @bytes.from_text("cd"))
@stream.close(ap)
@print(@bytes.to_text(@stream.read(r)))
@stream.close(r)
w = @fs.open("DROP", {mode: "write"})
@stream.write(w, @bytes.from_hex("ffff"))
@print(str(@stream.discard(w)))
@print(str(@stream.discard(w)))
`, "G", g)
	src = strings.ReplaceAll(src, "DROP", drop)
	out, err := runWith(t, it, caps, src)
	if err != nil {
		t.Fatal(err)
	}
	if out != "2\n0\ncd\nnil\nnil\n" {
		t.Fatalf("got %q", out)
	}
	if _, err := os.Stat(drop); err == nil {
		t.Fatal("discarded write stream must not create the target")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".slopp-stream-*")); len(left) != 0 {
		t.Fatalf("temp left: %v", left)
	}
}

func TestStreamUnclosedWriteFailsLoudly(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "out.bin")
	it := NewInterp(2_000_000, 100)
	caps := buildCaps(t, it, CapTable{"fs.save": {dir}, "print": nil, "bytes.from_hex": nil, "bytes.to_hex": nil})
	src := strings.ReplaceAll(`
w = @fs.open("OUT", {mode: "write"})
@stream.write(w, @bytes.from_hex("00"))
`, "OUT", target)
	_, err := runWith(t, it, caps, src)
	if err == nil || !strings.Contains(err.Error(), "was not closed; the file was not written") {
		t.Fatalf("err %v", err)
	}
	if _, serr := os.Stat(target); serr == nil {
		t.Fatal("unclosed write stream must not create the target")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".slopp-stream-*")); len(left) != 0 {
		t.Fatalf("temp left after leak: %v", left)
	}
	// an unclosed READ stream is fine
	os.WriteFile(target, []byte("hi"), 0o644)
	it2 := NewInterp(2_000_000, 100)
	caps2 := buildCaps(t, it2, CapTable{"fs.load": {dir}, "print": nil, "bytes.to_text": nil})
	if _, err := runWith(t, it2, caps2, strings.ReplaceAll(`r = @fs.open("OUT", {mode: "read"})
@print(@bytes.to_text(@stream.read(r)))`, "OUT", target)); err != nil {
		t.Fatalf("open read stream at end must be fine: %v", err)
	}
}

func TestStreamCopyAndDirection(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.bin")
	b := filepath.Join(dir, "b.bin")
	os.WriteFile(a, []byte("0123456789"), 0o644)
	it := NewInterp(2_000_000, 100)
	caps := buildCaps(t, it, CapTable{"fs.load": {dir}, "fs.save": {dir}, "print": nil, "bytes.from_hex": nil, "bytes.to_hex": nil})
	src := strings.ReplaceAll(`
r = @fs.open("A", {mode: "read"})
w = @fs.open("B", {mode: "write"})
x = @stream.copy(r, w, {length: 4})
@print(str(x.bytes))
y = @stream.copy(r, w)
@print(str(y.bytes))
@stream.close(w)
@stream.close(r)
p = @fs.open("A", {mode: "read"})
@print(message!(@stream.copy(p, p)))
@print(message!(@stream.copy(w, p)))
@stream.close(p)
`, "A", a)
	src = strings.ReplaceAll(src, "B", b)
	out, err := runWith(t, it, caps, src)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"4", "6",
		"stream.copy: source and destination are the same stream",
		"stream.copy needs an open readable stream as the source",
	}, "\n") + "\n"
	if out != want {
		t.Fatalf("got %q\nwant %q", out, want)
	}
	data, _ := os.ReadFile(b)
	if string(data) != "0123456789" {
		t.Fatalf("b %q", data)
	}
}

func TestStreamOpenGrantsAndMax(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.bin")
	os.WriteFile(in, []byte("x"), 0o644)
	it := NewInterp(2_000_000, 100)
	loadOnly := buildCaps(t, it, CapTable{"fs.load": {dir}, "print": nil})
	if _, err := runWith(t, it, loadOnly, strings.ReplaceAll(`h = @fs.open("IN", {mode: "write"})
@stream.close(h)`, "IN", in)); err == nil || !strings.Contains(err.Error(), "needs the fs.save grant") {
		t.Fatalf("write with load only: %v", err)
	}
	it2 := NewInterp(2_000_000, 100)
	saveOnly := buildCaps(t, it2, CapTable{"fs.save": {dir}, "print": nil})
	if _, err := runWith(t, it2, saveOnly, strings.ReplaceAll(`h = @fs.open("IN", {mode: "read"})
@stream.close(h)`, "IN", in)); err == nil || !strings.Contains(err.Error(), "needs the fs.load grant") {
		t.Fatalf("read with save only: %v", err)
	}
	// max chunk cap and max option validation
	it3 := NewInterp(2_000_000, 100)
	loadCaps := buildCaps(t, it3, CapTable{"fs.load": {dir}, "print": nil})
	_, err := runWith(t, it3, loadCaps, strings.ReplaceAll(`h = @fs.open("IN", {mode: "read"})
@stream.read(h, {max: 0})`, "IN", in))
	if err == nil || !strings.Contains(err.Error(), "max needs a whole number of 1 or more") {
		t.Fatalf("max 0: %v", err)
	}
	// 256 open cap
	it4 := NewInterp(20_000_000, 100)
	loadCaps4 := buildCaps(t, it4, CapTable{"fs.load": {dir}, "print": nil})
	script := strings.ReplaceAll(`
hs = loop([], hs -> append(hs, @fs.open("IN", {mode: "read"})), hs -> length(hs) == 257)
@print(str(length(hs)))
`, "IN", in)
	_, err = runWith(t, it4, loadCaps4, script)
	if err == nil || !strings.Contains(err.Error(), "too many open streams (256)") {
		t.Fatalf("cap: %v", err)
	}
}

func TestDownloadBasicAndResume(t *testing.T) {
	payload := make([]byte, 0)
	for i := 0; i < 200; i++ {
		payload = append(payload, byte(i))
	}
	sum := sha256.Sum256(payload)
	gotRange := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/missing":
			http.Error(w, "nope", 404)
			return
		case "/file":
			rn := r.Header.Get("Range")
			gotRange = rn
			if strings.HasPrefix(rn, "bytes=") && r.URL.Query().Get("resume") != "no" {
				st, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rn, "bytes="), "-"))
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
		}
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	dir := t.TempDir()
	it := NewInterp(2_000_000, 100)
	it.AllowPrivateHTTP = true
	caps := buildCaps(t, it, CapTable{"http.request": {host}, "fs.save": {dir}, "print": nil, "bytes.to_hex": nil, "bytes.from_text": nil})
	target := filepath.Join(dir, "file.bin")
	src := strings.ReplaceAll(`
r = @http.download("SRV/file", "TGT")
@print(str(r.status) + " " + str(r.bytes) + " " + str(r.resumed))
`, "SRV", srv.URL)
	src = strings.ReplaceAll(src, "TGT", target)
	out, err := runWith(t, it, caps, src)
	if err != nil {
		t.Fatal(err)
	}
	if out != fmt.Sprintf("200 200 false\n") {
		t.Fatalf("out %q", out)
	}
	data, _ := os.ReadFile(target)
	if string(data) != string(payload) {
		t.Fatal("content mismatch")
	}
	if _, err := os.Stat(target + ".part"); err == nil {
		t.Fatal(".part should be gone after rename")
	}
	// resume with a .part holding the first 50 bytes
	target2 := filepath.Join(dir, "file2.bin")
	os.WriteFile(target2+".part", payload[:50], 0o644)
	it2 := NewInterp(2_000_000, 100)
	it2.AllowPrivateHTTP = true
	caps2 := buildCaps(t, it2, CapTable{"http.request": {host}, "fs.save": {dir}, "print": nil})
	src2 := strings.ReplaceAll(`
r = @http.download("SRV/file", "TGT", {resume: true})
@print(str(r.status) + " " + str(r.bytes) + " " + str(r.resumed))
`, "SRV", srv.URL)
	src2 = strings.ReplaceAll(src2, "TGT", target2)
	out, err = runWith(t, it2, caps2, src2)
	if err != nil {
		t.Fatal(err)
	}
	if out != "206 200 true\n" || gotRange != "bytes=50-" {
		t.Fatalf("resume out %q range %q", out, gotRange)
	}
	data, _ = os.ReadFile(target2)
	if string(data) != string(payload) {
		t.Fatal("resumed content mismatch")
	}
	// 416 complete: .part already holds everything
	target3 := filepath.Join(dir, "file3.bin")
	os.WriteFile(target3+".part", payload, 0o644)
	it3 := NewInterp(2_000_000, 100)
	it3.AllowPrivateHTTP = true
	caps3 := buildCaps(t, it3, CapTable{"http.request": {host}, "fs.save": {dir}, "print": nil})
	src3 := strings.ReplaceAll(`
r = @http.download("SRV/file", "TGT", {resume: true})
@print(str(r.status) + " " + str(r.bytes) + " " + str(r.resumed))
`, "SRV", srv.URL)
	src3 = strings.ReplaceAll(src3, "TGT", target3)
	out, err = runWith(t, it3, caps3, src3)
	if err != nil {
		t.Fatal(err)
	}
	if out != "416 200 true\n" {
		t.Fatalf("416 out %q", out)
	}
	if _, err := os.Stat(target3); err != nil {
		t.Fatal("target should be renamed from complete .part")
	}
	// sha256 mismatch removes the .part; 404 fails without creating one; lock refuses
	it4 := NewInterp(2_000_000, 100)
	it4.AllowPrivateHTTP = true
	caps4 := buildCaps(t, it4, CapTable{"http.request": {host}, "fs.save": {dir}, "print": nil, "bytes.to_hex": nil})
	t4 := filepath.Join(dir, "bad.bin")
	wrong := hex.EncodeToString(sum[:])
	if wrong[0] == '0' {
		wrong = "1" + wrong[1:]
	} else {
		wrong = "0" + wrong[1:]
	}
	src4 := strings.ReplaceAll(`r = @http.download("SRV/file", "TGT", {sha256: "WRONG"})
@print(str(r.bytes))`, "SRV", srv.URL)
	src4 = strings.ReplaceAll(src4, "TGT", t4)
	src4 = strings.ReplaceAll(src4, "WRONG", wrong)
	if _, err := runWith(t, it4, caps4, src4); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("sha mismatch: %v", err)
	}
	if _, err := os.Stat(t4 + ".part"); err == nil {
		t.Fatal("sha mismatch must delete .part")
	}
	if _, err := os.Stat(t4); err == nil {
		t.Fatal("sha mismatch must not create target")
	}
	it5 := NewInterp(2_000_000, 100)
	it5.AllowPrivateHTTP = true
	caps5 := buildCaps(t, it5, CapTable{"http.request": {host}, "fs.save": {dir}, "print": nil})
	t5 := filepath.Join(dir, "m.bin")
	src5 := strings.ReplaceAll(`r = @http.download("SRV/missing", "TGT")
@print(str(r.status))`, "SRV", srv.URL)
	src5 = strings.ReplaceAll(src5, "TGT", t5)
	if _, err := runWith(t, it5, caps5, src5); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("404: %v", err)
	}
	if _, err := os.Stat(t5 + ".part"); err == nil {
		t.Fatal("404 must not create .part")
	}
	os.WriteFile(t5+".part.lock", []byte("x"), 0o600)
	if _, err := runWith(t, it5, caps5, src5); err == nil || !strings.Contains(err.Error(), "in progress") {
		t.Fatalf("lock: %v", err)
	}
	os.Remove(t5 + ".part.lock")
	// happy sha256
	it6 := NewInterp(2_000_000, 100)
	it6.AllowPrivateHTTP = true
	caps6 := buildCaps(t, it6, CapTable{"http.request": {host}, "fs.save": {dir}, "print": nil})
	t6 := filepath.Join(dir, "ok.bin")
	src6 := strings.ReplaceAll(`r = @http.download("SRV/file", "TGT", {sha256: "GOOD"})
@print(str(r.bytes))`, "SRV", srv.URL)
	src6 = strings.ReplaceAll(src6, "TGT", t6)
	src6 = strings.ReplaceAll(src6, "GOOD", hex.EncodeToString(sum[:]))
	out, err = runWith(t, it6, caps6, src6)
	if err != nil || strings.TrimSpace(out) != "200" {
		t.Fatalf("good sha: %v %q", err, out)
	}
}

func TestDownloadStallThenResume(t *testing.T) {
	payload := make([]byte, 200)
	for i := range payload {
		payload[i] = byte(i)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow":
			rn := r.Header.Get("Range")
			if strings.HasPrefix(rn, "bytes=") {
				st, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rn, "bytes="), "-"))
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
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
			w.Write(payload[:50])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			time.Sleep(1500 * time.Millisecond)
			w.Write(payload[50:])
		case "/hang":
			time.Sleep(1500 * time.Millisecond)
			w.Write(payload)
		}
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	dir := t.TempDir()
	target := filepath.Join(dir, "slow.bin")
	it := NewInterp(2_000_000, 100)
	it.AllowPrivateHTTP = true
	caps := buildCaps(t, it, CapTable{"http.request": {host}, "fs.save": {dir}, "print": nil})
	src := strings.ReplaceAll(`r = @http.download("SRV/slow", "TGT", {stall: 0.2})
@print(str(r.bytes))`, "SRV", srv.URL)
	src = strings.ReplaceAll(src, "TGT", target)
	_, err := runWith(t, it, caps, src)
	if err == nil || !strings.Contains(err.Error(), "stalled: no data for 0.2 seconds (partial file kept") {
		t.Fatalf("stall err: %v", err)
	}
	part, perr := os.ReadFile(target + ".part")
	if perr != nil || len(part) != 50 {
		t.Fatalf("part: %d bytes err %v", len(part), perr)
	}
	if _, serr := os.Stat(target); serr == nil {
		t.Fatal("stalled download must not create the target")
	}
	// resume finishes it
	it2 := NewInterp(2_000_000, 100)
	it2.AllowPrivateHTTP = true
	caps2 := buildCaps(t, it2, CapTable{"http.request": {host}, "fs.save": {dir}, "print": nil})
	src2 := strings.ReplaceAll(`r = @http.download("SRV/slow", "TGT", {resume: true, timeout: 5})
@print(str(r.status) + " " + str(r.bytes) + " " + str(r.resumed))`, "SRV", srv.URL)
	src2 = strings.ReplaceAll(src2, "TGT", target)
	out, err := runWith(t, it2, caps2, src2)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "206 200 true" {
		t.Fatalf("resume out %q", out)
	}
	data, _ := os.ReadFile(target)
	if string(data) != string(payload) {
		t.Fatal("resumed content mismatch")
	}
	// total timeout
	it3 := NewInterp(2_000_000, 100)
	it3.AllowPrivateHTTP = true
	caps3 := buildCaps(t, it3, CapTable{"http.request": {host}, "fs.save": {dir}, "print": nil})
	target3 := filepath.Join(dir, "hang.bin")
	src3 := strings.ReplaceAll(`r = @http.download("SRV/hang", "TGT", {timeout: 0.2})
@print(str(r.bytes))`, "SRV", srv.URL)
	src3 = strings.ReplaceAll(src3, "TGT", target3)
	_, err = runWith(t, it3, caps3, src3)
	// Pin the Slopp prefix, not the host/driver's timeout wording.
	if err == nil || !strings.Contains(err.Error(), "http.download:") {
		t.Fatalf("timeout err: %v", err)
	}
	if _, serr := os.Stat(target3); serr == nil {
		t.Fatal("timed out download must not create the target")
	}
}

func TestDownloadRedirectPolicy(t *testing.T) {
	mk := func(raw string) *http.Request {
		r, err := http.NewRequest("GET", raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	pol := downloadRedirectPolicy(nil)
	httpsReq := mk("https://example.test/a")
	nextHTTP := mk("http://example.test/b")
	if err := pol(nextHTTP, []*http.Request{httpsReq}); err == nil || !strings.Contains(err.Error(), "https to http") {
		t.Fatalf("https->http must be refused: %v", err)
	}
	if err := pol(mk("https://example.test/c"), []*http.Request{httpsReq}); err != nil {
		t.Fatalf("https->https allowed: %v", err)
	}
	if err := pol(mk("http://example.test/d"), []*http.Request{mk("http://example.test/a")}); err != nil {
		t.Fatalf("http->http allowed: %v", err)
	}
}
