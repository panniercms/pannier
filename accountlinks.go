package pannier

import (
	"context"
	"errors"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/queue"

	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/adminui"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/internal/mailsettings"
)

// Invites and password reset (ADR 0038, phase 1b): the account notices'
// mail job, the pruning of old links, and the commands.

// UserInvited is dispatched after an invite is created or re-sent, with the
// link's ID only; InviteAccepted after an invitee created their account;
// PasswordReset after someone set a new password with a reset link (ADR
// 0038, section 10). Like Pannier's other account events they carry IDs, so
// an application can sync a directory or a CRM.
type (
	UserInvited    = accounts.UserInvited
	InviteAccepted = accounts.InviteAccepted
	PasswordReset  = accounts.PasswordReset
)

// accountNotice is the Pannier mail job that sends an account notice
// without a secret (password changed, email changed, deactivated): five
// tries over about 2.5 hours (ADR 0035, section 4). It loads the user when
// it runs.
type accountNotice struct {
	Notice adminui.Notice `json:"notice"`
}

func (accountNotice) JobOptions() queue.Options { return mailsettings.JobOptions }

func (j accountNotice) Handle(ctx context.Context) error {
	g := From(ctx)
	if g == nil || g.admin == nil {
		return queue.Fail(errors.New("pannier: the account notice found no Pannier in the application"))
	}
	return mailsettings.Settle(g.admin.SendNotice(ctx, j.Notice))
}

// Failed tells the people who may update the mail settings that the
// notice could not be sent (ADR 0042, mail.failed). Laravel Go calls it
// when the job fails for good on a worker, and when its one attempt fails
// on the sync connection, which dispatches no queue.JobFailed.
func (accountNotice) Failed(ctx context.Context, err error) error {
	if g := From(ctx); g != nil {
		g.mailFailed(ctx, err)
	}
	return nil
}

func queueNotice(ctx context.Context, n adminui.Notice) error {
	_, err := queue.Dispatch(ctx, accountNotice{Notice: n})
	return err
}

// checkAccounts is pannier:doctor's look at invites and password reset (ADR
// 0038, section 11): links are built from APP_URL, which must be https in
// production, and "Forgot password?" needs mail.
func (g *Pannier) checkAccounts(e *doctor.Env) []doctor.Result {
	var results []doctor.Result
	url := strings.TrimSpace(e.Config.App.URL)
	switch {
	case e.Config.App.Env != config.Production:
	case url == "":
		results = append(results, doctor.Fail("app url", "APP_URL is not set, so invite and password reset links lead nowhere",
			"set APP_URL to the site's public https address"))
	case !strings.HasPrefix(url, "https://"):
		results = append(results, doctor.Fail("app url", "APP_URL is not https, so invite and password reset links travel unencrypted",
			"set APP_URL to the site's https address"))
	default:
		results = append(results, doctor.OK("app url", "%s", url))
	}
	if g.admin == nil || e.Reach() != nil {
		return results
	}
	if g.admin.MailReady(e.Ctx) {
		results = append(results, doctor.OK("password reset", "by email, and invitations are emailed"))
	} else {
		results = append(results, doctor.Warn("password reset", "Password reset by email is off, because mail is not set up; invitations and reset links are shown to copy",
			"set mail up in the admin's Mail tool"))
	}
	return results
}
