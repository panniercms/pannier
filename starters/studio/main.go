// Command studio runs Studio, a Pannier starter: a small business or agency
// site in English, with Pannier's admin at /admin.
//
// With no arguments it serves the site. With a command name it runs that
// command, such as `go run . pannier:migrate` or `go run . pannier:seed`.
package main

import (
	laravel "go.laravel.com"

	"github.com/panniercms/pannier/starters/studio/bootstrap"
)

func main() {
	laravel.Run(bootstrap.Options())
}
