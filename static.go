// Package argeros holds the home page, which cmd/site embeds and serves.
package argeros

import "embed"

// Static is the home page: index.html and the whole assets/ directory. Embed the directory, never a
// list of its files: cmd/scene decides what goes in assets/scene/.
//
//go:embed index.html assets
var Static embed.FS
