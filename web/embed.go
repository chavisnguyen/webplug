// Package web chứa giao diện React đã build (dist/), nhúng sẵn vào binary. Sửa giao diện: `make web`.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist trả thư mục gốc của giao diện (có index.html và assets/).
func Dist() fs.FS {
	sub, _ := fs.Sub(dist, "dist")
	return sub
}
