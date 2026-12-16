// Package golden compares generated output with files checked in under
// testdata. When a change to a generator is intended, rewrite the files with:
//
//	go test ./... -update
//
// and review the diff like any other code change.
package golden

import (
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var update = flag.Bool("update", false, "rewrite golden files in testdata with the current output")

// Assert fails the test when got differs from testdata/<name>.
func Assert(t *testing.T, name string, got []byte) {
	t.Helper()
	AssertFile(t, filepath.Join("testdata", name), got)
}

// AssertFile fails the test when got differs from the file at path,
// relative to the test's package. It is for generated Go code that other
// tests compile and use, which cannot live under testdata.
func AssertFile(t *testing.T, path string, got []byte) {
	t.Helper()
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v (run go test -update to create it)", path, err)
	}
	if string(want) != string(got) {
		t.Errorf("%s is out of date. If the change is intended, run go test ./... -update and review the diff.", path)
	}
}
