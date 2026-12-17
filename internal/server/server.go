package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/youcd/toolkit/log"
	"gorm.io/gorm"

	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
)

// Server holds the HTTP server and active runs
type Server struct {
	router  *gin.Engine
	httpSrv *http.Server                   // nil until Start; exists so Shutdown can drain it
	runners map[string]*bench.MatrixRunner // run_id -> runner
	hubs    map[string]*eventHub           // run_id -> SSE fan-out hub
	mu      sync.RWMutex
	dataDir string
	db      *gorm.DB

	// runWg tracks the background goroutines that run benchmarks and persist
	// their results. Graceful shutdown waits on it (bounded) so an interrupted
	// run still lands in the database instead of dying mid-write.
	runWg sync.WaitGroup

	// shutdownCh is closed by the first Shutdown call; Start blocks on it.
	shutdownOnce sync.Once
	shutdownCh   chan struct{}
}

// shutdownRunWait bounds how long shutdown waits for in-flight benchmark
// goroutines. A run stops between points (runner.Stop), but the point in
// flight can still take up to the configured request timeout — past this
// bound the process exits anyway and that run's results are lost, which is
// the accepted tradeoff of a bounded shutdown.
const shutdownRunWait = 15 * time.Second

// NewServer creates a new web server. logLevel is the app-wide level from
// main (flag/env): it picks gin's mode and the GORM SQL-logger mapping so all
// three logging layers follow one knob.
func NewServer(_ int, dataDir, logLevel string) (*Server, error) {
	// Route gin's console output through the unified zap logger and pick the
	// mode from the same level: debug keeps gin's route dump and verbose
	// logging, everything else runs in release mode.
	if strings.EqualFold(logLevel, "debug") {
		gin.SetMode(gin.DebugMode)
	} else {
		gin.SetMode(gin.ReleaseMode)
	}
	gin.DefaultWriter = zapWriter{}
	gin.DefaultErrorWriter = zapWriter{level: "error"}

	s := &Server{
		router:     gin.Default(), // Gin with Logger and Recovery middleware
		runners:    make(map[string]*bench.MatrixRunner),
		hubs:       make(map[string]*eventHub),
		dataDir:    dataDir,
		shutdownCh: make(chan struct{}),
	}

	// Ensure data directory exists
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, fmt.Errorf("failed to create data directory: %w", err)
	}

	// Initialize database
	db, err := database.InitDB(dataDir, logLevel)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize database: %w", err)
	}
	s.db = db

	s.setupRoutes()
	return s, nil
}

// zapWriter adapts gin's io.Writer console output to the unified zap logger
// so request and recovery lines carry the app's timestamp/level format
// instead of gin's bare stdout format.
type zapWriter struct {
	level string // "" = info (request lines), "error" = recovery output
}

func (w zapWriter) Write(p []byte) (int, error) {
	msg := strings.TrimSpace(string(p))
	if msg == "" {
		return len(p), nil
	}
	if w.level == "error" {
		log.GetLogger().Errorf("%s", msg)
	} else {
		log.GetLogger().Infof("%s", msg)
	}
	return len(p), nil
}

// Start binds the listener and serves until Shutdown is called (or the
// listener fails). Splitting bind from serve lets Shutdown distinguish
// "server never came up" (bind error returned here) from a clean drain.
func (s *Server) Start(port int) error {
	addr := fmt.Sprintf(":%d", port)
	// ListenConfig.Listen (rather than net.Listen) so the listener can carry
	// context cancellation and timeouts; nil ctx here means "no limit", which
	// is what a plain Listen would have given.
	lc := net.ListenConfig{}
	ln, err := lc.Listen(context.Background(), "tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}

	// ReadHeaderTimeout guards against slowloris-style stalled connections:
	// without it a client can hold a connection open forever by dribbling
	// header bytes.
	s.httpSrv = &http.Server{
		Handler:           s.router,
		ReadHeaderTimeout: 30 * time.Second,
	}

	srvErr := make(chan error, 1)
	go func() {
		// Log the REAL bound address (ln.Addr(), e.g. "[::]:8081") plus the
		// machine's primary LAN IP: ":8081" alone tells an operator nothing
		// about which URL to open from another machine.
		msg := fmt.Sprintf("Starting server on %s (bound %s)", addr, ln.Addr())
		if ip := localOutboundIP(); ip != "" {
			msg += fmt.Sprintf(", LAN http://%s:%d", ip, port)
		}
		log.GetLogger().Info(msg)
		if err := s.httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			srvErr <- fmt.Errorf("server run failed: %w", err)
		}
		close(srvErr)
	}()

	select {
	case err := <-srvErr:
		// Serve died on its own (not via Shutdown): surface it.
		if err != nil {
			return err
		}
		return nil
	case <-s.shutdownCh:
		return nil
	}
}

