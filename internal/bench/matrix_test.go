package bench

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"tokenpulse/internal/models"

	"github.com/gin-gonic/gin"
)

// startRunBody is a realistic POST /api/runs payload.
const startRunBody = `{
  "models": ["gpt-4o-mini"],
  "scenarios": ["creative"],
  "contexts": [1024, 8192],
  "concurrencies": [1, 4],
  "repeats": 2,
  "max_tokens": 512,
  "temperature": 0.7,
  "cache": "bust",
  "reply_mode": "free",
  "gateway_url": "https://gw.example.com/v1",
  "api_key": "sk-secret-token",
  "timeout_s": 120
}`

// TestMatrixConfigBindsPromotedFields guards the models.Config embedding:
// MatrixConfig has no fields of its own besides APIKey, so every field above
// must still bind through promotion. If the embedding ever breaks (e.g. a json
// tag is accidentally added to the embedded field, which would turn it into a
// nested object), this test fails instead of the server silently accepting an
// empty config.
func TestMatrixConfigBindsPromotedFields(t *testing.T) {
	var cfg MatrixConfig
	if err := json.Unmarshal([]byte(startRunBody), &cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if len(cfg.Models) != 1 || cfg.Models[0] != "gpt-4o-mini" {
		t.Errorf("Models = %v, want [gpt-4o-mini]", cfg.Models)
	}
	if len(cfg.Scenarios) != 1 || cfg.Scenarios[0] != "creative" {
		t.Errorf("Scenarios = %v, want [creative]", cfg.Scenarios)
	}
	if len(cfg.Contexts) != 2 || cfg.Contexts[0] != 1024 || cfg.Contexts[1] != 8192 {
		t.Errorf("Contexts = %v, want [1024 8192]", cfg.Contexts)
	}
	if len(cfg.Concurrencies) != 2 || cfg.Concurrencies[1] != 4 {
		t.Errorf("Concurrencies = %v, want [1 4]", cfg.Concurrencies)
	}
	if cfg.Repeats != 2 || cfg.MaxTokens != 512 || cfg.TimeoutS != 120 {
		t.Errorf("scalar fields not bound: repeats=%d max_tokens=%d timeout_s=%d",
			cfg.Repeats, cfg.MaxTokens, cfg.TimeoutS)
	}
	if cfg.Temperature != 0.7 {
		t.Errorf("Temperature = %v, want 0.7", cfg.Temperature)
	}
	// Note the wire key for CacheMode is "cache", not "cache_mode".
	if cfg.CacheMode != "bust" {
		t.Errorf("CacheMode = %q, want bust", cfg.CacheMode)
	}
	if cfg.ReplyMode != "free" {
		t.Errorf("ReplyMode = %q, want free", cfg.ReplyMode)
	}
	if cfg.GatewayURL != "https://gw.example.com/v1" {
		t.Errorf("GatewayURL = %q", cfg.GatewayURL)
	}
	if cfg.APIKey != "sk-secret-token" {
		t.Errorf("APIKey = %q, want sk-secret-token", cfg.APIKey)
	}
}

// TestMatrixConfigBindsViaGin exercises the real request-binding path rather
// than encoding/json directly: gin may bind with sonic, which has to promote
// the embedded fields the same way.
func TestMatrixConfigBindsViaGin(t *testing.T) {
	gin.SetMode(gin.TestMode)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/runs", strings.NewReader(startRunBody))
	c.Request.Header.Set("Content-Type", "application/json")

	var cfg MatrixConfig
	if err := c.ShouldBindJSON(&cfg); err != nil {
		t.Fatalf("ShouldBindJSON: %v", err)
	}

	if len(cfg.Models) == 0 || cfg.GatewayURL == "" || cfg.APIKey == "" {
		t.Fatalf("gin binding dropped fields: %+v", cfg.Public())
	}
	if cfg.APIKey != "sk-secret-token" {
		t.Errorf("APIKey = %q, want sk-secret-token", cfg.APIKey)
	}
}

// TestPublicStripsAPIKey is the security guarantee for the SSE "cfg" event and
// the run log line: the credential must not appear in the published config.
func TestPublicStripsAPIKey(t *testing.T) {
	var cfg MatrixConfig
	if err := json.Unmarshal([]byte(startRunBody), &cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	out, err := json.Marshal(cfg.Public())
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(out), "sk-secret-token") {
		t.Errorf("Public() leaked the API key: %s", out)
	}
	if strings.Contains(string(out), "api_key") {
		t.Errorf("Public() should not emit an api_key field at all: %s", out)
	}

	// Everything else must survive, or the frontend loses its cfg.
	var back map[string]any
	if err := json.Unmarshal(out, &back); err != nil {
		t.Fatalf("re-unmarshal: %v", err)
	}
	for _, key := range []string{"models", "scenarios", "contexts", "concurrencies", "gateway_url", "max_tokens"} {
		if _, ok := back[key]; !ok {
			t.Errorf("Public() dropped %q", key)
		}
	}
}

// TestPlannedPointsMatchesTheLoop guards the progress counter in the log.
// iterateMatrix prints [seq/total], and a wrong total would make every line
// read like the run ended early — so the formula is pinned to the same product
// the four nested loops walk, including the repeat dimension that is easy to
// forget because it is a count rather than a slice.
func TestPlannedPointsMatchesTheLoop(t *testing.T) {
	tests := []struct {
		name string
		cfg  MatrixConfig
		want int
	}{
		{
			name: "single scenario single tier",
			cfg: MatrixConfig{
				Config: models.Config{
					Models: []string{"m1"}, Scenarios: []string{"creative"},
					Contexts: []int{4096}, Concurrencies: []int{1}, Repeats: 1,
				},
			},
			want: 1,
		},
		{
			name: "two scenarios two tiers two reps",
			cfg: MatrixConfig{
				Config: models.Config{
					Models: []string{"m1"}, Scenarios: []string{"creative", "code"},
					Contexts: []int{4096, 8192}, Concurrencies: []int{1}, Repeats: 2,
				},
			},
			want: 8,
		},
		{
			name: "concurrency is a dimension too",
			cfg: MatrixConfig{
				Config: models.Config{
					Models: []string{"m1", "m2"}, Scenarios: []string{"creative"},
					Contexts: []int{4096}, Concurrencies: []int{1, 4, 8}, Repeats: 3,
				},
			},
			want: 18,
		},
		{
			name: "empty config plans nothing",
			cfg:  MatrixConfig{},
			want: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PlannedPoints(tt.cfg); got != tt.want {
				t.Errorf("PlannedPoints() = %d, want %d", got, tt.want)
			}
		})
	}
}

