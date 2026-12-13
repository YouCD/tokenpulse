package bench

import (
	"context"
	"fmt"
	"math"
	"unicode/utf8"

	"github.com/youcd/toolkit/log"
)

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
