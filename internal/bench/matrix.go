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
	results  *MatrixResult
	eventCh  chan<- any // SSE event channel
	stopFlag chan struct{}
	mu       sync.Mutex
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

// pointLabel renders a point's coordinates the way every log line names one:
// model/scenario/ctx/conc/rep. Context tiers are powers of two, so the /1024
// is exact for anything the UI can select.
func pointLabel(model, scenario string, ctxTier, conc, rep int) string {
	return fmt.Sprintf("%s/%s/%dK/conc%d/rep%d", model, scenario, ctxTier/1024, conc, rep)
}

// outTokens sums the output tokens across a point's requests.
func outTokens(p *models.Point) int {
	n := 0
	for _, r := range p.Reqs {
		if r != nil {
			n += r.OutTokens
		}
	}
	return n
}

// pointErrors collects the per-request failure reasons of a point. A point is
// only "not ok" because some request failed, and the reason lives on that
// request — without this the log would say "FAILED" and nothing else, which is
// the one thing an operator cannot act on.
func pointErrors(p *models.Point) string {
	var msgs []string
	for i, r := range p.Reqs {
		switch {
		case r == nil:
			msgs = append(msgs, fmt.Sprintf("req%d: no result returned", i))
		case r.Err != "":
			msgs = append(msgs, fmt.Sprintf("req%d: %s", r.ReqI, r.Err))
		}
	}
	if len(msgs) == 0 {
		if p.Err != "" {
			return p.Err
		}
		return "point marked not-ok without a per-request reason"
	}
	return strings.Join(msgs, "; ")
}

// iterateMatrix walks the model x scenario x context x concurrency matrix,
// running each point. Labels let any nesting level bail out on stop.
func (mr *MatrixRunner) iterateMatrix(ctx context.Context) {
	// seq/total drive the [3/14] progress prefix. Points run strictly one after
	// another (concurrency is *within* a point), so a plain counter needs no
	// synchronisation.
	total := PlannedPoints(mr.cfg)
	seq := 0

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
						log.GetLogger().Infof("run %s: [%d/%d] point start %s", mr.results.RunID, seq, total, pointLabel(model, scenario, ctxTier, conc, rep))

						point := mr.runPoint(ctx, model, scenario, ctxTier, conc, rep)

						// Point results are the payload of the whole run: before this
						// the server log recorded that a point *started* and nothing
						// about how it measured, so the numbers existed only in the
						// SSE stream and the database.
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
					}
				}
			}
		}
	}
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

// runPoint executes a single benchmark point (model/scenario/ctx/conc/rep).
// Logging of start and result lives in iterateMatrix, which owns the progress
// counter this needs.
func (mr *MatrixRunner) runPoint(ctx context.Context, model, scenario string, ctxTier, conc, rep int) *models.Point {
	// Build messages for all concurrent requests
	msgsList := make([][]Message, conc)
	for i := range conc {
		// Generate unique nonce per request for cache busting
		nonce := fmt.Sprintf("%d-%d-%d", time.Now().UnixNano(), i, rep)
		msgs := buildMessages(scenario, ctxTier, nonce, mr.cfg.ReplyMode)
		msgsList[i] = msgs
	}

	// Execute all concurrent requests in parallel
	var wg sync.WaitGroup
	results := make([]*RequestResult, conc)

	startTime := time.Now()

	for i := range conc {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			params := RequestParams{
				Model:       model,
				Messages:    msgsList[idx],
				MaxTokens:   mr.cfg.MaxTokens,
				Temperature: mr.cfg.Temperature,
				Scenario:    scenario,
				Ctx:         ctxTier,
				Conc:        conc,
				ReqI:        idx,
				Rep:         rep,
				OnPreview: func(preview string) {
					mr.emitEvent(map[string]any{
						"type":     "preview",
						"model":    model,
						"scenario": scenario,
						"ctx":      ctxTier,
						"conc":     conc,
						"req":      idx,
						"preview":  preview,
					})
				},
				// Emit a tick the moment the first token arrives so the live TTFT
				// tile updates immediately, instead of waiting for the whole
				// request to finish (the completion tick below).
				OnFirstToken: func(ttftMs float64) {
					mr.emitTick(TickEvent{
						Type:     EventTick,
						Model:    model,
						Scenario: scenario,
						Ctx:      ctxTier,
						Conc:     conc,
						Req:      idx,
						Phase:    "first_token",
						TTFT:     ttftMs,
						Elapsed:  time.Since(startTime).Seconds() * 1000,
					})
				},
			}
			result, err := mr.client.One(ctx, params)
			results[idx] = result
			_ = err // the failure detail travels in result.Err, which drives AllOK

			// Emit tick events for real-time monitoring
			if result != nil && result.TTFT > 0 {
				mr.emitTick(TickEvent{
					Type:     EventTick,
					Model:    model,
					Scenario: scenario,
					Ctx:      ctxTier,
					Conc:     conc,
					Req:      idx,
					Phase:    "decode",
					Tokens:   result.OutTokens,
					Speed:    result.DecodeSpeed,
					TTFT:     result.TTFT,
					Elapsed:  time.Since(startTime).Seconds() * 1000, // milliseconds
				})
			}
		}(i)
	}

	wg.Wait()

	// Aggregate results. The client already produces []*models.RequestResult
	// (bench.RequestResult is an alias), so no per-field copying is needed.
	reqResults := results

	point := &models.Point{
		Model:    model,
		Scenario: scenario,
		Ctx:      ctxTier,
		Conc:     conc,
		Rep:      rep,
		AllOK:    true,
		Reqs:     reqResults,
	}

	// Calculate point-level metrics (sum/sum for decode speed)
	var totalOutTokens, totalDecodeWindow float64
	var promptTokensSum float64
	var ttftMax float64
	var ttftCount int
	var minStart, maxLast float64

	for _, r := range results {
		if r == nil || r.Err != "" {
			point.AllOK = false
			continue
		}
		// Wall-clock span of the whole point (abs times are Unix seconds)
		if r.StartAbs > 0 && r.LastAbs > 0 {
			if minStart == 0 || r.StartAbs < minStart {
				minStart = r.StartAbs
			}
			if r.LastAbs > maxLast {
				maxLast = r.LastAbs
			}
		}
		totalOutTokens += float64(r.OutTokens)
		totalDecodeWindow += r.DecodeWindow
		promptTokensSum += float64(r.PromptTokens)
		if r.TTFT > ttftMax {
			ttftMax = r.TTFT
		}
		if r.TTFT > 0 {
			ttftCount++
		}
	}

	if totalDecodeWindow > 0 {
		point.DecodeTokS = totalOutTokens / (totalDecodeWindow / 1000)
	}

	if ttftCount > 0 {
		point.TTFTS = ttftMax
		point.PromptTokens = int(promptTokensSum / float64(ttftCount))
		if point.PromptTokens > 0 {
			point.PrefillTokS = float64(point.PromptTokens) / (point.TTFTS / 1000)
		}
	}

	if minStart > 0 && maxLast > minStart {
		point.TotalS = (maxLast - minStart) * 1000
	}

	// Emit point completion event
	mr.emitEvent(map[string]any{
		"type":  EventPoint,
		"point": point,
	})

	return point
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