// TestPointErrorsNamesTheReason covers the failure branch of the point log:
// a point is only "not ok" because a request failed, and the log must carry
// that reason or it is useless for diagnosis.
func TestPointErrorsNamesTheReason(t *testing.T) {
	p := &models.Point{
		Reqs: []*models.RequestResult{
			{ReqI: 0, Err: "HTTP 503: upstream busy"},
			{ReqI: 1},
			nil,
		},
	}
	got := pointErrors(p)
	for _, want := range []string{"HTTP 503", "no result returned"} {
		if !strings.Contains(got, want) {
			t.Errorf("pointErrors() = %q, want it to contain %q", got, want)
		}
	}

	// A healthy point must not produce a spurious reason.
	ok := &models.Point{Reqs: []*models.RequestResult{{ReqI: 0}}}
	if s := pointErrors(ok); s != "point marked not-ok without a per-request reason" {
		t.Errorf("pointErrors(healthy) = %q, want the fallback text", s)
	}
}

// TestScenarioDefsAreTheSourceOfTruth pins the scenario table that both the
// validator and buildMessages read. The frontend's SCENARIOS list in format.ts
// has to match these ids: buildMessages falls back to "creative" for anything
// it does not know, so a name that exists on one side only would render one
// label in the UI while sending a different prompt to the model.
func TestScenarioDefsAreTheSourceOfTruth(t *testing.T) {
	ids := ScenarioIDs()
	if len(ids) == 0 {
		t.Fatal("ScenarioIDs() is empty — the engine cannot run anything")
	}
	for _, id := range ids {
		if !IsScenario(id) {
			t.Errorf("ScenarioIDs() listed %q but IsScenario(%q) is false", id, id)
		}
		def := scenarioDefs[id]
		if def.System == "" || def.Instruction == "" || def.Filler == "" {
			t.Errorf("scenario %q has an empty prompt field: %+v", id, def)
		}
	}

	// Sorted, so the error message is stable across runs.
	for i := 1; i < len(ids); i++ {
		if ids[i-1] >= ids[i] {
			t.Errorf("ScenarioIDs() not sorted: %v", ids)
			break
		}
	}
}

