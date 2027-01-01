package slopp

import (
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFileOpsPatchCopyHash(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.bin")
	q := filepath.Join(dir, "b.bin")
	r := filepath.Join(dir, "c.bin")
	it := NewInterp(500_000, 100)
	caps := safeCaps(t, it)
	for _, n := range []string{"fs.load", "fs.save"} {
		v, err := it.NewCapability(n, []string{dir})
		if err != nil {
			t.Fatal(err)
		}
		caps[n] = v
	}
	for _, n := range []string{"fs.patch", "fs.copy", "fs.hash"} {
		v, err := it.NewCapability(n, nil)
		if err != nil {
			t.Fatal(err)
		}
		caps[n] = v
	}
	src := `
@fs.save("` + p + `", @bytes.from_hex("0001020304"))
@print("patch:" + str(@fs.patch("` + p + `", 1, @bytes.from_hex("ff"))))
@print(@bytes.to_hex(@fs.load("` + p + `", {raw: true})))
@print(message!(@fs.patch("` + p + `", 4, @bytes.from_hex("ffff"))))
@print(@bytes.to_hex(@fs.load("` + p + `", {raw: true})))
cp = @fs.copy("` + p + `", "` + q + `")
@print(str(cp.bytes))
@print(@bytes.to_hex(@fs.load("` + q + `", {raw: true})))
@fs.copy("` + p + `", "` + r + `", {offset: 1, length: 2})
@fs.copy("` + p + `", "` + r + `", {offset: 3, length: 2, append: true})
@print(@bytes.to_hex(@fs.load("` + r + `", {raw: true})))
@print(str(@fs.hash("` + p + `") == @hash.sha256(@bytes.from_hex("00ff020304"))))
@print(str(@fs.hash("` + p + `", {algorithm: "md5"}) == @hash.md5(@bytes.from_hex("00ff020304"))))
@print(str(@fs.hash("` + p + `", {offset: 1, length: 2}) == @hash.sha256(@bytes.from_hex("ff02"))))
@print(message!(@fs.hash("` + p + `", {offset: 9})))
`
	out, err := runWith(t, it, caps, src)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"patch:nil",
		"00ff020304",
		"fs.patch: offset 4 + 2 bytes exceeds the file size 5 (patching never extends; use @fs.save)",
		"5",
		"ff020304",
		"true",
		"true",
		"true",
		"fs.hash: offset 9 is past the end",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	// patch outside scope fails
	it2 := NewInterp(500_000, 100)
	other := t.TempDir()
	caps2 := safeCaps(t, it2)
	v, _ := it2.NewCapability("fs.save", []string{other})
	caps2["fs.save"] = v
	_, err = runWith(t, it2, caps2, `@fs.patch("`+p+`", 0, @bytes.from_hex("00"))`)
	if err == nil || !strings.Contains(err.Error(), "fs.patch") {
		t.Fatalf("scope err %v", err)
	}
}

func TestFileOpsGrantsFollowTable(t *testing.T) {
	dir := t.TempDir()
	it := NewInterp(500_000, 100)
	mk := func(tbl CapTable) map[string]Value {
		caps, err := tbl.Build(it)
		if err != nil {
			t.Fatal(err)
		}
		return caps
	}
	saveOnly := mk(CapTable{"fs.save": {dir}, "print": nil})
	if saveOnly["fs.patch"] == nil || saveOnly["fs.hash"] != nil || saveOnly["fs.copy"] != nil {
		t.Fatalf("fs.save only: patch=%v hash=%v copy=%v", saveOnly["fs.patch"], saveOnly["fs.hash"], saveOnly["fs.copy"])
	}
	loadOnly := mk(CapTable{"fs.load": {dir}, "print": nil})
	if loadOnly["fs.hash"] == nil || loadOnly["fs.patch"] != nil || loadOnly["fs.copy"] != nil {
		t.Fatalf("fs.load only: hash=%v patch=%v copy=%v", loadOnly["fs.hash"], loadOnly["fs.patch"], loadOnly["fs.copy"])
	}
	both := mk(CapTable{"fs.load": {dir}, "fs.save": {dir}, "print": nil})
	if both["fs.patch"] == nil || both["fs.hash"] == nil || both["fs.copy"] == nil {
		t.Fatal("both grants should bring patch, hash and copy")
	}
	code, _, errs := cli("--profile=none", "--caps=fs.patch", "caps")
	if code != 2 || !strings.Contains(errs, "comes with the fs.save grant") {
		t.Fatalf("--caps=fs.patch: %d %q", code, errs)
	}
}

func TestShellAndProcRaw(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell/proc raw bytes are Unix-only")
	}
	it := NewInterp(1_000_000, 100)
	src := `
r = @shell(["sh", "-c", "printf '\\377\\000'"], {raw: true})
@print(@bytes.to_hex(r.stdout))
t = @shell(["sh", "-c", "printf '\\377\\000'"])
@print(@bytes.to_hex(@bytes.from_text(t.stdout)))
c = @shell(["cat"], {stdin: @bytes.from_hex("ff00"), raw: true})
@print(@bytes.to_hex(c.stdout))
p = @proc.start(["sh", "-c", "cat; printf '\\377\\000'"], {stdin: @bytes.from_hex("00ff"), raw: true})
w = @proc.wait(p, {timeout: 5})
@print(@bytes.to_hex(w.stdout))
q = @proc.start(["sh", "-c", "printf '\\377\\000'"])
u = @proc.wait(q, {timeout: 5})
@print(@bytes.to_hex(@bytes.from_text(u.stdout)))
`
	out, err := runWith(t, it, procCaps(t, it, ""), src)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ff00", "efbfbd00", "00ffff00"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Count(out, "efbfbd00") < 2 {
		t.Fatalf("expected both text paths lossy: %q", out)
	}
}

func TestHTTPBytesBodyAndRaw(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/bin" {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write([]byte{0xff, 0x00})
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		io.WriteString(w, r.Header.Get("Content-Type")+"|")
		w.Write(body)
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	it := NewInterp(1_000_000, 100)
	it.AllowPrivateHTTP = true
	caps := capsOf(t, it, map[string][]string{"http.request": {host}, "bytes.from_hex": nil, "bytes.to_hex": nil, "bytes.from_text": nil})
	src := strings.ReplaceAll(`
r = @http.request("POST", "SRV/echo", {body: @bytes.from_hex("00ff"), raw: true})
@print(r.headers["content-type"] + "|" + @bytes.to_hex(r.body))
b1 = @http.request("GET", "SRV/bin")
@print(@bytes.to_hex(@bytes.from_text(b1.body)))
b2 = @http.request("GET", "SRV/bin", {raw: true})
@print(@bytes.to_hex(b2.body))
`, "SRV", srv.URL)
	out, err := runWith(t, it, caps, src)
	if err != nil {
		t.Fatal(err)
	}
	echoHex := strings.ToLower("application/octet-stream|")
	echoHex = strings.TrimPrefix(hexOf(echoHex), "")
	if !strings.Contains(out, "text/plain|"+echoHex+"00ff") {
		t.Fatalf("body echo: %q (want text/plain|%s00ff)", out, echoHex)
	}
	if !strings.Contains(out, "efbfbd00") || !strings.Contains(out, "ff00") {
		t.Fatalf("raw response: %q", out)
	}
}

func hexOf(s string) string { return hex.EncodeToString([]byte(s)) }
