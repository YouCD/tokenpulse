package bench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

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
	// contFlagsLocked is set by probeContinuationFlags when the gateway
	// rejects the continuation params; written before iterateMatrix starts
	// and read afterwards on request goroutines — no synchronisation needed.
	contFlagsLocked bool
	// thinkingLocked mirrors contFlagsLocked for the thinking params.
	thinkingLocked bool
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
	sort.Slice(cfg.Contexts, func(i, j int) bool { return cfg.Contexts[i] < cfg.Contexts[j] })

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

		// Pre-matrix density probe (LLM-SPEED ADR-0005): one short, low-output
		// request per (model, scenario) while the ledger is still empty — it
		// doubles as server warm-up and seeds the chars-per-token ledger, so the
		// first measured point is already built on the calibrated coefficient.
		for _, model := range mr.cfg.Models {
			for _, scenario := range mr.cfg.Scenarios {
				if _, ok := mr.calibs[scenario]; ok {
					continue
				}
				mr.probeDensity(ctx, model, scenario)
			}
		}
	}

	mr.iterateMatrix(ctx)

	mr.results.FinishedAt = float64(time.Now().Unix())
	return mr.results, nil
}

// cptCalib is the runtime chars-per-token ledger for one scenario: observed
// density (measured prompt chars ÷ server prompt_tokens) blended as a weighted
// moving average whose cumulative weight is capped, so the estimate stays
// adaptive to density shifts further down the corpus stream (LLM-SPEED
// ADR-0005 / cpt_calib).
type cptCalib struct {
	val float64 // blended chars-per-token; 0 means "not yet learned"
	w   float64 // cumulative char weight
	src string  // provenance of val: "probe" / "run" / ""

	// Nested-prefix accounting (LLM-SPEED ADR-0005 root fix): the corpus
	// stream is deterministically nested, so the latest accepted observation
	// anchors (chars, tokens) and tiers beyond it are built as known prefix +
	// increment × marginal density — deviation stops scaling with tier size.
	anchorChars  int     // measured chars of the latest accepted observation
	anchorTokens int     // server prompt_tokens at that observation
	marg         float64 // marginal chars/token of increment segments; 0 = none
	margW        float64 // cumulative weight of the marginal blend
}

const (
	// cptCalibMinChars skips observations whose prompt is too small for the
	// chat-template overhead to be negligible (LLM-SPEED: the 0K tier once
	// skewed the 4K construction by 20%+).
	cptCalibMinChars = 2000
	// cptCalibWeightCap caps the blended weight so recent observations keep
	// influence when corpus density drifts.
	cptCalibWeightCap = 65536.0
)

// cptFor returns the chars-per-token to size a tier's filler with: the
// calibrated density once learned, else the scenario prior.
func (mr *MatrixRunner) cptFor(scenario string) float64 {
	v, _ := mr.cptAndSrc(scenario)
	return v
}

// cptSizing is everything buildMessages needs to size a tier's filler.
type cptSizing struct {
	cpt          float64 // overall blended density (fallback path)
	anchorChars  int     // nested-prefix anchor: measured chars
	anchorTokens int     // nested-prefix anchor: measured server tokens
	marg         float64 // marginal chars/token of increment segments; 0 = none
	interp       int     // piecewise ledger filler chars covering the tier; 0 = none
}

// sizing returns the filler-sizing coefficients for a scenario: the overall
// density plus the nested-prefix anchor and marginal density once the ledger
// has learned them (LLM-SPEED ADR-0005).
func (mr *MatrixRunner) sizing(model, scenario string, target int) cptSizing {
	s := cptSizing{cpt: mr.cptFor(scenario)}
	if c, ok := mr.calibs[scenario]; ok && c.anchorTokens > 0 && c.marg > 0 {
		s.anchorChars, s.anchorTokens, s.marg = c.anchorChars, c.anchorTokens, c.marg
	}
	// Cross-run persisted ledger: piecewise anchors bracket the tier and
	// describe their own segment, superseding the in-run estimates.
	if mr.dens != nil {
		if n, ok := mr.dens.needChars(model, scenario, mr.corpus[scenario], target, s.cpt); ok {
			s.interp = n
		}
	}
	return s
}

// cptAndSrc returns the sizing coefficient together with its provenance:
// "probe" when the ledger was seeded by the pre-matrix probe, "run" when a
// measured point moved it, "prior" when nothing has been learned yet.
func (mr *MatrixRunner) cptAndSrc(scenario string) (float64, string) {
	if c, ok := mr.calibs[scenario]; ok && c.val > 0 {
		src := c.src
		if src == "" {
			src = "run"
		}
		return c.val, src
	}
	if sc, ok := scenarioDefs[scenario]; ok && sc.InCpt > 0 {
		return sc.InCpt, "prior"
	}
	return 4.0, "prior"
}

