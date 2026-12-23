package mailer

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"go.laravel.com/httpclient"
	"go.laravel.com/mail"
)

// Postmark sends email through Postmark's API (ADR 0035, section 1), with
// a server token. The endpoint is fixed in code: the admin never takes a
// URL for it. Its errors are mail.RejectedError, so 4xx answers other than
// 408, 409 and 429 fail at once and the rest are tried again.
type Postmark struct {
	// Token is the server's API token.
	Token Secret
	// MessageStream names the message stream, "outbound" when empty.
	MessageStream string

	// endpoint replaces Postmark's API in this package's tests.
	endpoint string
}

// PostmarkEndpoint is Postmark's API.
const PostmarkEndpoint = "https://api.postmarkapp.com"

type postmarkHeader struct {
	Name  string `json:"Name"`
	Value string `json:"Value"`
}

type postmarkAttachment struct {
	Name        string `json:"Name"`
	Content     string `json:"Content"`
	ContentType string `json:"ContentType"`
	ContentID   string `json:"ContentID,omitempty"`
}

type postmarkMessage struct {
	From          string               `json:"From"`
	To            string               `json:"To"`
	Cc            string               `json:"Cc,omitempty"`
	Bcc           string               `json:"Bcc,omitempty"`
	ReplyTo       string               `json:"ReplyTo,omitempty"`
	Subject       string               `json:"Subject"`
	HTMLBody      string               `json:"HtmlBody,omitempty"`
	TextBody      string               `json:"TextBody,omitempty"`
	Headers       []postmarkHeader     `json:"Headers,omitempty"`
	Attachments   []postmarkAttachment `json:"Attachments,omitempty"`
	MessageStream string               `json:"MessageStream"`
}

// Send delivers email.
func (p *Postmark) Send(ctx context.Context, email *mail.Email) error {
	if !p.Token.IsSet() {
		return &mail.RejectedError{Provider: "Postmark", Status: 401, Err: errors.New("postmark: the connection has no server token")}
	}
	m := postmarkMessage{
		From: email.From.String(), To: joined(email.To), Cc: joined(email.CC), Bcc: joined(email.BCC), ReplyTo: joined(email.ReplyTo),
		Subject: email.Subject, HTMLBody: email.HTML, TextBody: email.Text, MessageStream: cmp.Or(p.MessageStream, "outbound"),
	}
	for _, name := range slices.Sorted(maps.Keys(email.Headers)) {
		m.Headers = append(m.Headers, postmarkHeader{Name: name, Value: email.Headers[name]})
	}
	for _, a := range email.Attachments {
		data, err := a.Read(ctx)
		if err != nil {
			return err
		}
		m.Attachments = append(m.Attachments, postmarkAttachment{Name: a.Name(), Content: base64.StdEncoding.EncodeToString(data), ContentType: a.ContentType(), ContentID: a.ContentID()})
	}
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	res, err := httpclient.Header("X-Postmark-Server-Token", p.Token.Reveal()).
		AcceptJSON().
		Timeout(30*time.Second).
		Body(body, "application/json").
		Post(ctx, strings.TrimRight(cmp.Or(p.endpoint, PostmarkEndpoint), "/")+"/email")
	if err != nil {
		return fmt.Errorf("postmark: couldn't reach Postmark: %w", p.Token.scrubbed(err))
	}
	var answer struct {
		ErrorCode int    `json:"ErrorCode"`
		Message   string `json:"Message"`
		MessageID string `json:"MessageID"`
	}
	_ = json.Unmarshal(res.Body, &answer)
	if !res.Successful() || answer.ErrorCode != 0 {
		status := res.Status
		if res.Successful() {
			status = 422
		}
		return &mail.RejectedError{Provider: "Postmark", Status: status, Err: fmt.Errorf("postmark: Postmark refused the email with HTTP %d: %s", res.Status, providerMessage(answer.Message, res.Body))}
	}
	received(ctx, answer.MessageID)
	return nil
}

// joined lists addresses for an API that takes them comma-separated.
func joined(list []mail.Address) string {
	out := make([]string, 0, len(list))
	for _, a := range list {
		out = append(out, a.String())
	}
	return strings.Join(out, ", ")
}

// providerMessage is a provider's error message, or its body cut short.
func providerMessage(message string, body []byte) string {
	if message = strings.TrimSpace(message); message != "" {
		return cut(message, 300)
	}
	return cut(strings.TrimSpace(string(body)), 300)
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
