package bench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"tokenpulse/internal/models"

	"github.com/youcd/toolkit/log"
)

// ErrUnknownScenario is the sentinel for a scenario id this build cannot run.
// Wrapped rather than formatted directly so callers can test for it with
// errors.Is while still getting the offending ids in the message.
var ErrUnknownScenario = errors.New("unknown scenario")

// MatrixConfig is the engine-side configuration for a benchmark run: the
// persisted/wire configuration (models.Config — what the server stores and
// serves back to clients) plus the API credential.
//
// Embedding keeps the two in lockstep: a new field on models.Config is both
// bindable from POST /api/runs and persisted, with no second declaration to
// forget. Anything leaving the process goes through Public().
type MatrixConfig struct {
	models.Config
	// APIKey authenticates against the gateway. Inbound only — it is never
	// published to clients (see Public) and is redacted before persistence.
	APIKey string `json:"api_key"`
}

// Public returns the credential-free view of the configuration. This is what
// gets published on the SSE "cfg" event and written to logs.
func (c MatrixConfig) Public() models.Config { return c.Config }

// MatrixResult holds the results of a single benchmark run
type MatrixResult struct {
	RunID      string         `json:"run_id"`
	StartedAt  float64        `json:"started_at"`
	FinishedAt float64        `json:"finished_at"`
	Points     []models.Point `json:"points"`
	Stats      map[string]any `json:"stats"`
	Stopped    bool           `json:"stopped"`
	Err        string         `json:"err,omitempty"`
}

// Event types for SSE streaming
const (
	EventCfg     = "cfg"
	EventTick    = "tick"
	EventStatus  = "status"
	EventPoint   = "point"
	EventStopped = "stopped"
	EventError   = "error"
)

// TickEvent represents a real-time measurement tick
type TickEvent struct {
	Type     string  `json:"type"`
	Model    string  `json:"model"`
	Scenario string  `json:"scenario"`
	Ctx      int     `json:"ctx"`
	Conc     int     `json:"conc"`
	Req      int     `json:"req"`
	Phase    string  `json:"phase"` // "prefill", "decode", "done"
	Tokens   int     `json:"tokens"`
	Speed    float64 `json:"speed"`             // tok/s
	TTFT     float64 `json:"ttft_ms,omitempty"` // milliseconds
	Elapsed  float64 `json:"elapsed_ms"`        // milliseconds
	Est      bool    `json:"est,omitempty"`     // Estimated value
}

// MatrixRunner orchestrates the benchmark matrix
type MatrixRunner struct {
	cfg      MatrixConfig
	client   *BenchmarkClient
	detector *AnomalyDetector // per-point anomaly checks (see runPoint)
	results  *MatrixResult
	eventCh  chan<- any // SSE event channel
	stopFlag chan struct{}
	mu       sync.Mutex

	// rttS is the network RTT baseline (seconds) measured once at run start.
	// Written by Run before iterateMatrix starts and only read afterwards,
	// on the same goroutine — no synchronisation needed. 0 means the probe
	// failed: net-caliber figures are left unset rather than computed against
	// a fabricated baseline.
	rttS float64
}

// NewMatrixRunner creates a new matrix runner.
//
// runID is supplied by the caller rather than generated here: the server owns
// run identity (it is the run_id in the database, the SSE subscription path and
// the API response). Generating a second, differently-formatted id inside the
// engine meant a single run produced two ids, so its log lines could not be
// grepped together.
func NewMatrixRunner(cfg MatrixConfig, eventCh chan<- any, runID string) *MatrixRunner {
	client := NewBenchmarkClient(
		cfg.GatewayURL,
		cfg.APIKey,
		time.Duration(cfg.TimeoutS)*time.Second,
	)

	return &MatrixRunner{
		cfg:      cfg,
		client:   client,
		detector: NewAnomalyDetector(),
		results:  &MatrixResult{RunID: runID},
		eventCh:  eventCh,
		stopFlag: make(chan struct{}),
	}
}

// Run executes the benchmark matrix
func (mr *MatrixRunner) Run(ctx context.Context) (*MatrixResult, error) {
	// Initialize run metadata
	mr.results.StartedAt = float64(time.Now().Unix())

	// Emit initial config event. Public() strips the API credential so it never
	// reaches a browser over SSE.
	mr.emitEvent(map[string]any{
		"type":       EventCfg,
		"started_at": mr.results.StartedAt,
		"cfg":        mr.cfg.Public(),
	})

	// Measure the network round-trip baseline (informational only; it is not
	// subtracted from TTFT — client-side TTFT intentionally includes transport).
	rtt := mr.client.MeasureRTT(ctx, 5)

	// The baseline is only informational — it is never subtracted from TTFT —
	// but it is the first thing the engine says about the gateway, so it belongs
	// in the log and not only in the SSE stream. A zero here means the probe
	// never got an answer, which is worth an explicit warning: every TTFT in the
	// run will be inflated by an unknown amount.
	if rtt > 0 {
		mr.rttS = rtt
		log.GetLogger().Infof("run %s: network RTT baseline %.1fms (%d probes)", mr.results.RunID, rtt*1000, 5)
		mr.emitStatus(fmt.Sprintf("网络往返基线 %.0f ms", rtt*1000))
	} else {
		log.GetLogger().Warnf("run %s: network RTT baseline measurement failed — TTFT figures will include unmeasured transport delay", mr.results.RunID)
		mr.emitStatus("网络往返基线测量失败")
	}

	mr.iterateMatrix(ctx)

	mr.results.FinishedAt = float64(time.Now().Unix())
	return mr.results, nil
}

