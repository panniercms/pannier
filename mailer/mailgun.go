package mailer

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"go.laravel.com/httpclient"
	"go.laravel.com/mail"
)

// Mailgun sends email through Mailgun's API (ADR 0035, section 1), as the
// full message Laravel Go built. The region is a choice, not a URL: the
// endpoints are fixed in code. Its errors are mail.RejectedError, so 4xx
// answers other than 408, 409 and 429 fail at once and the rest are tried
// again.
type Mailgun struct {
	// Key is the sending API key.
	Key Secret
	// Domain is the sending domain set up at Mailgun, such as
	// mg.example.com.
	Domain string
	// Region is MailgunUS (the default) or MailgunEU.
	Region string

	// endpoint replaces Mailgun's API in this package's tests.
	endpoint string
}

// Mailgun's regions.
const (
	MailgunUS = "us"
	MailgunEU = "eu"
)

// MailgunEndpoint returns the API of a region.
func MailgunEndpoint(region string) string {
	if strings.EqualFold(region, MailgunEU) {
		return "https://api.eu.mailgun.net"
	}
	return "https://api.mailgun.net"
}

// Send delivers email.
func (m *Mailgun) Send(ctx context.Context, email *mail.Email) error {
	if !m.Key.IsSet() || m.Domain == "" {
		return &mail.RejectedError{Provider: "Mailgun", Status: 401, Err: errors.New("mailgun: the connection needs an API key and a sending domain")}
	}
	raw, err := email.MIME(ctx)
	if err != nil {
		return err
	}
	to := url.Values{}
	for _, list := range [][]mail.Address{email.To, email.CC, email.BCC} {
		for _, a := range list {
			to.Add("to", a.Email)
		}
	}
	endpoint := strings.TrimRight(cmp.Or(m.endpoint, MailgunEndpoint(m.Region)), "/")
	res, err := httpclient.BasicAuth("api", m.Key.Reveal()).
		AcceptJSON().
		Timeout(60*time.Second).
		Form(to).
		Attach("message", httpclient.AttachData(raw, "message.mime")).
		Post(ctx, endpoint+"/v3/"+url.PathEscape(m.Domain)+"/messages.mime")
	if err != nil {
		return fmt.Errorf("mailgun: couldn't reach Mailgun: %w", m.Key.scrubbed(err))
	}
	var answer struct {
		ID      string `json:"id"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(res.Body, &answer)
	if !res.Successful() {
		return &mail.RejectedError{Provider: "Mailgun", Status: res.Status, Err: fmt.Errorf("mailgun: Mailgun refused the email with HTTP %d: %s", res.Status, providerMessage(answer.Message, res.Body))}
	}
	received(ctx, strings.Trim(answer.ID, "<>"))
	return nil
}
