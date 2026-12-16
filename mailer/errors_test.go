package mailer

import (
	"errors"
	"net"
	"testing"
)

func TestClassifyUnknownHost(t *testing.T) {
	keep := func(s string) string { return s }
	notFound := &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "smtp.example.invalid", IsNotFound: true}}
	if e := classify(StageConnect, notFound, keep); e.Kind != KindUnknownHost || !e.Permanent() {
		t.Fatalf("a name that does not resolve: kind %q, permanent %v; want %q, permanent", e.Kind, e.Permanent(), KindUnknownHost)
	}
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	if e := classify(StageConnect, refused, keep); e.Kind != KindUnreachable {
		t.Fatalf("a refused connection: kind %q, want %q", e.Kind, KindUnreachable)
	}
	busy := &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "server misbehaving", Name: "smtp.example.com", IsTemporary: true}}
	if e := classify(StageConnect, busy, keep); e.Kind != KindUnreachable || e.Permanent() {
		t.Fatalf("a DNS server that failed: kind %q, permanent %v; want %q, not permanent", e.Kind, e.Permanent(), KindUnreachable)
	}
}
