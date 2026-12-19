package digest

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"fmt"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

const testMailHost = "mail.example.test"

func testCert(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: testMailHost},
		DNSNames: []string{testMailHost}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(c)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}, pool
}

// fakeSMTP speaks just enough SMTP for net/smtp: EHLO, STARTTLS, AUTH PLAIN, MAIL, RCPT, DATA, QUIT.
type fakeSMTP struct {
	cert     tls.Certificate
	starttls bool
	implicit bool
	reject   bool

	mu   sync.Mutex
	got  []received
	addr string
}

type received struct {
	from, auth string
	rcpt       []string
	data       string
	tls        bool
}

func startSMTP(t *testing.T, f *fakeSMTP) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if f.implicit {
		ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{f.cert}})
	}
	f.addr = ln.Addr().String()
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakeSMTP) serve(c net.Conn) {
	defer c.Close()
	_, isTLS := c.(*tls.Conn)
	r, w := bufio.NewReader(c), bufio.NewWriter(c)
	say := func(s string) { w.WriteString(s + "\r\n"); w.Flush() }
	say("220 " + testMailHost + " ESMTP")
	var cur received
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.TrimRight(line, "\r\n")
		up := strings.ToUpper(cmd)
		switch {
		case strings.HasPrefix(up, "EHLO"):
			w.WriteString("250-" + testMailHost + "\r\n")
			if f.starttls && !isTLS {
				w.WriteString("250-STARTTLS\r\n")
			}
			say("250 AUTH PLAIN")
		case up == "STARTTLS":
			say("220 go ahead")
			tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{f.cert}})
			if tc.Handshake() != nil {
				return
			}
			c, isTLS = tc, true
			r, w = bufio.NewReader(c), bufio.NewWriter(c)
		case strings.HasPrefix(up, "AUTH PLAIN"):
			b, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(cmd[len("AUTH PLAIN"):]))
			cur.auth = string(b)
			say("235 ok")
		case strings.HasPrefix(up, "MAIL FROM:"):
			cur.from = cmd[len("MAIL FROM:"):]
			say("250 ok")
		case strings.HasPrefix(up, "RCPT TO:"):
			if f.reject {
				say("550 no such user")
				continue
			}
			cur.rcpt = append(cur.rcpt, cmd[len("RCPT TO:"):])
			say("250 ok")
		case up == "DATA":
			say("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			cur.data, cur.tls = b.String(), isTLS
			f.mu.Lock()
			f.got = append(f.got, cur)
			f.mu.Unlock()
			cur = received{}
			say("250 queued")
		case up == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func (f *fakeSMTP) received() []received {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]received(nil), f.got...)
}

func testSender(f *fakeSMTP, host, port string, pool *x509.CertPool) *SMTP {
	s := &SMTP{Host: host, Port: port, User: "bot", Pass: "s3cret", From: "Artifold <digest@example.test>"}
	s.rootCAs = pool
	s.dial = func(ctx context.Context, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", f.addr)
	}
	return s
}

func TestSMTPStartTLSSendsWithAuth(t *testing.T) {
	cert, pool := testCert(t)
	f := startSMTP(t, &fakeSMTP{cert: cert, starttls: true})
	s := testSender(f, testMailHost, "587", pool)
	if err := s.Send(context.Background(), "an@example.test", []byte("Subject: hi\r\n\r\nbody\r\n")); err != nil {
		t.Fatal(err)
	}
	got := f.received()
	if len(got) != 1 || !got[0].tls || got[0].auth != "\x00bot\x00s3cret" || got[0].from != "<digest@example.test>" ||
		len(got[0].rcpt) != 1 || got[0].rcpt[0] != "<an@example.test>" || !strings.Contains(got[0].data, "body") {
		t.Fatalf("received %+v", got)
	}
}

func TestSMTPRefusesPlaintextToRemoteHost(t *testing.T) {
	cert, pool := testCert(t)
	f := startSMTP(t, &fakeSMTP{cert: cert})
	s := testSender(f, testMailHost, "587", pool)
	if err := s.Send(context.Background(), "an@example.test", []byte("x\r\n")); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("err = %v", err)
	}
	if len(f.received()) != 0 {
		t.Fatal("message sent without TLS")
	}
}

func TestSMTPRejectsUntrustedCert(t *testing.T) {
	cert, _ := testCert(t)
	f := startSMTP(t, &fakeSMTP{cert: cert, starttls: true})
	s := testSender(f, testMailHost, "587", x509.NewCertPool())
	if err := s.Send(context.Background(), "an@example.test", []byte("x\r\n")); err == nil {
		t.Fatal("untrusted certificate accepted")
	}
}

func TestSMTPLoopbackAllowsPlaintext(t *testing.T) {
	f := startSMTP(t, &fakeSMTP{})
	s := testSender(f, "127.0.0.1", "25", nil)
	s.User, s.Pass = "", ""
	if err := s.Send(context.Background(), "an@example.test", []byte("x\r\n")); err != nil {
		t.Fatal(err)
	}
	if got := f.received(); len(got) != 1 || got[0].tls {
		t.Fatalf("received %+v", got)
	}
}

func TestSMTPImplicitTLSOn465(t *testing.T) {
	cert, pool := testCert(t)
	f := startSMTP(t, &fakeSMTP{cert: cert, implicit: true})
	s := testSender(f, testMailHost, "465", pool)
	if err := s.Send(context.Background(), "an@example.test", []byte("x\r\n")); err != nil {
		t.Fatal(err)
	}
	if got := f.received(); len(got) != 1 || !got[0].tls {
		t.Fatalf("received %+v", got)
	}
}

func TestSMTPReportsRejectedRecipient(t *testing.T) {
	cert, pool := testCert(t)
	f := startSMTP(t, &fakeSMTP{cert: cert, starttls: true, reject: true})
	if err := testSender(f, testMailHost, "587", pool).Send(context.Background(), "an@example.test", []byte("x\r\n")); err == nil {
		t.Fatal("rejected recipient not reported")
	}
}

func TestSMTPErrorsNeverCarryPassword(t *testing.T) {
	s := &SMTP{Host: testMailHost, Port: "587", User: "bot", Pass: "s3cret", From: "digest@example.test"}
	s.dial = func(context.Context, string) (net.Conn, error) { return nil, net.ErrClosed }
	err := s.Send(context.Background(), "an@example.test", []byte("x"))
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(fmt.Sprintf("%v %+v", s, *s), "s3cret") {
		t.Fatal("formatted sender shows the password")
	}
}
