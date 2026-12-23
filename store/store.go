// Package store names what the local API and hooks take and return: a Record
// and a Page of them, the options of a write, the errors a write is refused
// with, a hook's Event, and the parts of releases, schedules, reviews and
// comments. Reading and writing is pannier's, as somebody:
//
//	page, err := pannier.From(ctx).System("Import").Collection("articles").Limit(10).List(ctx)
//	var invalid *store.InvalidError
//	if errors.As(err, &invalid) { … }
package store

import (
	"context"

	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/schema"
)

// Block is a blocked range.
type Block = store.Block

// CommentAuthor is who wrote a comment or resolved a thread: a user, a
// token or the system, with their name as it was then.
type CommentAuthor = store.CommentAuthor

// Mention is a person a comment mentions, with their name when it was
// written.
type Mention = store.Mention

// Comment is one comment of a thread.
type Comment = store.Comment

// Thread is a conversation about a document, or one of its fields.
type Thread = store.Thread

// CommentInput is a new comment, or the new text of one.
type CommentInput = store.CommentInput

// ThreadsQuery narrows a document's threads.
type ThreadsQuery = store.ThreadsQuery

// CreateOptions are a create's options beyond its values (ADR 0050,
// section 2), for writes an application makes for a visitor, such as a
// booking from the site.
type CreateOptions = store.CreateOptions

// RuleError is an error from a collection's CheckFunc rule that the store
// has no response for: anything but Invalid, Deny and Conflict, which pass
// through unchanged. A panic becomes one too. The API answers it as a
// server error.
type RuleError = store.RuleError

// DuplicateOptions say how Duplicate copies a record.
type DuplicateOptions = store.DuplicateOptions

// ReadOptions shape the records a read returns (ADR 0023). List takes the
// same options in ListOptions.
type ReadOptions = store.ReadOptions

// Filter is one condition on a list of records. Conditions are joined with
// AND.
type Filter = store.Filter

// Event describes a write to a record or a media item. Hooks receive it
// (ADR 0016, ADR 0030).
type Event = store.Event

// HookError is an error from a hook that the store has no response for:
// anything but Invalid, Deny, Conflict and ErrHookDepth, which pass through
// unchanged. A panic in BeforeWrite or BeforeCommit becomes one too. It
// names the hook, so the log says which one failed; the API answers it as
// a server error.
type HookError = store.HookError

// Fit says how a preset fits an image into its size.
type Fit = store.Fit

// ImageFormat is the file format a preset writes.
type ImageFormat = store.ImageFormat

// ImagePreset is a named size that images are resized to. A variant is
// never larger than its original.
type ImagePreset = store.ImagePreset

// ImageEncoder writes images in formats Pannier does not write itself,
// such as WebP or AVIF. An application may back it with a cgo or
// WebAssembly library of its choosing; Pannier calls it only for presets
// whose Format is FormatWebP or FormatAVIF.
type ImageEncoder = store.ImageEncoder

// FocalPoint is the part of an image that matters most when it is cropped,
// from 0 to 1 measured from the top left. A nil focal point is the centre.
type FocalPoint = store.FocalPoint

// ByLocale holds a localized field's values by locale code, as a read with
// ?locale=* and a version snapshot give them. A nil value is a missing
// translation.
type ByLocale = store.ByLocale

// MediaFile is an uploaded file. The HTTP layer fills it in from the
// request. ContentType and Extension must come from the file's bytes, never
// from the name the client sent.
type MediaFile = store.MediaFile

// MediaQuery filters the media library.
type MediaQuery = store.MediaQuery

// Risk says how dangerous a migration step is.
type Risk = store.Risk

// Step is one change the plan makes to the database.
type Step = store.Step

// Plan lists the steps that bring the database in line with the models.
type Plan = store.Plan

// PlanCollections names collections by what a plan does to them, each list
// sorted. Removed are collections whose shapes the planner recorded and
// that are no longer declared; their tables stay.
type PlanCollections = store.PlanCollections

