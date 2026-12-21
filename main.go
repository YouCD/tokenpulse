package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"tokenpulse/internal/cli"
	"tokenpulse/internal/server"

	"github.com/gin-gonic/gin"
	"github.com/youcd/toolkit/log"
)

// Version information injected at build time via -ldflags -X (see
// .github/workflows/release.yml and build.sh).
var (
	version = "dev"
	commit  = "unknown"
)

// printTopUsage lists the subcommands; serve's own flags show with
// `token-pulse serve -h` (or a bare run, which defaults to serve).
func printTopUsage() {
	fmt.Fprintf(os.Stderr, `Usage of token-pulse:
  token-pulse bench [flags]    Benchmark models (see: token-pulse bench --help)
  token-pulse serve [flags]    Start the web server (default)
  token-pulse --help           Show this help
`)
}

func main() {
	// Subcommands: `bench` runs a matrix in-process and exits; `serve` (or
	// no subcommand) starts the HTTP server. Bench owns its own flags, so
	// dispatch before the serve flag set is defined.
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "bench":
			os.Exit(cli.Run(os.Args[2:]))
		case "serve":
			os.Args = append([]string{os.Args[0]}, os.Args[2:]...)
		case "-h", "--help", "-help", "help":
			if len(os.Args) > 2 && os.Args[2] == "bench" {
				os.Exit(cli.Run([]string{"--help"}))
			}
			printTopUsage()
			os.Exit(0)
		default:
			if !strings.HasPrefix(os.Args[1], "-") {
				fmt.Fprintf(os.Stderr, "unknown command %q (bench|serve)\n", os.Args[1])
				os.Exit(2)
			}
		}
	}

	// Pin the program name in usage output. The flag package defaults to
	// os.Args[0], which under `go run` is the cached temp binary path — a
	// build-cache path leaking into --help — and under a direct exec is
	// whatever path invoked the binary. Both read better as the product
	// name, matching the "token-pulse" prefix of --version output.
	// (CommandLine.Usage routes through the global flag.Usage, so overriding
	// the variable — not FlagSet.Init — is what actually takes effect.)
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage of token-pulse:\n")
		flag.PrintDefaults()
	}

	var (
		port     = flag.Int("port", 8081, "Server port")
		dataDir  = flag.String("data", "./data", "Data directory for SQLite database")
		showVer  = flag.Bool("version", false, "Print version and exit")
		logLevel = flag.String("log-level", "", "Log level: debug|info|warn|error|panic|fatal (default info; env TOKENPULSE_LOG_LEVEL wins)")
	)
	flag.Parse()

	if *showVer {
		fmt.Printf("token-pulse %s (commit: %s)\n", version, commit)
		return
	}

	// Single source of truth for the log level: env overrides the flag, the
	// flag overrides the default. The same string drives the zap level, the
	// GORM SQL-logger mapping and gin's mode, so "-log-level debug" turns SQL
	// + route dumps on everywhere and "info" turns them off everywhere.
	level := strings.TrimSpace(os.Getenv("TOKENPULSE_LOG_LEVEL"))
	if level == "" {
		level = strings.TrimSpace(*logLevel)
	}
	if level == "" {
		level = "info"
	}

	// Initialize logger with default config (stdout only)
	log.Init(&log.Config{
		Stdout: true,
	})
	log.SetLogLevel(level)

	log.GetLogger().Infof("Starting Token Pulse server on port %d with data dir: %s", *port, *dataDir)

	// Create data directory if it doesn't exist
	if err := os.MkdirAll(*dataDir, 0o750); err != nil {
		log.GetLogger().Fatalf("Failed to create data directory: %v", err)
	}

	// Create server
	srv, err := server.NewServer(*port, *dataDir, level)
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

		// Read index.html once at startup: it is immutable for the process's
		// lifetime (embedded FS), and re-reading it on every request meant a
		// fresh allocation + FS lookup per page load for nothing.
		indexHTML, err := fs.ReadFile(distFS, "index.html")
		if err != nil {
			log.GetLogger().Fatalf("Failed to read index.html: %v", err)
		}

		// Also serve the root index.html from the cached bytes
		srv.Router().GET("/", func(c *gin.Context) {
			c.Data(http.StatusOK, "text/html; charset=utf-8", indexHTML)
		})
	} else {
		log.GetLogger().Info("Frontend not embedded (backend-only build); API only")
	}

	// Start server. Serve and shutdown are decoupled: this goroutine serves
	// while the main goroutine waits for SIGINT/SIGTERM, then drains —
	// stopping active runs, letting in-flight requests finish, and closing
	// the database (see Server.Shutdown).
	srvErr := make(chan error, 1)
	go func() {
		srvErr <- srv.Start(*port)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-srvErr:
		// Server exited on its own before any signal (bind error, or a
		// Shutdown triggered elsewhere).
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.GetLogger().Fatalf("Server failed: %v", err)
		}
		return
	case sig := <-sigCh:
		log.GetLogger().Infof("Received %s — shutting down gracefully…", sig)
		// Bound the whole drain: if a run refuses to settle (its in-flight
		// request is wedged), the process still exits instead of hanging
		// forever on Ctrl-C.
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if err := srv.Shutdown(ctx); err != nil {
			cancel()
			log.GetLogger().Errorf("Graceful shutdown incomplete: %v", err)
			os.Exit(1)
		}
		cancel()
		log.GetLogger().Info("Server stopped cleanly")
	}
}
