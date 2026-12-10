package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/youcd/toolkit/log"
	"gorm.io/gorm"

	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
	"tokenpulse/internal/models"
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
	if err := os.MkdirAll(dataDir, 0750); err != nil {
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

// handleDeleteRun deletes a run and all of its points/requests
func (s *Server) handleDeleteRun(c *gin.Context) {
	runID := c.Param("run_id")

	if err := database.DeleteRunCascade(runID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to delete run: %v", err)})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// handleListRuns returns a list of completed runs
func (s *Server) handleListRuns(c *gin.Context) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Get pagination parameters
	limit := 50
	offset := 0
	if l := c.Query("limit"); l != "" {
		if v, err := strconv.Atoi(l); err == nil && v > 0 {
			limit = v
		}
	}
	if o := c.Query("offset"); o != "" {
		if v, err := strconv.Atoi(o); err == nil && v > 0 {
			offset = v
		}
	}
	status := c.Query("status")

	// Query database
	runs, total, err := database.ListRuns(limit, offset, status)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to list runs: %v", err)})
		return
	}

	// Convert to models.RunSummary, resolving provider name/kind by BaseURL
	provs := []database.Provider{}
	database.DB.Find(&provs)
	byURL := make(map[string]database.Provider, len(provs))
	for _, p := range provs {
		byURL[p.BaseURL] = p
	}
	summaries := make([]models.RunSummary, 0, len(runs))
	for _, run := range runs {
		sum := run.ConvertToModelsRun()
		if p, ok := byURL[run.BaseURL]; ok {
			sum.ProviderName = p.Name
			sum.ProviderKind = p.Kind
		}
		summaries = append(summaries, sum)
	}

	c.JSON(http.StatusOK, gin.H{
		"runs":   summaries,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

// handleGetRun returns a specific run by ID
func (s *Server) handleGetRun(c *gin.Context) {
	runID := c.Param("run_id")

	s.mu.RLock()
	defer s.mu.RUnlock()

	// Check if run is active: return in-memory partial results plus the
	// stored config (the placeholder row written at start time).
	if runner, ok := s.runners[runID]; ok {
		res := runner.Results()
		resp := gin.H{
			"run_id": runID,
			"status": "running",
			"points": res.Points,
		}
		if row, err := database.GetRun(runID); err == nil {
			resp["config"] = row.ConvertToModelsConfig()
			resp["summary"] = row.ConvertToModelsRun()
		}
		c.JSON(http.StatusOK, resp)
		return
	}

	// Query database
	run, err := database.GetRun(runID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Run not found"})
		return
	}

	// Get points for this run (with per-request rows) and convert to
	// models.Point so the JSON uses the snake_case keys the frontend expects.
	points, err := database.GetPointsWithRequests(runID)
	if err != nil {
		log.GetLogger().Errorf("Failed to get points for run %s: %v", runID, err)
	}
	modelPoints := make([]models.Point, 0, len(points))
	for i := range points {
		modelPoints = append(modelPoints, points[i].ConvertToModelsPoint())
	}

	// Convert to response format
	response := gin.H{
		"run_id":      run.RunID,
		"status":      run.Status,
		"config":      run.ConvertToModelsConfig(),
		"summary":     run.ConvertToModelsRun(),
		"points":      modelPoints,
		"started_at":  run.StartedAt,
		"finished_at": run.FinishedAt,
	}

	c.JSON(http.StatusOK, response)
}

// handleAnnotateRun persists user corrections (model id / note) for a
// completed or running run.
func (s *Server) handleAnnotateRun(c *gin.Context) {
	runID := c.Param("run_id")
	var body struct {
		ModelID string `json:"model_id"`
		Note    string `json:"note"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Invalid body: %v", err)})
		return
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	run, err := database.GetRun(runID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Run not found"})
		return
	}
	run.ModelID = body.ModelID
	run.Note = body.Note
	if err := database.SaveRun(run); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to save: %v", err)})
		return
	}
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

// handleStartRun starts a new benchmark run
func (s *Server) handleStartRun(c *gin.Context) {
	var cfg bench.MatrixConfig
	if err := c.ShouldBindJSON(&cfg); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Invalid config: %v", err)})
		return
	}

	// Validate config
	if len(cfg.Models) == 0 || len(cfg.Scenarios) == 0 || len(cfg.Contexts) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Config missing required fields"})
		return
	}

	// Scenario ids are checked against the engine's own table, not merely for
	// non-emptiness. buildMessages falls back to "creative" for anything it does
	// not recognise, so an unvalidated id would produce a run that looks fine
	// and reports the wrong scenario's numbers.
	if err := bench.ValidateScenarios(cfg.Scenarios); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Validate gateway_url is not empty
	if cfg.GatewayURL == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Gateway URL is required"})
		return
	}

	// NOTE: Duplicate check removed to allow repeated test runs with the same gateway_url
	// If duplicate prevention is needed in the future, consider adding:
	// - Time-based window (e.g., prevent runs within 5 minutes)
	// - User confirmation dialog in frontend
	// - Version/timestamp in gateway_url

	// Create event channel for SSE
	eventCh := make(chan any, 100)

	// Nanosecond precision: second-precision IDs collide when two runs are
	// started within the same second (UNIQUE constraint on run_id).
	// Generated before the runner so the engine logs the same id the API
	// returns and the database stores.
	runID := strconv.FormatInt(time.Now().UnixNano(), 10)

	// Create runner
	runner := bench.NewMatrixRunner(cfg, eventCh, runID)

	// Store runner and event channel
	s.mu.Lock()
	s.runners[runID] = runner
	s.eventChs[runID] = eventCh
	s.mu.Unlock()

	// Insert a placeholder row (status "running") so the run is visible in
	// /api/runs while executing; saveRunToDatabase updates it on completion.
	placeholder := &database.BenchmarkRun{
		RunID:         runID,
		StartedAt:     time.Now(),
		Status:        "running",
		BaseURL:       cfg.GatewayURL,
		Models:        toJSONString(cfg.Models),
		Scenarios:     toJSONString(cfg.Scenarios),
		Contexts:      toJSONString(cfg.Contexts),
		Concurrencies: toJSONString(cfg.Concurrencies),
		Repeats:       cfg.Repeats,
		MaxTokens:     cfg.MaxTokens,
		Temperature:   cfg.Temperature,
		CacheMode:     cfg.CacheMode,
		ReplyMode:     cfg.ReplyMode,
		TimeoutS:      cfg.TimeoutS,
	}
	if err := database.SaveRun(placeholder); err != nil {
		log.GetLogger().Errorf("Failed to insert running placeholder for %s: %v", runID, err)
	}

	log.GetLogger().Infof("run %s accepted: gateway=%s models=%v scenarios=%v contexts=%v concurrencies=%v repeats=%d max_tokens=%d temperature=%v timeout=%ds cache_mode=%q reply_mode=%q — %d point(s) planned",
		runID, cfg.GatewayURL, cfg.Models, cfg.Scenarios, cfg.Contexts, cfg.Concurrencies,
		cfg.Repeats, cfg.MaxTokens, cfg.Temperature, cfg.TimeoutS, cfg.CacheMode, cfg.ReplyMode,
		bench.PlannedPoints(cfg))

	// Start run in background
	go func() {
		ctx := context.Background()
		results, err := runner.Run(ctx)

		if err != nil {
			log.GetLogger().Errorf("Run %s failed: %v", runID, err)
			if updateErr := database.UpdateRunStatus(runID, "failed"); updateErr != nil {
				log.GetLogger().Errorf("Failed to mark run %s as failed: %v", runID, updateErr)
			}
		} else {
			// Save results to database
			s.saveRunToDatabase(runID, cfg, results)
		}

		// Send final event
		eventCh <- map[string]any{
			"type":   "finished",
			"run_id": runID,
			"err":    err,
		}
		close(eventCh)

		// Clean up runner and event channel
		s.mu.Lock()
		delete(s.runners, runID)
		delete(s.eventChs, runID)
		s.mu.Unlock()
	}()

	// Return JSON response immediately with run_id
	// Frontend will subscribe to SSE events via GET /api/events/:run_id
	c.JSON(http.StatusAccepted, gin.H{
		"run_id":  runID,
		"status":  "started",
		"message": "Run started successfully, subscribe to /api/events/" + runID + " for real-time updates",
	})
}

// handleStopRun stops an active run
func (s *Server) handleStopRun(c *gin.Context) {
	runID := c.Param("run_id")

	s.mu.Lock()
	defer s.mu.Unlock()

	runner, ok := s.runners[runID]
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "Run not found"})
		return
	}

	runner.Stop()
	log.GetLogger().Infof("Stopped run %s", runID)

	c.JSON(http.StatusOK, gin.H{"status": "stopped"})
}

// handleRunEvents streams SSE events for a specific run
func (s *Server) handleRunEvents(c *gin.Context) {
	runID := c.Param("run_id")

	s.mu.RLock()
	eventCh, ok := s.eventChs[runID]
	s.mu.RUnlock()

	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "Run not found or already completed"})
		return
	}

	// Set SSE headers
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")

	log.GetLogger().Infof("SSE subscription started for run %s", runID)

	// Stream events
	for {
		select {
		case event, ok := <-eventCh:
			if !ok {
				// Channel closed, run finished
				log.GetLogger().Infof("SSE subscription ended for run %s", runID)
				return
			}

			data, err := json.Marshal(event)
			if err != nil {
				log.GetLogger().Errorf("Failed to marshal SSE event for run %s: %v", runID, err)
				continue
			}
			fmt.Fprintf(c.Writer, "data: %s\n\n", data)
			c.Writer.Flush()

			// Check if run finished
			if evt, ok := event.(map[string]any); ok {
				if evt["type"] == "finished" {
					log.GetLogger().Infof("Run %s finished, closing SSE subscription", runID)
					return
				}
			}
		case <-c.Request.Context().Done():
			log.GetLogger().Infof("SSE client disconnected for run %s", runID)
			return
		}
	}
}

// handleEvents streams all events (for dashboard)
func (s *Server) handleEvents(c *gin.Context) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")

	// TODO: Stream events from all active runs

	// Keep connection alive
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			fmt.Fprintf(c.Writer, ":\n\n") // Comment line to keep connection alive
			c.Writer.Flush()
		case <-c.Request.Context().Done():
			return
		}
	}
}

// saveRunToDatabase saves a completed run to the database
func (s *Server) saveRunToDatabase(runID string, cfg bench.MatrixConfig, results *bench.MatrixResult) {
	// Convert config to JSON strings
	modelsJSON, err := json.Marshal(cfg.Models)
	if err != nil {
		log.GetLogger().Errorf("Failed to marshal models for run %s: %v", runID, err)
		return
	}
	scenariosJSON, err := json.Marshal(cfg.Scenarios)
	if err != nil {
		log.GetLogger().Errorf("Failed to marshal scenarios for run %s: %v", runID, err)
		return
	}
	contextsJSON, err := json.Marshal(cfg.Contexts)
	if err != nil {
		log.GetLogger().Errorf("Failed to marshal contexts for run %s: %v", runID, err)
		return
	}
	concurrenciesJSON, err := json.Marshal(cfg.Concurrencies)
	if err != nil {
		log.GetLogger().Errorf("Failed to marshal concurrencies for run %s: %v", runID, err)
		return
	}

	// Calculate metrics
	var totalDecode, totalPrefill, totalTTFT float64
	var pointCount int
	var allOK = true

	for _, point := range results.Points {
		if point.AllOK {
			totalDecode += point.DecodeTokS
			totalPrefill += point.PrefillTokS
			totalTTFT += point.TTFTS
			pointCount++
		} else {
			allOK = false
		}
	}

	if pointCount > 0 {
		totalDecode /= float64(pointCount)
		totalPrefill /= float64(pointCount)
		totalTTFT /= float64(pointCount)
	}

	// Run-level summary. Logged before persistence so a database failure cannot
	// swallow the measurement results — the numbers are the point of the run, the
	// rows are just where they are kept.
	elapsed := time.Unix(int64(results.FinishedAt), 0).Sub(time.Unix(int64(results.StartedAt), 0))
	if results.Stopped {
		log.GetLogger().Warnf("run %s finished EARLY (stopped by user): %d/%d point(s) ok, avg ttft=%.0fms, avg prefill=%.1f tok/s, avg decode=%.1f tok/s, elapsed=%s",
			runID, pointCount, len(results.Points), totalTTFT, totalPrefill, totalDecode, elapsed.Round(100*time.Millisecond))
	} else {
		log.GetLogger().Infof("run %s finished: %d/%d point(s) ok, avg ttft=%.0fms, avg prefill=%.1f tok/s, avg decode=%.1f tok/s, elapsed=%s",
			runID, pointCount, len(results.Points), totalTTFT, totalPrefill, totalDecode, elapsed.Round(100*time.Millisecond))
	}

	// Update the placeholder row created at start time (or insert if absent)
	startedAt := time.Unix(int64(results.StartedAt), 0)
	finishedAt := time.Unix(int64(results.FinishedAt), 0)

	run, _ := database.GetRun(runID)
	if run == nil {
		run = &database.BenchmarkRun{RunID: runID}
	}
	run.StartedAt = startedAt
	run.FinishedAt = finishedAt
	run.Status = "completed"

	run.BaseURL = cfg.GatewayURL
	run.APIKey = "" // Redacted
	run.Models = string(modelsJSON)
	run.Scenarios = string(scenariosJSON)
	run.Contexts = string(contextsJSON)
	run.Concurrencies = string(concurrenciesJSON)
	run.Repeats = cfg.Repeats
	run.MaxTokens = cfg.MaxTokens
	run.Temperature = cfg.Temperature
	run.CacheMode = cfg.CacheMode
	run.ReplyMode = cfg.ReplyMode
	run.TimeoutS = cfg.TimeoutS

	run.TotalPoints = len(results.Points)
	run.CompletedPoints = pointCount
	run.FailedPoints = len(results.Points) - pointCount
	run.AllOK = allOK

	run.AvgDecodeSpeed = totalDecode
	run.AvgPrefillSpeed = totalPrefill
	run.AvgTTFT = totalTTFT

	// Save run
	if err := database.SaveRun(run); err != nil {
		log.GetLogger().Errorf("Failed to save run %s to database: %v", runID, err)
		return
	}

	// Save points
	reqCount := 0
	for _, point := range results.Points {
		dbPoint := &database.BenchmarkPoint{
			RunID:    runID,
			Model:    point.Model,
			Scenario: point.Scenario,
			Ctx:      point.Ctx,
			Conc:     point.Conc,
			Rep:      point.Rep,

			AllOK:        point.AllOK,
			PromptTokens: point.PromptTokens,
			TTFTS:        point.TTFTS,
			PrefillTokS:  point.PrefillTokS,
			DecodeTokS:   point.DecodeTokS,

			TotalS: point.TotalS,
			Err:    point.Err,
		}

		if err := database.SavePoint(dbPoint); err != nil {
			log.GetLogger().Errorf("Failed to save point for run %s: %v", runID, err)
			continue
		}

		// Save requests for this point
		reqCount += len(point.Reqs)
		for _, req := range point.Reqs {
			dbReq := &database.BenchmarkRequest{
				PointID: dbPoint.ID,
				RunID:   runID,
				ReqI:    req.ReqI,

				PromptTokens: req.PromptTokens,
				OutTokens:    req.OutTokens,
				TTFT:         req.TTFT,
				DecodeWindow: req.DecodeWindow,
				DecodeSpeed:  req.DecodeSpeed,
				FinishReason: req.FinishReason,
				UsageReal:    req.UsageReal,

				StartAbs: req.StartAbs,
				FirstAbs: req.FirstAbs,
				LastAbs:  req.LastAbs,

				Err: req.Err,
			}

			if err := database.SaveRequest(dbReq); err != nil {
				log.GetLogger().Errorf("Failed to save request for run %s: %v", runID, err)
			}
		}
	}

	log.GetLogger().Infof("run %s persisted: %d point(s), %d request(s)", runID, len(results.Points), reqCount)
}

// handleListProviders returns all providers
func (s *Server) handleListProviders(c *gin.Context) {
	var providers []database.Provider
	if err := database.DB.Find(&providers).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to fetch providers: %v", err)})
		return
	}

	c.JSON(http.StatusOK, providers)
}

// handleCreateProvider creates a new provider
func (s *Server) handleCreateProvider(c *gin.Context) {
	var provider database.Provider
	if err := c.ShouldBindJSON(&provider); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Invalid provider data: %v", err)})
		return
	}

	// Check for duplicate BaseURL
	var count int64
	database.DB.Model(&database.Provider{}).Where("base_url = ?", provider.BaseURL).Count(&count)
	if count > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "Provider with this Base URL already exists"})
		return
	}

	// Generate the provider id server-side. Identity belongs to the server: a
	// client-supplied ProviderID (or ID) is discarded rather than trusted.
	//
	// Nanosecond precision matches the run and group ids — provider_id carries a
	// uniqueIndex, so the old time.Now().Unix() fallback would collide on two
	// providers created within the same second and surface as a 500.
	provider.ID = 0
	provider.ProviderID = fmt.Sprintf("p-%d", time.Now().UnixNano())

	if err := database.DB.Create(&provider).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to create provider: %v", err)})
		return
	}

	c.JSON(http.StatusCreated, provider)
}

// handleUpdateProvider updates an existing provider
func (s *Server) handleUpdateProvider(c *gin.Context) {
	id := c.Param("id")

	var provider database.Provider
	if err := database.DB.Where("provider_id = ?", id).First(&provider).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Provider not found"})
		return
	}

	// Get update data
	var updateData database.Provider
	if err := c.ShouldBindJSON(&updateData); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Invalid update data: %v", err)})
		return
	}

	// Check for duplicate BaseURL (excluding current provider)
	var count int64
	database.DB.Model(&database.Provider{}).Where("base_url = ? AND provider_id != ?", updateData.BaseURL, id).Count(&count)
	if count > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "Provider with this Base URL already exists"})
		return
	}

	// Update fields
	provider.Name = updateData.Name
	provider.Kind = updateData.Kind
	provider.BaseURL = updateData.BaseURL
	provider.APIKey = updateData.APIKey
	if updateData.Models != "" {
		provider.Models = updateData.Models
	}
	if updateData.Status != "" {
		provider.Status = updateData.Status
	}
	if updateData.Err != "" {
		provider.Err = updateData.Err
	}

	if err := database.DB.Save(&provider).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to update provider: %v", err)})
		return
	}

	c.JSON(http.StatusOK, provider)
}

// handleDeleteProvider deletes a provider
func (s *Server) handleDeleteProvider(c *gin.Context) {
	id := c.Param("id")

	result := database.DB.Where("provider_id = ?", id).Delete(&database.Provider{})
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to delete provider: %v", result.Error)})
		return
	}

	if result.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Provider not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Provider deleted successfully"})
}

// handleLoadModels loads models from a provider
func (s *Server) handleLoadModels(c *gin.Context) {
	id := c.Param("id")

	// Look up the provider
	var provider database.Provider
	if err := database.DB.Where("provider_id = ?", id).First(&provider).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Provider not found"})
		return
	}

	// Update status to loading
	database.DB.Model(&provider).Update("status", "loading")

	// Call the provider's API to get models
	modelsURL := provider.BaseURL + "/models"
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, modelsURL, nil)
	if err != nil {
		database.DB.Model(&provider).Updates(map[string]any{
			"status": "error",
			"err":    fmt.Sprintf("Failed to create request: %v", err),
		})
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to create request: %v", err)})
		return
	}

	// Add authorization header if API key is provided
	if provider.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+provider.APIKey)
	}

	client := &http.Client{
		Timeout: 30 * time.Second,
	}

	resp, err := client.Do(req)
	if err != nil {
		database.DB.Model(&provider).Updates(map[string]any{
			"status": "error",
			"err":    fmt.Sprintf("Failed to fetch models: %v", err),
		})
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to fetch models: %v", err)})
		return
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		database.DB.Model(&provider).Updates(map[string]any{
			"status": "error",
			"err":    fmt.Sprintf("HTTP %d: %s", resp.StatusCode, resp.Status),
		})
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("HTTP %d: %s", resp.StatusCode, resp.Status)})
		return
	}

	// Parse the response
	var data struct {
		Data   []map[string]any `json:"data"`
		Models []map[string]any `json:"models"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		database.DB.Model(&provider).Updates(map[string]any{
			"status": "error",
			"err":    fmt.Sprintf("Failed to parse response: %v", err),
		})
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to parse response: %v", err)})
		return
	}

	// Extract model IDs
	var models []string
	if len(data.Data) > 0 {
		for _, m := range data.Data {
			if id, ok := m["id"].(string); ok {
				models = append(models, id)
			}
		}
	} else if len(data.Models) > 0 {
		for _, m := range data.Models {
			if id, ok := m["id"].(string); ok {
				models = append(models, id)
			}
		}
	}

	if len(models) == 0 {
		database.DB.Model(&provider).Updates(map[string]any{
			"status": "error",
			"err":    "返回模型列表为空",
		})
		c.JSON(http.StatusInternalServerError, gin.H{"error": "返回模型列表为空"})
		return
	}

	// Update provider with models
	modelsJSON, err := json.Marshal(models)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to marshal models: %v", err)})
		return
	}
	database.DB.Model(&provider).Updates(map[string]any{
		"models":     string(modelsJSON),
		"status":     "ready",
		"err":        "",
		"updated_at": time.Now(),
	})

	c.JSON(http.StatusOK, gin.H{
		"models": models,
		"count":  len(models),
	})
}