// Stop stops the running matrix
func (mr *MatrixRunner) Stop() {
	select {
	case <-mr.stopFlag:
		// Already stopped
	default:
		close(mr.stopFlag)
	}
}

// Results returns the current results of the matrix runner
func (mr *MatrixRunner) Results() *MatrixResult {
	return mr.results
}

// PlannedPoints returns how many measurement points the configuration will
// produce: the size of the model x scenario x context x concurrency x repeat
// product. The server logs it when a run is accepted (so the operator knows
// what is about to happen) and the runner logs it as a [3/14] progress
// counter, so both need the same number — hence one formula rather than the
// product spelled out twice.
func PlannedPoints(cfg MatrixConfig) int {
	return len(cfg.Models) * len(cfg.Scenarios) * len(cfg.Contexts) * len(cfg.Concurrencies) * cfg.Repeats
}

// fatalPointStreak is how many consecutive all-requests-4xx points trip the
// circuit breaker. One is too eager: a single hiccup (gateway restart, load
// balancer flapping a 400) would kill an otherwise healthy run. Two
// consecutive points — i.e. at least 2×conc identical rejections — is a
// config error (bad model id, revoked key), not weather.
const fatalPointStreak = 2

// pointIsFatal reports whether a failed point's every request was rejected
// with a 4xx status (and at least one request exists). Points that failed for
// other reasons (timeout, empty output, cancelled) return false: those can be
// transient and a later point may succeed, so they never count toward the
// breaker.
func pointIsFatal(p *models.Point) bool {
	if p.AllOK || len(p.Reqs) == 0 {
		return false
	}
	for _, r := range p.Reqs {
		if r == nil || r.HTTPStatus < 400 || r.HTTPStatus >= 500 {
			return false
		}
	}
	return true
}

// fatalBreaker is the circuit breaker's state: how many consecutive points
// were rejected outright by the gateway. A 4xx means the gateway refused the
// request itself — wrong model id, bad auth, malformed payload — so running
// the remaining points can only produce the same failure while burning
// wall-clock time (and possibly quota). 5xx/timeouts/empty-output never
// count: those can be transient and a later point may succeed.
type fatalBreaker struct {
	streak int
}

// observe feeds one completed point to the breaker and returns the abort
// message (and true) once fatalPointStreak consecutive all-4xx points have
// been seen.
func (b *fatalBreaker) observe(p *models.Point) (string, bool) {
	if !pointIsFatal(p) {
		b.streak = 0
		return "", false
	}
	b.streak++
	if b.streak < fatalPointStreak {
		return "", false
	}
	// Deliberately just the status codes, not pointErrors(): the latter carries
	// the gateway's full response body (a whole JSON error document with
	// request_id), which made the toast unreadable. The operator can diagnose
	// from the code — and the per-point logs / detail view keep the full body.
	codes := make([]int, 0, len(p.Reqs))
	seen := map[int]bool{}
	for _, r := range p.Reqs {
		if r != nil && !seen[r.HTTPStatus] {
			seen[r.HTTPStatus] = true
			codes = append(codes, r.HTTPStatus)
		}
	}
	sort.Ints(codes)
	status := fmt.Sprint(codes)
	return fmt.Sprintf(
		"网关连续拒绝请求（HTTP %s），已中止测试 — 请检查模型 ID / API Key / Base URL",
		strings.Trim(status, "[]"),
	), true
}

// iterateMatrix walks the model x scenario x context x concurrency matrix,
// running each point. Labels let any nesting level bail out on stop.
func (mr *MatrixRunner) iterateMatrix(ctx context.Context) {
	// seq/total drive the [3/14] progress prefix. Points run strictly one after
	// another (concurrency is *within* a point), so a plain counter needs no
	// synchronisation.
	total := PlannedPoints(mr.cfg)
	seq := 0

	// Breaker state is local: two concurrent runs must not share one counter.
	var breaker fatalBreaker

	log.GetLogger().Infof("run %s: matrix start — %d point(s) planned across %d model(s) x %d scenario(s) x %d ctx tier(s) x %d concurrency level(s) x %d repeat(s)",
		mr.results.RunID, total, len(mr.cfg.Models), len(mr.cfg.Scenarios), len(mr.cfg.Contexts), len(mr.cfg.Concurrencies), mr.cfg.Repeats)

runMatrix:
	for _, model := range mr.cfg.Models {
		if mr.checkStop() {
			break runMatrix
		}

		for _, scenario := range mr.cfg.Scenarios {
			if mr.checkStop() {
				break runMatrix
			}

			for _, ctxTier := range mr.cfg.Contexts {
				if mr.checkStop() {
					break runMatrix
				}

				for _, conc := range mr.cfg.Concurrencies {
					if mr.checkStop() {
						break runMatrix
					}

					// Run a single point with repetitions
					for rep := range mr.cfg.Repeats {
						seq++
						if mr.runAndRecordPoint(ctx, &breaker, model, scenario, ctxTier, conc, rep, seq, total) {
							break runMatrix
						}
					}
				}
			}
		}
	}
}

