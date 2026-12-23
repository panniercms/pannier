package tests

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/audit"
	"github.com/panniercms/pannier/internal/engine"
	"github.com/panniercms/pannier/internal/store"
	tasknames "github.com/panniercms/pannier/internal/tasks"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/internal/version"
)

// These tests cover the audit log of ADR 0031: the events it records, the
// changesets that say where each change came from, the Activity view and
// API with their permissions, export, retention and the IP setting.

// events returns the audit events with the given name, newest first.
func events(t *testing.T, client *laraveltest.Client, name string) []audit.Event {
	t.Helper()
	list, err := audit.List(client.Context(), audit.Query{Events: []string{name}, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestAuditRecordsSignIns(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user edith@example.com --name Edith --role editor --password long-enough-password").AssertSuccessful()
	edith, err := accounts.FindUserByEmail(client.Context(), "edith@example.com")
	if err != nil {
		t.Fatal(err)
	}

	testkit.SignIn(client, "edith@example.com", "wrong password").AssertUnprocessable()
	failed := events(t, client, audit.SignInFailed)
	if len(failed) != 1 || failed[0].ActorID != edith.ID || failed[0].ActorKind != access.User ||
		failed[0].Data["reason"] != "wrong_password" || failed[0].Outcome != audit.Failed || failed[0].IP != "192.0.2.1" {
		t.Fatalf("a wrong password was recorded as %+v", failed)
	}

	// An email address that belongs to nobody is never stored: people type
	// passwords into the email field.
	typed := "hunter2-secret@example.com"
	testkit.SignIn(client, typed, "whatever").AssertUnprocessable()
	failed = events(t, client, audit.SignInFailed)
	if len(failed) != 2 || failed[0].ActorKind != "" || failed[0].ActorID != "" || failed[0].Data["reason"] != "unknown_account" {
		t.Fatalf("an unknown account was recorded as %+v", failed[0])
	}
	var rows []struct {
		ActorName string  `db:"actor_name"`
		SubjectID *string `db:"subject_id"`
		Data      string  `db:"data"`
	}
	if err := db.Table(audit.Table).Select("actor_name", "subject_id", "data").GetInto(client.Context(), &rows); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(rows)
	if strings.Contains(string(raw), "hunter2") {
		t.Fatalf("the typed email address was stored: %s", raw)
	}

	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	client.Get("/admin/").AssertOK().AssertAuthenticated()
	in := events(t, client, audit.SignedIn)
	if len(in) != 1 || in[0].ActorID != edith.ID || in[0].ActorName != "Edith" || in[0].Data["via"] != "admin" {
		t.Fatalf("the sign-in was recorded as %+v", in)
	}
	client.Post("/admin/logout", nil).AssertRedirect("/admin/login")
	if out := events(t, client, audit.SignedOut); len(out) != 1 || out[0].ActorID != edith.ID {
		t.Fatalf("the sign-out was recorded as %+v", out)
	}
	if lines := len(events(t, client, "auth.*")); lines != 4 {
		t.Fatalf("got %d auth events, want 4", lines)
	}
}

func TestAThrottledSignInIsOneEventPerLockout(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user edith@example.com --role editor --password long-enough-password").AssertSuccessful()
	for range 5 {
		testkit.SignIn(client, "edith@example.com", "wrong password").AssertUnprocessable()
	}
	for range 3 {
		testkit.SignIn(client, "edith@example.com", "wrong password").AssertStatus(429)
	}
	var throttled int
	for _, e := range events(t, client, audit.SignInFailed) {
		if e.Data["reason"] == "throttled" {
			throttled++
			if e.Outcome != audit.Denied || e.ActorName == "" {
				t.Errorf("the lockout was recorded as %+v", e)
			}
		}
	}
	if throttled != 1 {
		t.Fatalf("got %d throttled events, want one per lockout", throttled)
	}
}

func TestAuditIPSetting(t *testing.T) {
	for _, c := range []struct {
		ip   string
		mode audit.IPMode
		want string
	}{
		{"203.0.113.77", audit.IPFull, "203.0.113.77"},
		{"203.0.113.77", audit.IPTruncated, "203.0.113.0"},
		{"2001:db8:1234:5678::1", audit.IPTruncated, "2001:db8:1234::"},
		{"::ffff:198.51.100.9", audit.IPTruncated, "198.51.100.0"},
		{"203.0.113.77", audit.IPOff, ""},
		{"not an address", audit.IPTruncated, ""},
	} {
		if got := audit.MaskIP(c.ip, c.mode); got != c.want {
			t.Errorf("MaskIP(%q, %s) = %q, want %q", c.ip, c.mode, got, c.want)
		}
	}
	if _, err := pannier.New(pannier.Config{AuditIPs: "partial"}); err == nil {
		t.Error("an unknown AuditIPs setting was accepted")
	}

	// One client at a time: each holds a transaction, and on PostgreSQL a
	// second one would wait for the first's locks.
	for mode, want := range map[audit.IPMode]string{audit.IPTruncated: "203.0.113.0", audit.IPOff: ""} {
		t.Run(string(mode), func(t *testing.T) {
			client := newClientWith(t, func(cfg *pannier.Config) { cfg.AuditIPs = mode })
			client.Command("pannier:user ada@example.com --role admin --password long-enough-password").AssertSuccessful()
			remote := client.WithIP("203.0.113.77")
			remote.From("/admin/login").
				PostJSON("/admin/login", map[string]any{"email": "ada@example.com", "password": "long-enough-password"})
			in := events(t, client, audit.SignedIn)
			if len(in) != 1 || in[0].IP != want {
				t.Errorf("the sign-in kept the address %+v, want %q", in, want)
			}
			// Changesets follow the same setting.
			remote.PostJSON("/admin/collections/authors", map[string]any{"name": "Ada"})
			list, err := version.Recent(client.Context(), []string{"authors"}, 1)
			if err != nil || len(list) != 1 {
				t.Fatal(list, err)
			}
			cs, err := audit.Changesets(client.Context(), []string{list[0].ChangesetID})
			if err != nil {
				t.Fatal(err)
			}
			if got := cs[list[0].ChangesetID]; got.Via != audit.Admin || got.IP != want {
				t.Errorf("the changeset is %+v, want the address %q", got, want)
			}
		})
	}
}

func TestTokenUseIsRecordedOncePerAddressAndHour(t *testing.T) {
	client := newClient(t)
	plain := testkit.Token(t, client, "ada@example.com", "admin")
	api := client.WithToken(plain)
	for range 3 {
		api.GetJSON("/api/v1/articles").AssertOK()
	}
	api.WithIP("198.51.100.4").GetJSON("/api/v1/articles").AssertOK()
	used := events(t, client, audit.TokenUsed)
	if len(used) != 2 || used[0].IP != "198.51.100.4" || used[1].IP != "192.0.2.1" || used[0].ActorKind != access.Token {
		t.Fatalf("token use was recorded as %+v", used)
	}
	ada, _ := accounts.FindUserByEmail(client.Context(), "ada@example.com")
	tokens, _ := accounts.ListTokens(client.Context(), ada.ID)
	if len(tokens) != 1 || tokens[0].LastUsedIP == nil || *tokens[0].LastUsedIP != "198.51.100.4" {
		t.Fatalf("last_used_ip is not the latest address: %+v", tokens)
	}
	// An hour later, the same address is recorded again.
	if _, err := db.Table(audit.Table).WhereEq("event", audit.TokenUsed).
		Update(client.Context(), db.Values{"created_at": time.Now().UTC().Add(-61 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Table(accounts.Token{}.TableName()).
		Update(client.Context(), db.Values{"last_used_at": time.Now().UTC().Add(-61 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	api.GetJSON("/api/v1/articles").AssertOK()
	if n := len(events(t, client, audit.TokenUsed)); n != 3 {
		t.Fatalf("an hour later got %d token.used events, want 3", n)
	}
}

// via returns where the latest version of subject came from.
func via(t *testing.T, client *laraveltest.Client, subject string) audit.Changeset {
	t.Helper()
	list, err := version.Recent(client.Context(), []string{subject}, 1)
	if err != nil || len(list) != 1 {
		t.Fatalf("no version of %s: %v", subject, err)
	}
	cs, err := audit.Changesets(client.Context(), []string{list[0].ChangesetID})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := cs[list[0].ChangesetID]
	if !ok {
		t.Fatalf("the changeset of %s has no row", subject)
	}
	return got
}

func TestEveryChangesetSaysWhereItCameFrom(t *testing.T) {
	client, cms := newApp(t, func(cfg *pannier.Config) {
		for _, c := range cfg.Collections {
			if c.Name == "articles" {
				c.Drafts = true
			}
		}
	}, nil)

	// A command: the operating-system user and host.
	client.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	if cs := via(t, client, "pannier_users"); cs.Via != audit.CLI || cs.Host == "" || cs.IP != "" || cs.ActorName != "Command line" {
		t.Errorf("pannier:user: %+v", cs)
	}

	// The admin: the address and user agent.
	testkit.SignIn(client, "ada@example.com", "long-enough-password")
	client.WithHeader("User-Agent", "Firefox/150").PostJSON("/admin/collections/authors", map[string]any{"name": "Grace"})
	if cs := via(t, client, "authors"); cs.Via != audit.Admin || cs.IP != "192.0.2.1" || cs.UserAgent != "Firefox/150" || cs.RequestID == "" || cs.ActorName != "Ada" {
		t.Errorf("admin: %+v", cs)
	}

	// The REST API.
	api := client.WithToken(testkit.Token(t, client, "grace@example.com", "admin"))
	id := api.PostJSON("/api/v1/articles", map[string]any{"title": "Hello"}).AssertCreated().JSON[map[string]any]()["id"].(string)
	if cs := via(t, client, "articles"); cs.Via != audit.API || cs.IP != "192.0.2.1" || cs.ActorKind != access.Token {
		t.Errorf("API: %+v", cs)
	}

	// The local API, as the system.
	if _, err := cms.System("Nightly import").Collection("authors").Create(client.Context(), map[string]any{"name": "Hopper"}); err != nil {
		t.Fatal(err)
	}
	if cs := via(t, client, "authors"); cs.Via != audit.Local || cs.ActorName != "Nightly import" || cs.ActorKind != access.System {
		t.Errorf("local API: %+v", cs)
	}

	// The scheduler.
	api.PutJSON("/api/v1/articles/"+id+"/schedule", map[string]any{"publish_at": client.Now().Add(time.Hour).Format(time.RFC3339)}).AssertOK()
	client.Travel(2 * time.Hour)
	if err := engine.Of(cms).PublishDue(client.Context()); err != nil {
		t.Fatal(err)
	}
	if cs := via(t, client, "articles"); cs.Via != audit.Schedule || !strings.HasPrefix(cs.ActorName, "Schedule set by") {
		t.Errorf("scheduler: %+v", cs)
	}

	// pannier:publish-due by hand is a command.
	api.PutJSON("/api/v1/articles/"+id+"/schedule", map[string]any{"unpublish_at": client.Now().Add(time.Hour).Format(time.RFC3339)}).AssertOK()
	client.Travel(2 * time.Hour)
	client.Command("pannier:publish-due").AssertSuccessful()
	if cs := via(t, client, "articles"); cs.Via != audit.CLI {
		t.Errorf("pannier:publish-due: %+v", cs)
	}

	// The API shows the origin on each version.
	api.GetJSON("/api/v1/audit?subject=authors&limit=1").AssertOK().
		AssertJSONPath("data.0.via", "local").
		AssertJSONPath("data.0.title", "Hopper")
}

func TestTheActivityLogFollowsPermissions(t *testing.T) {
	client := newClient(t)
	admin := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	viewer := client.WithToken(testkit.Token(t, client, "vic@example.com", "viewer"))
	admin.PostJSON("/api/v1/authors", map[string]any{"name": "Grace"}).AssertCreated()
	testkit.SignIn(client, "vic@example.com", "wrong password")

	client.GetJSON("/api/v1/audit").AssertUnauthorized()

	// Full access sees the change, the users made by the command, the
	// failed sign-in and token use.
	all := admin.GetJSON("/api/v1/audit?limit=500").AssertOK().JSON[map[string]any]()["data"].([]any)
	seen := map[string]bool{}
	for _, e := range all {
		seen[e.(map[string]any)["event"].(string)] = true
	}
	for _, want := range []string{"record.created", "user.created", "token.created", audit.SignInFailed, audit.TokenUsed} {
		if !seen[want] {
			t.Errorf("full access does not see %s: %v", want, seen)
		}
	}

	// A viewer sees content changes only.
	mine := viewer.GetJSON("/api/v1/audit?limit=500").AssertOK().JSON[map[string]any]()["data"].([]any)
	if len(mine) != 1 || mine[0].(map[string]any)["event"] != "record.created" {
		t.Fatalf("a viewer sees %v, want the one content change", mine)
	}
	// Grant @audit, and the rest appears.
	client.Command("pannier:role viewer --allow *=read,preview --allow @audit=read").AssertSuccessful()
	if n := len(viewer.GetJSON("/api/v1/audit?limit=500").AssertOK().JSON[map[string]any]()["data"].([]any)); n <= 1 {
		t.Fatalf("with @audit a viewer sees %d entries", n)
	}

	// A role that may read nothing at all is refused.
	client.Command("pannier:role nobody --label Nobody").AssertSuccessful()
	nobody := client.WithToken(testkit.Token(t, client, "nobody@example.com", "nobody"))
	nobody.GetJSON("/api/v1/audit").AssertForbidden()

	// The admin page: an editor sees content, not sign-ins.
	client.Command("pannier:user edith@example.com --role editor --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	client.Get("/admin/activity").AssertOK().AssertInertia("Activity").AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("canAudit", false).
			Equals("groups.0.entries.0.event", "record.created").
			Equals("groups.0.entries.0.title", "Grace").
			Where("groups", func(groups []any) bool { return len(groups) == 1 }).Etc()
	})
	// Refused changes to users are recorded.
	client.PostJSON("/admin/users/invites", map[string]any{"name": "Eve", "email": "eve@example.com", "role": "admin"})
	denied := events(t, client, audit.AccessDenied)
	if len(denied) != 1 || denied[0].Subject != access.Users || denied[0].ActorName == "" || denied[0].Data["action"] != "create" {
		t.Fatalf("the refusal was recorded as %+v", denied)
	}
}

func TestTheActivityViewGroupsChangesetsAndKeepsFilters(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user ada@example.com --name Ada --role admin --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "ada@example.com", "long-enough-password")
	client.Command("pannier:role author --label Author --allow articles=read").AssertSuccessful()
	client.Command("pannier:role author --label Author --allow articles=read,delete").AssertSuccessful()

	client.Get("/admin/activity?group=people").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("filters.group", "people").Equals("canAudit", true).
			Equals("groups.0.entries.0.event", "role.updated").
			Equals("groups.0.entries.0.title", "Author").
			Equals("groups.0.entries.0.data.granted.0.action", "delete").
			Equals("groups.0.entries.0.data.granted.0.subject", "articles").
			Equals("groups.0.via", "cli").Etc()
	})
	// Sign-ins only.
	client.Get("/admin/activity?group=auth").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("groups.0.entries.0.event", audit.SignedIn).Equals("groups.0.kind", "event").Etc()
	})
	// A user's link opens the tool filtered to them.
	ada, _ := accounts.FindUserByEmail(client.Context(), "ada@example.com")
	client.Get("/admin/activity?actor=user:" + ada.ID).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("labels.actor", "Ada").Equals("filters.actor", "user:"+ada.ID).Etc()
	})

	// Deleting a user deletes their tokens in the same changeset: one line.
	plain := testkit.Token(t, client, "bo@example.com", "editor")
	_ = plain
	bo, _ := accounts.FindUserByEmail(client.Context(), "bo@example.com")
	client.Delete("/admin/users/" + bo.ID).AssertRedirect("/admin/users")
	client.Get("/admin/activity?group=people,auth").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Where("groups.0.entries", func(entries []any) bool { return len(entries) == 2 }).
			Equals("groups.0.entries.0.event", "user.deleted").
			Equals("groups.0.entries.1.event", "token.revoked").Etc()
	})
}

