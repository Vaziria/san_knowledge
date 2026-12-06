package server

import (
	"embed"
	"io/fs"
)

// The page: the Vite build of ../web, embedded at build time. Until the first
// build, dist/ holds only .gitkeep and the page answers 503.
//
//go:embed all:dist
var dist embed.FS

// Dist is the embedded page.
func Dist() fs.FS {
	files, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return files
}