// observeCpt folds one measured point into the scenario ledger and reports
// sizeable drifts on the status channel.
func (mr *MatrixRunner) observeCpt(model, scenario string, chars, fillerChars, promptTokens, tier int) {
	if chars < cptCalibMinChars || promptTokens <= 0 {
		return
	}
	obs := float64(chars) / float64(promptTokens)
	// Density clamp (LLM-SPEED): readings outside 0.3~20 chars/token are
	// malformed (wrong tokenizer, truncated prompt) and must not steer sizing.
	if obs < 0.3 || obs > 20 {
		return
	}
	c := mr.calibs[scenario]
	if c == nil {
		c = &cptCalib{}
		mr.calibs[scenario] = c
	}
	w := c.w
	if w > cptCalibWeightCap {
		w = cptCalibWeightCap
	}
	old := c.val
	if old <= 0 {
		c.val = obs
	} else {
		c.val = (old*w + obs*float64(chars)) / (w + float64(chars))
	}
	c.w = w + float64(chars)
	c.src = "run"

	// Nested-prefix marginal accounting: the increment segment between this
	// observation and the anchor is observed as Δchars / Δtokens — the prefix's
	// template/instruction overhead cancels in the difference. Folded into a
	// char-weighted WMA under the same cap; readings outside 0.3~20 are
	// malformed (truncated prompt, wrong tokenizer) and ignored.
	if c.anchorTokens > 0 && chars > c.anchorChars && promptTokens > c.anchorTokens {
		mChars := float64(chars - c.anchorChars)
		mObs := mChars / float64(promptTokens-c.anchorTokens)
		if mObs >= 0.3 && mObs <= 20 {
			mw := c.margW
			if mw > cptCalibWeightCap {
				mw = cptCalibWeightCap
			}
			if c.marg <= 0 {
				c.marg = mObs
			} else {
				c.marg = (c.marg*mw + mObs*mChars) / (mw + mChars)
			}
			c.margW = mw + mChars
		}
	}
	c.anchorChars, c.anchorTokens = chars, promptTokens

	// Fold the observation into the cross-run persisted ledger (piecewise
	// anchors per tokenizer caliber); the in-run cache above stays as the
	// same-run fallback while the ledger warms up.
	if mr.dens != nil {
		mr.dens.note(model, scenario, mr.corpus[scenario], fillerChars, promptTokens, tier, mr.cfg.GatewayURL)
	}

	if old > 0 && math.Abs(c.val-old)/old > 0.02 {
		mr.emitStatus(fmt.Sprintf("%s 输入系数按实测校准为 %.2f 字符/token",
			scenario, c.val))
	}
}

// probeCtxTokens / probeMaxTokens size the pre-matrix density probe: short
// enough to be cheap, long enough to pass the ledger's 2000-char gate
// (2048 × prior: creative ≈3.1k chars, code ≈8k).
const (
	probeCtxTokens = 2048
	probeMaxTokens = 64
)

// probeDensity sends one short, low-output request for a (model, scenario)
// whose density ledger is still empty. The reading seeds the ledger (and
// warms the server) so the first measured point is built on the calibrated
// chars-per-token instead of the scenario prior. Failures are logged and
// leave the prior in charge.
func (mr *MatrixRunner) probeDensity(ctx context.Context, model, scenario string) {
	sc, ok := scenarioDefs[scenario]
	if !ok {
		return
	}
	prior := sc.InCpt
	if prior <= 0 {
		prior = 4.0
	}
	msgs, probeNeed := buildMessages(scenario, probeCtxTokens, "bench-probe", mr.cfg.ReplyMode,
		mr.corpus[scenario], cptSizing{cpt: prior}, probeMaxTokens, 1)
	chars := 0
	for _, m := range msgs {
		chars += utf8.RuneCountInString(m.Content)
	}
	res, err := mr.client.One(ctx, RequestParams{
		Model:     model,
		Messages:  msgs,
		MaxTokens: probeMaxTokens,
		Scenario:  scenario,
		Ctx:       probeCtxTokens,
		Prime:     true,
		Quiet:     true,
	})
	if err != nil || res == nil || res.Err != "" || res.PromptTokens <= 0 {
		log.GetLogger().Warnf("run %s: density probe %s/%s failed (%v), keeping scenario prior",
			mr.results.RunID, model, scenario, err)
		return
	}
	mr.observeCpt(model, scenario, chars, probeNeed, res.PromptTokens, 0)
	if c, ok := mr.calibs[scenario]; ok {
		c.src = "probe"
	}
	if c, ok := mr.calibs[scenario]; ok && c.val > 0 {
		mr.emitStatus(fmt.Sprintf("%s/%s 探测完成（兼服务端预热），输入系数校准为 %.2f 字符/token",
			model, scenario, c.val))
	}
}

// calibSnapshot freezes a scenario's ledger entry so the repeats of one point
// construct byte-identical prompts (LLM-SPEED _calib_snapshot).
func (mr *MatrixRunner) calibSnapshot(scenario string) (float64, float64) {
	if c, ok := mr.calibs[scenario]; ok {
		return c.val, c.w
	}
	return 0, 0
}

// calibRestore rewinds the ledger to a snapshot; a (0,0) snapshot removes the
// entry so the next cptFor falls back to the scenario prior.
func (mr *MatrixRunner) calibRestore(scenario string, val, w float64) {
	if val <= 0 {
		delete(mr.calibs, scenario)
		return
	}
	mr.calibs[scenario] = &cptCalib{val: val, w: w}
}

