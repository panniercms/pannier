package pannier

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/event"
	"go.laravel.com/queue"

	"github.com/panniercms/pannier/internal/clock"
	"github.com/panniercms/pannier/internal/mailsettings"
	"github.com/panniercms/pannier/internal/notifications"
	"github.com/panniercms/pannier/internal/store"
)

// Notifications in the admin (ADR 0042). Pannier's own listeners turn its
// events into notifications after the write's transaction commits; a
// failure there is reported and never fails or rolls back the write. Events
// that event.Muted silences, as in seeders, notify nobody.
//
// Failed email (mail.failed) has two entry points, because Laravel Go's
// sync connection runs a job once, in the dispatching process, and
// dispatches no queue.JobFailed:
//
//   - Pannier's own mail jobs (accountNotice) notify from their Failed
//     method, which Laravel Go calls when a job fails for good on a worker
//     and when its one attempt fails on sync, so that one place covers
//     both.
//   - laravel.mail.deliver, the job behind mail.To(…).Queue(…) that carries
//     the emails with a link, has no Failed method Pannier can add: with a
//     worker the queue.JobFailed listener below notifies; on sync the
//     admin's call sites do, with the error the dispatch returns
//     (adminui's MailFailed hook), and only then, so a failure is never
//     counted twice.

func (g *Pannier) notifier() *notifications.Notifier {
	return &notifications.Notifier{Store: g.store, Now: clock.Now}
}

// notificationListeners are the package's listeners of the events that
// notify people. Package listeners run before an application's own.
func (g *Pannier) notificationListeners() []laravel.Listener {
	return []laravel.Listener{
		laravel.Listen(func(ctx context.Context, e ScheduleFailed) error {
			return notifications.Safely(ctx, notifications.ScheduleFailed, func() error {
				return g.notifier().ScheduleFailed(ctx, notifications.ScheduleFailure{
					Collection: e.Collection, ID: e.ID, Action: e.Action, SetBy: e.SetBy, Reason: e.Text,
				})
			})
		}),
		laravel.Listen(func(ctx context.Context, e UserDeactivated) error {
			return notifications.Safely(ctx, notifications.UserDeactivated, func() error {
				return g.notifier().UserDeactivated(ctx, e.UserID)
			})
		}),
		laravel.Listen(func(ctx context.Context, e UserReactivated) error {
			return notifications.Safely(ctx, notifications.UserReactivated, func() error {
				return g.notifier().UserReactivated(ctx, e.UserID)
			})
		}),
		laravel.Listen(func(ctx context.Context, e InviteAccepted) error {
			return notifications.Safely(ctx, notifications.InviteAccepted, func() error {
				return g.notifier().InviteAccepted(ctx, e.UserID, e.LinkID)
			})
		}),
		laravel.Listen(func(ctx context.Context, e PasswordReset) error {
			return notifications.Safely(ctx, notifications.ResetLinkUsed, func() error {
				return g.notifier().ResetLinkUsed(ctx, e.UserID, e.LinkID)
			})
		}),
		laravel.Listen(func(ctx context.Context, e queue.JobFailed) error {
			// The email log's rows of the job turn failed (ADR 0035,
			// section 5), for any job that sent mail.
			g.failedMailJob(ctx, string(e.Job.ID), e.Err)
			if e.Job.Name != mailDeliverJob {
				return nil
			}
			g.mailFailed(ctx, e.Err)
			return nil
		}),
	}
}

// mailDeliverJob is the name of Laravel Go's job behind
// mail.To(…).Queue(…).
const mailDeliverJob = "laravel.mail.deliver"

// mailFailed tells the people who may update the mail settings that an
// email could not be sent, for good, with the reason as a code.
func (g *Pannier) mailFailed(ctx context.Context, err error) {
	_ = notifications.Safely(ctx, notifications.MailFailed, func() error {
		return g.notifier().MailFailed(ctx, mailsettings.FailureReason(err))
	})
}

