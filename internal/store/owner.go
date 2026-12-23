package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/version"
	pannierschema "github.com/panniercms/pannier/schema"
)

// Own records (ADR 0043, section 2). A role may hold read, update, delete,
// publish and preview for the records its user owns only ("update:own").
// Every record has an owner (_owner, a user or nobody), separate from who
// created it. An own grant is one rule in the language of editor rules
// (ADR 0041), _owner eq $me, used two ways from the one value: compiled to
// an indexed SQL condition for lists, counts and pagination (source.from),
// and evaluated on the stored record with the Go evaluator before a write
// (ownerCheck). The two cannot disagree.

// Me stands for the principal's user in a record rule.
const Me = "$me"

// OwnRule is the record rule of an own grant: the record's owner is the
// principal's user.
func OwnRule() *pannierschema.Rule { return pannierschema.Eq(pannierschema.OwnerKey, Me) }

// ownerField is the system field _owner as the rule evaluator sees it.
var ownerField = &pannierschema.Field{Name: pannierschema.OwnerKey, Kind: pannierschema.KindText}

// recordRule is the record rule of one action for one principal: the own
// rule of an own grant, the application's rule (access.RecordAuthorizer),
// or both, which must then both hold. $me is replaced with the principal's
// owner reference. A nil *recordRule reaches every record.
type recordRule struct {
	// rule is the own rule, or nil when the roles reach every record.
	rule *pannierschema.Rule
	me   string
	// app is the application's rule, or nil (apprules.go); refusal is the
	// decision a record outside it is refused with, and c the collection
	// it is compiled against.
	app     *pannierschema.Rule
	refusal access.Decision
	c       *pannierschema.Collection
}

// ownRuleFor returns the own rule bound to p, or nil when p owns nothing.
func ownRuleFor(p access.Principal) *recordRule {
	me := access.Owns(p)
	if me == "" {
		return nil
	}
	return &recordRule{rule: OwnRule(), me: me}
}

// bindMe returns rule with $me replaced by me.
func bindMe(in *pannierschema.Rule, me string) *pannierschema.Rule {
	if in == nil {
		return nil
	}
	out := *in
	if v, ok := out.Value.(string); ok && v == Me {
		out.Value = me
	}
	if list, ok := out.Value.([]any); ok {
		values := make([]any, len(list))
		for i, v := range list {
			if text, ok := v.(string); ok && text == Me {
				v = me
			}
			values[i] = v
		}
		out.Value = values
	}
	out.Not = bindMe(in.Not, me)
	out.And, out.Or = nil, nil
	for _, sub := range in.And {
		out.And = append(out.And, bindMe(sub, me))
	}
	for _, sub := range in.Or {
		out.Or = append(out.Or, bindMe(sub, me))
	}
	return &out
}

// bound returns the own rule with $me replaced by the principal's owner
// reference.
func (r *recordRule) bound() *pannierschema.Rule { return bindMe(r.rule, r.me) }

// holds evaluates the rule on a stored record with the rule evaluator: the
// own rule and the application's.
func (r *recordRule) holds(record Record) bool {
	return r.ownHolds(record) && r.appHolds(record)
}

// ownHolds evaluates the own rule alone.
func (r *recordRule) ownHolds(record Record) bool {
	if r == nil || r.rule == nil {
		return true
	}
	values := pannierschema.Values{pannierschema.OwnerKey: record[pannierschema.OwnerKey]}
	return r.bound().Holds([]*pannierschema.Field{ownerField}, values, nil, nil)
}

// where adds the rule to q, a query on table, as SQL. Only a comparison of
// _owner with eq compiles for the own rule; any other rule matches nothing,
// so a rule that cannot be compiled never runs per row in Go and never
// reaches more than it says (ADR 0043, section 6). The application's rule
// is compiled with the filters' conditions (apprules.go).
func (r *recordRule) where(q *db.Query, table string) *db.Query {
	if r == nil {
		return q
	}
	if r.rule != nil {
		rule := r.bound()
		compiled := false
		if rule.Field == pannierschema.OwnerKey && rule.Op == "eq" && rule.And == nil && rule.Or == nil && rule.Not == nil {
			if v, ok := rule.Value.(string); ok {
				q, compiled = q.WhereEq(table+"."+ownerColumn, v), true
			}
		}
		if !compiled {
			return q.WhereRaw("1 = 0")
		}
	}
	return r.appWhere(q, table)
}