// PublishOptions say what Publish publishes.
type PublishOptions = store.PublishOptions

// LinkedRecord is a record that another record's relation points at.
type LinkedRecord = store.LinkedRecord

// ReleaseStatus is where a release stands.
type ReleaseStatus = store.ReleaseStatus

// ReleaseAction is what a release does to a record.
type ReleaseAction = store.ReleaseAction

// ReleaseActor is who created a release or added an item: a user, a token
// or the system, with their name as it was then.
type ReleaseActor = store.ReleaseActor

// Release is a release, without its items.
type Release = store.Release

// ReleaseItem is what a release does to one record.
type ReleaseItem = store.ReleaseItem

// ReleaseProblem is something in the way of publishing or scheduling a
// release, or worth knowing before: Item names the record
// ("collection/id"), or is empty for the release as a whole.
type ReleaseProblem = store.ReleaseProblem

// ReleaseDetail is a release with its items and what stands in the way of
// publishing it.
type ReleaseDetail = store.ReleaseDetail

// ReleaseBlockedError refuses to publish or schedule a release, with every
// reason.
type ReleaseBlockedError = store.ReleaseBlockedError

// ReleaseInput creates or changes a release.
type ReleaseInput = store.ReleaseInput

// ReleaseItemInput adds a record to a release, or changes what it does.
type ReleaseItemInput = store.ReleaseItemInput

// ReleaseResolve is how an item is brought up to date.
type ReleaseResolve = store.ReleaseResolve

// ReleasesQuery narrows a list of releases.
type ReleasesQuery = store.ReleasesQuery

// RevertResult is what RevertRelease did.
type RevertResult = store.RevertResult

// ScheduleAction is what a schedule does.
type ScheduleAction = store.ScheduleAction

// Schedule is a publish or unpublish set for a time. A record has at most
// one of each.
type Schedule = store.Schedule

// ScheduleInput sets a record's schedules.
type ScheduleInput = store.ScheduleInput

// Record is one record's values by field name, including the system fields
// (id, _version, _created_at, _updated_at, _created_by, _updated_by; see
// schema.SystemFields). Times are RFC 3339 strings in UTC, so a Record is
// exactly what the API returns. A version snapshot holds the same values,
// with the system fields under their column names (see clean).
type Record = store.Record

// InvalidError reports input that failed validation.
type InvalidError = store.InvalidError

// DeniedError reports a permission check that failed.
type DeniedError = store.DeniedError

// ConflictError reports a write that would break another record, such as
// deleting an author that articles still point to.
type ConflictError = store.ConflictError

// ListOptions narrows and orders a list of records.
type ListOptions = store.ListOptions

// Page is one page of records.
type Page = store.Page

// SubmissionFile is a file a visitor sent with a submission, as reads
// return it.
type SubmissionFile = store.SubmissionFile

// SubmittedFile is a file of a submission being made, as Event.Files
// gives it to the BeforeWrite and BeforeCommit hooks: what the checks
// found, and Open on the temporary file, to read its bytes (a virus scan,
// a comparison with a list of known bad files). It is a copy: changing
// it changes nothing.
type SubmittedFile = store.SubmittedFile

// Submission is one form's submission.
type Submission = store.Submission

// FormRef names the form a submission answered, on the Event of a write
// to access.Submissions.
type FormRef = store.FormRef

// FormError is a submission refused for the visitor: its Message and
// Errors are in the visitor's language, from the forms' message
// catalogue. Status is 409 for a closed form and 422 for answers that
// are not valid.
type FormError = store.FormError

// PathMove is a record of a tree collection whose public paths a write
// changed: the record written, or one of its descendants. Paths are by
// locale code, "" for a collection without localized fields; a locale in
// which the record has no path is left out.
type PathMove = store.PathMove

// Verdict is what a review says.
type Verdict = store.Verdict

// Stage is one step of a workflow.
type Stage = store.Stage

