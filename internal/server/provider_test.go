package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/youcd/toolkit/log"
	"gorm.io/gorm"

	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
)

// setupTestDB creates a temporary test database
func setupTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	// Create in-memory SQLite database
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("Failed to create test database: %v", err)
	}

	// Auto-migrate schema
	if err := db.AutoMigrate(
		&database.BenchmarkRun{},
		&database.Provider{},
	); err != nil {
		t.Fatalf("Failed to migrate test database: %v", err)
	}

	// Set global DB instance
	database.DB = db

	return db
}

// setupTestServer creates a test server with initialized runners map
func setupTestServer(t *testing.T) *Server {
	t.Helper()

	setupTestDB(t)

	// Initialize logger (handlers call log.GetLogger(), which is nil before Init)
	log.Init(&log.Config{})

	gin.SetMode(gin.TestMode)
	router := gin.New()

	server := &Server{
		router:  router,
		runners: make(map[string]*bench.MatrixRunner), // Initialize runners map
		hubs:    make(map[string]*eventHub),           // Initialize SSE fan-out hubs
		dataDir: t.TempDir(),                          // per-test artifact root: leftover run goroutines must not litter a shared path
	}

	server.setupRoutes()

	// Tests that POST /api/runs leave a benchmark goroutine running in the
	// background: it probes the unreachable test gateway with transient
	// retries and keeps logging for a few seconds. Settle it before the next
	// test starts — a leftover goroutine logging while the next test's
	// log.Init re-initializes the global logger is a data race under -race,
	// and its late DB writes would land in the next test's replaced database.
	t.Cleanup(func() {
		done := make(chan struct{})
		go func() {
			server.runWg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Log("warning: background benchmark runs did not settle within 15s")
		}
	})

	return server
}

// TestProviderDuplicateURLValidation tests that duplicate gateway URLs are accepted:
// the duplicate check was intentionally removed from handleStartRun so that
// repeated test runs can target the same gateway.
func TestProviderDuplicateURLValidation(t *testing.T) {
	// Setup test environment
	server := setupTestServer(t)
	router := server.router

	// Test case 1: First provider should succeed
	config1 := map[string]any{
		"models":        []string{"test-model"},
		"scenarios":     []string{"creative"},
		"contexts":      []int{512},
		"concurrencies": []int{1},
		"repeats":       1,
		"maxTokens":     512,
		"temperature":   0.7,
		"gateway_url":   "http://192.168.110.15:8000",
		"api_key":       "test-key",
	}

	json1, err := json.Marshal(config1)
	if err != nil {
		t.Fatalf("Failed to marshal config: %v", err)
	}
	req1, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "/api/runs", bytes.NewBuffer(json1))
	if err != nil {
		t.Fatalf("Failed to create request: %v", err)
	}
	req1.Header.Set("Content-Type", "application/json")
	w1 := httptest.NewRecorder()
	router.ServeHTTP(w1, req1)

	// Note: The actual run will fail because there's no real server, but the duplicate check should pass
	if w1.Code == http.StatusConflict {
		t.Errorf("First provider should not be rejected as duplicate, got status %d", w1.Code)
	}

	// Test case 2: Same gateway URL should also be accepted (duplicate check removed)
	config2 := map[string]any{
		"models":        []string{"test-model"},
		"scenarios":     []string{"creative"},
		"contexts":      []int{512},
		"concurrencies": []int{1},
		"repeats":       1,
		"maxTokens":     512,
		"temperature":   0.7,
		"gateway_url":   "http://192.168.110.15:8000", // Same as config1
		"api_key":       "test-key-2",
	}

	json2, err := json.Marshal(config2)
	if err != nil {
		t.Fatalf("Failed to marshal config: %v", err)
	}
	req2, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "/api/runs", bytes.NewBuffer(json2))
	if err != nil {
		t.Fatalf("Failed to create request: %v", err)
	}
	req2.Header.Set("Content-Type", "application/json")
	w2 := httptest.NewRecorder()
	router.ServeHTTP(w2, req2)

	// Should be accepted with 202 (duplicate gateway URLs are allowed)
	if w2.Code != http.StatusAccepted {
		t.Errorf("Duplicate gateway URL should be accepted with 202, got status %d", w2.Code)
	}

	// Verify a run_id was returned
	var resp2 map[string]any
	if err := json.Unmarshal(w2.Body.Bytes(), &resp2); err != nil {
		t.Fatalf("Failed to unmarshal response: %v", err)
	}
	if resp2["run_id"] == nil {
		t.Error("Expected run_id in response")
	}
}