// reach decides action on subject for p: the decision, and the record rule
// that narrows it to some records (nil for every record). An action the
// authorizer refuses is allowed for own records when p's role holds its own
// form (access.Policy.DecideOwn); the refusal is returned otherwise. An
// application's RecordAuthorizer then narrows what is allowed further, or
// refuses it (apprules.go).
func (s *Store) reach(ctx context.Context, p access.Principal, action access.Action, subject string) (access.Decision, *recordRule, error) {
	d := s.decide(ctx, p, action, subject)
	c := s.reg.Collection(subject)
	if !slices.Contains(access.OwnActions, action) || c == nil {
		return d, nil, nil
	}
	var rule *recordRule
	if !d.Allowed {
		policy, ok, err := s.policy(ctx)
		if err != nil || !ok {
			return d, nil, err
		}
		own := policy.DecideOwn(p, action, subject)
		rule = ownRuleFor(p)
		if !own.Allowed || rule == nil {
			return d, nil, nil
		}
		d = own
	}
	return s.appRecords(ctx, p, action, c, d, rule)
}

// allowSome is allow for an action that may reach only some records: it
// returns the collection when p may perform action on any of its records.
// Whoever calls it must check each record with ownerCheck before changing
// it.
func (s *Store) allowSome(ctx context.Context, p access.Principal, action access.Action, collection string) (*pannierschema.Collection, error) {
	c := s.reg.Collection(collection)
	if c == nil {
		return nil, ErrUnknownCollection
	}
	d, _, err := s.reach(ctx, p, action, collection)
	if err != nil {
		return nil, err
	}
	if !d.Allowed {
		return nil, &DeniedError{Decision: d}
	}
	return c, nil
}

// ownerCheck refuses action on current, a stored record of c, when p's
// grant reaches only its own records and current is not one of them: a
// 403 naming the owner ("The Author role may update only articles they
// own; Grace Hopper owns this one.") when p may read it, else ErrNotFound. It decides
// again, inside the write's transaction, so a write is checked against the
// record as stored.
func (s *Store) ownerCheck(ctx context.Context, p access.Principal, action access.Action, c *pannierschema.Collection, current Record) error {
	d, rule, err := s.reach(ctx, p, action, c.Name)
	if err != nil {
		return err
	}
	if !d.Allowed {
		return &DeniedError{Decision: d}
	}
	if rule.holds(current) {
		return nil
	}
	// Someone else's record that p may not even read is one that does not
	// exist for p (read:own): a 404, which names nobody.
	if read, readRule, err := s.reach(ctx, p, access.Read, c.Name); err != nil {
		return err
	} else if !read.Allowed || !readRule.holds(current) {
		return ErrNotFound
	}
	if rule.ownHolds(current) {
		// Outside the application's rule: its reason.
		return &DeniedError{Decision: rule.refused(action, c)}
	}
	owner := "-"
	if ref, _ := current[pannierschema.OwnerKey].(string); ref != "" {
		owner = s.ownerName(ctx, ref)
	}
	return &DeniedError{Decision: access.Deny(access.OwnRefusal(s.roleLabel(ctx, p), action, c.Name, owner))}
}

// ownerName returns the name of the user an owner reference names, or a
// word for someone the lookup cannot find.
func (s *Store) ownerName(ctx context.Context, ref string) string {
	if id := access.OwnerID(ref); id != "" && s.principals != nil {
		if who, err := s.principals(ctx, access.User, id); err == nil && who.Name != "" {
			return who.Name
		}
	}
	return i18n.English(i18n.M("server.access.ownerSomeone"))
}

// roleLabel returns the label of p's role, for reasons.
func (s *Store) roleLabel(ctx context.Context, p access.Principal) string {
	if policy, ok, err := s.policy(ctx); err == nil && ok {
		if r, found := policy.Role(p.Role); found && r.Label != "" {
			return r.Label
		}
	}
	return string(p.Role)
}

