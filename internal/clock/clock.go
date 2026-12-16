// Package clock reads the time the way Pannier's writes and tasks do.
package clock

import (
	"context"
	"time"

	"go.laravel.com/date"
)

// Now reads Laravel Go's clock, which tests can move, or the system clock
// when ctx carries no application, as when a program calls Store with a
// plain context.
func Now(ctx context.Context) (t time.Time) {
	defer func() {
		if recover() != nil {
			t = time.Now()
		}
	}()
	return date.Now(ctx)
}
