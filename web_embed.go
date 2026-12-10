//go:build embed_web

// Embed build: frontend (web/dist) is compiled into the binary.
// Build with: go build -tags embed_web -o bin/token-pulse .
package main

import (
	"embed"
	"io/fs"
)

//go:embed all:web/dist
var embeddedWebDist embed.FS

// webEmbedded reports whether the frontend was embedded at build time.
const webEmbedded = true

// embeddedDistFS returns the embedded filesystem rooted at the module root.
func embeddedDistFS() fs.FS { return embeddedWebDist }
