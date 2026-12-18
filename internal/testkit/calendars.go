package testkit

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
)

// CalendarClient is an HTTP client for tests that dials srv, an httptest TLS
// server, whatever host an address names, trusting its certificate (made
// for example.com), and follows no redirect, as the guarded client. Give
// it to Fetcher.Client; production code never does.
func CalendarClient(srv *httptest.Server) *http.Client {
	c := srv.Client()
	transport := c.Transport.(*http.Transport).Clone()
	addr := srv.Listener.Addr().String()
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	return &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