// scenarioDef is one benchmark scenario: the system prompt, the task
// instruction, and the filler used to pad the prompt up to a context tier.
type scenarioDef struct {
	System      string
	Instruction string
	Filler      string
}

// scenarioDefs is the single source of truth for which scenarios exist.
//
// It is a package-level variable rather than a map literal rebuilt inside
// buildMessages on every call, because the *set of legal ids* has to be
// observable from outside the function. While it was buried in the builder the
// server could only check that the slice was non-empty, so an unrecognised id
// reached the engine and buildMessages silently swapped it for "creative" —
// the run completed and reported creative-writing numbers under a code label.
var scenarioDefs = map[string]scenarioDef{
	"creative": {
		System:      "你是一位专业的创意写作助手，根据参考材料进行创作。",
		Instruction: "请根据参考材料写一个短篇故事。",
		Filler:      "暮色四合，远山在雾霭中只剩下淡淡的轮廓。旅人沿着溪谷独行，鞋底踩过松针与碎石，发出细碎的声响。",
	},
	"code": {
		System:      "你是一位资深的软件工程师，根据参考材料完成编码任务。",
		Instruction: "请根据参考材料实现一个函数。",
		Filler:      "def calculate_average(numbers):\n    \"\"\"Calculate the average of a list of numbers.\"\"\"\n    if not numbers:\n        return 0\n    return sum(numbers) / len(numbers)\n",
	},
}

// IsScenario reports whether id is a scenario this build can actually run.
func IsScenario(id string) bool {
	_, ok := scenarioDefs[id]
	return ok
}

// ScenarioIDs returns the known scenario ids in a stable order, for error
// messages and for anything that needs to enumerate them.
func ScenarioIDs() []string {
	ids := make([]string, 0, len(scenarioDefs))
	for id := range scenarioDefs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// ValidateScenarios rejects a scenario list containing anything this build does
// not know.
//
// The check has to be loud because buildMessages falls back to "creative" for
// an unknown id: without it a run asked for e.g. "codding" would complete
// happily and publish creative-writing measurements under a code label.
func ValidateScenarios(ids []string) error {
	var bad []string
	for _, id := range ids {
		if !IsScenario(id) {
			bad = append(bad, fmt.Sprintf("%q", id))
		}
	}
	if len(bad) == 0 {
		return nil
	}
	return fmt.Errorf("%w: %s (known scenarios: %s)",
		ErrUnknownScenario, strings.Join(bad, ", "), strings.Join(ScenarioIDs(), ", "))
}

// buildMessages constructs the prompt messages for a benchmark request
func buildMessages(scenario string, targetTokens int, nonce, replyMode string) []Message {
	sc, ok := scenarioDefs[scenario]
	if !ok {
		// Unreachable through the API: handleStartRun rejects unknown ids via
		// ValidateScenarios before a runner is built. Kept as a last-resort
		// guard for direct/internal callers, which would otherwise index a
		// nil-able zero value and send an empty prompt.
		sc = scenarioDefs["creative"]
	}

	// Build the user message with filler and instruction
	head := fmt.Sprintf("参考材料（编号 %s）：\n", nonce)

	// Estimate filler length based on target tokens (~4 chars per token)
	needChars := targetTokens*4 - len(head) - len(sc.Instruction) - 20
	if needChars < 0 {
		needChars = 100
	}

	// Repeat filler to reach target length
	filler := sc.Filler
	for len(filler) < needChars {
		filler += sc.Filler
	}
	filler = filler[:needChars]

	userMsg := fmt.Sprintf("%s%s\n\n任务：%s", head, filler, sc.Instruction)

	messages := []Message{
		{Role: "system", Content: sc.System},
		{Role: "user", Content: userMsg},
	}

	// Echo mode: add assistant prefill
	if replyMode == "echo" && len(filler) > 100 {
		prefill := filler[len(filler)-100:] // Last 100 chars as prefill
		messages = append(messages, Message{Role: "assistant", Content: prefill})
	}

	return messages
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