// runAndRecordPoint executes one point, logs its outcome, appends it to the
// results and feeds the circuit breaker. Returns true when the breaker
// tripped and the matrix must stop.
func (mr *MatrixRunner) runAndRecordPoint(
	ctx context.Context,
	breaker *fatalBreaker,
	model, scenario string,
	ctxTier, conc, rep, seq, total int,
) bool {
	log.GetLogger().Infof("run %s: [%d/%d] point start %s", mr.results.RunID, seq, total, pointLabel(model, scenario, ctxTier, conc, rep))

	point := mr.runPoint(ctx, model, scenario, ctxTier, conc, rep)

	// Point results are the payload of the whole run: before this the server
	// log recorded that a point *started* and nothing about how it measured,
	// so the numbers existed only in the SSE stream and the database.
	if point.AllOK {
		log.GetLogger().Infof("run %s: [%d/%d] point ok %s — prompt=%d tok, ttft=%.0fms, prefill=%.1f tok/s, decode=%.1f tok/s, out=%d tok, total=%.0fms",
			mr.results.RunID, seq, total, pointLabel(model, scenario, ctxTier, conc, rep),
			point.PromptTokens, point.TTFTS, point.PrefillTokS, point.DecodeTokS, outTokens(point), point.TotalS)
	} else {
		log.GetLogger().Warnf("run %s: [%d/%d] point FAILED %s — %s",
			mr.results.RunID, seq, total, pointLabel(model, scenario, ctxTier, conc, rep), pointErrors(point))
	}

	mr.mu.Lock()
	mr.results.Points = append(mr.results.Points, *point)
	mr.mu.Unlock()

	// Circuit breaker: stop the run when the gateway keeps rejecting requests
	// outright. Without it a wrong model id turns into a full-matrix wait for
	// 0% success.
	if msg, tripped := breaker.observe(point); tripped {
		mr.results.Err = msg
		log.GetLogger().Errorf("run %s: circuit breaker tripped: %s", mr.results.RunID, msg)
		mr.emitEvent(map[string]any{"type": EventError, "msg": msg})
		return true
	}
	return false
}

// checkStop reports whether the runner has been stopped, marking the result
// and emitting the stopped event exactly once.
func (mr *MatrixRunner) checkStop() bool {
	select {
	case <-mr.stopFlag:
		if !mr.results.Stopped {
			mr.results.Stopped = true
			mr.emitEvent(map[string]any{"type": EventStopped})
		}
		return true
	default:
		return false
	}
}

// previewReserve is the number of event-channel slots kept free for result-level
// events (point/finished/...). Preview events are emitted per token now, so they
// must never crowd results out of the shared channel.
const previewReserve = 20

// emitEvent sends an event to the SSE channel. Preview events are dropped once
// the channel is crowded (leaving previewReserve slots for result events);
// all other events keep the previous non-blocking behavior.
func (mr *MatrixRunner) emitEvent(event any) {
	if evt, ok := event.(map[string]any); ok {
		if evt["type"] == "preview" && len(mr.eventCh) >= cap(mr.eventCh)-previewReserve {
			return // drop preview when the channel is crowded
		}
	}
	select {
	case mr.eventCh <- event:
	default:
		// Channel full or closed, drop event
	}
}

// emitStatus sends a status message event
func (mr *MatrixRunner) emitStatus(msg string) {
	mr.emitEvent(map[string]any{
		"type": EventStatus,
		"msg":  msg,
	})
}

// emitTick sends a tick event
func (mr *MatrixRunner) emitTick(tick TickEvent) {
	mr.emitEvent(tick)
}

// MarshalJSON for MatrixResult
func (mr *MatrixResult) MarshalJSON() ([]byte, error) {
	b, err := json.Marshal(struct {
		RunID      string         `json:"run_id"`
		StartedAt  float64        `json:"started_at"`
		FinishedAt float64        `json:"finished_at"`
		Points     []models.Point `json:"points"`
		Stats      map[string]any `json:"stats"`
		Stopped    bool           `json:"stopped"`
		Err        string         `json:"err,omitempty"`
	}{
		RunID:      mr.RunID,
		StartedAt:  mr.StartedAt,
		FinishedAt: mr.FinishedAt,
		Points:     mr.Points,
		Stats:      mr.Stats,
		Stopped:    mr.Stopped,
		Err:        mr.Err,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal matrix result: %w", err)
	}
	return b, nil
}