// TestStartRunRejectsUnknownScenario is the HTTP-level half of the scenario
// whitelist. TestValidateScenarios proves the function works; this proves the
// route actually calls it — a guard that exists but is never wired up is the
// failure mode that let an unrecognised id reach buildMessages in the first
// place, where it was silently replaced by "creative".
func TestStartRunRejectsUnknownScenario(t *testing.T) {
	server := setupTestServer(t)

	tests := []struct {
		name string
		scn  []string
		want int
	}{
		{name: "known scenarios accepted", scn: []string{"creative", "code"}, want: http.StatusAccepted},
		{name: "typo rejected", scn: []string{"codding"}, want: http.StatusBadRequest},
		{name: "unwired scenario from scenarios.go rejected", scn: []string{"agent"}, want: http.StatusBadRequest},
		{name: "one bad id poisons the batch", scn: []string{"creative", "ocr"}, want: http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, err := json.Marshal(map[string]any{
				"models":        []string{"test-model"},
				"scenarios":     tt.scn,
				"contexts":      []int{512},
				"concurrencies": []int{1},
				"repeats":       1,
				"maxTokens":     16,
				"temperature":   0.7,
				"gateway_url":   "http://127.0.0.1:9/v1",
				"api_key":       "test-key",
			})
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "/api/runs", bytes.NewReader(body))
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			server.router.ServeHTTP(w, req)

			if w.Code != tt.want {
				t.Errorf("scenarios=%v: status = %d, want %d (body %s)", tt.scn, w.Code, tt.want, w.Body.String())
			}
			if tt.want == http.StatusBadRequest {
				var resp map[string]any
				if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				msg, _ := resp["error"].(string)
				if msg == "" {
					t.Error("expected an error message naming the offending scenario")
				}
			}
		})
	}
}