// localOutboundIP returns the machine's primary outbound IPv4 address — the
// one the OS would pick to reach the network — or "" when it cannot be
// determined. The UDP dial sends NO packet (it only triggers a route lookup),
// so it works offline and costs nothing. The interface walk is the fallback
// for hosts without a default route.
func localOutboundIP() string {
	// Bounded timeout: the route lookup is local and instant in practice, but
	// a pathological resolver setup must not delay the startup log line.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp", "8.8.8.8:80")
	if err == nil {
		defer func() { _ = conn.Close() }()
		if udpAddr, ok := conn.LocalAddr().(*net.UDPAddr); ok && udpAddr.IP != nil {
			return udpAddr.IP.String()
		}
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip4 := ip.To4(); ip4 != nil && !ip4.IsLoopback() && !ip4.IsLinkLocalUnicast() {
				return ip4.String()
			}
		}
	}
	return ""
}

// Shutdown gracefully stops the server. Order matters:
//  1. Stop every running benchmark so its matrix breaks between points and
//     the persistence goroutine can flush results to SQLite.
//  2. Wait (bounded) for those goroutines — an SSE stream stays open until
//     its run's channel closes, which only happens after persistence.
//  3. Drain in-flight HTTP requests via http.Server.Shutdown.
//  4. Close the database last, so no writer is still active.
func (s *Server) Shutdown(ctx context.Context) error {
	var sherr error
	s.shutdownOnce.Do(func() {
		log.GetLogger().Info("Shutdown requested: stopping active runs…")

		// 1. Signal every runner to stop. Stop() is idempotent; the matrix
		// checks the flag between points, so a run finishes its current point.
		s.mu.RLock()
		for id, runner := range s.runners {
			runner.Stop()
			log.GetLogger().Infof("Requested stop for run %s", id)
		}
		s.mu.RUnlock()

		// 2. Bounded wait for the run goroutines to persist and close their
		// event channels. Each run's broadcaster then drains the channel and
		// closes its hub, which ends the SSE handlers' loops.
		done := make(chan struct{})
		go func() {
			s.runWg.Wait()
			close(done)
		}()
		select {
		case <-done:
			log.GetLogger().Info("All runs settled")
		case <-time.After(shutdownRunWait):
			log.GetLogger().Warnf("Timed out after %s waiting for runs to settle — exiting anyway", shutdownRunWait)
		case <-ctx.Done():
			log.GetLogger().Warn("Shutdown context cancelled while waiting for runs")
		}

		// 3. Stop accepting connections and let in-flight requests finish.
		if s.httpSrv != nil {
			if err := s.httpSrv.Shutdown(ctx); err != nil {
				sherr = fmt.Errorf("http shutdown: %w", err)
				log.GetLogger().Errorf("HTTP shutdown failed: %v", err)
			}
		}

		// 4. Close the database only after every writer has stopped.
		if err := database.CloseDB(); err != nil {
			if sherr == nil {
				sherr = fmt.Errorf("close database: %w", err)
			}
			log.GetLogger().Errorf("Failed to close database: %v", err)
		} else {
			log.GetLogger().Info("Database closed")
		}

		close(s.shutdownCh)
	})
	return sherr
}

// Router returns the gin router for adding routes
func (s *Server) Router() *gin.Engine {
	return s.router
}

// setupRoutes configures the HTTP routes
func (s *Server) setupRoutes() {
	// Static file serving is handled in main.go with embedded filesystem
	// Only register API routes here

	// API routes
	api := s.router.Group("/api")
	{
		api.GET("/health", s.handleHealth)
		api.GET("/runs", s.handleListRuns)
		api.GET("/meta/facets", s.handleMetaFacets)
		api.GET("/runs/:run_id", s.handleGetRun)
		api.POST("/runs", s.handleStartRun)
		api.POST("/runs/:run_id/stop", s.handleStopRun)
		api.POST("/runs/:run_id/recheck-deviation", s.handleRecheckDeviation)
		api.POST("/runs/:run_id/recheck-tier", s.handleRecheckTier)
		api.POST("/runs/:run_id/recheck-failed", s.handleRecheckFailed)
		api.GET("/rechecks/active", s.handleActiveRechecks)
		api.GET("/runs/:run_id/request-payload", s.handleRequestPayload)
		api.GET("/runs/:run_id/request-response", s.handleRequestResponse)
		api.GET("/runs/:run_id/point-revisions", s.handlePointRevisions)
		api.DELETE("/runs/:run_id", s.handleDeleteRun)
		api.PUT("/runs/:run_id/annotate", s.handleAnnotateRun)
		api.GET("/events/:run_id", s.handleRunEvents)

		// Provider CRUD endpoints
		api.GET("/providers", s.handleListProviders)
		api.POST("/providers", s.handleCreateProvider)
		api.PUT("/providers/:id", s.handleUpdateProvider)
		api.DELETE("/providers/:id", s.handleDeleteProvider)
		api.POST("/providers/:id/models", s.handleLoadModels)

		// Run-group CRUD endpoints (persisted in SQLite)
		api.GET("/groups", s.handleListGroups)
		api.POST("/groups", s.handleCreateGroup)
		api.PUT("/groups/:id", s.handleUpdateGroup)
		api.DELETE("/groups/:id", s.handleDeleteGroup)
	}
}

// handleHealth returns server health status
func (s *Server) handleHealth(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// toJSONString marshals a slice to a JSON string for text columns.
func toJSONString[T any](v []T) string {
	b, err := json.Marshal(v)
	if err != nil {
		log.GetLogger().Errorf("Failed to marshal value to JSON: %v", err)
		return ""
	}
	return string(b)
}
