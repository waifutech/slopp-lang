package slopp

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLiteralPrivateGrant(t *testing.T) {
	cases := []struct {
		host, port string
		scopes     []string
		want       bool
	}{
		{"localhost", "11434", []string{"localhost:11434"}, true},
		{"localhost", "80", []string{"localhost"}, false},
		{"127.0.0.1", "9", []string{"127.0.0.1:9"}, true},
		{"evil.example.com", "80", []string{"evil.example.com:80"}, true},
		{"127.0.0.1", "9", []string{"localhost:9"}, false},
	}
	for _, c := range cases {
		if got := literalPrivateGrant(c.host, c.port, c.scopes); got != c.want {
			t.Errorf("literalPrivateGrant(%q, %q, %v) = %v, want %v", c.host, c.port, c.scopes, got, c.want)
		}
	}
}

func TestNewCapabilityOptions(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "s.slopp")
	src := `
@print(@json.encode({a: 1, b: [1]}, {indent: 2}))
@fs.save("` + dir + `/sub/a.txt", "hi", {mkdir: true})
@print(@fs.stat("` + dir + `/sub/a.txt").size)
@print(nil?(@fs.stat("` + dir + `/missing")))
@fs.save("` + dir + `/sub/a.txt", " more", {append: true})
@print(@fs.load("` + dir + `/sub/a.txt"))
r = @shell(["printf", "%s", "ok"], {stdin: "ignored"})
@print(r.stdout)
@print(trim(@input({all: true})))
@print("err line", {stderr: true})
@print(@now() > 1700000000)
@print(@script().dir == "` + dir + `")
`
	if err := os.WriteFile(script, []byte(slashWindowsPaths(src)), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	caps := "--caps=fs.save:" + dir + ",fs.stat:" + dir + ",fs.load:" + dir + ",shell,now,json.encode,json.parse,input,print,script"
	code := Main("safe", []string{caps, script}, strings.NewReader("in1\nin2\n"), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d; stderr: %s", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{
		"{\n  \"a\": 1,\n  \"b\": [\n    1\n  ]\n}",
		"2\n",
		"true\n",
		"hi more\n",
		"ok\n",
		"in1\nin2\n",
		"true\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout missing %q; got:\n%s", want, out)
		}
	}
	if !strings.Contains(stderr.String(), "err line") {
		t.Errorf("stderr missing the printed line: %q", stderr.String())
	}
	if strings.Contains(out, "err line") {
		t.Errorf("stderr print leaked to stdout: %q", out)
	}
}