// mayOwn reports whether p may set who owns c's records: only a principal
// that may update every record (ADR 0043). It returns the refusal.
func (s *Store) mayOwn(ctx context.Context, p access.Principal, c *pannierschema.Collection) error {
	if d := s.decide(ctx, p, access.Update, c.Name); !d.Allowed {
		return &DeniedError{Decision: access.Deny(i18n.M("server.access.ownerLocked", "role", s.roleLabel(ctx, p), "subject", access.SubjectText(c.Name)))}
	}
	return nil
}

// takeOwner removes _owner from input and returns the owner it names: a
// reference "user:<id>" (a bare user ID is taken too) or nil for nobody.
// set is false when input does not name one.
func (s *Store) takeOwner(ctx context.Context, input map[string]any) (map[string]any, any, bool, error) {
	raw, ok := input[pannierschema.OwnerKey]
	if !ok {
		return input, nil, false, nil
	}
	input = cloneInput(input)
	delete(input, pannierschema.OwnerKey)
	if raw == nil {
		return input, nil, true, nil
	}
	text, _ := raw.(string)
	id := access.OwnerID(text)
	if id == "" {
		id = text
	}
	if _, err := uuid.Parse(id); err != nil || len(id) != 36 {
		return nil, nil, false, invalidField(pannierschema.OwnerKey, i18n.M("server.store.ownerInvalid"))
	}
	if s.principals != nil {
		if _, err := s.principals(ctx, access.User, id); errors.Is(err, ErrNotFound) {
			return nil, nil, false, invalidField(pannierschema.OwnerKey, i18n.M("server.store.ownerGone"))
		} else if err != nil && !errors.Is(err, ErrDeactivated) {
			var denied *DeniedError
			if !errors.As(err, &denied) {
				return nil, nil, false, err
			}
		}
	}
	return input, access.OwnerRef(id), true, nil
}

func cloneInput(input map[string]any) map[string]any {
	out := make(map[string]any, len(input))
	for k, v := range input {
		out[k] = v
	}
	return out
}

// ownerKey carries the owner a create sets through to its insert.
type ownerKey struct{}

// creating returns ctx carrying the owner of the record being created.
func creating(ctx context.Context, owner any) context.Context {
	return context.WithValue(ctx, ownerKey{}, owner)
}

// newOwner returns the owner a create inserts: what creating set, or p's
// user (nil for the system, which owns nothing).
func newOwner(ctx context.Context, p access.Principal) any {
	if owner, ok := ctx.Value(ownerKey{}).(ownerValue); ok {
		return owner.v
	}
	if me := access.Owns(p); me != "" {
		return me
	}
	return nil
}

// ownerValue wraps an owner set explicitly, nil included.
type ownerValue struct{ v any }

// createOwner reads _owner from a create's input: an owner set explicitly
// needs permission to update every record; without one the record is
// p's. It returns the input without it, and ctx carrying the owner.
func (s *Store) createOwner(ctx context.Context, p access.Principal, c *pannierschema.Collection, input map[string]any) (context.Context, map[string]any, error) {
	input, owner, set, err := s.takeOwner(ctx, input)
	if err != nil || !set {
		return ctx, input, err
	}
	if owner == access.Owns(p) && owner != nil {
		return ctx, input, nil
	}
	if err := s.mayOwn(ctx, p, c); err != nil {
		return ctx, nil, err
	}
	return creating(ctx, ownerValue{owner}), input, nil
}

