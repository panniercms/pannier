// Package version names what happened to a record (Op), as a hook receives it
// in store.Event, and holds a record's Version, as Versions on a query of the
// local API returns it.
package version

import (
	"github.com/panniercms/pannier/internal/version"
)

// Op is the kind of change a version records.
type Op = version.Op

// Version is one recorded change.
type Version = version.Version

// Cause says why a version was saved (ADR 0052). Each field is empty
// unless it applies; a version may have more than one. Readers ignore
// keys they do not know, so more may be added.
type Cause = version.Cause

// AICause names the AI suggestions a save included (ADR 0053, section 7).
type AICause = version.AICause

// The operations.
const (
	Created = version.Created
	Updated = version.Updated
	Deleted = version.Deleted
	// Published copies a record of a collection with drafts to its
	// published table. The snapshot is the published record.
	Published = version.Published
	// Unpublished removes a record's published copy. The snapshot is the
	// published record as it was.
	Unpublished = version.Unpublished
	// Scheduled sets when a record is published or unpublished, and
	// Unscheduled cancels it (ADR 0030). They are the Op of a hook's
	// store.Event; the schedule's own versions are recorded under the
	// schedules table with create, update and delete.
	Scheduled   = version.Scheduled
	Unscheduled = version.Unscheduled
)
