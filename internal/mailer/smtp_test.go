package mailer_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"go.laravel.com/mail"

	"github.com/panniercms/pannier/internal/fakesmtp"
	"github.com/panniercms/pannier/internal/golden"
	"github.com/panniercms/pannier/internal/mailer"
)

const password = "correct horse battery staple"

func testEmail(to ...string) *mail.Email {
	if len(to) == 0 {
		to = []string{"ada@example.com"}
	}
	email := &mail.Email{
		ID:      "0193e7c0-0000-7000-8000-000000000001",
		From:    mail.Addr("hello@example.com", "Example"),
		Subject: "Hello",
		Text:    "Hello from the tests.\n.\nA line with only a dot above.",
	}
	for _, a := range to {
		email.To = append(email.To, mail.Addr(a))
	}
	return email
}

// smtpTo returns an SMTP transport for the fake on 127.0.0.1.
func smtpTo(port int, encryption mailer.Encryption) *mailer.SMTP {
	return &mailer.SMTP{
		Host: "127.0.0.1", Port: port, Encryption: encryption,
		Username: "hello@example.com", Password: mailer.NewSecret(password),
		RootCAs: fakesmtp.Pool(), HELO: "pannier.test",
	}
}

func smtpError(t *testing.T, err error) *mailer.SMTPError {
	t.Helper()
	var e *mailer.SMTPError
	if !errors.As(err, &e) {
		t.Fatalf("got %v (%T), want an *SMTPError", err, err)
	}
	return e
}

func stages(trace *mailer.Trace) string {
	var out []string
	for _, s := range trace.Steps {
		mark := "ok"
		if !s.OK {
			mark = "failed"
		}
		out = append(out, s.Stage+":"+mark)
	}
	return strings.Join(out, " ")
}

func conversation(trace *mailer.Trace) string {
	var b strings.Builder
	for _, l := range trace.Conversation {
		who := "S: "
		if l.Client {
			who = "C: "
		}
		b.WriteString(who + l.Text + "\n")
	}
	return b.String()
}

// noSecrets fails when text holds the password in any form.
func noSecrets(t *testing.T, what, text string) {
	t.Helper()
	for _, form := range []string{
		password,
		base64.StdEncoding.EncodeToString([]byte(password)),
		base64.StdEncoding.EncodeToString([]byte("\x00hello@example.com\x00" + password)),
	} {
		if strings.Contains(text, form) {
			t.Fatalf("%s holds the password (%q):\n%s", what, form, text)
		}
	}
}

func TestSMTPStartTLSSendsOverTLS(t *testing.T) {
	fake := &fakesmtp.Server{StartTLS: true, Auth: []string{"PLAIN", "LOGIN"}, User: "hello@example.com", Pass: password}
	port := fake.Start(t)
	trace := &mailer.Trace{}
	if err := mailer.SendTrace(context.Background(), smtpTo(port, mailer.StartTLS), testEmail(), trace); err != nil {
		t.Fatal(err)
	}
	got := fake.Messages()
	if len(got) != 1 || !got[0].TLS || got[0].Mechanism != "PLAIN" || got[0].From != "hello@example.com" || got[0].To[0] != "ada@example.com" {
		t.Fatalf("the server received %+v", got)
	}
	// Dot-stuffed by the client, and unstuffed by the server.
	if !strings.Contains(got[0].Data, "\r\n.\r\nA line with only a dot above.") && !strings.Contains(got[0].Data, "\n.\n") {
		t.Fatalf("the body was not sent as written: %q", got[0].Data)
	}
	if s := stages(trace); s != "connect:ok tls:ok auth:ok from:ok rcpt:ok data:ok" {
		t.Fatalf("steps: %s", s)
	}
	if trace.Steps[1].TLSVersion != "TLS 1.3" || trace.Steps[1].CertExpires.IsZero() {
		t.Fatalf("the TLS step is %+v", trace.Steps[1])
	}
	talk := conversation(trace)
	noSecrets(t, "the conversation", talk)
	for _, want := range []string{"C: STARTTLS", "C: AUTH PLAIN [hidden]", "S: 235 2.7.0 Authentication succeeded", "C: MAIL FROM:<hello@example.com>", "C: [the message, "} {
		if !strings.Contains(talk, want) {
			t.Errorf("the conversation lacks %q:\n%s", want, talk)
		}
	}
	if strings.Contains(talk, "Hello from the tests") {
		t.Errorf("the conversation holds the message:\n%s", talk)
	}
}

