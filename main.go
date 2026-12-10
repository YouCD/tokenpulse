package main

import (
	"flag"
	"io/fs"
	"net/http"
	"os"

	"tokenpulse/internal/server"

	"github.com/gin-gonic/gin"
	"github.com/youcd/toolkit/log"
)

func main() {
	var (
		port    = flag.Int("port", 8081, "Server port")
		dataDir = flag.String("data", "./data", "Data directory for SQLite database")
	)
	flag.Parse()

	// Initialize logger with default config (stdout only, info level)
	log.Init(&log.Config{
		Stdout: true,
	})
	log.SetLogLevel("info")

	log.GetLogger().Infof("Starting Token Pulse server on port %d with data dir: %s", *port, *dataDir)

	// Create data directory if it doesn't exist
	if err := os.MkdirAll(*dataDir, 0o750); err != nil {
		log.GetLogger().Fatalf("Failed to create data directory: %v", err)
	}

	// Create server
	srv, err := server.NewServer(*port, *dataDir)
	if err != nil {
		log.GetLogger().Fatalf("Failed to create server: %v", err)
	}

	// Serve embedded frontend files (only present when built with -tags embed_web).
	// This allows the Go binary to serve the frontend without separate static files.
	if webEmbedded {
		distFS, err := fs.Sub(embeddedDistFS(), "web/dist")
		if err != nil {
			log.GetLogger().Fatalf("Failed to create embedded filesystem: %v", err)
		}

		// Serve embedded frontend files using Gin's Static method
		// Create a sub-filesystem rooted at web/dist/static/ to match the Vite build structure
		staticFS, err := fs.Sub(distFS, "static")
		if err != nil {
			log.GetLogger().Fatalf("Failed to create static filesystem: %v", err)
		}
		// Wrap io/fs.FS into http.FileSystem for Gin's StaticFS method
		srv.Router().StaticFS("/static", http.FS(staticFS))

		// Also serve the root index.html
		srv.Router().GET("/", func(c *gin.Context) {
			data, err := fs.ReadFile(distFS, "index.html")
			if err != nil {
				c.String(http.StatusInternalServerError, "Failed to read index.html: %v", err)
				return
			}
			c.Data(http.StatusOK, "text/html; charset=utf-8", data)
		})
	} else {
		log.GetLogger().Info("Frontend not embedded (backend-only build); API only")
	}

	// Start server
	if err := srv.Start(*port); err != nil {
		log.GetLogger().Fatalf("Server failed: %v", err)
	}
}
