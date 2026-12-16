package schema

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// ruleVector is one entry of schema/testdata/rules/*.json, which the
// admin's tests (admin/src/lib/rules.test.ts) run too.
type ruleVector struct {
	Name   string                 `json:"name"`
	Fields map[string]vectorField `json:"fields"`
	Root   map[string]vectorField `json:"root"`
	Rule   *Rule                  `json:"rule"`
	Cases  []struct {
		Values     map[string]any `json:"values"`
		RootValues map[string]any `json:"rootValues"`
		Holds      bool           `json:"holds"`
	} `json:"cases"`
}

type vectorField struct {
	Kind    Kind     `json:"kind"`
	Places  int      `json:"places"`
	Options []string `json:"options"`
	When    *Rule    `json:"when"`
}

func vectorFields(spec map[string]vectorField) []*Field {
	var out []*Field
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for k := range spec {
			if !yield(k) {
				return
			}
		}
	}) {
		v := spec[name]
		out = append(out, &Field{Name: name, Kind: v.Kind, Places: v.Places, Options: v.Options, When: v.When})
	}
	return out
}

func loadRuleVectors(t *testing.T) map[string][]ruleVector {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("testdata", "rules", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no rule vectors: %v", err)
	}
	out := map[string][]ruleVector{}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		var vectors []ruleVector
		if err := dec.Decode(&vectors); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		out[filepath.Base(file)] = vectors
	}
	return out
}

// TestRuleVectors runs every shared vector through the Go evaluator.
func TestRuleVectors(t *testing.T) {
	for file, vectors := range loadRuleVectors(t) {
		for _, v := range vectors {
			t.Run(file+"/"+v.Name, func(t *testing.T) {
				fields := vectorFields(v.Fields)
				var root []*Field
				if v.Root != nil {
					root = vectorFields(v.Root)
				}
				// Every vector's rule passes the startup checks, so the
				// vectors test what a registry can hold.
				self := &Field{Name: "self_field", Kind: KindText}
				if err := checkRule(v.Rule, self, append(slices.Clone(fields), self), root, 0); err != nil {
					t.Fatalf("the rule is refused at startup: %v", err)
				}
				for i, c := range v.Cases {
					var rootValues Values
					if root != nil {
						rootValues = c.RootValues
						if rootValues == nil {
							rootValues = Values{}
						}
					}
					if got := v.Rule.Holds(fields, c.Values, root, rootValues); got != c.Holds {
						t.Errorf("case %d (%v): holds = %v, want %v", i, c.Values, got, c.Holds)
					}
				}
			})
		}
	}
}
