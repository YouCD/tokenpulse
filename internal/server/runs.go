package server

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/youcd/toolkit/log"

	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
	"tokenpulse/internal/models"
)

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
// scenarioSpan is a read-side derivation of a scenario's wall-clock window:
// min(start_abs) → max(last_abs) over the scenario's request rows. Nothing
// new is written — benchmark_requests already persists the timestamps — so
// old runs gain the view without a migration.
type scenarioSpan struct {
	Scenario string  `json:"scenario"`
	StartAbs float64 `json:"start_abs"`
	EndAbs   float64 `json:"end_abs"`
	SpanS    float64 `json:"span_s"`
}

func computeScenarioSpans(points []models.Point) []scenarioSpan {
	type acc struct{ start, end float64 }
	accs := map[string]*acc{}
	var order []string
	for i := range points {
		p := &points[i]
		for _, r := range p.Reqs {
			if r == nil {
				continue
			}
			a := accs[p.Scenario]
			if a == nil {
				a = &acc{}
				accs[p.Scenario] = a
				order = append(order, p.Scenario)
			}
			if r.StartAbs > 0 && (a.start == 0 || r.StartAbs < a.start) {
				a.start = r.StartAbs
			}
			// End of attempt: completion time when it streamed, else first token,
			// else the request start (rejected/failed builds never reach first/last).
			end := r.LastAbs
			if end == 0 {
				end = r.FirstAbs
			}
			if end == 0 {
				end = r.StartAbs
			}
			if end > a.end {
				a.end = end
			}
		}
	}
	sort.Strings(order)
	spans := make([]scenarioSpan, 0, len(order))
	for _, sc := range order {
		a := accs[sc]
		span := 0.0
		if a.start > 0 && a.end > a.start {
			span = a.end - a.start
		}
		spans = append(spans, scenarioSpan{Scenario: sc, StartAbs: a.start, EndAbs: a.end, SpanS: span})
	}
	return spans
}

func (s *Server) handleGetRun(c *gin.Context) {
	runID := c.Param("run_id")

	s.mu.RLock()
	defer s.mu.RUnlock()

	// Check if run is active: return in-memory partial results plus the
	// stored config (the placeholder row written at start time).
	if runner, ok := s.runners[runID]; ok {
		res := runner.Results()
		resp := gin.H{
			"run_id":         runID,
			"status":         "running",
			"points":         res.Points,
			"scenario_spans": computeScenarioSpans(res.Points),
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
		"run_id":         run.RunID,
		"status":         run.Status,
		"config":         run.ConvertToModelsConfig(),
		"summary":        run.ConvertToModelsRun(),
		"points":         modelPoints,
		"started_at":     run.StartedAt,
		"finished_at":    run.FinishedAt,
		"scenario_spans": computeScenarioSpans(modelPoints),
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

	runID := s.startRun(cfg)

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
