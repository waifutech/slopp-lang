package slopp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNetworkScopeValidation(t *testing.T) {
	bad := []struct {
		args []string
		want string
	}{
		{[]string{"--caps=http.request:*", "caps"}, "wildcard scopes are reserved for a later version"},
		{[]string{"--caps=http.request:localhost:*", "caps"}, "wildcard scopes are reserved for a later version"},
		{[]string{"--caps=http.request:*:8080", "caps"}, "wildcard scopes are reserved for a later version"},
		{[]string{"--caps=ws.connect:api.example.com:*", "caps"}, "wildcard scopes are reserved for a later version"},
		{[]string{"--caps=http.serve:*", "caps"}, "wildcard scopes are reserved for a later version"},
		{[]string{"--caps=net.serve:8080", "caps"}, "reserved and not implemented yet"},
		{[]string{"--no-caps=net.serve:8080", "caps"}, "reserved and not implemented yet"},
	}
	for _, c := range bad {
		code, _, errs := cli(c.args...)
		if code == 0 || !strings.Contains(errs, c.want) {
			t.Errorf("%v: want error containing %q, got code=%d errs=%q", c.args, c.want, code, errs)
		}
	}
	for _, args := range [][]string{
		{"--caps=http.request:localhost:8080", "caps"},
		{"--caps=http.request:api.example.com", "caps"},
		{"--caps=ws.connect:localhost:1234", "caps"},
		{"--caps=http.serve:8080", "caps"},
		{"--caps=net.connect:localhost:1", "caps"},
	} {
		if code, _, errs := cli(args...); code != 0 {
			t.Errorf("%v: want ok, got %d %q", args, code, errs)
		}
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "net.slopp")
	os.WriteFile(p, []byte("@print(@net.serve(\"localhost\", 1))\n"), 0o644)
	code, out, errs := cli("check", p)
	if code == 0 || !strings.Contains(errs+out, "reserved and not implemented yet") {
		t.Fatalf("@net serve check: code=%d out=%q errs=%q", code, out, errs)
	}
	code, out, errs = cli("--caps=shell", p)
	if code == 0 || !strings.Contains(out+errs, "capability @net.serve is reserved and not implemented yet") {
		t.Fatalf("@net serve run: code=%d out=%q errs=%q", code, out, errs)
	}
}