func TestAuditAPIPagesWithACursor(t *testing.T) {
	client := newClient(t)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	for _, name := range []string{"A", "B", "C", "D", "E"} {
		api.PostJSON("/api/v1/authors", map[string]any{"name": name}).AssertCreated()
	}
	var titles []string
	seen := map[string]bool{}
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("the cursor does not end")
		}
		res := api.GetJSON("/api/v1/audit?subject=authors&limit=2&cursor=" + cursor).AssertOK().JSON[map[string]any]()
		for _, e := range res["data"].([]any) {
			entry := e.(map[string]any)
			if seen[entry["id"].(string)] {
				t.Fatalf("entry %s came twice", entry["id"])
			}
			seen[entry["id"].(string)] = true
			titles = append(titles, entry["title"].(string))
		}
		next, _ := res["next_cursor"].(string)
		if next == "" {
			break
		}
		cursor = next
	}
	if strings.Join(titles, "") != "EDCBA" {
		t.Fatalf("pages gave %v, want newest first", titles)
	}
	api.GetJSON("/api/v1/audit?cursor=not-a-cursor").AssertUnprocessable().
		AssertJSONPath("errors.cursor.0", "The cursor must be a next_cursor from an earlier page.")
	api.GetJSON("/api/v1/audit?since=yesterday").AssertUnprocessable()
	api.GetJSON("/api/v1/audit?group=everything").AssertUnprocessable()
}