// TestValidateScenarios is the guard handleStartRun relies on. Without it an
// unrecognised id is silently replaced by "creative" inside buildMessages, and
// the run reports the wrong scenario's measurements.
func TestValidateScenarios(t *testing.T) {
	tests := []struct {
		name    string
		ids     []string
		wantErr bool
		// wantMentioned are substrings the error must name, so the operator can
		// tell what was wrong and what was legal.
		wantMentioned []string
	}{
		{name: "known scenarios pass", ids: []string{"creative", "code"}},
		{name: "single known scenario", ids: []string{"code"}},
		{name: "empty list is not this guard's job", ids: []string{}},
		{name: "typo rejected", ids: []string{"codding"}, wantErr: true, wantMentioned: []string{"codding", "code"}},
		{name: "empty string rejected", ids: []string{""}, wantErr: true, wantMentioned: []string{`""`}},
		{name: "legacy id from scenarios.go rejected", ids: []string{"agent"}, wantErr: true},
		{
			name:          "all offenders are named",
			ids:           []string{"creative", "translate", "ocr"},
			wantErr:       true,
			wantMentioned: []string{"translate", "ocr"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateScenarios(tt.ids)
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("ValidateScenarios(%v) = %v, want nil", tt.ids, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidateScenarios(%v) = nil, want an error", tt.ids)
			}
			// Wrapped, not merely formatted: callers branch on errors.Is.
			if !errors.Is(err, ErrUnknownScenario) {
				t.Errorf("ValidateScenarios(%v) error %v does not wrap ErrUnknownScenario", tt.ids, err)
			}
			for _, m := range tt.wantMentioned {
				if !strings.Contains(err.Error(), m) {
					t.Errorf("error %q does not mention %q", err.Error(), m)
				}
			}
		})
	}
}

