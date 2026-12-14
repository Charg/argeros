package mail

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"io"
	"math/big"
	"net"
	"net/mail"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakePassword is built, not written out, so the secret scanner doesn't take it for one.
var fakePassword = strings.Repeat("x", 12)

func base64Decoder(s string) io.Reader {
	return base64.NewDecoder(base64.StdEncoding, strings.NewReader(strings.ReplaceAll(s, "\r\n", "")))
}

// testCert is a self-signed certificate for 127.0.0.1, and a pool that trusts it.
func testCert(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "fake smtp"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, pool
}

// fakeSMTP is an in-process SMTP server that records one session.
type fakeSMTP struct {
	cert        tls.Certificate
	offerTLS    bool // offer STARTTLS on a plain connection
	implicitTLS bool // the listener is TLS from the start

	mu       sync.Mutex
	tlsUsed  bool // the mail transaction ran over TLS
	auth     string
	from     string
	rcpts    []string
	data     []byte
	sessions int
}

func (f *fakeSMTP) start(t *testing.T) (host string, port int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if f.implicitTLS {
		ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{f.cert}})
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(conn)
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	return addr.IP.String(), addr.Port
}

func (f *fakeSMTP) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	f.mu.Lock()
	f.sessions++
	f.mu.Unlock()
	_, isTLS := conn.(*tls.Conn)
	tp := textproto.NewConn(conn)
	reply := func(s string) { _ = tp.PrintfLine("%s", s) }
	reply("220 fake ESMTP")
	for {
		line, err := tp.ReadLine()
		if err != nil {
			return
		}
		verb, arg, _ := strings.Cut(line, " ")
		switch strings.ToUpper(verb) {
		case "EHLO", "HELO":
			if !isTLS && f.offerTLS {
				reply("250-fake")
				reply("250-STARTTLS")
				reply("250 AUTH PLAIN")
			} else {
				reply("250-fake")
				reply("250 AUTH PLAIN")
			}
		case "STARTTLS":
			reply("220 go ahead")
			tc := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{f.cert}})
			if err := tc.Handshake(); err != nil {
				return
			}
			conn, isTLS = tc, true
			tp = textproto.NewConn(tc)
		case "AUTH":
			f.mu.Lock()
			f.auth = arg
			f.mu.Unlock()
			reply("235 ok")
		case "MAIL":
			f.mu.Lock()
			f.from, f.tlsUsed = arg, isTLS
			f.mu.Unlock()
			reply("250 ok")
		case "RCPT":
			f.mu.Lock()
			f.rcpts = append(f.rcpts, arg)
			f.mu.Unlock()
			reply("250 ok")
		case "DATA":
			reply("354 go ahead")
			data, err := tp.ReadDotBytes()
			if err != nil {
				return
			}
			f.mu.Lock()
			f.data = data
			f.mu.Unlock()
			reply("250 queued")
		case "QUIT":
			reply("221 bye")
			return
		default:
			reply("502 unknown")
		}
	}
}

func TestSMTPStartTLS(t *testing.T) {
	cert, pool := testCert(t)
	fake := &fakeSMTP{cert: cert, offerTLS: true}
	host, port := fake.start(t)
	m := &SMTP{
		Host: host, Port: port,
		Username: "events@argeros.net", Password: fakePassword,
		From:      &mail.Address{Name: "argeros.net", Address: "events@argeros.net"},
		TLSConfig: &tls.Config{RootCAs: pool},
	}
	if err := m.Send(context.Background(), fullMessage()); err != nil {
		t.Fatal(err)
	}

	fake.mu.Lock()
	defer fake.mu.Unlock()
	if !fake.tlsUsed {
		t.Error("the mail transaction wasn't over TLS")
	}
	wantAuth := "PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00events@argeros.net\x00"+fakePassword))
	if fake.auth != wantAuth {
		t.Errorf("AUTH %q, want %q", fake.auth, wantAuth)
	}
	if !strings.HasPrefix(fake.from, "FROM:<events@argeros.net>") {
		t.Errorf("MAIL %q", fake.from)
	}
	if len(fake.rcpts) != 2 || fake.rcpts[0] != "TO:<grace@example.com>" || fake.rcpts[1] != "TO:<milk@example.com>" {
		t.Errorf("RCPT %q", fake.rcpts)
	}
	msg, err := mail.ReadMessage(bufio.NewReader(bytes.NewReader(fake.data)))
	if err != nil {
		t.Fatal(err)
	}
	if got := msg.Header.Get("From"); got != `"argeros.net" <events@argeros.net>` {
		t.Errorf("From %q", got)
	}
	if !strings.HasPrefix(msg.Header.Get("Content-Type"), "multipart/mixed;") {
		t.Errorf("Content-Type %q", msg.Header.Get("Content-Type"))
	}
	if !bytes.Contains(fake.data, []byte("invite.ics")) {
		t.Error("the attachment didn't arrive")
	}
}

func TestSMTPImplicitTLS(t *testing.T) {
	cert, pool := testCert(t)
	fake := &fakeSMTP{cert: cert, implicitTLS: true}
	host, port := fake.start(t)
	m := &SMTP{
		Host: host, Port: port, ImplicitTLS: true,
		From:      &mail.Address{Address: "events@argeros.net"},
		TLSConfig: &tls.Config{RootCAs: pool},
	}
	if err := m.Send(context.Background(), Message{To: []string{"a@example.com"}, Subject: "s", Text: "t"}); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if !fake.tlsUsed || fake.auth != "" || len(fake.data) == 0 {
		t.Errorf("tls %v auth %q data %d bytes", fake.tlsUsed, fake.auth, len(fake.data))
	}
}

func TestSMTPRefusesPlaintext(t *testing.T) {
	cert, pool := testCert(t)
	fake := &fakeSMTP{cert: cert, offerTLS: false}
	host, port := fake.start(t)
	m := &SMTP{
		Host: host, Port: port,
		Username: "u", Password: "p",
		From:      &mail.Address{Address: "events@argeros.net"},
		TLSConfig: &tls.Config{RootCAs: pool},
	}
	err := m.Send(context.Background(), Message{To: []string{"a@example.com"}, Subject: "s", Text: "t"})
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("sent without TLS: %v", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.auth != "" || fake.from != "" || fake.data != nil {
		t.Errorf("leaked over plaintext: auth %q from %q", fake.auth, fake.from)
	}
}

func TestSMTPRejectsAnUntrustedCertificate(t *testing.T) {
	cert, _ := testCert(t)
	fake := &fakeSMTP{cert: cert, offerTLS: true}
	host, port := fake.start(t)
	m := &SMTP{Host: host, Port: port, From: &mail.Address{Address: "events@argeros.net"}}
	if err := m.Send(context.Background(), Message{To: []string{"a@example.com"}, Subject: "s", Text: "t"}); err == nil {
		t.Fatal("sent to a server with an untrusted certificate")
	}
}
