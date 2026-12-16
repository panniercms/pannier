package mailer

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/mail"
)

// Logger is an email log that transports report to: Pannier registers one
// (ADR 0035, section 5). Send logs the email as connection and calls send
// to deliver it, or holds it back over the site's sending cap.
type Logger interface {
	LogSend(ctx context.Context, connection string, email *mail.Email, send func(ctx context.Context) error) error
}

// Logged wraps any transport so its emails appear in Pannier's email log
// as "mailer:" and name, with the site's sending cap applied:
//
//	Mailers: map[string]mail.Transport{
//		"postal": mailer.Logged("postal", &postal.Transport{…}),
//	},
//
// In an application without Pannier it sends as t does.
func Logged(name string, t mail.Transport) mail.Transport {
	return &logged{name: name, t: t}
}

type logged struct {
	name string
	t    mail.Transport
}

func (l *logged) Send(ctx context.Context, email *mail.Email) error {
	logger := loggerOf(ctx)
	if logger == nil {
		return l.t.Send(ctx, email)
	}
	return logger.LogSend(ctx, "mailer:"+l.name, email, func(ctx context.Context) error { return l.t.Send(ctx, email) })
}

// loggerOf finds the application's email log, or nil.
func loggerOf(ctx context.Context) (logger Logger) {
	defer func() {
		if recover() != nil {
			logger = nil
		}
	}()
	return laravel.ServicesOf[Logger](ctx)
}

// Receipt holds what a provider said about an email it accepted: its
// message ID, or the SMTP server's queue ID. The email log passes one in
// the context of each send.
type Receipt struct {
	ProviderID string
}

type receiptKey struct{}

// WithReceipt returns ctx carrying r, which a transport of this package
// fills when the provider accepts the email.
func WithReceipt(ctx context.Context, r *Receipt) context.Context {
	return context.WithValue(ctx, receiptKey{}, r)
}

// received records a provider's message ID in ctx's receipt, if any.
func received(ctx context.Context, id string) {
	if r, ok := ctx.Value(receiptKey{}).(*Receipt); ok && r != nil {
		r.ProviderID = id
	}
}
