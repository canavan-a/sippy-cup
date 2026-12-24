package voip

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emiago/sipgo"

	"main/config"
)

// testCert is a self-signed certificate for 127.0.0.1, and its PEM file. RSA,
// like VoIP.ms's, so RSA key exchange can be tested.
func testCert(t *testing.T) (tls.Certificate, string) {
	t.Helper()
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fake voip.ms"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, file
}

// newFakeTLS is the fake registrar on SIP over TLS (Encrypted SIP Traffic).
func newFakeTLS(t *testing.T, cert tls.Certificate) *fakeVoIPms {
	t.Helper()
	// What the real POPs accept (newyork3, Dec 2026): TLS 1.2 with RSA key
	// exchange only, no ECDHE, none of which Go offers by default.
	l, err := tls.Listen("tcp4", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert},
		MaxVersion:   tls.VersionTLS12,
		CipherSuites: []uint16{tls.TLS_RSA_WITH_AES_256_GCM_SHA384, tls.TLS_RSA_WITH_AES_128_GCM_SHA256},
	})
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeVoIPms{t: t, port: l.Addr().(*net.TCPAddr).Port}
	f.ua, _ = sipgo.NewUA(sipgo.WithUserAgent("voipms"))
	f.srv, _ = sipgo.NewServer(f.ua)
	f.client, _ = sipgo.NewClient(f.ua)
	f.handle(nil)
	go func() { _ = f.srv.ServeTLS(l) }()
	t.Cleanup(func() { f.ua.Close(); l.Close() })
	return f
}

func startTLSLine(t *testing.T, f *fakeVoIPms, ca string) (*Line, chan State) {
	t.Helper()
	cfg := config.SIP{
		Server: "127.0.0.1", Port: f.port, Transport: "tls", TLSCAFile: ca,
		User: testUser, Password: testPass, DID: "+15185953475",
	}
	l := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	states := make(chan State, 16)
	l.OnState = func(s State) { states <- s }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = l.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return l, states
}

// Over TLS: register, text out, and a text in down the same connection.
func TestTLSRegisterAndText(t *testing.T) {
	cert, ca := testCert(t)
	f := newFakeTLS(t, cert)
	l, states := startTLSLine(t, f, ca)
	s := waitState(t, states, "registered")
	if !strings.Contains(s.Contact, "transport=tls") {
		t.Fatalf("contact %q", s.Contact)
	}
	got := make(chan string, 2)
	l.OnText = func(from, body, callID string) { got <- from + ": " + body }
	if err := l.SendText(context.Background(), "+15185550001", "hi over tls"); err != nil {
		t.Fatal(err)
	}
	res, err := f.sendText("15185550002", "back down the same connection")
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("inbound MESSAGE: %v %v", res, err)
	}
	select {
	case g := <-got:
		if g != "+15185550002: back down the same connection" {
			t.Fatalf("OnText got %q", g)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("OnText never fired")
	}
}

// A certificate we don't trust: never registers.
func TestTLSUntrustedServer(t *testing.T) {
	cert, _ := testCert(t)
	_, otherCA := testCert(t)
	f := newFakeTLS(t, cert)
	_, states := startTLSLine(t, f, otherCA)
	s := waitState(t, states, "failed")
	if !strings.Contains(s.Error, "certificate") {
		t.Fatalf("error %q", s.Error)
	}
}