func TestSMTPStartTLSIsRequired(t *testing.T) {
	fake := &fakesmtp.Server{Auth: []string{"PLAIN"}, User: "hello@example.com", Pass: password}
	port := fake.Start(t)
	trace := &mailer.Trace{}
	err := mailer.SendTrace(context.Background(), smtpTo(port, mailer.StartTLS), testEmail(), trace)
	e := smtpError(t, err)
	if e.Stage != mailer.StageTLS || e.Kind != mailer.KindNoStartTLS || !e.Permanent() {
		t.Fatalf("got %+v, want a permanent no_starttls error", e)
	}
	if len(fake.Messages()) != 0 || strings.Contains(conversation(trace), "C: AUTH") {
		t.Fatalf("it went on without TLS:\n%s", conversation(trace))
	}
}

func TestSMTPImplicitTLS(t *testing.T) {
	fake := &fakesmtp.Server{ImplicitTLS: true, Auth: []string{"PLAIN"}, User: "hello@example.com", Pass: password}
	port := fake.Start(t)
	if err := smtpTo(port, mailer.TLS).Send(context.Background(), testEmail()); err != nil {
		t.Fatal(err)
	}
	if got := fake.Messages(); len(got) != 1 || !got[0].TLS {
		t.Fatalf("the server received %+v", got)
	}
}

func TestSMTPAuthMechanisms(t *testing.T) {
	for _, c := range []struct {
		offered []string
		auth    mailer.Auth
		want    string
	}{
		{[]string{"PLAIN"}, mailer.AuthPlain, "PLAIN"},
		{[]string{"LOGIN"}, mailer.AuthLogin, "LOGIN"},
		{[]string{"CRAM-MD5"}, mailer.AuthCRAMMD5, "CRAM-MD5"},
		{[]string{"CRAM-MD5", "LOGIN", "PLAIN"}, mailer.AuthAuto, "PLAIN"},
		{[]string{"CRAM-MD5", "LOGIN"}, mailer.AuthAuto, "LOGIN"},
		{[]string{"CRAM-MD5"}, mailer.AuthAuto, "CRAM-MD5"},
	} {
		t.Run(fmt.Sprint(c.auth, c.offered), func(t *testing.T) {
			fake := &fakesmtp.Server{ImplicitTLS: true, Auth: c.offered, User: "hello@example.com", Pass: password}
			port := fake.Start(t)
			s := smtpTo(port, mailer.TLS)
			s.Auth = c.auth
			trace := &mailer.Trace{}
			if err := mailer.SendTrace(context.Background(), s, testEmail(), trace); err != nil {
				t.Fatal(err)
			}
			if got := fake.Messages(); len(got) != 1 || got[0].Mechanism != c.want {
				t.Fatalf("signed in with %+v, want %s", got, c.want)
			}
			noSecrets(t, "the conversation", conversation(trace))
		})
	}

	// A mechanism the server does not offer, and no mechanism at all.
	fake := &fakesmtp.Server{ImplicitTLS: true, Auth: []string{"PLAIN"}, User: "hello@example.com", Pass: password}
	port := fake.Start(t)
	s := smtpTo(port, mailer.TLS)
	s.Auth = mailer.AuthCRAMMD5
	if e := smtpError(t, s.Send(context.Background(), testEmail())); e.Kind != mailer.KindNoMechanism || !e.Permanent() {
		t.Fatalf("got %+v", e)
	}
}

func TestSMTPCertificatesAreChecked(t *testing.T) {
	fake := &fakesmtp.Server{ImplicitTLS: true, Cert: fakesmtp.OtherCert()}
	port := fake.Start(t)
	e := smtpError(t, smtpTo(port, mailer.TLS).Send(context.Background(), testEmail()))
	if e.Stage != mailer.StageTLS || e.Kind != mailer.KindCertificate || !e.Permanent() {
		t.Fatalf("a certificate for another name gave %+v", e)
	}

	// The test authority is not trusted without RootCAs.
	trusted := &fakesmtp.Server{StartTLS: true}
	port = trusted.Start(t)
	s := smtpTo(port, mailer.StartTLS)
	s.RootCAs = nil
	if e := smtpError(t, s.Send(context.Background(), testEmail())); e.Kind != mailer.KindCertificate {
		t.Fatalf("an unknown authority gave %+v", e)
	}
	if len(fake.Messages())+len(trusted.Messages()) != 0 {
		t.Fatal("a message was sent over a connection with a bad certificate")
	}
}

