package slopp

import (
	"context"
	"crypto/x509"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Shared network policy for HTTP, WebSockets and (later) @net.
// Scope kinds:
//   - web:   scope is host or host:port (ports 80/443 implied when omitted)
//   - exact: host:port required
//   - bind:  http.serve address: [addr:]port
type scopeKind int

const (
	scopeWeb scopeKind = iota
	scopeExact
	scopeBind
)

type netScope struct {
	Host    string // lower-case, IPv6 without brackets
	Port    int
	Implied bool // web scope without an explicit port
}

// parseNetScope validates one network scope. It rejects wildcards and
// malformed hosts/ports with a teaching error.
func parseNetScope(capName, raw string, k scopeKind) (netScope, error) {
	if wildcardScope(raw) {
		return netScope{}, fmt.Errorf("wildcard scopes are reserved for a later version")
	}
	host, portStr, explicit, err := splitScopeHostPort(raw, capName)
	if err != nil {
		return netScope{}, err
	}
	if host == "" {
		return netScope{}, fmt.Errorf("%s needs a host", capName)
	}
	if host == "*" {
		return netScope{}, fmt.Errorf("wildcard scopes are reserved for a later version")
	}
	if k == scopeExact && !explicit {
		return netScope{}, fmt.Errorf("%s:%s needs an explicit port", capName, raw)
	}
	ns := netScope{Host: strings.ToLower(host), Implied: !explicit}
	if !explicit {
		return ns, nil
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p < 1 || p > 65535 {
		return netScope{}, fmt.Errorf("%s needs a port from 1 to 65535, got %q", capName, portStr)
	}
	ns.Port = p
	return ns, nil
}

// splitScopeHostPort splits a host[:port] scope. IPv6 hosts must be bracketed
// when a port is present; a bare bracketed IPv6 literal is accepted.
func splitScopeHostPort(raw, capName string) (host, port string, explicit bool, err error) {
	if strings.HasPrefix(raw, "[") {
		if strings.HasSuffix(raw, "]") && !strings.Contains(raw, "]:") {
			return strings.Trim(raw, "[]"), "", false, nil
		}
		h, p, e := net.SplitHostPort(raw)
		if e != nil {
			return "", "", false, fmt.Errorf("%s needs a host or host:port, got %q", capName, raw)
		}
		if net.ParseIP(h) == nil {
			return "", "", false, fmt.Errorf("%s needs a valid IPv6 address, got %q", capName, raw)
		}
		return h, p, true, nil
	}
	if h, p, e := net.SplitHostPort(raw); e == nil {
		if h == "" {
			return "", "", false, fmt.Errorf("%s needs a host", capName)
		}
		return h, p, true, nil
	}
	if strings.Count(raw, ":") > 1 {
		return "", "", false, fmt.Errorf("%s needs IPv6 hosts in brackets: [%s]", capName, raw)
	}
	if strings.Contains(raw, ":") {
		return "", "", false, fmt.Errorf("%s needs a host or host:port, got %q", capName, raw)
	}
	return raw, "", false, nil
}

func (s netScope) matches(host string, port int) bool {
	if !strings.EqualFold(s.Host, host) {
		return false
	}
	if s.Implied {
		return port == 80 || port == 443
	}
	return s.Port == port
}

// isPrivateIP reports whether ip is one of the addresses that a wildcard or
// implicit grant must never reach: loopback, RFC1918/ULA private, CGNAT,
// link-local (including 169.254.169.254), unspecified, multicast, broadcast,
// and IPv4-mapped / NAT64 forms of any of those.
func isPrivateIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	} else if len(ip) == net.IPv6len &&
		ip[0] == 0x00 && ip[1] == 0x64 && ip[2] == 0xff && ip[3] == 0x9b &&
		ip[4] == 0 && ip[5] == 0 && ip[6] == 0 && ip[7] == 0 &&
		ip[8] == 0 && ip[9] == 0 && ip[10] == 0 && ip[11] == 0 {
		ip = net.IPv4(ip[12], ip[13], ip[14], ip[15])
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast() || ip.IsInterfaceLocalMulticast() ||
		ip.Equal(net.IPv4bcast) || (ip.To4() != nil && ip.To4()[0] == 0) ||
		(ip.To4() != nil && ip.To4()[0] == 100 && ip.To4()[1]&0xc0 == 64)
}

// netTestHooks are test-only seams; nil in production.
type netTestHooks struct {
	allowPrivate bool
	resolver     func(ctx context.Context, host string) ([]net.IP, error)
	dial         func(ctx context.Context, addr string) (net.Conn, error)
	roots        *x509.CertPool
}

type netPolicy struct {
	capName string
	kind    scopeKind
	scopes  []netScope
	hooks   *netTestHooks
}

func newNetPolicy(capName string, raw []string, kind scopeKind, hooks *netTestHooks) netPolicy {
	p := netPolicy{capName: capName, kind: kind, hooks: hooks}
	for _, r := range raw {
		ns, err := parseNetScope(capName, r, kind)
		if err != nil {
			continue // invalid scopes are rejected at startup
		}
		p.scopes = append(p.scopes, ns)
	}
	return p
}

// privateGrant reports whether the grant names this exact host AND an
// explicit matching port. An implied web port never permits private targets.
func (p netPolicy) privateGrant(host string, port int) bool {
	for _, s := range p.scopes {
		if s.Implied {
			continue
		}
		if strings.EqualFold(s.Host, host) && s.Port == port {
			return true
		}
	}
	return false
}

// resolve resolves host once and applies the private-address invariant.
// It returns the checked, pinned IP list.
func (p netPolicy) resolve(ctx context.Context, host string, port int) ([]net.IP, error) {
	var ips []net.IP
	var err error
	if p.hooks != nil && p.hooks.resolver != nil {
		ips, err = p.hooks.resolver(ctx, host)
	} else if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		ips, err = []net.IP{ip}, nil
	} else {
		ips, err = net.DefaultResolver.LookupIP(ctx, "ip", host)
	}
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("no address for %s", host)
	}
	privCount := 0
	var firstPriv net.IP
	for _, ip := range ips {
		if isPrivateIP(ip) {
			privCount++
			if firstPriv == nil {
				firstPriv = ip
			}
		}
	}
	allow := p.hooks != nil && p.hooks.allowPrivate
	if privCount > 0 && !allow {
		if privCount < len(ips) {
			return nil, fmt.Errorf("%s resolves to both public and private addresses; refusing the mixed result", host)
		}
		if !p.privateGrant(host, port) {
			return nil, fmt.Errorf("%s resolves to a private address (%s); a private address needs a grant naming it with its port, e.g. %s:%s:%d", host, firstPriv, p.capName, host, port)
		}
	}
	return ips, nil
}

