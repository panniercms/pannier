package access

import (
	"slices"
	"strings"

	"github.com/panniercms/pannier/i18n"
)

// Own records (ADR 0043, section 2). Read, update, delete, publish and
// preview may be granted for every record of a collection, as the action
// itself ("update"), or for the records the principal owns only, as the
// action with ":own" ("update:own"). The own form is stored inside
// Permissions, so code that does not know it refuses: RoleDef.Allows(Update,
// …) is false for a role that holds only "update:own".

// OwnSuffix ends the own form of an action.
const OwnSuffix = ":own"

// OwnActions are the actions that may be granted for own records only.
// Create has no own form: a record one creates is one's own.
var OwnActions = []Action{Read, Update, Delete, Publish, Preview}

// Own returns the own form of action: "update:own" for Update.
func Own(a Action) Action { return a + OwnSuffix }

// Owned returns the action an own form stands for and true, or a and false
// when a is not an own form.
func Owned(a Action) (Action, bool) {
	base, ok := strings.CutSuffix(string(a), OwnSuffix)
	if !ok || !slices.Contains(OwnActions, Action(base)) {
		return a, false
	}
	return Action(base), true
}

// Reach says which records an action reaches.
type Reach int

// The reaches of an action, from none to every record.
const (
	ReachNone Reach = iota
	// ReachOwn reaches the records the principal owns.
	ReachOwn
	// ReachAll reaches every record.
	ReachAll
)

// ownSubject reports whether subject may hold own grants: AllCollections
// and collections, never Pannier's own subjects (@media, @users …).
func ownSubject(subject string) bool {
	return subject != "" && !strings.HasPrefix(subject, "@")
}

// Reaches returns which records of subject the role reaches with action:
// every one, the role's own (an own grant on subject or on
// AllCollections), or none.
func (r RoleDef) Reaches(action Action, subject string) Reach {
	if r.Allows(action, subject) {
		return ReachAll
	}
	if !slices.Contains(OwnActions, action) || !ownSubject(subject) {
		return ReachNone
	}
	own := Own(action)
	if slices.Contains(r.Permissions[subject], own) || (subject != AllCollections && slices.Contains(r.Permissions[AllCollections], own)) {
		return ReachOwn
	}
	return ReachNone
}

// OwnGranted reports whether a role reaches some records of subject only
// as their owner: it holds an own form of an action on subject, or on
// AllCollections, without the action on every record. While none does, who
// owns a record of subject decides nothing about access, and the admin
// leaves its owner controls out (ADR 0043).
func (p Policy) OwnGranted(subject string) bool {
	for _, r := range p.roles {
		if r.Super || r.Name == Public {
			continue
		}
		for _, a := range OwnActions {
			if r.Reaches(a, subject) == ReachOwn {
				return true
			}
		}
	}
	return false
}

// Reaches returns which records the scopes let a token reach with action
// on subject; nil scopes reach every record.
func (s *Scopes) Reaches(action Action, subject string) Reach {
	if s == nil {
		return ReachAll
	}
	return RoleDef{Permissions: s.Permissions}.Reaches(action, subject)
}

// Owns returns the reference a record's owner holds for pr: "user:<id>"
// for a user, and for a token the user it acts for. The system, a guest
// and a token without a user own nothing ("").
func Owns(pr Principal) string {
	switch {
	case pr.Kind == User && pr.ID != "":
		return OwnerRef(pr.ID)
	case pr.Kind == Token && pr.User != "":
		return OwnerRef(pr.User)
	}
	return ""
}

// OwnerRef returns the owner reference of the user with this ID.
func OwnerRef(userID string) string { return string(User) + ":" + userID }

// OwnerID returns the user ID an owner reference names, or "".
func OwnerID(ref string) string {
	id, ok := strings.CutPrefix(ref, string(User)+":")
	if !ok {
		return ""
	}
	return id
}

// DecideOwn returns whether pr may perform action on the records of
// subject it owns, when Decide refuses the action on every record: its
// role holds the action's own form (or the action itself, narrowed to own
// records by the token's scopes), and the principal is a user or a token
// acting for one. The decision's reason says the grant is for own records
// ("The Author role may update only articles they own."). It never allows
// what the role and scopes do not, and never a guest or the Public role.
func (p Policy) DecideOwn(pr Principal, action Action, subject string) Decision {
	if pr.Kind != User && pr.Kind != Token {
		return Deny(i18n.M("server.access.denied", "role", string(pr.Role), "action", ActionText(action), "subject", SubjectText(subject)))
	}
	role, ok := p.roles[pr.Role]
	if !ok {
		return Deny(i18n.M("server.access.roleGone", "actor", pr.describe(), "role", string(pr.Role)))
	}
	reach := min(role.Reaches(action, subject), pr.Scopes.Reaches(action, subject))
	if reach != ReachOwn || Owns(pr) == "" {
		return Deny(i18n.M("server.access.denied", "role", role.label(), "action", ActionText(action), "subject", SubjectText(subject)))
	}
	return Allow(OwnRefusal(role.label(), action, subject, ""))
}

// OwnRefusal is the message of an own grant: "The Author role may update
// only articles they own.", and with owner (the name of who owns the
// record at hand, or "-" for nobody) why this record is refused.
func OwnRefusal(role string, action Action, subject, owner string) i18n.Message {
	switch owner {
	case "":
		return i18n.M("server.access.ownOnly", "role", role, "action", ActionText(action), "subject", SubjectText(subject))
	case "-":
		return i18n.M("server.access.ownNobody", "role", role, "action", ActionText(action), "subject", SubjectText(subject))
	}
	return i18n.M("server.access.ownOther", "role", role, "action", ActionText(action), "subject", SubjectText(subject), "owner", owner)
}

// normalizeOwn keeps the own form of an action on subject when the role
// may hold it and does not hold the action on every record already.
func normalizeOwn(name Role, subject string, actions []Action, a Action) bool {
	return slices.Contains(OwnActions, a) && ownSubject(subject) && name != Public &&
		!slices.Contains(actions, a) && slices.Contains(actions, Own(a))
}