func TestSMTPTimeouts(t *testing.T) {
	fake := &fakesmtp.Server{Silent: true}
	port := fake.Start(t)
	s := smtpTo(port, mailer.NoEncryption)
	s.ReplyTimeout = 200 * time.Millisecond
	start := time.Now()
	e := smtpError(t, s.Send(context.Background(), testEmail()))
	if e.Kind != mailer.KindTimeout || e.Permanent() || time.Since(start) > 3*time.Second {
		t.Fatalf("got %+v after %s, want a temporary timeout", e, time.Since(start))
	}

	// The context's deadline wins, and so does the whole conversation's.
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	s.ReplyTimeout = 0
	if e := smtpError(t, s.Send(ctx, testEmail())); e.Kind != mailer.KindTimeout {
		t.Fatalf("the context's deadline gave %+v", e)
	}
	s.Timeout = 200 * time.Millisecond
	if e := smtpError(t, s.Send(context.Background(), testEmail())); e.Kind != mailer.KindTimeout {
		t.Fatalf("the whole conversation's timeout gave %+v", e)
	}
}

func TestSMTPRefusedConnectionIsTemporary(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	e := smtpError(t, smtpTo(port, mailer.StartTLS).Send(context.Background(), testEmail()))
	if e.Stage != mailer.StageConnect || e.Kind != mailer.KindUnreachable || e.Permanent() {
		t.Fatalf("got %+v, want a temporary unreachable error", e)
	}
}

func TestSMTPRepliesTemporaryAndPermanent(t *testing.T) {
	for _, c := range []struct {
		reply     string
		permanent bool
		enhanced  string
	}{
		{"451 4.3.0 Try again later", false, "4.3.0"},
		{"550 5.7.1 Sender not allowed", true, "5.7.1"},
	} {
		fake := &fakesmtp.Server{StartTLS: true, Auth: []string{"PLAIN"}, User: "hello@example.com", Pass: password, MailReply: c.reply}
		port := fake.Start(t)
		e := smtpError(t, smtpTo(port, mailer.StartTLS).Send(context.Background(), testEmail()))
		if e.Stage != mailer.StageFrom || e.Permanent() != c.permanent || e.Enhanced != c.enhanced || e.Code == 0 {
			t.Fatalf("%q gave %+v (permanent %v)", c.reply, e, e.Permanent())
		}
	}

	fake := &fakesmtp.Server{StartTLS: true, Auth: []string{"PLAIN"}, User: "hello@example.com", Pass: "another password"}
	port := fake.Start(t)
	e := smtpError(t, smtpTo(port, mailer.StartTLS).Send(context.Background(), testEmail()))
	if e.Stage != mailer.StageAuth || e.Code != 535 || e.Enhanced != "5.7.8" || !e.Permanent() {
		t.Fatalf("a wrong password gave %+v", e)
	}
}

func TestSMTPSomeRecipientsRefused(t *testing.T) {
	fake := &fakesmtp.Server{StartTLS: true, Refuse: map[string]string{"gone@example.com": "550 5.1.1 No such user"}}
	port := fake.Start(t)
	s := smtpTo(port, mailer.StartTLS)
	s.Username = ""
	trace := &mailer.Trace{}
	e := smtpError(t, mailer.SendTrace(context.Background(), s, testEmail("ada@example.com", "gone@example.com"), trace))
	if e.Kind != mailer.KindRecipients || !e.Permanent() || len(e.Refused) != 1 || e.Refused[0] != "gone@example.com" {
		t.Fatalf("got %+v", e)
	}
	if got := fake.Messages(); len(got) != 1 || len(got[0].To) != 1 || got[0].To[0] != "ada@example.com" {
		t.Fatalf("the accepted recipient did not get it: %+v", got)
	}

	// Every recipient refused: nothing is sent.
	e = smtpError(t, s.Send(context.Background(), testEmail("gone@example.com")))
	if e.Stage != mailer.StageRcpt || e.Kind != mailer.KindReply || !e.Permanent() || len(fake.Messages()) != 1 {
		t.Fatalf("got %+v", e)
	}
}

func TestSMTPSize(t *testing.T) {
	fake := &fakesmtp.Server{StartTLS: true, Size: 100}
	port := fake.Start(t)
	s := smtpTo(port, mailer.StartTLS)
	s.Username = ""
	e := smtpError(t, s.Send(context.Background(), testEmail()))
	if e.Kind != mailer.KindTooLarge || !e.Permanent() || len(fake.Messages()) != 0 {
		t.Fatalf("got %+v", e)
	}
}

