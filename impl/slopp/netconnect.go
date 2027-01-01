package slopp

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func (p netPolicy) allows(host string, port int) bool {
	for _, s := range p.scopes {
		if s.matches(strings.ToLower(strings.Trim(host, "[]")), port) {
			return true
		}
	}
	return false
}

// netConnect is @net.connect(host, port, {timeout, stall, tls}).
func (it *Interp) netConnect(c *Ctx, scopes []string, a []Value) (Value, error) {
	rawHost, fl := wantStr("@net.connect", a[0])
	if fl != nil {
		return fl, nil
	}
	host := strings.TrimSpace(string(rawHost))
	if host == "" {
		return NewFailure("net.connect: host must be a non-empty string"), nil
	}
	bareHost := strings.Trim(host, "[]")
	if strings.Contains(host, ":") && strings.HasPrefix(host, "[") != strings.HasSuffix(host, "]") && net.ParseIP(bareHost) == nil {
		return NewFailure("net.connect: bad host %q", host), nil
	}
	portV, fl := wantInt("@net.connect", a[1])
	if fl != nil {
		return fl, nil
	}
	if portV < 1 || portV > 65535 {
		return NewFailure("net.connect: port must be a whole number from 1 to 65535, got %d", portV), nil
	}
	port := int(portV)
	timeout := 30 * time.Second
	stall := 60 * time.Second
	useTLS := false
	if len(a) == 3 {
		opts, fl := wantRec("@net.connect", a[2])
		if fl != nil {
			return fl, nil
		}
		var bad *VFailure
		opts.each(func(k string, v Value) {
			if bad != nil {
				return
			}
			switch k {
			case "timeout":
				secs, ok := asFloat(v)
				if !ok || float64(secs) <= 0 {
					bad = NewFailure("net.connect: timeout needs a positive number of seconds")
					return
				}
				timeout = time.Duration(float64(secs) * float64(time.Second))
			case "stall":
				secs, ok := asFloat(v)
				if !ok || float64(secs) <= 0 {
					bad = NewFailure("net.connect: stall needs a positive number of seconds")
					return
				}
				stall = time.Duration(float64(secs) * float64(time.Second))
			case "tls":
				b, ok := v.(VBool)
				if !ok {
					bad = NewFailure("net.connect: tls needs true or false")
					return
				}
				useTLS = bool(b)
			default:
				bad = NewFailure("net.connect: unknown option %s (use timeout, stall and tls)", k)
			}
		})
		if bad != nil {
			return bad, nil
		}
	}
	pol := newNetPolicy("net.connect", scopes, scopeExact, it.netHooks())
	if !pol.allows(bareHost, port) {
		return NewFailure("net.connect: %s is not granted; run with --caps=net.connect:%s:%d", net.JoinHostPort(bareHost, strconv.Itoa(port)), bareHost, port), nil
	}
	// Reserve two stream slots before doing any network work.
	sh := it.shared
	sh.mu.Lock()
	if len(sh.streams)+2 > streamMaxOpen {
		sh.mu.Unlock()
		return NewFailure("net.connect: too many open streams (%d); close some first", streamMaxOpen), nil
	}
	sh.mu.Unlock()

	ctx, cancel := context.WithTimeout(it.taskCtx(), timeout)
	defer cancel()
	conn, peerIP, err := pol.dial(ctx, bareHost, port)
	if err != nil {
		if ctx.Err() != nil || it.taskCtx().Err() != nil {
			if it.taskCtx().Err() != nil {
				return nil, &cancelError{}
			}
			return NewFailure("net.connect: connecting to %s:%d timed out after %ss", bareHost, port, formatNumber(timeout.Seconds())), nil
		}
		msg := err.Error()
		switch {
		case strings.Contains(msg, "no such host") || strings.Contains(msg, "lookup "):
			return NewFailure("net.connect: cannot resolve %s: %s", bareHost, msg), nil
		case errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(msg, "connection refused") || strings.Contains(strings.ToLower(msg), "connectex"):
			return NewFailure("net.connect: %s:%d refused the connection", bareHost, port), nil
		}
		return NewFailure("net.connect: %v", err), nil
	}
	if useTLS {
		roots := (*x509.CertPool)(nil)
		if hk := it.netHooks(); hk != nil {
			roots = hk.roots
		}
		tc := tls.Client(conn, &tls.Config{
			ServerName: bareHost,
			RootCAs:    roots,
			MinVersion: tls.VersionTLS12,
		})
		if terr := tc.HandshakeContext(ctx); terr != nil {
			conn.Close()
			if it.taskCtx().Err() != nil {
				return nil, &cancelError{}
			}
			if ctx.Err() != nil {
				return NewFailure("net.connect: TLS handshake with %s timed out after %ss", bareHost, formatNumber(timeout.Seconds())), nil
			}
			return tlsConnectFailure(bareHost, terr), nil
		}
		conn = tc
	}
	peer := net.JoinHostPort(peerIP.String(), strconv.Itoa(port))
	in, out, fl := it.newSocketStreams(conn, stall)
	if fl != nil {
		conn.Close()
		return fl, nil
	}
	return NewRecord([]string{"input", "output", "peer"}, []Value{in, out, VString(peer)}), nil
}

func tlsConnectFailure(host string, err error) *VFailure {
	var unk x509.UnknownAuthorityError
	var hn x509.HostnameError
	var inv x509.CertificateInvalidError
	switch {
	case errors.As(err, &unk):
		return NewFailure("net.connect: TLS with %s failed: certificate is not trusted", host)
	case errors.As(err, &hn):
		return NewFailure("net.connect: TLS with %s failed: certificate is for %s, not %s", host, hn.Certificate.Subject.CommonName, host)
	case errors.As(err, &inv):
		if inv.Reason == x509.Expired {
			return NewFailure("net.connect: TLS with %s failed: certificate expired or not yet valid", host)
		}
		return NewFailure("net.connect: TLS with %s failed: %v", host, err)
	}
	return NewFailure("net.connect: TLS with %s failed: %v", host, err)
}

var _ io.Reader = (*socketBodyReader)(nil)

type socketBodyReader struct {
	st *streamState
}

func (r *socketBodyReader) Read(p []byte) (int, error) {
	st := r.st
	if st == nil || st.b == nil {
		return 0, io.EOF
	}
	n, err := st.b.read(p, st.h)
	if err != nil && !errors.Is(err, io.EOF) {
		return n, err
	}
	return n, err
}
