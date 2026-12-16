// Package fakesmtp is a scripted SMTP server for tests (ADR 0035), written
// in Pannier so the tests need no dependency and never send real email.
package fakesmtp

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"fmt"
	"math/big"
	"net"
	"net/textproto"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Server is a scripted SMTP server on 127.0.0.1. Each field changes what
// it offers or answers.
type Server struct {
	// ImplicitTLS speaks TLS from the first byte; StartTLS offers it.
	ImplicitTLS, StartTLS bool
	// Cert is the server's certificate; by default one for localhost and
	// 127.0.0.1 signed by Pool.
	Cert *tls.Certificate
	// Auth lists the mechanisms offered; User and Pass are the account.
	Auth       []string
	User, Pass string
	// Size is the SIZE offered, 0 for none.
	Size int
	// MailReply answers MAIL FROM ("" is 250).
	MailReply string
	// Refuse answers RCPT TO for an address with this reply.
	Refuse map[string]string
	// DataReply answers the end of the message ("" is 250).
	DataReply string
	// Banner replaces the greeting with these bytes, for a service that is
	// not a mail server.
	Banner string
	// Silent never greets, for the timeouts.
	Silent bool
	// EchoAuth repeats what the client sent at sign-in in its refusal, as
	// some servers do, to check that it is scrubbed.
	EchoAuth bool

	ln       net.Listener
	mu       sync.Mutex
	received []Received
}

// Received is a message the server accepted.
type Received struct {
	From      string
	To        []string
	Data      string
	Mechanism string
	TLS       bool
}

var (
	certOnce  sync.Once
	testCert  tls.Certificate
	testPool  *x509.CertPool
	otherCert tls.Certificate
)

// Pool returns the test certificate authority, which signed the server's
// certificates.
func Pool() *x509.CertPool { certs(); return testPool }

// OtherCert returns a certificate for mail.other.example, not for the
// address the server listens on.
func OtherCert() *tls.Certificate { certs(); return &otherCert }

// certs makes a certificate for localhost and 127.0.0.1, signed by a test
// authority in testPool, and one for another name.
func certs() {
	certOnce.Do(func() {
		caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		caTmpl := &x509.Certificate{
			SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test CA"},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
			IsCA: true, KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true,
		}
		caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
		if err != nil {
			panic(err)
		}
		ca, _ := x509.ParseCertificate(caDER)
		testPool = x509.NewCertPool()
		testPool.AddCert(ca)
		leaf := func(names []string, ips []net.IP) tls.Certificate {
			key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			tmpl := &x509.Certificate{
				SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: names[0]},
				NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
				DNSNames: names, IPAddresses: ips, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			}
			der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
			if err != nil {
				panic(err)
			}
			return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
		}
		testCert = leaf([]string{"localhost"}, []net.IP{net.ParseIP("127.0.0.1")})
		otherCert = leaf([]string{"mail.other.example"}, nil)
	})
}

