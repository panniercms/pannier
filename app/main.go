// Command pannier runs the reference Pannier application: a standard Laravel
// Go application with Pannier installed and a small blog as sample content.
//
// With no arguments it serves the application. With a command name it runs
// that command, such as `pannier migrate` or `pannier pannier:user`.
package main

import (
	laravel "go.laravel.com"

	"app/bootstrap"
)

func main() {
	laravel.Run(bootstrap.Options())
}
