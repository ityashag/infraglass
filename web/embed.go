// Package web holds the viewer page. It is plain HTML, CSS and JavaScript with no build step
// and no third-party code, embedded in the binary so the viewer works offline.
package web

import (
	"embed"
	"io/fs"
)

//go:embed static
var files embed.FS

// Assets is the page's files, rooted at static/.
func Assets() fs.FS {
	sub, err := fs.Sub(files, "static")
	if err != nil {
		panic(err)
	}
	return sub
}
