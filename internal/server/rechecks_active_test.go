package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
)

// TestHandleActiveRechecks pins the discovery contract for the server-side auto
// re-measure chain: running re-measure runs must be reported (with their source
// run ids) even though /api/runs hides them, and stale/completed rows must not.
func TestHandleActiveRechecks(t *testing.T) {
	if _, err := database.InitDB(t.TempDir(), "info"); err != nil {
		t.Fatalf("init db: %v", err)
	}

	now := time.Now()
	runs := []database.BenchmarkRun{
		// Running re-measures (the auto chain's passes) — reported.
		{RunID: "rc-old", StartedAt: now.Add(-2 * time.Minute), Status: "running", RecheckOf: `{"run_id":"src-1"}`},
		{RunID: "rc-new", StartedAt: now.Add(-1 * time.Minute), Status: "running", RecheckOf: `{"run_id":"src-1","targets":[{"scenario":"creative","context":131072}]}`},
		// Not re-measures / not running — hidden.
		{RunID: "src-1", StartedAt: now.Add(-10 * time.Minute), Status: "completed"},
		{RunID: "rc-done", StartedAt: now.Add(-5 * time.Minute), Status: "completed", RecheckOf: `{"run_id":"src-1"}`},
		// Running re-measure row whose runner is gone (crashed server): stale.
		{RunID: "rc-stale", StartedAt: now.Add(-30 * time.Minute), Status: "running", RecheckOf: `{"run_id":"src-1"}`},
	}
	for _, r := range runs {
		if err := database.DB.Create(&r).Error; err != nil {
			t.Fatalf("create run %s: %v", r.RunID, err)
		}
	}

	// Only rc-new and rc-old are actively executing in this process.
	s := &Server{
		runners: map[string]*bench.MatrixRunner{"rc-old": nil, "rc-new": nil},
		hubs:    make(map[string]*eventHub),
	}

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	s.handleActiveRechecks(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var resp struct {
		Rechecks []ActiveRecheck `json:"rechecks"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	// Newest first; stale and completed rows filtered out.
	if len(resp.Rechecks) != 2 {
		t.Fatalf("want 2 active rechecks, got %d: %+v", len(resp.Rechecks), resp.Rechecks)
	}
	if resp.Rechecks[0].RunID != "rc-new" || resp.Rechecks[0].SourceRunID != "src-1" {
		t.Errorf("first = %+v, want rc-new/src-1", resp.Rechecks[0])
	}
	if resp.Rechecks[1].RunID != "rc-old" {
		t.Errorf("second = %+v, want rc-old", resp.Rechecks[1])
	}
}