// TestSMTPCredentialsAreHidden checks the conversation, the error and a
// log line after a server that echoes what it was sent.
func TestSMTPCredentialsAreHidden(t *testing.T) {
	fake := &fakesmtp.Server{ImplicitTLS: true, Auth: []string{"PLAIN"}, User: "hello@example.com", Pass: "not it", EchoAuth: true}
	port := fake.Start(t)
	trace := &mailer.Trace{}
	err := mailer.SendTrace(context.Background(), smtpTo(port, mailer.TLS), testEmail(), trace)
	if err == nil {
		t.Fatal("a wrong password was accepted")
	}
	var logged bytes.Buffer
	slog.New(slog.NewJSONHandler(&logged, nil)).Error("mail failed", "error", err, "trace", trace.Steps)
	noSecrets(t, "the error", err.Error())
	noSecrets(t, "the log line", logged.String())
	talk := conversation(trace)
	noSecrets(t, "the conversation", talk)
	golden.Assert(t, "auth-failed.conversation", []byte(talk))
}

func TestSMTPAddressGuard(t *testing.T) {
	fake := &fakesmtp.Server{StartTLS: true}
	port := fake.Start(t)
	for _, host := range []string{"127.0.0.1", "localhost"} {
		s := smtpTo(port, mailer.StartTLS)
		s.Host, s.PublicOnly = host, true
		e := smtpError(t, s.Send(context.Background(), testEmail()))
		if e.Stage != mailer.StageConnect || e.Kind != mailer.KindAddress || !e.Permanent() {
			t.Fatalf("%s gave %+v, want the address refused", host, e)
		}
	}
	// The metadata address, even without PublicOnly: refused before a
	// packet is sent, so this does not wait for a timeout.
	s := smtpTo(25, mailer.NoEncryption)
	s.Host, s.ConnectTimeout = "169.254.169.254", 2*time.Second
	if e := smtpError(t, s.Send(context.Background(), testEmail())); e.Kind != mailer.KindAddress {
		t.Fatalf("the metadata address gave %+v", e)
	}
	if len(fake.Messages()) != 0 {
		t.Fatal("a refused address was reached")
	}
}

func TestSMTPNotAMailServer(t *testing.T) {
	fake := &fakesmtp.Server{Banner: "HTTP/1.1 400 Bad Request\r\nServer: internal-admin-panel 2.4\r\n\r\n"}
	port := fake.Start(t)
	trace := &mailer.Trace{}
	e := smtpError(t, mailer.SendTrace(context.Background(), smtpTo(port, mailer.StartTLS), testEmail(), trace))
	if e.Kind != mailer.KindNotSMTP || strings.Contains(e.Error(), "internal-admin-panel") {
		t.Fatalf("got %+v", e)
	}
	if talk := conversation(trace); strings.Contains(talk, "internal-admin-panel") || strings.Contains(talk, "HTTP") {
		t.Fatalf("the service's bytes are in the conversation:\n%s", talk)
	}
}

func TestSMTPNoPasswordInPlainTextToARemoteHost(t *testing.T) {
	// "localhost." is this machine, but not by a name SMTP trusts as
	// loopback, so it stands for a remote host here.
	if _, err := net.LookupHost("localhost."); err != nil {
		t.Skip("localhost. does not resolve here")
	}
	fake := &fakesmtp.Server{Auth: []string{"PLAIN", "LOGIN"}, User: "hello@example.com", Pass: password}
	port := fake.Start(t)
	s := smtpTo(port, mailer.NoEncryption)
	s.Host = "localhost."
	trace := &mailer.Trace{}
	e := smtpError(t, mailer.SendTrace(context.Background(), s, testEmail(), trace))
	if e.Kind != mailer.KindPlainText || !e.Permanent() || strings.Contains(conversation(trace), "C: AUTH") {
		t.Fatalf("got %+v:\n%s", e, conversation(trace))
	}

	// To a relay on this machine it may sign in.
	s.Host = "127.0.0.1"
	if err := s.Send(context.Background(), testEmail()); err != nil {
		t.Fatal(err)
	}
}

func TestSecretNeverPrints(t *testing.T) {
	s := mailer.NewSecret(password)
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X"} {
		if got := fmt.Sprintf(verb, s); strings.Contains(got, password) || strings.Contains(got, fmt.Sprintf("%x", password)) {
			t.Errorf("%s printed %q", verb, got)
		}
	}
	if got := fmt.Sprintf("%+v", mailer.SMTP{Password: s}); strings.Contains(got, password) {
		t.Errorf("a struct with the secret printed %q", got)
	}
	if _, err := json.Marshal(map[string]any{"password": s}); err == nil {
		t.Error("the secret was encoded as JSON")
	}
	var logged bytes.Buffer
	slog.New(slog.NewTextHandler(&logged, nil)).Info("x", "password", s)
	if strings.Contains(logged.String(), password) {
		t.Errorf("slog wrote %s", logged.String())
	}
	if s.Reveal() != password || !s.IsSet() || mailer.NewSecret("").IsSet() {
		t.Error("Reveal or IsSet is wrong")
	}
}
