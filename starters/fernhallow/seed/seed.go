// Package seed holds Fernhallow House's demo content: records as JSON, long
// texts as Markdown, and images with their sources and licences. pannier:seed
// loads it (see docs/starters.md in Pannier's repository).
//
// Once your own content is in, delete this directory and the Seeds entry in
// content/content.go.
package seed

import "embed"

// Files are the seed's files, embedded so the binary needs nothing beside
// it.
//
//go:embed seed.json content media
var Files embed.FS
