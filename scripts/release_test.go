package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The release script runs in a temporary Git repository shaped like
// Pannier's (CHANGELOG.md, starters/<name>/go.mod), never in this one, and
// with no remote, so nothing can be pushed.

const releaseScript = "release.sh"

// repo makes a repository on main with two starters and one commit, and
// returns its directory.
func repo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	// The user's Git configuration (signing, hooks, templates) stays out.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Release Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "release@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Release Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "release@example.com")
	script, err := os.ReadFile(releaseScript)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"scripts/release.sh":    string(script),
		"CHANGELOG.md":          "# Changelog\n\n## Unreleased\n\n### Added\n\n- Something new.\n\n## Milestone 0 (not tagged)\n",
		"go.mod":                "module github.com/panniercms/pannier\n\ngo 1.27.4\n",
		"starters/alpha/go.mod": "module github.com/panniercms/pannier/starters/alpha\n\ngo 1.27.4\n",
		"starters/beta/go.mod":  "module github.com/panniercms/pannier/starters/beta\n\ngo 1.27.4\n",
		"starters/README.md":    "Not a starter.\n",
	}
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "first")
	return dir
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// release runs the script in dir and returns its output and whether it
// succeeded.
func release(t *testing.T, dir string, args ...string) (string, bool) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{filepath.Join(dir, "scripts", "release.sh")}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

func tags(t *testing.T, dir string) string {
	t.Helper()
	return git(t, dir, "tag", "--list")
}

// prepared runs --prepare for version and commits the CHANGELOG.
func prepared(t *testing.T, dir, version string) {
	t.Helper()
	if out, ok := release(t, dir, "--prepare", version); !ok {
		t.Fatalf("--prepare %s failed:\n%s", version, out)
	}
	git(t, dir, "commit", "-q", "-am", "chore: release "+version)
}

func TestReleaseRefusesAVersionThatIsNotSemver(t *testing.T) {
	dir := repo(t)
	for _, v := range []string{"0.4.0", "v0.4", "v01.4.0", "v0.4.0+build", "v0.4.0-", "latest"} {
		out, ok := release(t, dir, "--dry-run", v)
		if ok || !strings.Contains(out, "is not a semantic version") {
			t.Errorf("%s: ok=%v\n%s", v, ok, out)
		}
	}
	if tags(t, dir) != "" {
		t.Error("tags were made")
	}
}

func TestPrepareMovesUnreleasedToTheVersion(t *testing.T) {
	dir := repo(t)
	prepared(t, dir, "v0.4.0")
	log := readFile(t, dir, "CHANGELOG.md")
	if !strings.Contains(log, "## Unreleased\n\n## [0.4.0] - ") || !strings.Contains(log, "- Something new.") {
		t.Errorf("CHANGELOG.md:\n%s", log)
	}
	// No earlier release: no starters line.
	if strings.Contains(log, "Starters:") {
		t.Errorf("a starters line without an earlier release:\n%s", log)
	}
	if out, ok := release(t, dir, "--prepare", "v0.4.0"); ok || !strings.Contains(out, "already has a section") {
		t.Errorf("a second --prepare: ok=%v\n%s", ok, out)
	}

	// After a release, the next one links the starters' changes.
	if out, ok := release(t, dir, "v0.4.0"); !ok {
		t.Fatal(out)
	}
	prepared(t, dir, "v0.5.0")
	if log := readFile(t, dir, "CHANGELOG.md"); !strings.Contains(log, "## [0.5.0] - ") || !strings.Contains(log, "git diff v0.4.0 v0.5.0 -- starters/") {
		t.Errorf("CHANGELOG.md:\n%s", log)
	}
}

func TestDryRunSaysWhatItWouldDoAndChangesNothing(t *testing.T) {
	dir := repo(t)
	prepared(t, dir, "v0.4.0")
	out, ok := release(t, dir, "--dry-run", "v0.4.0")
	if !ok {
		t.Fatal(out)
	}
	for _, want := range []string{
		"Would run: git tag -a v0.4.0 ",
		"Would run: git tag -a starters/alpha/v0.4.0 ",
		"Would run: git tag -a starters/beta/v0.4.0 ",
		"git push origin v0.4.0 starters/alpha/v0.4.0 starters/beta/v0.4.0",
		"CI must have passed",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	if tags(t, dir) != "" {
		t.Errorf("tags were made: %s", tags(t, dir))
	}
}

func TestReleaseTagsPannierAndEveryStarterOnHEAD(t *testing.T) {
	dir := repo(t)
	prepared(t, dir, "v0.4.0")
	out, ok := release(t, dir, "v0.4.0")
	if !ok {
		t.Fatal(out)
	}
	head := git(t, dir, "rev-parse", "HEAD")
	for _, tag := range []string{"v0.4.0", "starters/alpha/v0.4.0", "starters/beta/v0.4.0"} {
		if kind := git(t, dir, "cat-file", "-t", tag); kind != "tag" {
			t.Errorf("%s is a %s, not an annotated tag", tag, kind)
		}
		if at := git(t, dir, "rev-parse", tag+"^{commit}"); at != head {
			t.Errorf("%s is on %s, not HEAD %s", tag, at, head)
		}
	}
	if got := strings.Fields(tags(t, dir)); len(got) != 3 {
		t.Errorf("tags: %v", got)
	}
	if !strings.Contains(out, "Nothing was pushed") || !strings.Contains(out, "git push origin v0.4.0 starters/alpha/v0.4.0 starters/beta/v0.4.0") {
		t.Errorf("output:\n%s", out)
	}

	// The same version again is refused.
	if out, ok := release(t, dir, "v0.4.0"); ok || !strings.Contains(out, "exists already") {
		t.Errorf("a second release: ok=%v\n%s", ok, out)
	}
}

func TestReleaseRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		arrange func(t *testing.T, dir string)
		want    string
	}{
		"a tree with changes": {func(t *testing.T, dir string) {
			writeFile(t, dir, "notes.txt", "work in progress")
		}, "the working tree has changes"},
		"another branch": {func(t *testing.T, dir string) {
			git(t, dir, "checkout", "-q", "-b", "feature")
		}, "releases are tagged on main"},
		"a starter's tag that exists": {func(t *testing.T, dir string) {
			git(t, dir, "tag", "starters/beta/v0.4.0")
		}, "the tag starters/beta/v0.4.0 exists already"},
		"a starter with another module path": {func(t *testing.T, dir string) {
			writeFile(t, dir, "starters/beta/go.mod", "module example.com/beta\n")
			git(t, dir, "commit", "-q", "-am", "rename")
		}, "a starter's must be github.com/panniercms/pannier/starters/beta"},
		"a CHANGELOG without the release": {func(t *testing.T, dir string) {
			git(t, dir, "reset", "-q", "--hard", "HEAD~1")
		}, "CHANGELOG.md has no section for 0.4.0"},
		"main behind origin/main": {func(t *testing.T, dir string) {
			git(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD~1")
		}, "main is not origin/main"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := repo(t)
			prepared(t, dir, "v0.4.0")
			c.arrange(t, dir)
			before := tags(t, dir)
			for _, args := range [][]string{{"v0.4.0"}, {"--dry-run", "v0.4.0"}} {
				out, ok := release(t, dir, args...)
				if ok || !strings.Contains(out, c.want) {
					t.Errorf("%v: ok=%v, want %q in\n%s", args, ok, c.want, out)
				}
			}
			if after := tags(t, dir); after != before {
				t.Errorf("tags changed: %q, then %q", before, after)
			}
		})
	}
}

func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
