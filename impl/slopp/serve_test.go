package slopp

import (
	"bufio"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Host-level checks from CONFORMANCE §5 for serving (async step 5).

const serveScript = `
router = @import("std:router")
s = @store()
app = router.Routes({
  "GET /hi": req -> {
    @print("saying hi")
    "hi"
  },
  "POST /echo": req -> req.body,
  "GET /count": req -> str(@store.update(s, "n", n -> n + 1, 0)),
  "GET /slow": req -> @sleep(5),
  "GET /stop": req -> {
    @http.stop(@store.get(s, "server"))
    "bye"
  },
})
server = @http.serve(0, app, {max_body: 10, timeout: 0.2})
@store.set(s, "server", server)
@print(@http.address(server))
`

type served struct {
	base   string
	lines  chan string // stdout, line by line
	code   chan int
	stderr *syncBuf
}

func (s *served) line(t *testing.T) string {
	t.Helper()
	select {
	case l := <-s.lines:
		return l
	case <-time.After(5 * time.Second):
		t.Fatal("no output line")
		return ""
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func startServe(t *testing.T, flags ...string) *served {
	t.Helper()
	dir := t.TempDir()
	f := filepath.Join(dir, "app.slopp")
	os.WriteFile(f, []byte(serveScript), 0o644)
	pr, pw := io.Pipe()
	s := &served{lines: make(chan string, 100), code: make(chan int, 1), stderr: &syncBuf{}}
	go func() {
		sc := bufio.NewScanner(pr)
		for sc.Scan() {
			s.lines <- sc.Text()
		}
		close(s.lines)
	}()
	args := append([]string{"--caps=http.serve:0,store,sleep"}, flags...)
	args = append(args, f)
	go func() {
		s.code <- Main("safe", args, strings.NewReader(""), pw, s.stderr)
		pw.Close()
	}()
	select {
	case line, ok := <-s.lines:
		if !ok {
			t.Fatalf("no address:\n%s", s.stderr.String())
		}
		s.base = "http://" + line
	case <-time.After(5 * time.Second):
		t.Fatalf("no address:\n%s", s.stderr.String())
	}
	return s
}

func (s *served) do(t *testing.T, method, path, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, s.base+path, strings.NewReader(body))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func (s *served) stop(t *testing.T) {
	t.Helper()
	if code, body := s.do(t, "GET", "/stop", ""); code != 200 || body != "bye" {
		t.Errorf("/stop: %d %q", code, body)
	}
	select {
	case code := <-s.code:
		if code != 0 {
			t.Errorf("exit %d\n%s", code, s.stderr.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the program didn't end after @http.stop")
	}
}

func TestServeLive(t *testing.T) {
	s := startServe(t, "--access-log")
	if code, body := s.do(t, "GET", "/hi", ""); code != 200 || body != "hi" {
		t.Errorf("/hi: %d %q", code, body)
	}
	line := s.line(t)
	if !strings.HasPrefix(line, "[r") || !strings.HasSuffix(line, "] saying hi") {
		t.Errorf("print line: %q", line)
	}
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.do(t, "GET", "/count", "")
		}()
	}
	wg.Wait()
	if _, body := s.do(t, "GET", "/count", ""); body != "31" {
		t.Errorf("count: %q", body)
	}
	if code, _ := s.do(t, "POST", "/echo", "this is longer than ten bytes"); code != 413 {
		t.Errorf("big body: %d", code)
	}
	if code, _ := s.do(t, "POST", "/echo", "\xff\xfe"); code != 400 {
		t.Errorf("bad utf-8: %d", code)
	}
	if code, body := s.do(t, "POST", "/echo", "short"); code != 200 || body != "short" {
		t.Errorf("echo: %d %q", code, body)
	}
	if code, _ := s.do(t, "GET", "/slow", ""); code != 503 {
		t.Errorf("slow: %d", code)
	}
	s.stop(t)
	log := s.stderr.String()
	for _, want := range []string{"serving http://127.0.0.1:", "this computer only", "GET /hi 200", "timed out after 200ms"} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
}

func TestServePlainLog(t *testing.T) {
	s := startServe(t, "--log=plain")
	s.do(t, "GET", "/hi", "")
	if line := s.line(t); line != "saying hi" {
		t.Errorf("plain print line: %q", line)
	}
	s.stop(t)
}

func TestServeGrants(t *testing.T) {
	if code, _, errs := cli("--caps=http.serve:abc", "caps"); code != 2 || !strings.Contains(errs, "http.serve") {
		t.Errorf("bad scope: %d %q", code, errs)
	}
	if code, _, errs := cli("--caps=http.serve", "caps"); code != 2 || !strings.Contains(errs, "requires a port") {
		t.Errorf("no scope: %d %q", code, errs)
	}
	for _, p := range Profiles {
		if _, out, _ := cli("--profile="+p, "caps"); strings.Contains(out, "http.serve") {
			t.Errorf("profile %s grants http.serve", p)
		}
	}
	if code, out, _ := cli("--caps=http.serve:0.0.0.0:8080,http.serve:9000", "--profile=none", "caps"); code != 0 || !strings.Contains(out, "0.0.0.0:8080") {
		t.Errorf("address scope: %d %q", code, out)
	}
}
