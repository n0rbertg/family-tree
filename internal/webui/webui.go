// Package webui embeds the built frontend (the Vite output of web/).
//
// The Docker build copies web/dist into internal/webui/dist before compiling,
// so the binary carries the whole single-page app. In a plain checkout the
// directory holds only a placeholder file; HasBuild reports false then and
// "familytree serve" refuses to start, while "go vet" and "go test" still work.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embedded embed.FS

// FS returns the built frontend with index.html at its root.
func FS() fs.FS {
	sub, err := fs.Sub(embedded, "dist")
	if err != nil {
		// Unreachable: "dist" is a valid, embedded path.
		panic(err)
	}
	return sub
}

// HasBuild reports whether a real frontend build is embedded.
func HasBuild() bool {
	info, err := fs.Stat(FS(), "index.html")
	return err == nil && info.Mode().IsRegular()
}