func TestAuditExports(t *testing.T) {
	client := newClient(t)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	api.PostJSON("/api/v1/authors", map[string]any{"name": "Grace, \"the\" admiral"}).AssertCreated()
	api.PostJSON("/api/v1/authors", map[string]any{"name": "=SUM(A1)"}).AssertCreated()

	res := api.Get("/api/v1/audit/export?format=csv&subject=authors").AssertOK()
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
		t.Errorf("Content-Type %q", ct)
	}
	if cd := res.Header.Get("Content-Disposition"); !strings.Contains(cd, ".csv") {
		t.Errorf("Content-Disposition %q", cd)
	}
	rows, err := csv.NewReader(strings.NewReader(res.Body)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0][0] != "kind" || rows[1][10] != "'=SUM(A1)" || rows[2][10] != `Grace, "the" admiral` || rows[1][12] != "api" {
		t.Fatalf("CSV: %q", rows)
	}

	res = api.Get("/api/v1/audit/export?subject=authors").AssertOK()
	scanner := bufio.NewScanner(strings.NewReader(res.Body))
	lines := 0
	for scanner.Scan() {
		var e map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &e); err != nil {
			t.Fatalf("not JSON Lines: %v: %s", err, scanner.Text())
		}
		if _, ok := e["snapshot"]; ok {
			t.Error("an export carries a snapshot")
		}
		lines++
	}
	if lines != 2 {
		t.Fatalf("got %d lines", lines)
	}
	api.Get("/api/v1/audit/export?format=xml").AssertUnprocessable()

	exports := events(t, client, audit.Exported)
	if len(exports) != 2 || exports[0].Data["format"] != "jsonl" || exports[0].Data["entries"] != float64(2) ||
		exports[1].Data["format"] != "csv" || exports[0].ActorKind != access.Token {
		t.Fatalf("exports were recorded as %+v", exports)
	}

	// The command exports everything as the system.
	out := client.Command("pannier:audit export --format jsonl --group content").AssertSuccessful().Stdout
	if n := strings.Count(out, "\n"); n != 2 {
		t.Fatalf("pannier:audit export wrote %d lines:\n%s", n, out)
	}
}