// setOwner gives record id of c a new owner, as p, in a transaction the
// caller started: on its working copy and, for a collection with drafts,
// its published copy, so both copies always agree. It appends a version
// whose only change is _owner, so history shows the transfer; restoring a
// version never changes the owner back. It writes nothing when the owner
// is already owner, and reports whether it wrote.
func (s *Store) setOwner(ctx context.Context, p access.Principal, c *pannierschema.Collection, id string, owner any) (bool, error) {
	current, err := s.findForWrite(ctx, c, id)
	if err != nil {
		return false, err
	}
	if sameValue(current[pannierschema.OwnerKey], owner) {
		return false, nil
	}
	event := Event{Op: version.Updated, Collection: c, Principal: p, ID: id, Previous: current}
	next := current[pannierschema.VersionKey].(int64) + 1
	row := db.Values{"version": next, ownerColumn: owner, "updated_at": time.Now().UTC(), "updated_by": actorRef(p)}
	if _, err := db.Table(c.Name).WhereEq("id", id).Update(ctx, row); err != nil {
		return false, err
	}
	if c.Drafts {
		if _, err := db.Table(pannierschema.PublishedTable(c)).WhereEq("id", id).Update(ctx, db.Values{ownerColumn: owner}); err != nil {
			return false, err
		}
	}
	record, err := s.find(ctx, working(c), id)
	if err != nil {
		return false, err
	}
	snap := clean(record)
	if c.IsLocalized() {
		rows, err := s.loadSide(ctx, working(c), []string{id})
		if err != nil {
			return false, err
		}
		snap = s.fullSnapshot(c, record, rows[id])
	}
	v, err := version.Append(ctx, p, c.Name, id, version.Updated, []string{pannierschema.OwnerKey}, historySnapshot(c, snap))
	if err != nil {
		return false, err
	}
	event.Record = record
	return true, s.finish(ctx, &event, v)
}

// --- Transfer -----------------------------------------------------------------

// Transfer is what TransferRecords did.
type Transfer struct {
	// Moved counts the records that changed owner, by collection.
	Moved map[string]int `json:"moved"`
	// Left counts the records left with their owner because the caller may
	// not update every record of their collection, by collection.
	Left map[string]int `json:"left"`
}

// Total is the number of records moved.
func (t Transfer) Total() int {
	n := 0
	for _, m := range t.Moved {
		n += m
	}
	return n
}

// TransferRecords gives every record owned by the user from to the user to,
// or to nobody when to is empty (ADR 0043, ownership when a user leaves).
// It needs update on every record of each collection; records of the other
// collections are counted in Left and stay as they are. Every record moves
// in one transaction and one changeset, with a version per record whose
// only change is _owner. Whoever calls it records the audit event.
func (s *Store) TransferRecords(ctx context.Context, p access.Principal, from, to string) (Transfer, error) {
	out := Transfer{Moved: map[string]int{}, Left: map[string]int{}}
	if _, err := uuid.Parse(from); err != nil {
		return out, invalidField("from", i18n.M("server.store.ownerInvalid"))
	}
	var owner any
	if to != "" {
		_, ref, _, err := s.takeOwner(ctx, map[string]any{pannierschema.OwnerKey: to})
		if err != nil {
			return out, err
		}
		owner = ref
	}
	source := access.OwnerRef(from)
	ctx = version.InChangeset(ctx)
	err := db.Transaction(ctx, func(ctx context.Context) error {
		// Collections by name, records by ID: the order every write that
		// locks several records uses (lockRecords). Each collection's
		// records are all locked before the first moves, so a hook that
		// writes another record of it finds that record locked already.
		collections := slices.SortedFunc(slices.Values(s.reg.Collections()), func(a, b *pannierschema.Collection) int {
			return strings.Compare(a.Name, b.Name)
		})
		for _, c := range collections {
			var rows []struct {
				ID string `db:"id"`
			}
			if err := db.Table(c.Name).Select("id").WhereEq(ownerColumn, source).OrderBy("id").GetInto(ctx, &rows); err != nil {
				return err
			}
			ids := make([]string, len(rows))
			for i, r := range rows {
				ids[i] = r.ID
			}
			if len(ids) == 0 {
				continue
			}
			if err := s.mayOwn(ctx, p, c); err != nil {
				out.Left[c.Name] = len(ids)
				continue
			}
			keys := make([]recordKey, len(ids))
			for i, id := range ids {
				keys[i] = recordKey{c.Name, id}
			}
			if err := s.lockRecords(ctx, keys); err != nil {
				return err
			}
			for _, id := range ids {
				moved, err := s.setOwner(ctx, p, c, id, owner)
				if err != nil {
					return err
				}
				if moved {
					out.Moved[c.Name]++
				}
			}
		}
		return nil
	})
	return out, err
}

