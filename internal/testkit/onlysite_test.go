package testkit

import (
	"strings"
	"testing"
)

// probe is a test that records whether it was failed, for OnlySite to fail.
type probe struct {
	testing.TB
	name, failed string
}

func (p *probe) Name() string              { return p.name }
func (p *probe) Helper()                   {}
func (p *probe) Fatalf(f string, a ...any) { p.failed = f }

func TestOnlySite(t *testing.T) {
	start := func(name string) string {
		p := &probe{TB: t, name: name}
		OnlySite(p)
		return p.failed
	}
	for _, name := range []string{"TestA", "TestB", "TestB2", "TestC/one", "TestC/two"} {
		if msg := start(name); msg != "" {
			t.Errorf("%s is refused: %s", name, msg)
		}
	}
	for _, name := range []string{"TestA", "TestA/inside", "TestA/inside/deeper", "TestC/one"} {
		if msg := start(name); !strings.Contains(msg, "has started an application already") {
			t.Errorf("%s is let through", name)
		}
	}
}

// A test that has ended lets the next start one.
func TestOnlySiteLetsGo(t *testing.T) {
	for range 2 {
		t.Run("again", func(t *testing.T) { OnlySite(&probe{TB: t, name: "TestAgain"}) })
	}
	t.Run("after", func(t *testing.T) {
		p := &probe{TB: t, name: "TestAgain"}
		if OnlySite(p); p.failed != "" {
			t.Error(p.failed)
		}
	})
}