// Comments (ADR 0031, phase 3a). The store hands every new or edited
// comment to commented inside the write's transaction; Pannier's own
// dispatcher holds it until the outermost commit, drops it on rollback, and
// is silenced by event.Muted, like the AfterWrite hooks (hooks.go). Its
// listener tells the people the comment mentions and, for a reply, the
// thread's participants (ADR 0042, section 11). A failure there is reported
// and never undoes the comment.

// commentWritten carries a comment to the listener that notifies.
type commentWritten struct{ store.CommentChange }

func (g *Pannier) commentListeners() *event.Dispatcher {
	return event.New([]event.Listener{
		event.Listen(func(ctx context.Context, w commentWritten) error {
			return notifications.Safely(ctx, "comment", func() error {
				return g.notifier().Commented(ctx, w.CommentChange)
			})
		}),
		// The webhooks' outbox, inside the write's transaction (ADR 0045).
		event.ListenAtDispatch(func(ctx context.Context, w commentWritten) error {
			return g.hooks.OutboxComment(ctx, w.CommentChange)
		}),
		event.ListenAtDispatch(func(ctx context.Context, w threadWritten) error {
			return g.hooks.OutboxThread(ctx, w.ThreadChange)
		}),
	})
}

// threadWritten carries a thread resolved or reopened to the outbox.
type threadWritten struct{ store.ThreadChange }

// threadResolved is the store's WithThreadResolved function.
func (g *Pannier) threadResolved(ctx context.Context, c store.ThreadChange) error {
	return g.comments.Dispatch(ctx, threadWritten{c})
}

// commented is the store's WithCommented function.
func (g *Pannier) commented(ctx context.Context, c store.CommentChange) error {
	return g.comments.Dispatch(ctx, commentWritten{c})
}

// Review workflows (ADR 0031, phase 3b). The store hands every stage move
// and review someone should hear of to reviewed inside the write's
// transaction; Pannier's own dispatcher holds it until the outermost commit,
// drops it on rollback, and is silenced by event.Muted, as for comments.
// Its listener tells the reviewers that a review is requested, and the
// version's author that it was approved or that changes were requested
// (ADR 0042). A failure there is reported and never undoes the write.

// reviewWritten carries a stage move or review to the listener that
// notifies.
type reviewWritten struct{ store.ReviewChange }

func (g *Pannier) reviewListeners() *event.Dispatcher {
	return event.New([]event.Listener{
		event.Listen(func(ctx context.Context, w reviewWritten) error {
			return notifications.Safely(ctx, "review", func() error {
				return g.notifier().Reviewed(ctx, w.ReviewChange)
			})
		}),
		// The webhooks' outbox, inside the write's transaction (ADR 0045).
		event.ListenAtDispatch(func(ctx context.Context, w reviewWritten) error {
			return g.hooks.OutboxReview(ctx, w.ReviewChange)
		}),
	})
}

// reviewed is the store's WithReviewed function.
func (g *Pannier) reviewed(ctx context.Context, c store.ReviewChange) error {
	return g.reviews.Dispatch(ctx, reviewWritten{c})
}

// Releases (ADR 0031, section 3). The store hands every release published,
// reverted or whose schedule failed to releaseChanged inside the write's
// transaction; Pannier's own dispatcher holds it until the outermost commit
// and drops it on rollback, as for reviews. Its listeners write the
// webhooks' release.published to the outbox inside the transaction, and
// notify after the commit (ADR 0042): a failure there is reported and never
// undoes the write.

// releaseWritten carries a release change to its listeners.
type releaseWritten struct{ store.ReleaseChange }

func (g *Pannier) releaseListeners() *event.Dispatcher {
	return event.New([]event.Listener{
		event.Listen(func(ctx context.Context, w releaseWritten) error {
			return notifications.Safely(ctx, "release", func() error {
				return g.notifier().Released(ctx, w.ReleaseChange)
			})
		}),
		event.ListenAtDispatch(func(ctx context.Context, w releaseWritten) error {
			return g.hooks.OutboxRelease(ctx, w.ReleaseChange)
		}),
	})
}

// releaseChanged is the store's WithReleaseChanges function.
func (g *Pannier) releaseChanged(ctx context.Context, c store.ReleaseChange) error {
	return g.releases.Dispatch(ctx, releaseWritten{c})
}