// probeContinuationFlags checks once whether the gateway accepts the echo-mode
// continuation params; on HTTP 400 the flags are locked off so the rest of the
// run falls back to the closed-turn prefill form (what LLM-SPEED effectively
// measures on such gateways).
func (mr *MatrixRunner) probeContinuationFlags(ctx context.Context) {
	if len(mr.cfg.Models) == 0 {
		return
	}
	res, _ := mr.client.One(ctx, RequestParams{
		Model:     mr.cfg.Models[0],
		Messages:  []Message{{Role: "user", Content: "ping"}},
		MaxTokens: 1,
		ReplyMode: "echo",
		Quiet:     true,
	})
	if res != nil && res.HTTPStatus == 400 {
		mr.contFlagsLocked = true
		log.GetLogger().Warnf("run %s: gateway rejected continuation params (HTTP 400) — echo falls back to closed-turn prefill", mr.results.RunID)
		mr.emitStatus("网关不支持续写参数，echo 回退闭合轮次预填")
	}
}

// probeThinkingParam checks once whether the gateway accepts the thinking
// control params; on HTTP 400 they are locked off so runs degrade to the
// server default (thinking auto) instead of failing every point.
func (mr *MatrixRunner) probeThinkingParam(ctx context.Context) {
	if len(mr.cfg.Models) == 0 {
		return
	}
	res, _ := mr.client.One(ctx, RequestParams{
		Model:     mr.cfg.Models[0],
		Messages:  []Message{{Role: "user", Content: "ping"}},
		MaxTokens: 1,
		Thinking:  mr.cfg.Thinking,
		Quiet:     true,
	})
	if res != nil && res.HTTPStatus == 400 {
		mr.thinkingLocked = true
		log.GetLogger().Warnf("run %s: gateway rejected thinking params (HTTP 400) — thinking falls back to server default", mr.results.RunID)
		mr.emitStatus("网关不支持思考参数，回退服务端默认")
	}
}

// Stop stops the running matrix: closes the stop flag (boundary check) AND
// cancels the derived context so any in-flight request stream aborts at once.
// Without the cancel, a stop pressed mid-point leaves the gateway generating
// until the point finishes — minutes at large contexts — which reads as "the
// button did nothing".
func (mr *MatrixRunner) Stop() {
	select {
	case <-mr.stopFlag:
		// Already stopped
	default:
		close(mr.stopFlag)
	}
	mr.mu.Lock()
	cancel := mr.cancel
	mr.mu.Unlock()
	if cancel != nil {
		cancel()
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

					// Run a single point with repetitions. The density ledger is
					// frozen across the repeats (LLM-SPEED): rep>0 rewinds to the
					// pre-point snapshot so every repeat constructs byte-identical
					// prompts; the loop leaves the last repeat's observation in
					// place, which advances the next tier's construction.
					snapVal, snapW := mr.calibSnapshot(scenario)
					for rep := range mr.cfg.Repeats {
						if rep > 0 {
							mr.calibRestore(scenario, snapVal, snapW)
						}
						seq++
						if mr.runAndRecordPoint(ctx, &breaker, model, scenario, ctxTier, conc, rep, seq, total) {
							break runMatrix
						}
					}
				}
			}
		}
	}

	// Final boundary check: a stop pressed mid-point aborts the in-flight
	// request, and when no point is left the loops exhaust without passing
	// another boundary check — without this the stopped flag never sets, the
	// 'stopped' SSE event never fires, and the run persists as 'completed'.
	mr.checkStop()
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

	// Deployment-cap awareness (LLM-SPEED _plan_ctx_edge / CTX_HEADROOM): once
	// the cap is known, plan the point against it — exact fit, edge trim, or
	// skip the tier when even a zero-input point cannot fit.
	if mr.maxCtx > 0 {
		if mode, eff, _ := planCtxEdge(ctxTier, mr.cfg.MaxTokens, mr.maxCtx); mode != "ok" {
			if mode == "skip" {
				log.GetLogger().Warnf("run %s: [%d/%d] point skipped %s — exceeds deployment cap %d tok",
					mr.results.RunID, seq, total, pointLabel(model, scenario, ctxTier, conc, rep), mr.maxCtx)
				return false
			}
			ctxTier = eff
		}
	}

	point := mr.runPoint(ctx, model, scenario, ctxTier, conc, rep)

	// Reactive cap detection: a context-length 400 reveals max_model_len
	// mid-run; re-plan the same point once against the discovered cap.
	if !point.AllOK {
		if cap := parseMaxCtx(pointErrors(point)); cap > 0 {
			mr.maxCtx = cap
			log.GetLogger().Infof("run %s: deployment cap detected as %d tok", mr.results.RunID, cap)
			if mode, eff, _ := planCtxEdge(ctxTier, mr.cfg.MaxTokens, cap); mode == "edge" {
				point = mr.runPoint(ctx, model, scenario, eff, conc, rep)
			}
		}
	}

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
