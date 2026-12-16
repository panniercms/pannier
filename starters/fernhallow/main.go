// Command fernhallow runs Fernhallow House, a Pannier starter: a small
// guesthouse's site in English, where guests book a room, with Pannier's
// admin at /admin for the rooms and their bookings.
//
// With no arguments it serves the site. With a command name it runs that
// command, such as `go run . pannier:migrate` or `go run . pannier:seed`.
package main

import (
	laravel "go.laravel.com"

	"github.com/panniercms/pannier/starters/fernhallow/bootstrap"
)

func main() {
	laravel.Run(bootstrap.Options())
}