// Workflow is a review workflow and the collections it applies to.
type Workflow = store.Workflow

// WorkflowInput is a new workflow, or all of an existing one's settings.
type WorkflowInput = store.WorkflowInput

// ReviewActor is who moved a document, or gave a review: a user, a token
// or the system, with their name as it was then.
type ReviewActor = store.ReviewActor

// Review is an approval or a request for changes of one version of a
// document.
type Review = store.Review

// DocumentReview is where a document stands in its collection's workflow.
type DocumentReview = store.DocumentReview

// MoveInput moves a document to a stage.
type MoveInput = store.MoveInput

// ReviewInput is an approval or a request for changes.
type ReviewInput = store.ReviewInput

// WaitingReview is a document waiting for an approval p may give.
type WaitingReview = store.WaitingReview

// The keys a record of a collection with drafts has besides its fields and
// system fields. Every one starts with an underscore.
const (
	// PublishedAtKey holds when the record was last published, or nil.
	PublishedAtKey = store.PublishedAtKey
	// FirstPublishedAtKey holds when the record was first published, or
	// nil when it never was. Publishing again does not change it, and it
	// stays after an unpublish.
	FirstPublishedAtKey = store.FirstPublishedAtKey
)

const (
	// FitCover fills Width × Height exactly, cropping round the focal
	// point. It is the default when a preset gives both sizes.
	FitCover = store.FitCover
	// FitWithin scales the image to fit inside the size, never cropping.
	// It is the default when a preset gives only one size.
	FitWithin = store.FitWithin
)

const (
	// FormatAuto writes PNG when the original can be transparent and has
	// transparent pixels, and JPEG otherwise.
	FormatAuto = store.FormatAuto
	FormatJPEG = store.FormatJPEG
	FormatPNG  = store.FormatPNG
	// FormatWebP and FormatAVIF are not built in: a preset that asks for
	// them needs an ImageEncoder.
	FormatWebP = store.FormatWebP
	FormatAVIF = store.FormatAVIF
)

// The keys a record of a localized collection has besides its fields.
const (
	// FallbackKey maps each field whose value came from another locale to
	// that locale's code.
	FallbackKey = store.FallbackKey
)

// MediaRoot names the library's root in MediaQuery.Folder: the files in
// no folder.
const MediaRoot = store.MediaRoot

const (
	// Safe steps only add things: a new table or a new nullable column.
	Safe = store.Safe
	// Risky steps keep data but can fail, such as a unique index on a
	// column that already holds duplicates.
	Risky = store.Risky
	// Destructive steps delete data, such as dropping a column.
	Destructive = store.Destructive
	// Refused steps are changes Pannier does not make, such as a text field
	// that became a relation. A plan that holds one cannot be applied; the
	// step's summary says what to do instead.
	Refused = store.Refused
)

// The statuses of a release. Publishing happens in one transaction, so no
// release is ever seen half published.
const (
	// ReleaseOpen: its items may change, and it may be published or
	// scheduled.
	ReleaseOpen = store.ReleaseOpen
	// ReleaseScheduled: it is published at PublishAt. Its items cannot
	// change until it is unscheduled.
	ReleaseScheduled = store.ReleaseScheduled
	// ReleasePublished: its items were published together. It may be
	// reverted.
	ReleasePublished = store.ReleasePublished
	// ReleaseReverted: its publish was undone. Its items may change again,
	// and it may be published again.
	ReleaseReverted = store.ReleaseReverted
)

// The actions of a release item.
const (
	// ReleasePublish publishes the pinned version.
	ReleasePublish = store.ReleasePublish
	// ReleaseUnpublish unpublishes the record.
	ReleaseUnpublish = store.ReleaseUnpublish
)

// The ways of updating an item.
const (
	// ResolveLatest pins the record's latest save, and accepts what is
	// published now as the item's base: "Update" in the admin, which also
	// resolves a conflict.
	ResolveLatest = store.ResolveLatest
	// ResolveKeep keeps the pinned version and accepts what is published
	// now as the base: the release's version will overwrite the live
	// change.
	ResolveKeep = store.ResolveKeep
)

