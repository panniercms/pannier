package tests

import (
	"context"
	"testing"

	"github.com/panniercms/pannier"
	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/i18n"
	"github.com/panniercms/pannier/internal/testkit"
	"github.com/panniercms/pannier/schema"
	"github.com/panniercms/pannier/webhooks"
)

// Rules of an application (ADR 0043, phase 3) on every path the roles'
// rules take: the API, the agents' MCP tools and webhooks.

// siteRules is an application's authorizer: the roles decide, and the site
// adds that editors never see an article's website and read only
// published articles.
type siteRules struct{ access.Authorizer }

func (siteRules) DecideFields(_ context.Context, p access.Principal, subject string) access.FieldRules {
	if subject == "articles" && p.Role == access.Editor {
		return access.FieldRules{"website": access.FieldHidden}
	}
	return nil
}

func (siteRules) DecideRecords(_ context.Context, p access.Principal, action access.Action, subject string) (*schema.Rule, access.Decision) {
	if subject == "articles" && p.Role == access.Editor && action == access.Read {
		return schema.Eq("status", "published"), access.Allow(i18n.M("Editors read published articles only."))
	}
	return nil, access.Unrestricted
}

func withSiteRules(cfg *pannier.Config) {
	cfg.Authorization = func(roles access.Authorizer) access.Authorizer { return siteRules{roles} }
}

func TestApplicationRulesOverTheAPIAndMCP(t *testing.T) {
	client, _ := agentApp(t, withSiteRules)
	admin := client.WithToken(testkit.Token(t, client, "ada@example.com", "admin"))
	draft := admin.PostJSON("/api/v1/articles", map[string]any{"title": "Draft", "status": "draft", "website": "https://a.example", "_publish": true}).AssertCreated().JSON[map[string]any]()["id"].(string)
	live := admin.PostJSON("/api/v1/articles", map[string]any{"title": "Live", "status": "published", "website": "https://b.example", "_publish": true}).AssertCreated().JSON[map[string]any]()["id"].(string)

	// The administrator is not narrowed.
	admin.GetJSON("/api/v1/articles").AssertOK().AssertJSONPath("total", float64(2))

	editor := client.WithToken(testkit.TokenWith(t, client, "eve@example.com", "editor", ""))
	editor.GetJSON("/api/v1/articles").AssertOK().AssertJSONPath("total", float64(1)).AssertJSONPath("data.0.id", live)
	editor.GetJSON("/api/v1/articles/" + draft).AssertNotFound()
	got := editor.GetJSON("/api/v1/articles/" + live).AssertOK().JSON[map[string]any]()
	if _, has := got["website"]; has {
		t.Fatalf("the application's hidden field is shown: %v", got)
	}
	// Filtering by it fails as for a field that does not exist.
	editor.GetJSON("/api/v1/articles?filter[website]=x").AssertUnprocessable()
	editor.PatchJSON("/api/v1/articles/"+live, map[string]any{"website": "https://c.example"}).AssertForbidden().
		AssertJSONPath("message", "This site's own rules do not let you change Website.")

	// The agents' tools take the same path.
	s := testkit.Connect(t, client, testkit.AgentToken(t, client, "max@example.com", "editor", "--allow articles=read"), "")
	list := testkit.MustCall(t, s, "list_records", map[string]any{"collection": "articles"})
	if total, _ := list["total"].(float64); total != 1 {
		t.Fatalf("list_records: %v", list)
	}
	record := testkit.MustCall(t, s, "get_record", map[string]any{"collection": "articles", "id": live})["data"].(map[string]any)
	if _, has := record["website"]; has {
		t.Fatalf("get_record shows the hidden field: %v", record)
	}
	if out, isErr := testkit.Call(t, s, "get_record", map[string]any{"collection": "articles", "id": draft}); !isErr {
		t.Fatalf("get_record of a record outside the rule: %v", out)
	}
}

func TestApplicationRulesInWebhooks(t *testing.T) {
	client, cms, api := testkit.WebhookApp(t, withSiteRules)
	rec := testkit.NewReceiver(t)
	testkit.CreateWebhook(t, client, cms, webhooks.Input{
		Name: "Editors", URL: rec.Srv.URL + "/hook", Events: []string{"record.*"}, IncludeRecord: true, ReadsAs: "editor", Collections: []string{"articles"},
	})
	// Outside the rule: nothing is sent.
	api.PostJSON("/api/v1/articles", map[string]any{"title": "Draft", "status": "draft", "website": "https://a.example"}).AssertCreated()
	testkit.Deliver(t, client, cms)
	if n := len(rec.Requests()); n != 0 {
		t.Fatalf("%d requests about a record outside the rule", n)
	}
	api.PostJSON("/api/v1/articles", map[string]any{"title": "Live", "status": "published", "website": "https://b.example"}).AssertCreated()
	testkit.Deliver(t, client, cms)
	got := rec.Requests()
	if len(got) != 1 {
		t.Fatalf("%d requests, want 1", len(got))
	}
	record, _ := got[0].Payload(t).Data["record"].(map[string]any)
	if record["title"] != "Live" {
		t.Fatalf("record %v", record)
	}
	if _, has := record["website"]; has {
		t.Fatalf("the application's hidden field reached the receiver: %v", record)
	}
}
