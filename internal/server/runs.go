package server

import (
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/youcd/toolkit/log"

	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
	"tokenpulse/internal/models"
)

// metaKeyRe 限定属性键的字符集：字母/数字开头，后续可含下划线、点、连字符、
// 空格（含 CJK——属性键本来就是用户自由文本）。引号/反斜杠/冒号/$ 一律拒绝：
// 键会被拼进 json_extract 的路径表达式 `$."key"`，虽然作为绑定参数传入不构成
// SQL 注入，但会破坏 JSON 路径语法。
var metaKeyRe = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}_\-. ]*$`)

// parseMetaAttrs 解析可重复的 attr=key:value 查询参数（AND 语义）。
func parseMetaAttrs(c *gin.Context) ([]database.MetaAttr, bool) {
	var attrs []database.MetaAttr
	for _, raw := range c.QueryArray("attr") {
		k, v, ok := strings.Cut(raw, ":")
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "attr must be in key:value form"})
			return nil, false
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !metaKeyRe.MatchString(k) {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("invalid attribute key %q", k)})
			return nil, false
		}
		attrs = append(attrs, database.MetaAttr{Key: k, Value: v})
	}
	return attrs, true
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

	// 属性过滤：?attr=engine:vLLM&attr=gpu:A100（AND 语义）
	attrs, ok := parseMetaAttrs(c)
	if !ok {
		return
	}

	// Query database
	runs, total, err := database.ListRuns(limit, offset, status, attrs)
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

	// Only the map lookup needs the server lock: the runner and the database
	// queries below are safe on their own (Results() snapshots under the
	// runner's own mutex), and holding s.mu across the DB work would block
	// run start/stop for the duration of a slow query.
	s.mu.RLock()
	runner := s.runners[runID]
	s.mu.RUnlock()

	// Check if run is active: return in-memory partial results plus the
	// stored config (the placeholder row written at start time).
	if runner != nil {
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

// handleAnnotateRun persists user corrections (model id / note / attributes)
// for a completed or running run.
func (s *Server) handleAnnotateRun(c *gin.Context) {
	runID := c.Param("run_id")
	var body struct {
		ModelID string `json:"model_id"`
		Note    string `json:"note"`
		// Meta 是 map 语义：字段缺失 = 不动属性；出现（即使空 map）=
		// 整体替换（前端每次发送完整属性表，删到空即清空）。
		Meta map[string]string `json:"meta"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Invalid body: %v", err)})
		return
	}

	// No s.mu needed: this handler only touches the database (the runners
	// map is not consulted), so holding the server lock across the DB work
	// would only block run start/stop.
	run, err := database.GetRun(runID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Run not found"})
		return
	}
	run.ModelID = body.ModelID
	run.Note = body.Note
	if body.Meta != nil {
		// 键去首尾空白（值保留原样：属性值里的空格可能是有意的）；
		// 非法键直接拒绝，避免坏键进库后无法被 facets/过滤稳定处理。
		meta := make(map[string]string, len(body.Meta))
		for k, v := range body.Meta {
			k = strings.TrimSpace(k)
			if !metaKeyRe.MatchString(k) {
				c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("invalid attribute key %q", k)})
				return
			}
			meta[k] = v
		}
		run.Meta = database.MetaJSON(meta)
	}
	if err := database.SaveRun(run); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to save: %v", err)})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// metaFacetValue / metaFacetKey 是属性分面的线上形态：
// {"keys":[{"key":"engine","values":[{"value":"vLLM","count":12},…]}]}
type metaFacetValue struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

type metaFacetKey struct {
	Key    string           `json:"key"`
	Values []metaFacetValue `json:"values"`
}

// handleMetaFacets 返回全部 run 上出现过的属性键值及计数，供筛选下拉与
// 编辑器候选使用。与列表接口同样排除重测 run；json_valid 守卫历史脏行。
// 量级（几千 run × 少量属性）下全表扫 json_each 毫无压力，不建索引。
func (s *Server) handleMetaFacets(c *gin.Context) {
	var rows []struct {
		Key   string `gorm:"column:k"`
		Value string `gorm:"column:v"`
		Count int    `gorm:"column:c"`
	}
	if err := database.DB.Raw(`
		SELECT je.key AS k, je.value AS v, COUNT(*) AS c
		FROM benchmark_runs, json_each(benchmark_runs.meta) AS je
		WHERE COALESCE(recheck_of, '') = ''
		  AND COALESCE(meta, '') != '' AND json_valid(meta)
		GROUP BY je.key, je.value
	`).Scan(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	byKey := map[string][]metaFacetValue{}
	for _, r := range rows {
		byKey[r.Key] = append(byKey[r.Key], metaFacetValue{Value: r.Value, Count: r.Count})
	}
	keys := make([]metaFacetKey, 0, len(byKey))
	for k, vals := range byKey {
		sort.Slice(vals, func(i, j int) bool {
			if vals[i].Count != vals[j].Count {
				return vals[i].Count > vals[j].Count
			}
			return vals[i].Value < vals[j].Value
		})
		keys = append(keys, metaFacetKey{Key: k, Values: vals})
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].Key < keys[j].Key })

	c.JSON(http.StatusOK, gin.H{"keys": keys})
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

	// Scenario ids are checked against the engine's own table, not merely for	// non-emptiness. buildMessages falls back to "creative" for anything it does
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

	// Look the runner up under the read lock and release before stopping:
	// Stop() is idempotent (idempotent close + context cancel), so a
	// concurrent stop needs no serialisation, and the write lock would only
	// block run starts meanwhile.
	s.mu.RLock()
	runner, ok := s.runners[runID]
	s.mu.RUnlock()

	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "Run not found"})
		return
	}

	runner.Stop()
	log.GetLogger().Infof("Stopped run %s", runID)

	c.JSON(http.StatusOK, gin.H{"status": "stopped"})
}
