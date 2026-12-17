package bench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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
	// CtxScale optionally scales a tier's filler chars (key "scenario:tier")
	// for user-initiated corrected re-measurement of deviating tiers; absent
	// or 1 means no correction.
	CtxScale map[string]float64 `json:"ctx_scale,omitempty"`
	// CtxChars overrides a tier's filler chars absolutely (key "scenario:tier")
	// when the tier's own build history predicts a char count; it wins over
	// CtxScale and over ledger sizing for that tier.
	CtxChars map[string]int `json:"ctx_chars,omitempty"`
	// RecheckOf names the run this run re-measures for: on completion its
	// results merge into that run's rows in place (server side), while this
	// run stays hidden from the run list as an audit source.
	RecheckOf *RecheckMeta `json:"recheck_of,omitempty"`
	// Density persists the cross-run density ledger (SQLite in production);
	// nil disables ledger construction entirely. Set programmatically, never
	// serialized into stored configs.
	Density DensityStore `json:"-"`
	// ArtifactDir is the forensic-artifact root (the server's data dir): every
	// request's wire body and assembled response persist under it (see
	// payload_store.go). Empty disables persistence. Set programmatically by
	// the server at run start, never serialized into stored configs.
	ArtifactDir string `json:"-"`
}

// RecheckMeta is the merge contract for an in-place re-measure: the source
// run id plus the (scenario, ctx) tiers whose results replace the source rows.
type RecheckMeta struct {
	RunID   string          `json:"run_id"`
	Targets []RecheckTarget `json:"targets"`
}

// RecheckTarget names one merged tier
type RecheckTarget struct {
	Scenario string `json:"scenario"`
	Ctx      int    `json:"ctx"`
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

	// cancel aborts the run's derived context: Stop() calls it so in-flight
	// HTTP streams die immediately instead of running to completion at a
	// point boundary. Guarded by mu because Stop() runs on the server's
	// request goroutine while Run() sets it on the matrix goroutine.
	cancel context.CancelFunc

	// stopOnce guards the stopFlag close so concurrent Stop callers (two
	// stop presses, or a stop racing the shutdown drain) cannot double-close
	// the channel and panic. The server lock no longer serialises stops.
	stopOnce sync.Once

	// rttS is the network RTT baseline (seconds) measured once at run start.
	// Written by Run before iterateMatrix starts and only read afterwards,
	// on the same goroutine — no synchronisation needed. 0 means the probe
	// failed: net-caliber figures are left unset rather than computed against
	// a fabricated baseline.
	rttS float64

	// maxCtx is the deployment cap (tokens) discovered from a gateway
	// context-length error; 0 until detected. Drives planCtxEdge so later
	// points are planned against the real cap instead of failing on 400s.
	maxCtx int

	// corpus holds real corpus documents per scenario (nil when no corpus
	// directory is configured). Loaded once in Run before iterateMatrix.
	corpus map[string][]string
	// calibs is the runtime chars-per-token ledger per scenario, learned from
	// measured prompt_tokens as points complete (LLM-SPEED ADR-0005). Written
	// only on the iterateMatrix goroutine, read there too — no synchronisation.
	calibs map[string]*cptCalib
	// dens is the cross-run persisted density ledger (piecewise anchors per
	// tokenizer caliber); nil when no store is configured.
	dens *DensityLedger
	// contFlagsLocked is set by probeContinuationFlags when the gateway rejects
	// the continuation params, keyed by model: gateways and models differ in
	// param support, so one model's rejection must not lock another's. Written
	// before iterateMatrix starts and read afterwards on request goroutines —
	// no synchronisation needed. A nil map reads as false (no lock).
	contFlagsLocked map[string]bool
	// thinkingLocked mirrors contFlagsLocked for the thinking params.
	thinkingLocked map[string]bool
}

