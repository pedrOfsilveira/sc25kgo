// Package web embeds the static user interface (plain HTML, CSS and JS) into
// the binary, so a release is a single executable.
//
// During development, set SC25K_DEV_STATIC=web/static to serve the files from
// disk instead and see edits without rebuilding.
package web

import (
	"embed"
	"io/fs"
)

//go:embed static
var files embed.FS

// Static returns the UI file system rooted at web/static.
func Static() fs.FS {
	sub, err := fs.Sub(files, "static")
	if err != nil {
		panic(err) // the embed path is fixed at compile time
	}
	return sub
}
