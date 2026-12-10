package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/youcd/toolkit/log"
	"gorm.io/gorm"

	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
)

// Server holds the HTTP server and active runs
type Server struct {
	router   *gin.Engine
	runners  map[string]*bench.MatrixRunner // run_id -> runner
	eventChs map[string]chan any            // run_id -> event channel
	mu       sync.RWMutex
	dataDir  string
	db       *gorm.DB
}

// NewServer creates a new web server
func NewServer(_ int, dataDir string) (*Server, error) {
	s := &Server{
		router:   gin.Default(), // Gin with Logger and Recovery middleware
		runners:  make(map[string]*bench.MatrixRunner),
		eventChs: make(map[string]chan any),
		dataDir:  dataDir,
	}

	// Ensure data directory exists
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, fmt.Errorf("failed to create data directory: %w", err)
	}

	// Initialize database
	db, err := database.InitDB(dataDir)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize database: %w", err)
	}
	s.db = db

	s.setupRoutes()
	return s, nil
}

// Start starts the HTTP server
func (s *Server) Start(port int) error {
	addr := fmt.Sprintf(":%d", port)
	log.GetLogger().Infof("Starting server on %s", addr)
	if err := s.router.Run(addr); err != nil {
		return fmt.Errorf("server run failed: %w", err)
	}
	return nil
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
		api.GET("/runs/:run_id", s.handleGetRun)
		api.POST("/runs", s.handleStartRun)
		api.POST("/runs/:run_id/stop", s.handleStopRun)
		api.DELETE("/runs/:run_id", s.handleDeleteRun)
		api.PUT("/runs/:run_id/annotate", s.handleAnnotateRun)
		api.GET("/events", s.handleEvents)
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
