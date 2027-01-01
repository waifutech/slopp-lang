package slopp

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"io"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"
)

func TestNetConnectEchoAndHalfClose(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		io.Copy(io.Discard, conn)
		// peer half-closed output: reply and close
		conn.Write([]byte("got it"))
	}()
	it := NewInterp(1_000_000, 100)
	src := fmt.Sprintf(`
c = @net.connect("127.0.0.1", %d)
@stream.write(c.output, @bytes.from_text("ping"))
@stream.close(c.output)
@print(@bytes.to_text(@stream.read(c.input, {max: 32})))
@print(c.peer)
@stream.close(c.input)
`, port)
	caps := capsOf(t, it, map[string][]string{
		"net.connect": {fmt.Sprintf("127.0.0.1:%d", port)},
		"print":       nil, "bytes.to_text": nil, "bytes.from_text": nil,
	})
	out, err := runWith(t, it, caps, src)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "got it\n") || !strings.Contains(out, "127.0.0.1:") {
		t.Fatalf("output %q", out)
	}
	<-done
}

func TestNetConnectRefusedAndStall(t *testing.T) {
	// find a closed port
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	closedPort := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	it := NewInterp(1_000_000, 100)
	caps := capsOf(t, it, map[string][]string{
		"net.connect": {fmt.Sprintf("127.0.0.1:%d", closedPort)},
		"print":       nil, "bytes.to_text": nil, "bytes.from_text": nil,
	})
	out, err := runWith(t, it, caps, fmt.Sprintf(`
@print(message!(@net.connect("127.0.0.1", %d)))
`, closedPort))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "net.connect:") || !strings.Contains(out, "refused the connection") {
		t.Fatalf("refused output %q", out)
	}

	// stall: server accepts and never writes
	ln2, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln2.Close()
	p2 := ln2.Addr().(*net.TCPAddr).Port
	go func() {
		c, err := ln2.Accept()
		if err == nil {
			defer c.Close()
			time.Sleep(3 * time.Second)
		}
	}()
	it2 := NewInterp(1_000_000, 100)
	caps2 := capsOf(t, it2, map[string][]string{
		"net.connect": {fmt.Sprintf("127.0.0.1:%d", p2)},
		"print":       nil, "bytes.to_text": nil, "bytes.from_text": nil,
	})
	start := time.Now()
	out, err = runWith(t, it2, caps2, fmt.Sprintf(`
c = @net.connect("127.0.0.1", %d, {stall: 1})
@print(message!(@stream.read(c.input, {max: 4})))
@stream.close(c.input)
@stream.close(c.output)
`, p2))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "stalled") || time.Since(start) < 800*time.Millisecond {
		t.Fatalf("stall output %q after %s", out, time.Since(start))
	}
}

func makeTLSServer(t *testing.T) (net.Listener, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	leaf, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	return ln, pool
}

func TestNetConnectTLSCertificateFailure(t *testing.T) {
	ln, _ := makeTLSServer(t)
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	done := make(chan struct{})
	go func() {
		defer close(done)
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		io.Copy(io.Discard, c)
	}()
	it := NewInterp(1_000_000, 100)
	// No TestTLSRoots: the self-signed certificate is untrusted.
	caps := capsOf(t, it, map[string][]string{
		"net.connect": {fmt.Sprintf("127.0.0.1:%d", port)},
		"print":       nil,
	})
	out, err := runWith(t, it, caps, fmt.Sprintf(`
@print(message!(@net.connect("127.0.0.1", %d, {tls: true, stall: 2})))
`, port))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "net.connect: TLS with") || !strings.Contains(out, "certificate is not trusted") {
		t.Fatalf("TLS failure output %q", out)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("server did not finish")
	}
}

func TestNetConnectTLSAndClose(t *testing.T) {
	ln, roots := makeTLSServer(t)
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	done := make(chan struct{})
	go func() {
		defer close(done)
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 4)
		io.ReadFull(c, buf)
		c.Write([]byte("pong"))
		time.Sleep(200 * time.Millisecond)
	}()
	it := NewInterp(1_000_000, 100)
	it.TestTLSRoots = roots
	caps := capsOf(t, it, map[string][]string{
		"net.connect": {fmt.Sprintf("127.0.0.1:%d", port)},
		"print":       nil, "bytes.to_text": nil, "bytes.from_text": nil,
	})
	out, err := runWith(t, it, caps, fmt.Sprintf(`
c = @net.connect("127.0.0.1", %d, {tls: true, stall: 2})
@stream.write(c.output, @bytes.from_text("ping"))
@stream.close(c.output)
@print(@bytes.to_text(@stream.read(c.input, {max: 16})))
@stream.close(c.input)
`, port))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "pong\n") {
		t.Fatalf("TLS output %q", out)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("server did not finish")
	}
}