// TestPointIsFatal pins the circuit-breaker classification: only points whose
// every request was rejected with a 4xx count as fatal. 5xx, transport errors
// (no HTTP status) and healthy points must not — a transient failure would
// otherwise abort an otherwise valid run.
func TestPointIsFatal(t *testing.T) {
	tests := []struct {
		name string
		p    *models.Point
		want bool
	}{
		{
			name: "all requests 4xx",
			p: &models.Point{Reqs: []*models.RequestResult{
				{HTTPStatus: 404, Err: "HTTP 404: model not found"},
				{HTTPStatus: 401, Err: "HTTP 401: unauthorized"},
			}},
			want: true,
		},
		{
			name: "one request 5xx makes it non-fatal",
			p: &models.Point{Reqs: []*models.RequestResult{
				{HTTPStatus: 404, Err: "HTTP 404"},
				{HTTPStatus: 503, Err: "HTTP 503"},
			}},
			want: false,
		},
		{
			name: "transport error (no HTTP status) is non-fatal",
			p: &models.Point{Reqs: []*models.RequestResult{
				{Err: "request failed: dial tcp: connection refused"},
			}},
			want: false,
		},
		{
			name: "healthy point",
			p:    &models.Point{AllOK: true, Reqs: []*models.RequestResult{{}}},
			want: false,
		},
		{
			name: "failed point with no requests",
			p:    &models.Point{},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pointIsFatal(tt.p); got != tt.want {
				t.Errorf("pointIsFatal() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestFatalBreaker trips on consecutive all-4xx points and resets on any
// non-fatal point (including a healthy one).
func TestFatalBreaker(t *testing.T) {
	fatal := &models.Point{Reqs: []*models.RequestResult{
		{HTTPStatus: 404, Err: "HTTP 404: model not found"},
	}}
	healthy := &models.Point{AllOK: true, Reqs: []*models.RequestResult{{}}}

	var b fatalBreaker
	if _, tripped := b.observe(fatal); tripped {
		t.Error("one fatal point should not trip the breaker")
	}
	if _, tripped := b.observe(healthy); tripped {
		t.Error("a healthy point must never trip the breaker")
	}
	if b.streak != 0 {
		t.Errorf("streak = %d after healthy point, want 0", b.streak)
	}
	if _, tripped := b.observe(fatal); tripped {
		t.Error("streak must have been reset by the healthy point")
	}
	msg, tripped := b.observe(fatal)
	if !tripped {
		t.Fatal("two consecutive fatal points must trip the breaker")
	}
	if !strings.Contains(msg, "HTTP 404") {
		t.Errorf("abort message %q should carry the gateway's reason", msg)
	}
}

func TestMatrixRunnerSortsContextsAscending(t *testing.T) {
	// Checkbox click order (or any API caller's array order) must not decide
	// the measurement sequence: the runner measures tiers low → high, and
	// clones before sorting so the caller's slice stays untouched.
	cfg := MatrixConfig{Contexts: []int{131072, 4096, 32768, 1024}}
	mr := NewMatrixRunner(cfg, nil, "run-test-order")
	want := []int{1024, 4096, 32768, 131072}
	if !slices.Equal(mr.cfg.Contexts, want) {
		t.Fatalf("want runner contexts %v, got %v", want, mr.cfg.Contexts)
	}
	if !slices.Equal(cfg.Contexts, []int{131072, 4096, 32768, 1024}) {
		t.Fatalf("runner mutated caller's contexts: %v", cfg.Contexts)
	}
}

// TestEmitEventGuaranteesResultDelivery pins the delivery policy: ticks and
// previews are lossy under back-pressure, but result events (point/status/…)
// must never be silently dropped — the send blocks until the channel accepts
// them. A dropped "point" would leave the client with an incomplete picture
// of the run, which is exactly what the engine must not do.
func TestEmitEventGuaranteesResultDelivery(t *testing.T) {
	ch := make(chan any, 2)
	mr := &MatrixRunner{eventCh: ch}

	// Fill the channel with ticks; a third tick must be dropped, not block.
	mr.emitEvent(TickEvent{Phase: "decode"})
	mr.emitEvent(TickEvent{Phase: "decode"})
	mr.emitEvent(TickEvent{Phase: "decode"}) // dropped: channel full

	// The result event blocks until a reader drains the channel — prove it
	// eventually arrives by reading from another goroutine.
	emitDone := make(chan struct{})
	go func() {
		defer close(emitDone)
		mr.emitEvent(map[string]any{"type": EventPoint})
	}()

	deadline := time.After(2 * time.Second)
	var gotPoint bool
	for !gotPoint {
		select {
		case evt := <-ch:
			if m, ok := evt.(map[string]any); ok && m["type"] == EventPoint {
				gotPoint = true
			}
		case <-deadline:
			t.Fatal("point event was never delivered — result events must block until accepted")
		}
	}
	<-emitDone
}

// TestEmitEventNilChannelDrops covers the no-consumer case: a runner built
// with a nil channel (tests, or an engine wired without SSE) must drop events
// instead of blocking forever on an unbuffered/nil channel send.
func TestEmitEventNilChannelDrops(t *testing.T) {
	mr := &MatrixRunner{} // eventCh == nil
	done := make(chan struct{})
	go func() {
		defer close(done)
		mr.emitEvent(map[string]any{"type": EventPoint})
		mr.emitEvent(TickEvent{Phase: "decode"})
		mr.emitEvent(map[string]any{"type": "preview"})
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("emitEvent blocked on a nil channel")
	}
}
