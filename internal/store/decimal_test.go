package store_test

import (
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/schema"

	"github.com/panniercms/pannier/internal/store"
	"github.com/panniercms/pannier/internal/testdb"
	"github.com/panniercms/pannier/internal/version"
	pannierschema "github.com/panniercms/pannier/schema"
)

func decimalItems() *pannierschema.Collection {
	return &pannierschema.Collection{Name: "items", Fields: []*pannierschema.Field{
		pannierschema.Text("name", pannierschema.Required),
		pannierschema.Decimal("price", 2),
		pannierschema.Decimal("ratio", 10),
	}}
}

func TestDecimalKeepsEveryDigit(t *testing.T) {
	ctx, s := setup(t, decimalItems())
	for _, tc := range []struct{ price, ratio, wantPrice, wantRatio string }{
		{"1234567890123456.78", "12345678.1234567890", "1234567890123456.78", "12345678.1234567890"},
		{"-9999999999999999.99", "-99999999.9999999999", "-9999999999999999.99", "-99999999.9999999999"},
		{"12.5", "5", "12.50", "5.0000000000"},
		{"0", "0", "0.00", "0.0000000000"},
	} {
		created, err := s.Create(ctx, admin, "items", map[string]any{"name": "x", "price": tc.price, "ratio": tc.ratio})
		if err != nil {
			t.Fatal(err)
		}
		read, err := s.Get(ctx, admin, "items", created["id"].(string))
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []store.Record{created, read} {
			if r["price"] != tc.wantPrice || r["ratio"] != tc.wantRatio {
				t.Errorf("%s/%s read back as %v/%v, want %s/%s", tc.price, tc.ratio, r["price"], r["ratio"], tc.wantPrice, tc.wantRatio)
			}
		}
	}
}

func TestDecimalSortsAndFiltersAsNumbers(t *testing.T) {
	ctx, s := setup(t, decimalItems())
	for _, p := range []string{"9.5", "10.25", "-3.00", "100.00"} {
		if _, err := s.Create(ctx, admin, "items", map[string]any{"name": p, "price": p}); err != nil {
			t.Fatal(err)
		}
	}
	prices := func(opts store.ListOptions) string {
		page, err := s.List(ctx, admin, "items", opts)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range page.Items {
			out = append(out, r["price"].(string))
		}
		return strings.Join(out, ",")
	}
	filter := func(op, v string) []store.Filter { return []store.Filter{{Path: "price", Op: op, Values: []string{v}}} }

	if got, want := prices(store.ListOptions{Sort: "price"}), "-3.00,9.50,10.25,100.00"; got != want {
		t.Errorf("ascending = %s, want %s", got, want)
	}
	if got, want := prices(store.ListOptions{Sort: "-price"}), "100.00,10.25,9.50,-3.00"; got != want {
		t.Errorf("descending = %s, want %s", got, want)
	}
	for _, tc := range []struct{ op, v, want string }{
		{"gt", "9.5", "10.25,100.00"},
		{"gte", "9.5", "9.50,10.25,100.00"},
		{"lte", "10.25", "-3.00,9.50,10.25"},
		{"lt", "-3", ""},
		{"eq", "9.50", "9.50"},
		{"ne", "9.5", "-3.00,10.25,100.00"},
	} {
		if got := prices(store.ListOptions{Sort: "price", Filters: filter(tc.op, tc.v)}); got != tc.want {
			t.Errorf("price %s %s = %q, want %q", tc.op, tc.v, got, tc.want)
		}
	}
	in := []store.Filter{{Path: "price", Op: "in", Values: []string{"100", "-3"}}}
	if got, want := prices(store.ListOptions{Sort: "price", Filters: in}), "-3.00,100.00"; got != want {
		t.Errorf("in = %s, want %s", got, want)
	}
}

func TestDecimalEqualityIsExact(t *testing.T) {
	ctx, s := setup(t, decimalItems())
	for _, p := range []string{"1234567890123456.78", "1234567890123456.79"} {
		if _, err := s.Create(ctx, admin, "items", map[string]any{"name": p, "price": p}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := s.List(ctx, admin, "items", store.ListOptions{Filters: []store.Filter{{Path: "price", Values: []string{"1234567890123456.79"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0]["price"] != "1234567890123456.79" {
		t.Errorf("eq matched %v", page.Items)
	}
}

// An older Pannier created decimal columns as SQLite's numeric type. The plan
// converts them to text and rewrites what they hold in its canonical form.
func TestPlanConvertsNumericDecimalColumnsOnSQLite(t *testing.T) {
	ctx := testdb.Open(t, version.Migration, version.CauseMigration)
	if db.From(ctx).Dialect() != db.SQLite {
		t.Skip("numeric decimal columns only exist on SQLite")
	}
	err := schema.Create(ctx, "items", func(table *schema.Blueprint) {
		table.UUID("id").Primary()
		table.BigInteger("version")
		table.Timestamp("created_at")
		table.Timestamp("updated_at")
		table.String("created_by").Length(100).Nullable()
		table.String("updated_by").Length(100).Nullable()
		table.String("name").Length(255).Nullable()
		table.Decimal("price", 18, 2).Nullable()
		table.Decimal("ratio", 18, 10).Nullable()
	})
	if err != nil {
		t.Fatal(err)
	}
	id := "0193a7a0-0000-7000-8000-000000000001"
	if err := db.Table("items").Insert(ctx, db.Values{
		"id": id, "version": 1, "name": "Old", "price": 19.9, "ratio": 5,
		"created_at": time.Now(), "updated_at": time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	reg, err := pannierschema.NewRegistry(decimalItems())
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.PlanMigration(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"[risky] Store items.price as text so SQLite keeps every digit",
		"[risky] Store items.ratio as text so SQLite keeps every digit",
	} {
		if !strings.Contains(plan.String(), want) {
			t.Errorf("plan is missing %q:\n%s", want, plan)
		}
	}
	if plan.Destructive() {
		t.Errorf("the plan must not be destructive:\n%s", plan)
	}
	if err := plan.Apply(ctx, false); err != nil {
		t.Fatal(err)
	}
	if again, _ := store.PlanMigration(ctx, reg); !again.Empty() {
		t.Fatalf("plan should be empty after applying:\n%s", again)
	}

	s := store.New(reg)
	got, err := s.Get(ctx, admin, "items", id)
	if err != nil || got["price"] != "19.90" || got["ratio"] != "5.0000000000" || got["name"] != "Old" {
		t.Fatalf("converted record = %v, %v", got, err)
	}
	filtered, err := s.List(ctx, admin, "items", store.ListOptions{Filters: []store.Filter{{Path: "price", Values: []string{"19.9"}}}})
	if err != nil || len(filtered.Items) != 1 {
		t.Fatalf("equality after conversion: %v, %v", filtered.Items, err)
	}
	if _, err := s.Create(ctx, admin, "items", map[string]any{"name": "New", "price": "1234567890123456.78"}); err != nil {
		t.Fatal(err)
	}
}