// OwnedRecords counts the records the user with this ID owns, by
// collection, for the dialogs that deactivate, delete or transfer.
func (s *Store) OwnedRecords(ctx context.Context, userID string) (map[string]int, error) {
	out := map[string]int{}
	for _, c := range s.reg.Collections() {
		n, err := db.Table(c.Name).WhereEq(ownerColumn, access.OwnerRef(userID)).Count(ctx)
		if err != nil {
			return nil, err
		}
		if n > 0 {
			out[c.Name] = n
		}
	}
	return out, nil
}

// --- Migration ----------------------------------------------------------------

// addOwnerStep adds _owner to a table made before it existed (ADR 0043),
// filled from created_by: a user's records are theirs; a token's are its
// user's, read from the token or, for a revoked token, from the version
// that created it; the system's and an unknown token's have no owner. The
// summary counts each, so --dry-run shows them.
func addOwnerStep(ctx context.Context, src source) (Step, error) {
	type group struct {
		CreatedBy *string `db:"created_by"`
		N         int     `db:"n"`
	}
	var groups []group
	if err := db.Table(src.table).Select("created_by").SelectRaw("count(*) as n").GroupBy("created_by").GetInto(ctx, &groups); err != nil {
		return Step{}, err
	}
	var tokens []string
	for _, g := range groups {
		if g.CreatedBy != nil {
			if id, ok := strings.CutPrefix(*g.CreatedBy, string(access.Token)+":"); ok {
				tokens = append(tokens, id)
			}
		}
	}
	users, revoked, err := tokenUsers(ctx, tokens)
	if err != nil {
		return Step{}, err
	}
	var fromUsers, fromTokens, fromRevoked, none int
	for _, g := range groups {
		ref := ""
		if g.CreatedBy != nil {
			ref = *g.CreatedBy
		}
		id, isToken := strings.CutPrefix(ref, string(access.Token)+":")
		switch {
		case access.OwnerID(ref) != "":
			fromUsers += g.N
		case isToken && users[id] != "" && revoked[id]:
			fromRevoked += g.N
		case isToken && users[id] != "":
			fromTokens += g.N
		default:
			none += g.N
		}
	}
	return Step{
		Risk: Safe,
		Summary: fmt.Sprintf("Add column %s.%s (who owns each record), indexed: %d record(s) owned by the user who created them, %d by the user of the token that did, %d by the user of a revoked token, %d without owner (made by the system or an unknown token)",
			src.table, ownerColumn, fromUsers, fromTokens, fromRevoked, none),
		apply: func(ctx context.Context) error {
			if err := schema.Alter(ctx, src.table, func(t *schema.Blueprint) { addOwnerColumn(t) }); err != nil {
				return err
			}
			if _, err := db.Table(src.table).Where("created_by", "like", string(access.User)+":%").
				Update(ctx, db.Values{ownerColumn: db.Raw(db.From(ctx).Dialect().Quote("created_by"))}); err != nil {
				return err
			}
			for _, id := range slices.Sorted(maps.Keys(users)) {
				if _, err := db.Table(src.table).WhereEq("created_by", string(access.Token)+":"+id).
					Update(ctx, db.Values{ownerColumn: access.OwnerRef(users[id])}); err != nil {
					return err
				}
			}
			return nil
		},
	}, nil
}

// tokenUsers returns the user of each token: from the tokens table, or for
// a revoked token (whose row is gone) from the version that created it.
// revoked marks the second kind.
func tokenUsers(ctx context.Context, ids []string) (map[string]string, map[string]bool, error) {
	users, revoked := map[string]string{}, map[string]bool{}
	if len(ids) == 0 {
		return users, revoked, nil
	}
	table := brand.Table("tokens")
	if ok, err := schema.HasTable(ctx, table); err != nil {
		return nil, nil, err
	} else if ok {
		var rows []struct {
			ID     string `db:"id"`
			UserID string `db:"user_id"`
		}
		for chunk := range slices.Chunk(ids, 500) {
			var some []struct {
				ID     string `db:"id"`
				UserID string `db:"user_id"`
			}
			if err := db.Table(table).Select("id", "user_id").WhereIn("id", chunk).GetInto(ctx, &some); err != nil {
				return nil, nil, err
			}
			rows = append(rows, some...)
		}
		for _, r := range rows {
			users[r.ID] = r.UserID
		}
	}
	if ok, err := schema.HasTable(ctx, version.Table); err != nil || !ok {
		return users, revoked, err
	}
	for _, id := range ids {
		if users[id] != "" {
			continue
		}
		versions, err := version.List(ctx, table, id)
		if err != nil {
			return nil, nil, err
		}
		for _, v := range versions {
			if v.Op != version.Created {
				continue
			}
			if user, _ := v.Snapshot["user_id"].(string); user != "" {
				users[id], revoked[id] = user, true
			}
		}
	}
	return users, revoked, nil
}

