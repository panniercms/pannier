package preview

import (
	"strings"
	"testing"
)

func TestMark(t *testing.T) {
	got, err := Mark("pages", "0194abcd-0000-7000-8000-000000000000", []string{"sections", "b7Kq2mXa", "heading"})
	if err != nil || got != "pages:0194abcd-0000-7000-8000-000000000000#sections.b7Kq2mXa.heading" {
		t.Errorf("Mark = %q, %v", got, err)
	}
	for _, bad := range [][]string{nil, {""}, {"a.b"}, {`x"`}, {"x y"}} {
		if _, err := Mark("pages", "id1", bad); err == nil {
			t.Errorf("Mark accepted %q", bad)
		}
	}
	if _, err := Mark("Pages", "id1", []string{"title"}); err == nil {
		t.Error("Mark accepted a collection name that is not snake_case")
	}
	if _, err := Mark("pages", "id#1", []string{"title"}); err == nil {
		t.Error("Mark accepted an ID with #")
	}
}

func TestScriptHasNoCommentLines(t *testing.T) {
	for _, line := range strings.Split(string(Script()), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "//") {
			t.Fatalf("comment line served: %s", line)
		}
	}
	if !strings.Contains(string(Module()), "export { connect, attr,") {
		t.Error("the module does not export attr")
	}
}
