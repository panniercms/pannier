// Package webhook is the old name of package webhooks/receiver, for a program
// that receives Pannier's webhooks. It goes in 0.8.
//
// Deprecated: import github.com/panniercms/pannier/webhooks/receiver. go fix
// -inline ./... rewrites your code.
package webhook

import (
	"net/http"
	"time"

	"github.com/panniercms/pannier/webhooks/receiver"
)

// Deprecated: use receiver.Event.
//
//go:fix inline
type Event = receiver.Event

// Deprecated: use receiver.Actor.
//
//go:fix inline
type Actor = receiver.Actor

// Deprecated: use receiver.RecordData.
//
//go:fix inline
type RecordData = receiver.RecordData

// Deprecated: use receiver.MediaData.
//
//go:fix inline
type MediaData = receiver.MediaData

// Deprecated: use receiver.ScheduleFailedData.
//
//go:fix inline
type ScheduleFailedData = receiver.ScheduleFailedData

// Deprecated: use receiver.SubmissionData.
//
//go:fix inline
type SubmissionData = receiver.SubmissionData

// Deprecated: use receiver.ReviewData.
//
//go:fix inline
type ReviewData = receiver.ReviewData

// Deprecated: use receiver.CommentData.
//
//go:fix inline
type CommentData = receiver.CommentData

// Deprecated: use receiver.MailFailedData.
//
//go:fix inline
type MailFailedData = receiver.MailFailedData

// Deprecated: use receiver.ReleasePublishedData.
//
//go:fix inline
type ReleasePublishedData = receiver.ReleasePublishedData

// Deprecated: use receiver.ReleaseItem.
//
//go:fix inline
type ReleaseItem = receiver.ReleaseItem

// Deprecated: use receiver.SchemaAppliedData.
//
//go:fix inline
type SchemaAppliedData = receiver.SchemaAppliedData

// Deprecated: use receiver.HeaderID.
//
//go:fix inline
const HeaderID = receiver.HeaderID

// Deprecated: use receiver.HeaderTimestamp.
//
//go:fix inline
const HeaderTimestamp = receiver.HeaderTimestamp

// Deprecated: use receiver.HeaderSignature.
//
//go:fix inline
const HeaderSignature = receiver.HeaderSignature

// Deprecated: use receiver.HeaderEvent.
//
//go:fix inline
const HeaderEvent = receiver.HeaderEvent

// Deprecated: use receiver.HeaderWebhook.
//
//go:fix inline
const HeaderWebhook = receiver.HeaderWebhook

// Deprecated: use receiver.HeaderAttempt.
//
//go:fix inline
const HeaderAttempt = receiver.HeaderAttempt

// Deprecated: use receiver.SecretPrefix.
//
//go:fix inline
const SecretPrefix = receiver.SecretPrefix

// Deprecated: use receiver.SecretBytes.
//
//go:fix inline
const SecretBytes = receiver.SecretBytes

// Deprecated: use receiver.Tolerance.
//
//go:fix inline
const Tolerance = receiver.Tolerance

// Deprecated: use receiver.ErrSecret.
var ErrSecret = receiver.ErrSecret

// Deprecated: use receiver.ErrTimestamp.
var ErrTimestamp = receiver.ErrTimestamp

// Deprecated: use receiver.ErrTooOld.
var ErrTooOld = receiver.ErrTooOld

// Deprecated: use receiver.ErrSignature.
var ErrSignature = receiver.ErrSignature

// Deprecated: use receiver.Verify.
//
//go:fix inline
func Verify(secret string, h http.Header, body []byte, now time.Time) error {
	return receiver.Verify(secret, h, body, now)
}

// Deprecated: use receiver.Sign.
//
//go:fix inline
func Sign(secrets []string, id string, timestamp int64, body []byte) (string, error) {
	return receiver.Sign(secrets, id, timestamp, body)
}

// Deprecated: use receiver.NewSecret.
//
//go:fix inline
func NewSecret() string {
	return receiver.NewSecret()
}

// Deprecated: use receiver.CheckSecret.
//
//go:fix inline
func CheckSecret(secret string) error {
	return receiver.CheckSecret(secret)
}