func TestAuditRetentionKeepsVersions(t *testing.T) {
	client := newClientWith(t, func(cfg *pannier.Config) { cfg.AuditRetention = 30 * 24 * time.Hour })
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	api.PostJSON("/api/v1/authors", map[string]any{"name": "Old"}).AssertCreated()
	ctx := client.Context()
	if _, err := audit.Record(ctx, audit.Event{Event: audit.SignedIn, CreatedAt: time.Now().Add(-40 * 24 * time.Hour), IP: "203.0.113.1"}); err != nil {
		t.Fatal(err)
	}
	countVersions := func() int {
		n, err := db.Table(version.Table).Count(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	versionsBefore := countVersions()

	client.Travel(31 * 24 * time.Hour)
	client.Command("pannier:audit prune").AssertSuccessful().AssertErrorOutputContains("Versions are kept.")
	if n := countVersions(); n != versionsBefore {
		t.Fatalf("pruning changed the versions: %d, was %d", n, versionsBefore)
	}
	if in := events(t, client, audit.SignedIn); len(in) != 0 {
		t.Fatalf("an old event survived: %+v", in)
	}
	pruned := events(t, client, audit.Pruned)
	if len(pruned) != 1 || pruned[0].Data["deleted"] == float64(0) {
		t.Fatalf("the prune was recorded as %+v", pruned)
	}
	// Changesets stay, without the address.
	if cs := via(t, client, "authors"); cs.IP != "" || cs.UserAgent != "" || cs.Via != audit.API {
		t.Fatalf("an old changeset kept personal data: %+v", cs)
	}
}

func TestTheAuditPruneTaskIsScheduled(t *testing.T) {
	client := newClient(t)
	out := client.Command("schedule:list --json").AssertSuccessful().Stdout
	var tasks []map[string]any
	if err := json.Unmarshal([]byte(out), &tasks); err != nil {
		t.Fatalf("schedule:list: %v\n%s", err, out)
	}
	for _, task := range tasks {
		if task["command"] == tasknames.AuditPrune && task["on_one_server"] == true {
			return
		}
	}
	t.Fatalf("%s is not scheduled: %s", tasknames.AuditPrune, out)
}

func TestTheAccountPageListsYourSignIns(t *testing.T) {
	client := newClient(t)
	client.Command("pannier:user edith@example.com --role viewer --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "edith@example.com", "wrong password")
	testkit.SignIn(client, "edith@example.com", "long-enough-password")
	client.Get("/admin/account").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("signIns.0.event", audit.SignedIn).Equals("signIns.1.event", audit.SignInFailed).Etc()
	})
}

// Activity pages both ways (older with cursor, newer with after) through
// versions and events merged, and counts where each page is, as the
// collection tables do.
func TestActivityPagesBackAndForthWithACount(t *testing.T) {
	client, cms := newApp(t, nil, nil)
	api := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	for i := range 30 {
		api.PostJSON("/api/v1/authors", map[string]any{"name": fmt.Sprintf("Author %02d", i)}).AssertCreated()
	}
	client.Command("pannier:user edith@example.com --role admin --password long-enough-password").AssertSuccessful()
	testkit.SignIn(client, "edith@example.com", "long-enough-password")

	// The store: forward with Cursor, then back with After, through
	// versions and sign-in and token events merged, gives the same pages.
	ctx := client.Context()
	p := cms.System("test").Principal()
	var forward [][]string
	var cursors []string
	cursor := ""
	for {
		page, err := engine.Store(cms).Log(ctx, p, store.LogQuery{Cursor: cursor, Limit: 7})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, e := range page.Data {
			ids = append(ids, e.ID)
		}
		forward = append(forward, ids)
		cursors = append(cursors, page.PrevCursor)
		if (cursor == "") != (page.PrevCursor == "") {
			t.Fatalf("page %d: prev cursor %q after cursor %q", len(forward), page.PrevCursor, cursor)
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if len(forward) < 5 {
		t.Fatalf("%d pages of 7", len(forward))
	}
	for n := len(forward) - 1; n > 0; n-- {
		page, err := engine.Store(cms).Log(ctx, p, store.LogQuery{After: cursors[n], Limit: 7})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, e := range page.Data {
			ids = append(ids, e.ID)
		}
		if strings.Join(ids, ",") != strings.Join(forward[n-1], ",") {
			t.Fatalf("back from page %d gave %v, want %v", n+1, ids, forward[n-1])
		}
		if (n-1 == 0) != (page.PrevCursor == "") || page.NextCursor == "" {
			t.Fatalf("back on page %d: prev %q next %q", n, page.PrevCursor, page.NextCursor)
		}
	}
	all := 0
	for _, ids := range forward {
		all += len(ids)
	}
	total, newer, err := engine.Store(cms).LogCount(ctx, p, store.LogQuery{}, cursors[2], 0)
	if err != nil || total != all || newer != 14 {
		t.Fatalf("count %d, %d newer than page 3 (%v), want %d and 14", total, newer, err, all)
	}
	if capped, _, _ := engine.Store(cms).LogCount(ctx, p, store.LogQuery{}, "", 10); capped != 10 {
		t.Fatalf("a count up to 10 gave %d", capped)
	}
	if _, err := engine.Store(cms).Log(ctx, p, store.LogQuery{Cursor: cursors[1], After: cursors[1]}); err == nil {
		t.Error("a cursor and after together were taken")
	}

	// The admin page: a page size of 25, "Page 2 of 2" and back.
	var next, prev string
	client.Get("/admin/activity?subject=authors&limit=25").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("paging.limit", 25).Equals("paging.total", 30).Equals("paging.newer", 0).
			Equals("prevCursor", nil).
			Where("nextCursor", func(c string) bool { next = c; return c != "" }).Etc()
	})
	client.Get("/admin/activity?subject=authors&limit=25&cursor=" + next).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("paging.total", 30).Equals("paging.newer", 25).Equals("nextCursor", nil).
			Equals("filters.cursor", next).
			Where("prevCursor", func(c string) bool { prev = c; return c != "" }).Etc()
	})
	client.Get("/admin/activity?subject=authors&limit=25&after=" + prev).AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("paging.newer", 0).Equals("prevCursor", nil).
			Equals("groups.0.entries.0.title", "Author 29").Etc()
	})
	// A page size the tables do not offer, or a bad cursor, falls back.
	client.Get("/admin/activity?limit=7&after=nonsense").AssertOK().AssertInertiaMatches(func(props *webtest.JSON) {
		props.Equals("paging.limit", 50).Equals("paging.newer", 0).Etc()
	})
}