// dial resolves once (pinned) and connects to the checked IPs in order.
func (p netPolicy) dial(ctx context.Context, host string, port int) (net.Conn, net.IP, error) {
	ips, err := p.resolve(ctx, host, port)
	if err != nil {
		return nil, nil, err
	}
	var lastErr error
	for _, ip := range ips {
		addr := net.JoinHostPort(ip.String(), strconv.Itoa(port))
		var conn net.Conn
		if p.hooks != nil && p.hooks.dial != nil {
			conn, err = p.hooks.dial(ctx, addr)
		} else {
			d := &net.Dialer{Timeout: 10 * time.Second}
			conn, err = d.DialContext(ctx, "tcp", addr)
		}
		if err == nil {
			return conn, ip, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no address for %s", host)
	}
	return nil, nil, lastErr
}

// hostAllowed checks a URL's host:port against web scopes (ports 80/443
// implied when the scope has no port).
func hostAllowed(u *url.URL, scopes []string) bool {
	host := strings.ToLower(u.Hostname())
	portStr := u.Port()
	if portStr == "" {
		portStr = map[string]string{"http": "80", "https": "443", "ws": "80", "wss": "443"}[u.Scheme]
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return false
	}
	for _, raw := range scopes {
		ns, err := parseNetScope("http.request", raw, scopeWeb)
		if err != nil {
			continue
		}
		if ns.matches(host, port) {
			return true
		}
	}
	return false
}

// literalPrivateGrant is the direct (non-DNS) check used by tests and the
// dialer: exact host (or IP literal) with an explicit matching port.
func literalPrivateGrant(host, portStr string, scopes []string) bool {
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return false
	}
	h := strings.ToLower(strings.Trim(host, "[]"))
	for _, raw := range scopes {
		ns, err := parseNetScope("http.request", raw, scopeWeb)
		if err != nil || ns.Implied {
			continue
		}
		if strings.EqualFold(ns.Host, h) && ns.Port == port {
			return true
		}
	}
	return false
}

// privateHostPort reports whether host[:port] is localhost or a private IP literal.
func privateHostPort(hostport string) bool {
	h := hostport
	if hh, _, err := net.SplitHostPort(hostport); err == nil {
		h = hh
	}
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(h, "[]"))
	return ip != nil && isPrivateIP(ip)
}

// parseBindAddr turns an http.serve scope into the address to listen on:
// a bare port binds loopback; addr:port binds that address (0.0.0.0 / [::]
// means external); port 0 picks a free port.
func parseBindAddr(scope string) (addr string, port int, err error) {
	host, p := "127.0.0.1", scope
	if i := strings.LastIndex(scope, ":"); i >= 0 {
		host, p = scope[:i], scope[i+1:]
		if host == "" || net.ParseIP(strings.Trim(host, "[]")) == nil && host != "localhost" {
			return "", 0, fmt.Errorf("http.serve needs a port or address:port, got %q", scope)
		}
	}
	port, err = strconv.Atoi(p)
	if err != nil || port < 0 || port > 65535 {
		return "", 0, fmt.Errorf("http.serve needs a port from 0 to 65535, got %q", scope)
	}
	return net.JoinHostPort(strings.Trim(host, "[]"), p), port, nil
}

func netFailure(op, host string, port int, err error) *VFailure {
	return NewFailure("%s: %v", op, err)
}
