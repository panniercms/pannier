// Package admin embeds the built admin interface: the React and TypeScript
// app in this directory, compiled by Vite into dist/.
//
// Run `make admin` (or `npm run build` here) before `go build` to include
// it. A binary built without it still serves the API, and the admin pages
// explain how to build the assets.
package admin

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Assets returns the built files: app.js, app.css and anything they import.
func Assets() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}

// Built reports whether the assets were built before this binary was
// compiled.
func Built() bool {
	_, err := fs.Stat(Assets(), "app.js")
	return err == nil
}

// Version returns a short hash of the built JavaScript. Inertia compares it
// on every visit and reloads the page when a new release is deployed.
func Version() string {
	data, err := fs.ReadFile(Assets(), "app.js")
	if err != nil {
		return "unbuilt"
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}
