package slopp

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
)

func TestNetPolicyPrivateHostname(t *testing.T) {
	ctx := context.Background()
	calls := 0
	var dialed []string
	hooks := &netTestHooks{
		resolver: func(ctx context.Context, host string) ([]net.IP, error) {
			calls++
			return []net.IP{net.ParseIP("10.0.0.5")}, nil
		},
		dial: func(ctx context.Context, addr string) (net.Conn, error) {
			dialed = append(dialed, addr)
			return nil, errors.New("stop")
		},
	}
	// Explicit host:port allows a hostname that resolves private; one resolution, pinned dial.
	p := newNetPolicy("http.request", []string{"db.internal:5432"}, scopeWeb, hooks)
	_, _, _ = p.dial(ctx, "db.internal", 5432)
	if calls != 1 || len(dialed) != 1 || dialed[0] != "10.0.0.5:5432" {
		t.Fatalf("calls=%d dialed=%v", calls, dialed)
	}
	// Implied port (80/443) never permits a private target.
	p = newNetPolicy("http.request", []string{"db.internal"}, scopeWeb, hooks)
	if _, _, err := p.dial(ctx, "db.internal", 80); err == nil || !strings.Contains(err.Error(), "needs a grant naming it with its port") {
		t.Fatalf("implied port: %v", err)
	}
	// Wrong explicit port does not permit it.
	p = newNetPolicy("http.request", []string{"db.internal:5432"}, scopeWeb, hooks)
	if _, _, err := p.dial(ctx, "db.internal", 5433); err == nil || !strings.Contains(err.Error(), "private address") {
		t.Fatalf("wrong port: %v", err)
	}
	// Mixed public/private answers are refused, even with an explicit host:port grant.
	mixed := &netTestHooks{
		resolver: func(ctx context.Context, host string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("10.0.0.5"), net.ParseIP("93.184.216.34")}, nil
		},
	}
	p = newNetPolicy("http.request", []string{"db.internal:5432"}, scopeWeb, mixed)
	if _, _, err := p.dial(ctx, "db.internal", 5432); err == nil || !strings.Contains(err.Error(), "both public and private") {
		t.Fatalf("mixed: %v", err)
	}
	// Exact IP literal grant is allowed; implied port is not.
	p = newNetPolicy("http.request", []string{"127.0.0.1:9"}, scopeWeb, nil)
	if _, err := p.resolve(ctx, "127.0.0.1", 9); err != nil {
		t.Fatalf("literal explicit: %v", err)
	}
	p = newNetPolicy("http.request", []string{"127.0.0.1"}, scopeWeb, nil)
	if _, err := p.resolve(ctx, "127.0.0.1", 9); err == nil {
		t.Fatalf("literal implied should refuse")
	}
}

func TestParsedNetScopes(t *testing.T) {
	good := []struct {
		raw  string
		kind scopeKind
		host string
		port int
		imp  bool
	}{
		{"api.example.com", scopeWeb, "api.example.com", 0, true},
		{"api.example.com:8080", scopeWeb, "api.example.com", 8080, false},
		{"[::1]:8080", scopeWeb, "::1", 8080, false},
		{"[::1]", scopeWeb, "::1", 0, true},
		{"db.internal:5432", scopeExact, "db.internal", 5432, false},
	}
	for _, c := range good {
		ns, err := parseNetScope("test", c.raw, c.kind)
		if err != nil || ns.Host != c.host || ns.Port != c.port || ns.Implied != c.imp {
			t.Errorf("%q: %+v err=%v", c.raw, ns, err)
		}
	}
	for _, c := range []struct {
		raw  string
		kind scopeKind
	}{
		{"*", scopeWeb},
		{"*:80", scopeWeb},
		{"host:*", scopeWeb},
		{"::1:80", scopeWeb},
		{"host:0", scopeWeb},
		{"host:99999", scopeWeb},
		{"db.internal", scopeExact},
		{"host:bad", scopeWeb},
	} {
		if _, err := parseNetScope("test", c.raw, c.kind); err == nil {
			t.Errorf("%q should fail", c.raw)
		}
	}
}

func TestPrivateIPTable(t *testing.T) {
	priv := []string{"127.0.0.1", "::1", "10.0.0.1", "172.16.0.1", "192.168.1.1",
		"100.64.0.1", "169.254.169.254", "fe80::1", "fc00::1", "::ffff:10.0.0.1",
		"64:ff9b::a00:1", "0.0.0.0", "224.0.0.1", "255.255.255.255"}
	for _, s := range priv {
		if !isPrivateIP(net.ParseIP(s)) {
			t.Errorf("%s should be private", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "93.184.216.34", "2606:4700:4700::1111"} {
		if isPrivateIP(net.ParseIP(s)) {
			t.Errorf("%s should be public", s)
		}
	}
}
