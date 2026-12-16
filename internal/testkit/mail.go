package testkit

import (
	"context"
	"strconv"

	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
	"go.laravel.com/queue"

	"github.com/panniercms/pannier/internal/mailsettings"
)

// MailPassword is the SMTP password the mail tests use.
const MailPassword = "app-password-for-tests-0001"

// MailEnv is the environment of the pannier mailer with no variables set.
func MailEnv(*laraveltest.Client) *mailsettings.Env {
	return mailsettings.TestEnv("pannier", map[string]string{})
}

// OnPort is the environment that points the pannier mailer at a fake's port.
func OnPort(port int, more ...string) map[string]string {
	env := map[string]string{"MAIL_PORT": strconv.Itoa(port)}
	for i := 0; i+1 < len(more); i += 2 {
		env[more[i]] = more[i+1]
	}
	return env
}

// SMTPSettings are the Mail tool's values for the fake on port.
func SMTPSettings(port int) map[string]any {
	return map[string]any{
		"kind": "smtp", "host": "127.0.0.1", "port": port, "encryption": "none", "auth": "auto",
		"username": "hello@example.com", "secret": MailPassword,
		"from_address": "site@example.com", "from_name": "The Site", "force_from": true, "reply_to": "",
	}
}

// SendJob is a Pannier mail job, as ADR 0034's will be.
type SendJob struct{ To string }

func (SendJob) JobOptions() queue.Options { return mailsettings.JobOptions }

func (j SendJob) Handle(ctx context.Context) error {
	return mailsettings.Settle(mail.To(mail.Addr(j.To)).Send(ctx, mail.Message{Subject: "Hi", Text: "Hello"}))
}

// ContainsAll reports whether list holds every one of want.
func ContainsAll(list []string, want ...string) bool {
	for _, w := range want {
		found := false
		for _, l := range list {
			found = found || l == w
		}
		if !found {
			return false
		}
	}
	return true
}
