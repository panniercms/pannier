package pannier

import (
	"strings"
	"testing"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"

	"github.com/panniercms/pannier/agents"
	"github.com/panniercms/pannier/internal/accounts"
	"github.com/panniercms/pannier/internal/brand"
	"github.com/panniercms/pannier/internal/doctor"
	"github.com/panniercms/pannier/schema"
)

// pannier:doctor checks the agents' endpoint and tokens (ADR 0039).
func TestDoctorChecksAgents(t *testing.T) {
	e := doctorTestEnv(t)
	if r := e.g.checkAgents(e.sync()); len(r) != 1 || r[0].Message != "off" {
		t.Fatalf("agents off: %+v", r)
	}
	e.g.cfg.Agents = &agents.Config{}
	e.Config.App.URL = "http://cms.example.com"
	e.Config.App.Env = config.Production
	if r := find(e.g.checkAgents(e.sync()), "agents"); r == nil || r.Status != doctor.StatusWarn || !strings.Contains(r.Message, "without HTTPS") {
		t.Fatalf("an endpoint without HTTPS in production: %+v", r)
	}
	// Written directly: hashing a password needs the application.
	now := time.Now().UTC()
	if err := db.Table(brand.Table("users")).Insert(e.Ctx, db.Values{
		"id": "0193a000-0000-7000-8000-000000000008", "name": "Ada", "email": "ada@example.com", "role": "editor",
		"password": "x", "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Table(brand.Table("tokens")).Insert(e.Ctx, db.Values{
		"id": "0193a000-0000-7000-8000-000000000009", "user_id": "0193a000-0000-7000-8000-000000000008",
		"name": "Publisher", "role": "editor", "hash": strings.Repeat("a", 64), "audience": accounts.AudienceAgent,
		"permissions": `{"notes":["read","publish"]}`, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatal(err)
	}
	var messages []string
	for _, r := range e.g.checkAgents(e.sync()) {
		if r.Name == "agent tokens" && r.Status == doctor.StatusWarn {
			messages = append(messages, r.Message)
		}
	}
	want := []string{`1 agent token may publish or delete without a person: "Publisher"`, `1 agent token never expires: "Publisher"`}
	if strings.Join(messages, "|") != strings.Join(want, "|") {
		t.Fatalf("agent tokens: %q", messages)
	}
}

// describe_content marks a field the application works out
// (schema.SetByCode) read-only, saying why, so an agent does not try to
// set it.
func TestDescribeFieldSetByCode(t *testing.T) {
	got := describeFieldAs(schema.Decimal("total", 2, schema.SetByCode), "total", nil)
	if got["readOnly"] != true || got["readOnly_text"] != "Worked out by the application, not typed." {
		t.Fatalf("got %v", got)
	}
	if got := describeFieldAs(schema.Decimal("total", 2), "total", nil); got["readOnly"] != nil {
		t.Fatalf("a plain field: %v", got)
	}
}