// TestProviderEmptyURLValidation tests that empty gateway URLs are rejected
func TestProviderEmptyURLValidation(t *testing.T) {
	// Setup test environment
	server := setupTestServer(t)
	router := server.router

	// Test case: Empty gateway URL should be rejected
	config := map[string]any{
		"models":        []string{"test-model"},
		"scenarios":     []string{"creative"},
		"contexts":      []int{512},
		"concurrencies": []int{1},
		"repeats":       1,
		"maxTokens":     512,
		"temperature":   0.7,
		"gateway_url":   "", // Empty URL
		"api_key":       "test-key",
	}

	jsonData, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("Failed to marshal config: %v", err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "/api/runs", bytes.NewBuffer(jsonData))
	if err != nil {
		t.Fatalf("Failed to create request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	// Should be rejected with 400 Bad Request
	if w.Code != http.StatusBadRequest {
		t.Errorf("Empty gateway URL should be rejected with 400, got status %d", w.Code)
	}

	// Verify error message
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Failed to unmarshal response: %v", err)
	}
	if resp["error"] == nil {
		t.Error("Expected error message in response")
	}
}

// TestProviderUniqueURLSuccess tests that unique gateway URLs are accepted
func TestProviderUniqueURLSuccess(t *testing.T) {
	// Setup test environment
	server := setupTestServer(t)
	router := server.router

	// Test case: Unique gateway URL should succeed (at the validation stage)
	config := map[string]any{
		"models":        []string{"test-model"},
		"scenarios":     []string{"creative"},
		"contexts":      []int{512},
		"concurrencies": []int{1},
		"repeats":       1,
		"maxTokens":     512,
		"temperature":   0.7,
		"gateway_url":   "http://unique-url:8080", // Unique URL
		"api_key":       "test-key",
	}

	jsonData, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("Failed to marshal config: %v", err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "/api/runs", bytes.NewBuffer(jsonData))
	if err != nil {
		t.Fatalf("Failed to create request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	// Should not be rejected with 409 Conflict (duplicate) or 400 Bad Request (empty)
	if w.Code == http.StatusConflict {
		t.Errorf("Unique gateway URL should not be rejected as duplicate, got status %d", w.Code)
	}
	if w.Code == http.StatusBadRequest {
		t.Errorf("Unique gateway URL should not be rejected as invalid, got status %d", w.Code)
	}
}

// TestProviderIDIsServerGeneratedAndUnique guards provider id generation.
//
// Two bugs are locked down here:
//  1. the backend fallback used time.Now().Unix() (second precision) while
//     provider_id carries a uniqueIndex — two creates in the same second
//     collided and surfaced as a 500;
//  2. the frontend sent its own `p-${Date.now()}` id in the create body, so
//     the same table held 13-digit ids from the UI and 10-digit ids from the API.
func TestProviderIDIsServerGeneratedAndUnique(t *testing.T) {
	server := setupTestServer(t)

	create := func(baseURL, clientID string) database.Provider {
		t.Helper()

		body := map[string]any{
			"Name":    "gw",
			"Kind":    "openai",
			"BaseURL": baseURL,
		}
		if clientID != "" {
			body["ProviderID"] = clientID
			body["ID"] = 9999
		}

		buf, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "/api/providers", bytes.NewReader(buf))
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")

		w := httptest.NewRecorder()
		server.router.ServeHTTP(w, req)
		if w.Code != http.StatusCreated {
			t.Fatalf("create %s: got %d, want 201: %s", baseURL, w.Code, w.Body.String())
		}

		var p database.Provider
		// database.Provider is a gorm-only model with no json tags, so it
		// marshals under the Go field names. Decode into a tagged mirror of the
		// two fields this test asserts on rather than the model itself.
		var resp struct {
			ID         uint   `json:"ID"`
			ProviderID string `json:"ProviderID"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		p.ID = resp.ID
		p.ProviderID = resp.ProviderID
		return p
	}

	// Back-to-back creates land in the same second; ids must still differ.
	a := create("http://gw-a.example.com/v1", "")
	b := create("http://gw-b.example.com/v1", "")

	if a.ProviderID == "" || b.ProviderID == "" {
		t.Fatalf("empty provider id: %q / %q", a.ProviderID, b.ProviderID)
	}
	if a.ProviderID == b.ProviderID {
		t.Errorf("id collision within the same second: both %q", a.ProviderID)
	}
	if !strings.HasPrefix(a.ProviderID, "p-") {
		t.Errorf("ProviderID = %q, want the p- prefix", a.ProviderID)
	}

	// A client-supplied id and primary key must be ignored, not stored.
	c := create("http://gw-c.example.com/v1", "p-1796807101996")
	if c.ProviderID == "p-1796807101996" {
		t.Errorf("client-supplied ProviderID was trusted: %q", c.ProviderID)
	}
	if c.ID == 9999 {
		t.Errorf("client-supplied primary key was trusted: %d", c.ID)
	}
	if c.ID == 0 {
		t.Error("primary key was not assigned by the database")
	}

	// The id handed back must resolve, since update/delete look up by provider_id.
	var stored database.Provider
	if err := database.DB.Where("provider_id = ?", c.ProviderID).First(&stored).Error; err != nil {
		t.Errorf("returned ProviderID does not resolve: %v", err)
	}
}