// NewMatrixRunner creates a new matrix runner.
//
// runID is supplied by the caller rather than generated here: the server owns
// run identity (it is the run_id in the database, the SSE subscription path and
// the API response). Generating a second, differently-formatted id inside the
// engine meant a single run produced two ids, so its log lines could not be
// grepped together.
func NewMatrixRunner(cfg MatrixConfig, eventCh chan<- any, runID string) *MatrixRunner {
	// Context tiers always measure low → high. Checkbox click order (frontend)
	// or any API caller's array order must not decide the sequence: tier order
	// is a measurement property (density ledger, cache warmth), not an input
	// property. Sorted on the runner's own copy of cfg.
	// Clone first: sort.Slice mutates the shared backing array, which would
	// silently reorder the caller's slice (and whatever it persists) too.
	cfg.Contexts = append([]int(nil), cfg.Contexts...)
	slices.Sort(cfg.Contexts)

	client := NewBenchmarkClient(
		cfg.GatewayURL,
		cfg.APIKey,
		time.Duration(cfg.TimeoutS)*time.Second,
	)
	client.SetArtifactStore(cfg.ArtifactDir, runID)

	return &MatrixRunner{
		cfg:      cfg,
		client:   client,
		detector: NewAnomalyDetector(),
		results:  &MatrixResult{RunID: runID},
		eventCh:  eventCh,
		stopFlag: make(chan struct{}),
		calibs:   map[string]*cptCalib{},
		dens:     NewDensityLedger(cfg.Density),
	}
}

// Run executes the benchmark matrix
func (mr *MatrixRunner) Run(ctx context.Context) (*MatrixResult, error) {
	// Derive a cancellable context: Stop() cancels it so in-flight request
	// streams abort immediately instead of waiting for the point boundary.
	ctx, cancel := context.WithCancel(ctx)
	mr.mu.Lock()
	mr.cancel = cancel
	mr.mu.Unlock()
	defer cancel()

	// Initialize run metadata (under mu: the HTTP detail endpoint snapshots
	// the result via Results() while the run is live).
	mr.mu.Lock()
	mr.results.StartedAt = float64(time.Now().Unix())
	mr.mu.Unlock()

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

	// Real-corpus material (optional): per-scenario documents used to pad
	// prompts instead of repeating the synthetic filler stream.
	mr.corpus = loadCorpusMap(mr.cfg.CorpusDir)
	if mr.corpus != nil {
		src := "内置语料"
		if mr.cfg.CorpusDir != "" {
			src = "外部语料"
		}
		mr.emitStatus(fmt.Sprintf("已加载%s：%d 个场景", src, len(mr.corpus)))
	}

	// Echo mode relies on true-continuation params. Probe once: gateways
	// that 400 on them (Qwen4 native encoding) lock off for the whole run
	// instead of failing every point.
	if mr.cfg.ReplyMode == "echo" {
		mr.probeContinuationFlags(ctx)
	}
	if mr.cfg.Thinking == "enabled" || mr.cfg.Thinking == "disabled" {
		mr.probeThinkingParam(ctx)
	}

	// Pre-matrix density probe (LLM-SPEED ADR-0005): one short, low-output
	// request per (model, scenario) while the ledger is still empty — it
	// doubles as server warm-up and seeds the chars-per-token ledger, so the
	// first measured point is already built on the calibrated coefficient.
	// Runs for EVERY thinking mode: density calibration is independent of the
	// thinking params, and gating it behind them meant thinking=auto runs fell
	// back to the scenario prior (a guess) for their first point instead of a
	// measured density.
	for _, model := range mr.cfg.Models {
		for _, scenario := range mr.cfg.Scenarios {
			if _, ok := mr.calibs[scenario]; ok {
				continue
			}
			mr.probeDensity(ctx, model, scenario)
		}
	}

	mr.iterateMatrix(ctx)

	// Drain the async forensic-artifact writes so every blob is on disk before
	// the run settles: the detail view's download links resolve immediately,
	// and the persisted request rows reference files that exist.
	mr.client.FlushArtifacts()

	mr.mu.Lock()
	mr.results.FinishedAt = float64(time.Now().Unix())
	mr.mu.Unlock()
	return mr.results, nil
}

// Stop stops the running matrix: closes the stop flag (boundary check) AND
// cancels the derived context so any in-flight request stream aborts at once.
// Without the cancel, a stop pressed mid-point leaves the gateway generating
// until the point finishes — minutes at large contexts — which reads as "the
// button did nothing".
func (mr *MatrixRunner) Stop() {
	mr.stopOnce.Do(func() {
		close(mr.stopFlag)
	})
	mr.mu.Lock()
	cancel := mr.cancel
	mr.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Results returns a consistent SNAPSHOT of the current results. The HTTP
// detail endpoint polls this while the matrix goroutine is still appending
// points (handleGetRun for a running run), so handing out mr.results directly
// would race the appends. The struct is copied and the Points slice cloned;
// individual points are immutable once appended (their Reqs are final before
// the append), so the clone is shallow.
func (mr *MatrixRunner) Results() *MatrixResult {
	mr.mu.Lock()
	defer mr.mu.Unlock()
	snap := *mr.results
	snap.Points = slices.Clone(mr.results.Points)
	return &snap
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
