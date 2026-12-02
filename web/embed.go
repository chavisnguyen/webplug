// Package web holds the built React UI (dist/), embedded in the binary. To change the UI: `make web`.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the UI root (index.html and assets/).
func Dist() fs.FS {
	sub, _ := fs.Sub(dist, "dist")
	return sub
}