// The actions a schedule may take.
const (
	SchedulePublish   = store.SchedulePublish
	ScheduleUnpublish = store.ScheduleUnpublish
)

// The verdicts.
const (
	// Approve counts towards the approvals a stage that may be published
	// needs.
	Approve = store.Approve
	// RequestChanges sends the document back to the first stage, with a
	// comment for its author.
	RequestChanges = store.RequestChanges
)

// ErrBlocksUnavailable is a collection's blocked ranges that cannot be
// read because their table does not exist, or calendar sync's migrations
// have not all run (pannier:migrate not run): what is free cannot be told.
var ErrBlocksUnavailable = store.ErrBlocksUnavailable

// ErrHookDepth is returned when hooks nest more than MaxHookDepth deep,
// usually because a hook writes to the records that run it.
var ErrHookDepth = store.ErrHookDepth

// Errors returned by the store. Use errors.Is and errors.As to tell them
// apart; the HTTP layer maps each one to a status code.
var (
	// ErrNotFound is a value of an unexported type, so that it can have a
	// StatusCode method; errors.Is works with it as with any sentinel.
	ErrNotFound = store.ErrNotFound
)

// SubmissionFilesTable holds the files of submissions.
var SubmissionFilesTable = store.SubmissionFilesTable

// The tables of the submissions.
var (
	SubmissionsTable = store.SubmissionsTable
)

// ReplaceBlocks replaces the ranges of one imported calendar with blocks,
// which must all be of its collection and lane, in one transaction. It
// locks the lane's row first, as NoOverlap does, so a write checking that
// lane sees the old ranges or the new, never half. A lane that does not
// exist (deleted meanwhile) is ErrNotFound, and nothing is written.
func ReplaceBlocks(ctx context.Context, sourceID, source, collection, lanesTable, lane string, blocks []store.Block) error {
	return store.ReplaceBlocks(ctx, sourceID, source, collection, lanesTable, lane, blocks)
}

// Invalid returns an error that reports message on field, as validation
// does. Return it from a BeforeWrite or BeforeCommit hook. The field
// schema.CollectionKey puts the message above the form.
func Invalid(field, message string) error {
	return store.Invalid(field, message)
}

// Deny returns an error that refuses the write with reason, as a missing
// permission does: the API answers 403 with the reason, and the admin
// shows it. Return it from a BeforeWrite or BeforeCommit hook.
func Deny(reason string) error {
	return store.Deny(reason)
}

// Conflict returns an error that refuses the write because of other
// records, as deleting an author still in use does: the API answers 409
// with the message, and the admin shows it. Return it from a BeforeWrite
// or BeforeCommit hook.
func Conflict(message string) error {
	return store.Conflict(message)
}

// OwnRule is the record rule of an own grant: the record's owner is the
// principal's user.
func OwnRule() *schema.Rule {
	return store.OwnRule()
}

// PlanMigration compares the models with the database and returns the steps
// needed to make the database match. It only reads the database.
func PlanMigration(ctx context.Context, reg *schema.Registry) (store.Plan, error) {
	return store.PlanMigration(ctx, reg)
}

// NewInvalidError returns the InvalidError of problems: their English as
// Errors, and the problems themselves.
func NewInvalidError(problems i18n.Problems) *store.InvalidError {
	return store.NewInvalidError(problems)
}

// NewConflictError returns the ConflictError of m.
func NewConflictError(m i18n.Message) *store.ConflictError {
	return store.NewConflictError(m)
}

// MarkSpam returns an error that a BeforeWrite hook of access.Submissions
// returns to keep the submission as spam, for reason: it is stored with
// status spam, sends no email and dispatches no pannier.Submitted, and the
// visitor is answered as if it succeeded, so a bot learns nothing.
func MarkSpam(reason string) error {
	return store.MarkSpam(reason)
}
