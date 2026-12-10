//go:build !embed_web

// Default build: backend only, no frontend embedded.
// web/dist is NOT required to exist for this build.
package main

import "io/fs"

// webEmbedded reports whether the frontend was embedded at build time.
const webEmbedded = false

// embeddedDistFS returns nil when the frontend is not embedded.
func embeddedDistFS() fs.FS { return nil }
