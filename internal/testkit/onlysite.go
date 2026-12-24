package testkit

import (
	"strings"
	"sync"
	"testing"
)

// sites are the names of the running tests that started an application.
var sites = struct {
	sync.Mutex
	running map[string]bool
}{running: map[string]bool{}}

// OnlySite fails the test when it, or a test it runs inside, has started an
// application already. Call it before laraveltest.New with RefreshDatabase.
//
// On PostgreSQL every test shares one database, where an application holds
// its tables locked until its test ends: a second one in the same test waits
// for the first for good. On SQLite each has a database of its own, so the
// mistake would pass there; it is refused on both, where it is made.
func OnlySite(t testing.TB) {
	t.Helper()
	name := t.Name()
	sites.Lock()
	defer sites.Unlock()
	if other := siteAround(name); other != "" {
		t.Fatalf("testkit: %s has started an application already. On PostgreSQL this one would wait for it until the test timed out. Give each application a test of its own, or a t.Run of its own beside the other", other)
		return
	}
	sites.running[name] = true
	t.Cleanup(func() {
		sites.Lock()
		defer sites.Unlock()
		delete(sites.running, name)
	})
}

// siteAround returns the running test with an application that is name or
// one name runs inside, or "".
func siteAround(name string) string {
	for {
		if sites.running[name] {
			return name
		}
		i := strings.LastIndex(name, "/")
		if i < 0 {
			return ""
		}
		name = name[:i]
	}
}
