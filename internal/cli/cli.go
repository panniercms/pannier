// Package cli holds what Pannier's console commands share: the actor their
// changes are recorded under, counts written with the word that agrees with
// them, and validation errors printed one per line.
package cli

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.laravel.com/console"

	"github.com/panniercms/pannier/access"
	"github.com/panniercms/pannier/internal/store"
)

// CommandLine names the actor of what the pannier: commands change, in
// History, Activity and an invitation: people read it, so it says where the
// change came from rather than an internal name.
const CommandLine = "Command line"

// SystemActor is the system principal a command or task acts as.
func SystemActor(name string) access.Principal { return access.SystemPrincipal(name) }

// Console output is in English. These write a count with the word that
// agrees with it, so a summary says "1 page" and "3 pages", never "1 pages"
// or "page(s)".

// Plural returns one when n is 1, and many otherwise.
func Plural[N ~int | ~int64](n N, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// Counted writes n and the noun that agrees with it: "1 record",
// "3 records".
func Counted[N ~int | ~int64](n N, one, many string) string {
	return fmt.Sprintf("%d %s", n, Plural(n, one, many))
}

// Explain prints validation messages one per line, as a form would show
// them, and fails the command.
func Explain(c *console.Console, err error) error {
	var (
		invalid  *store.InvalidError
		conflict *store.ConflictError
	)
	if errors.As(err, &conflict) {
		c.Error(conflict.Message)
		return console.Exit(1)
	}
	if !errors.As(err, &invalid) {
		return err
	}
	for field, messages := range invalid.Errors.All() {
		for _, m := range messages {
			c.Errorf("%s: %s", field, m)
		}
	}
	return console.Exit(1)
}

// RandomPassword returns 18 random bytes as 24 URL-safe characters.
func RandomPassword() string {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// HiddenValueLines describes HiddenValueCounts, one line per collection.
func HiddenValueLines(counts []store.HiddenCount) []string {
	var out []string
	for _, n := range counts {
		fields := make([]string, 0, len(n.Fields))
		for _, name := range slices.Sorted(maps.Keys(n.Fields)) {
			fields = append(fields, fmt.Sprintf("%s %d", name, n.Fields[name]))
		}
		verb := "hold"
		if n.Records == 1 {
			verb = "holds"
		}
		out = append(out, fmt.Sprintf("%s in %s %s values their rules hide (%s); each is cleared the next time it is saved, and its history keeps the value",
			Counted(n.Records, "record", "records"), n.Collection, verb, strings.Join(fields, ", ")))
	}
	return out
}
