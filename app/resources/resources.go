// Package resources embeds the application's views, so the binary needs no
// copy of resources/views. In debug mode Laravel Go reads them from disk
// instead, so edits show without a restart.
package resources

import (
	"embed"
	"io/fs"
)

//go:embed views
var files embed.FS

// Views are the files under resources/views.
var Views = mustSub(files, "views")

func mustSub(f fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(f, dir)
	if err != nil {
		panic(err)
	}
	return sub
}
