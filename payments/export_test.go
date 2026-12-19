package payments

import "context"

// BetweenStateReads makes State run f between its two reads, until the
// returned function is called: a test records a payment in the gap.
func BetweenStateReads(f func(context.Context)) (restore func()) {
	betweenStateReads = f
	return func() { betweenStateReads = nil }
}