// Start listens on 127.0.0.1 and serves until the test ends. It returns
// the port.
func (s *Server) Start(t testing.TB) int {
	t.Helper()
	certs()
	if s.Cert == nil {
		s.Cert = &testCert
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.ln = ln
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

// SetMailReply changes the answer to MAIL FROM while the server runs.
func (s *Server) SetMailReply(reply string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.MailReply = reply
}

// Messages returns what the server accepted, in order.
func (s *Server) Messages() []Received {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.received)
}

func (s *Server) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	encrypted := false
	if s.ImplicitTLS {
		tc := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{*s.Cert}})
		if err := tc.Handshake(); err != nil {
			return
		}
		conn, encrypted = tc, true
	}
	if s.Silent {
		time.Sleep(5 * time.Second)
		return
	}
	if s.Banner != "" {
		_, _ = conn.Write([]byte(s.Banner))
		return
	}
	text := textproto.NewConn(conn)
	reply := func(format string, args ...any) { _ = text.PrintfLine(format, args...) }
	reply("220 fake.test ESMTP ready")
	var msg Received
	signedIn := false
	for {
		line, err := text.ReadLine()
		if err != nil {
			return
		}
		verb, arg, _ := strings.Cut(line, " ")
		switch strings.ToUpper(verb) {
		case "EHLO":
			lines := []string{"fake.test"}
			if s.StartTLS && !encrypted {
				lines = append(lines, "STARTTLS")
			}
			if len(s.Auth) > 0 {
				lines = append(lines, "AUTH "+strings.Join(s.Auth, " "))
			}
			if s.Size > 0 {
				lines = append(lines, fmt.Sprintf("SIZE %d", s.Size))
			}
			for i, l := range lines {
				sep := "-"
				if i == len(lines)-1 {
					sep = " "
				}
				reply("250%s%s", sep, l)
			}
		case "HELO":
			reply("250 fake.test")
		case "STARTTLS":
			if !s.StartTLS || encrypted {
				reply("502 5.5.1 not offered")
				continue
			}
			reply("220 2.0.0 go ahead")
			tc := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{*s.Cert}})
			if err := tc.Handshake(); err != nil {
				return
			}
			conn, encrypted = tc, true
			text = textproto.NewConn(conn)
			reply = func(format string, args ...any) { _ = text.PrintfLine(format, args...) }
		case "AUTH":
			mech, initial, _ := strings.Cut(arg, " ")
			mech = strings.ToUpper(mech)
			user, pass, ok := s.authenticate(text, mech, initial)
			if ok && user == s.User && pass == s.Pass {
				signedIn = true
				msg.Mechanism = mech
				reply("235 2.7.0 Authentication succeeded")
				continue
			}
			if s.EchoAuth {
				reply("535 5.7.8 Authentication failed for %s (%s) %s", initial, base64.StdEncoding.EncodeToString([]byte(pass)), pass)
				continue
			}
			reply("535 5.7.8 Authentication failed")
		case "MAIL":
			if s.User != "" && !signedIn {
				reply("530 5.7.0 Authentication required")
				continue
			}
			s.mu.Lock()
			mailReply := s.MailReply
			s.mu.Unlock()
			if mailReply != "" {
				reply("%s", mailReply)
				continue
			}
			msg.From = strings.Trim(strings.TrimPrefix(strings.SplitN(arg, " ", 2)[0], "FROM:"), "<>")
			reply("250 2.1.0 OK")
		case "RCPT":
			to := strings.Trim(strings.TrimPrefix(arg, "TO:"), "<>")
			if r, ok := s.Refuse[to]; ok {
				reply("%s", r)
				continue
			}
			msg.To = append(msg.To, to)
			reply("250 2.1.5 OK")
		case "DATA":
			reply("354 go ahead")
			data, err := text.ReadDotBytes()
			if err != nil {
				return
			}
			if s.DataReply != "" {
				reply("%s", s.DataReply)
				continue
			}
			msg.Data, msg.TLS = string(data), encrypted
			s.mu.Lock()
			s.received = append(s.received, msg)
			s.mu.Unlock()
			msg = Received{Mechanism: msg.Mechanism}
			reply("250 2.0.0 OK queued as ABC123")
		case "RSET", "NOOP":
			reply("250 OK")
		case "QUIT":
			reply("221 bye")
			return
		default:
			reply("500 5.5.2 unknown command")
		}
	}
}

// authenticate runs one AUTH exchange and returns what the client sent.
func (s *Server) authenticate(text *textproto.Conn, mech, initial string) (user, pass string, ok bool) {
	if !slices.Contains(s.Auth, mech) {
		return "", "", false
	}
	ask := func(challenge string) string {
		_ = text.PrintfLine("334 %s", base64.StdEncoding.EncodeToString([]byte(challenge)))
		line, _ := text.ReadLine()
		b, _ := base64.StdEncoding.DecodeString(line)
		return string(b)
	}
	switch mech {
	case "PLAIN":
		var raw string
		if initial != "" {
			b, _ := base64.StdEncoding.DecodeString(initial)
			raw = string(b)
		} else {
			raw = ask("")
		}
		parts := strings.Split(raw, "\x00")
		if len(parts) != 3 {
			return "", "", false
		}
		return parts[1], parts[2], true
	case "LOGIN":
		user = ask("Username:")
		pass = ask("Password:")
		return user, pass, true
	case "CRAM-MD5":
		challenge := "<1896.697170952@fake.test>"
		answer := ask(challenge)
		name, digest, _ := strings.Cut(answer, " ")
		h := hmac.New(md5.New, []byte(s.Pass))
		h.Write([]byte(challenge))
		if fmt.Sprintf("%x", h.Sum(nil)) == digest {
			return name, s.Pass, true
		}
		return name, "", false
	}
	return "", "", false
}