// reachesRecord returns ErrNotFound unless rule reaches record id of c,
// as one that does not exist (ADR 0043: someone else's record is a 404
// under read:own). It reads the working copy, or for a deleted record the
// owner its last version holds.
func (s *Store) reachesRecord(ctx context.Context, c *pannierschema.Collection, rule *recordRule, id string) error {
	if rule == nil {
		return nil
	}
	current, err := s.find(ctx, working(c), id)
	if err == nil {
		if rule.holds(current) {
			return nil
		}
		return ErrNotFound
	}
	if !errors.Is(err, ErrNotFound) {
		return err
	}
	versions, err := version.List(ctx, c.Name, id)
	if err != nil {
		return err
	}
	if len(versions) > 0 && rule.holds(withID(versions[0].Snapshot, id)) {
		return nil
	}
	return ErrNotFound
}

// Reach decides action on collection for p, own grants included (ADR
// 0043): the decision, and the owner reference ("user:<id>") the records
// it reaches must have, or "" when it reaches every record. Code outside
// the store, such as the admin and notifications, asks it instead of Can
// to tell "none" from "own" from "all".
func (s *Store) Reach(ctx context.Context, p access.Principal, action access.Action, collection string) (access.Decision, string, error) {
	d, rule, err := s.reach(ctx, p, action, collection)
	if err != nil || rule == nil || rule.rule == nil {
		return d, "", err
	}
	return d, rule.me, nil
}

// Reaches reports whether p may perform action on record id of
// collection: on every record, or on this one because p owns it. A record
// that does not exist is not reached.
func (s *Store) Reaches(ctx context.Context, p access.Principal, action access.Action, collection, id string) (bool, error) {
	c := s.reg.Collection(collection)
	if c == nil {
		return false, nil
	}
	d, rule, err := s.reach(ctx, p, action, collection)
	if err != nil || !d.Allowed {
		return false, err
	}
	if rule == nil {
		return true, nil
	}
	err = s.reachesRecord(ctx, c, rule, id)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// CanRecord decides action on one stored record of collection for p, own
// grants included (ADR 0043): allowed when p reaches every record, or owns
// this one; otherwise the refusal, which names the owner. The admin shows
// it where the control is. record is the record as read (its _owner).
func (s *Store) CanRecord(ctx context.Context, p access.Principal, action access.Action, collection string, record Record) (access.Decision, error) {
	c := s.reg.Collection(collection)
	if c == nil {
		return access.Decision{}, ErrUnknownCollection
	}
	err := s.ownerCheck(ctx, p, action, c, record)
	var denied *DeniedError
	switch {
	case err == nil:
		d, _, err := s.reach(ctx, p, action, collection)
		return d, err
	case errors.As(err, &denied):
		return denied.Decision, nil
	}
	return access.Decision{}, err
}

// Unreachable reports whether record id of collection exists but p cannot
// open it because p reaches only its own records there (ADR 0043). A
// relation keeps such an ID; the admin shows it as "A record you cannot
// open".
func (s *Store) Unreachable(ctx context.Context, p access.Principal, collection, id string) (bool, error) {
	c := s.reg.Collection(collection)
	if c == nil || !looksLikeUUID(id) {
		return false, nil
	}
	d, rule, err := s.reach(ctx, p, access.Read, collection)
	if err != nil || rule == nil {
		return false, err
	}
	if !d.Allowed {
		return false, nil
	}
	current, err := s.find(ctx, working(c), id)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return !rule.holds(current), nil
}
