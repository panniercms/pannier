package payments

import (
	"context"
	"fmt"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/workflow"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/version"
)

// The hold: a record created held, its end, and its process.

// The events a hold's process hears: a payment recorded for its record, or
// the payer giving the hold up.
const (
	paymentReceived = "payment.received"
	holdGivenUp     = "hold.released"
)

// holdEvent is what a hold's process hears. It carries no payment: the
// process reads the recorded ones. Revision is the record's revision the
// payer gave the hold up at: a record changed since is not released.
type holdEvent struct {
	Type     string `json:"type"`
	Revision int    `json:"revision,omitempty"`
}

// holdToken is the token a record's process listens on. The process claims
// it when it starts, so an event that comes before it reaches its wait is
// kept for it.
func holdToken(collection, id string) workflow.Token[holdEvent] {
	return workflow.Token[holdEvent]("pannier.payments." + collection + "." + id)
}

// nudge tells a record's process what happened. With no process to tell
// (it never started, was cancelled in Settings → Jobs, or has finished),
// it settles the record itself.
func nudge(ctx context.Context, collection, id string, event holdEvent) error {
	resumed, err := workflow.Resume(ctx, holdToken(collection, id), event)
	if err != nil || resumed != workflow.ResumeNotFound {
		return err
	}
	var c *Collection
	if p, err := From(ctx); err != nil {
		return err
	} else {
		c = p.collections[collection]
	}
	_, err = settle(ctx, c, collection, byPayments, id, giveUpOf(event))
	return err
}

// giveUp is a payer giving a hold up, at the record's revision they were
// shown; nil for none.
type giveUp struct{ revision int }

func giveUpOf(e holdEvent) *giveUp {
	if e.Type != holdGivenUp {
		return nil
	}
	return &giveUp{revision: e.Revision}
}

// GiveUp gives up a record's hold, for a payer who chooses not to pay (a
// guest's "Choose other dates"), at the record's revision the payer was
// shown: its process releases it, or it is released here with no process
// to tell, under the record's lock and only while the record is still at
// that revision. A record changed since (another payer, another stay) is
// left held. A payment that comes after a release is refunded.
func (c *Collection) GiveUp(ctx context.Context, id string, revision int) error {
	return nudge(ctx, c.Name, id, holdEvent{Type: holdGivenUp, Revision: revision})
}

// Hold is the process of one held record, which Pannier registers for an
// application with payments. It waits for a payment, the payer giving up,
// or the hold's end (with Grace), and settles the record each time, until
// it is held no more.
type Hold struct {
	Collection string `json:"collection"`
	RecordID   string `json:"record_id"`
}

// WorkflowName names the process for its runs, in Settings → Jobs.
func (Hold) WorkflowName() string { return "pannier.payments.hold" }

// holdStart is what the process reads of its record when it starts.
type holdStart struct {
	// Attribute and Reference name the record in Settings → Jobs, such as
	// "booking" and "BK-2026-0042".
	Attribute string    `json:"attribute"`
	Reference string    `json:"reference"`
	Until     time.Time `json:"until"`
}

// settled is a Settle the process made: the record's status, whether it
// is still held, and when.
type settled struct {
	Status string    `json:"status"`
	Held   bool      `json:"held"`
	At     time.Time `json:"at"`
}

// Handle branches only on what its steps and waits returned, as Laravel Go
// asks, so each advance takes the same path. Its timing decides nothing:
// Settle compares the provider's time with the hold's, and the sweep
// releases a hold the process is late for.
func (h Hold) Handle(run *workflow.Run) (string, error) {
	start, err := run.Step("read the hold", h.read)
	if err != nil {
		return "", err
	}
	run.SetAttribute(start.Attribute, start.Reference)
	events := run.Inbox(holdToken(h.Collection, h.RecordID))
	last := run.StartedAt()
	for i := 1; ; i++ {
		e, heard, err := events.NextWithin(max(start.Until.Add(Grace).Sub(last), 0))
		if err != nil {
			return "", err
		}
		s, err := run.Step(fmt.Sprintf("settle %d", i), func(ctx context.Context) (settled, error) {
			c, err := h.collection(ctx)
			if err != nil {
				return settled{}, err
			}
			var gave *giveUp
			if heard {
				gave = giveUpOf(e)
			}
			status, err := settle(ctx, c, c.Name, byPayments, h.RecordID, gave)
			return settled{Status: status, Held: status == c.Held, At: date.Now(ctx)}, err
		})
		if err != nil || !s.Held || !heard || i == 20 {
			return s.Status, err
		}
		last = s.At
	}
}

func (h Hold) collection(ctx context.Context) (*Collection, error) {
	p, err := From(ctx)
	if err != nil {
		return nil, err
	}
	c := p.collections[h.Collection]
	if c == nil {
		return nil, fmt.Errorf("payments: the collection %q takes no payments", h.Collection)
	}
	return c, nil
}

func (h Hold) read(ctx context.Context) (holdStart, error) {
	c, err := h.collection(ctx)
	if err != nil {
		return holdStart{}, err
	}
	fields := []string{"id", c.HoldExpires}
	if c.Reference != "" {
		fields = append(fields, c.Reference)
	}
	r, err := c.as(ctx, byPayments).Fields(fields...).Get(ctx, h.RecordID)
	if err != nil {
		return holdStart{}, err
	}
	ref := h.RecordID
	if c.Reference != "" {
		ref = fmt.Sprint(r[c.Reference])
	}
	return holdStart{Attribute: c.singular, Reference: ref, Until: toTime(r[c.HoldExpires])}, nil
}

// hooks keep a payable record's hold and checkouts in step with it.
func (c *Collection) hooks() []pannier.Hook {
	return []pannier.Hook{{
		// A record created held gets its hold's end, and its process
		// starts once the record commits, and not at all if it rolls back.
		Name:         "payments: hold for " + c.Name,
		Collection:   c.Name,
		Ops:          []version.Op{version.Created},
		BeforeWrite:  c.setHoldExpiry,
		BeforeCommit: c.startHold,
	}, {
		// A record changed, or held no more, has its open payment pages
		// expired at the provider.
		Name:       "payments: checkouts of " + c.Name,
		Collection: c.Name,
		Ops:        []version.Op{version.Updated},
		AfterWrite: c.closeCheckouts,
	}}
}

// setHoldExpiry gives a record created held its hold's end.
func (c *Collection) setHoldExpiry(ctx context.Context, e *store.Event) error {
	if e.Values[c.Status] == c.Held {
		e.Values[c.HoldExpires] = date.Now(ctx).Add(c.HoldFor).UTC().Truncate(time.Second).Format(time.RFC3339)
	}
	return nil
}

// startHold starts the process of a record created held. In the write's
// transaction Laravel Go starts it once the transaction commits, so a
// record that rolls back has none; StartOnce with the record's ID never
// starts a second.
func (c *Collection) startHold(ctx context.Context, e store.Event) error {
	if e.Op != version.Created || e.Record[c.Status] != c.Held {
		return nil
	}
	id := str(e.Record["id"])
	_, err := workflow.ClaimToken(holdToken(c.Name, id)).StartOnce(ctx, "pannier.payments.hold."+c.Name+"."+id, Hold{Collection: c.Name, RecordID: id})
	return err
}
