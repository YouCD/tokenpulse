package bench

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// scenarioDef is one benchmark scenario: the system prompt, the task
// instruction, and the filler used to pad the prompt up to a context tier.
//
// The wording, the chars-per-token priors and the echo rewrite-region size
// are copied verbatim from LLM-SPEED's SCENARIOS table so a run here measures
// the same prompt material and the same output budget as their results.
type scenarioDef struct {
	System      string
	Instruction string
	// EchoInstruction replaces Instruction when reply_mode=echo: the model is
	// told to continue the assistant prefill instead of answering from scratch.
	EchoInstruction string
	Filler          string
	// InCpt is the chars-per-token prior used to size the filler for a context
	// tier (LLM-SPEED in_cpt, ADR-0006 fallback values).
	InCpt float64
	// OutCpt is the chars-per-token prior for generated text: it converts the
	// output budget into the chars the length guidance talks about.
	OutCpt float64
	// OutHint is the ADR-0016 bidirectional output-length guidance, repeated
	// at the head (system) and tail (user) of the prompt; {aim}/{limit} are
	// formatted from the output budget. Empty means no guidance.
	OutHint string
	// EchoRegionChars is the echo rewrite region in chars:
	// max_tokens_default × out_cpt (LLM-SPEED ADR-0021).
	EchoRegionChars int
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
		System:          "你是一位才华横溢的小说家，擅长创意写作，文风细腻，想象力丰富，善于刻画场景与人物情感。",
		Instruction:     "请基于上面的参考材料展开想象，写一篇约1500字的散文或短篇故事，要求有场景描写、人物对话和情感递进，语言优美流畅。",
		EchoInstruction: "请输出参考材料末尾约1500字的改写润色版（保持情节与信息不变，逐句优化表达）。你已经开始作答，请从已输出内容之后直接继续，保持与原文一致、仅做润色；不要任何前言或说明。",
		Filler:          "暮色四合，远山在雾霭中只剩下淡淡的轮廓。旅人沿着溪谷独行，鞋底踩过松针与碎石，发出细碎的声响。",
		InCpt:           1.5,
		OutCpt:          1.5,
		OutHint:         "篇幅要求：全文约 {aim} 字，不得超出 {limit} 字。",
		EchoRegionChars: 1536, // 1024 × 1.5
	},
	"code": {
		System:          "你是一位资深软件工程师，精通 C/C++ 与 Python，熟悉推理引擎与系统设计，代码规范，注重注释与边界情况处理。",
		Instruction:     "请基于上面的参考材料（某真实开源推理引擎项目的部分源码），实现一个与参考代码风格一致的功能模块：包含数据结构、核心算法与单元测试，需有注释并考虑边界情况。",
		EchoInstruction: "请输出参考材料末尾约4000字符代码的完整重构版（修复明显问题、补充注释与边界处理）。你已经开始作答，请从已输出内容之后直接继续，与参考材料保持一致、仅做必要修改；不要前言、解释或 markdown 标记。",
		Filler:          "def calculate_average(numbers):\n    \"\"\"Calculate the average of a list of numbers.\"\"\"\n    if not numbers:\n        return 0\n    return sum(numbers) / len(numbers)\n",
		InCpt:           3.9,
		OutCpt:          3.4,
		OutHint:         "篇幅要求：回复总长度约 {aim} 字符，不得超出 {limit} 字符。",
		EchoRegionChars: 3481, // 1024 × 3.4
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

// ECHO_PREFILL_CHARS is the single source of truth for the echo-mode
// assistant-prefill length (LLM-SPEED parity).
const ECHO_PREFILL_CHARS = 160

// minInt returns the smaller of two ints.
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// promptPlan is everything about a prompt that does not depend on the
// per-request nonce: the sized filler, the echo prefill, the system text
// with its length hint. A point fires `conc` requests whose prompts differ
// only in the nonce head, so the plan is built once per point and each
// request's messages are assembled from it — building the (up to 500KB)
// filler once instead of once per concurrent request.
type promptPlan struct {
	system         string // system content, length hint already appended
	filler         string
	bounds         []int
	instr          string
	hintSuffix     string // "" or "\n\n"+hint, appended to the user message too
	echoPrefill    string
	hasEchoPrefill bool
	needChars      int
}

// computeNeedChars sizes the filler for a tier: the scenario prior or the
// runtime calibration, nested-prefix anchor/marginal, piecewise ledger
// interp, and the corrected re-measurement scale. Pure sizing only — no
// filler is built — so callers that only need the char count (the CtxChars
// correction in fillerScale) do not pay for a full prompt construction.
func computeNeedChars(sc scenarioDef, instr, head string, targetTokens int, size cptSizing, charsScale float64) int {
	cpt := size.cpt
	if cpt <= 0 {
		cpt = sc.InCpt
	}
	baseChars := utf8.RuneCountInString(sc.System) + utf8.RuneCountInString(instr) +
		utf8.RuneCountInString(head) + 16
	needChars := int(float64(targetTokens)*cpt) - baseChars
	// Piecewise ledger interp wins when it covers the tier: the segment
	// bracketing the target describes itself instead of extrapolating a
	// neighbouring slope across a density step.
	if size.interp > 0 {
		needChars = size.interp
	} else if size.anchorTokens > 0 && size.anchorChars > 0 && size.marg > 0 &&
		targetTokens > size.anchorTokens {
		if total := int(float64(size.anchorChars)+
			float64(targetTokens-size.anchorTokens)*size.marg) - baseChars; total > 0 {
			needChars = total
		}
	}
	// Corrected re-measurement: scale the filler so a tier whose measured
	// tokens landed off target lands on target this time (measured tokens are
	// proportional to filler chars at a roughly constant density).
	if charsScale > 0 && charsScale != 1 {
		needChars = int(float64(needChars) * charsScale)
	}
	if needChars < 0 {
		needChars = 0
	}
	return needChars
}

// planPrompt builds the nonce-independent part of a prompt for one tier.
// sizingNonce only fixes the head length used for sizing; the assembled
// messages carry each request's own nonce (see messages).
func planPrompt(scenario string, targetTokens int, sizingNonce, replyMode string, corpus []string, size cptSizing, maxTokens int, charsScale float64) promptPlan {
	sc, ok := scenarioDefs[scenario]
	if !ok {
		// Unreachable through the API: handleStartRun rejects unknown ids via
		// ValidateScenarios before a runner is built. Kept as a last-resort
		// guard for direct/internal callers, which would otherwise index a
		// nil-able zero value and send an empty prompt.
		sc = scenarioDefs["creative"]
	}

	// Echo mode asks the model to continue the assistant prefill instead of
	// starting a fresh answer; keeping the free-answer instruction would
	// contradict the prefill and make the model re-answer from scratch.
	instr := sc.Instruction
	if replyMode == "echo" && sc.EchoInstruction != "" {
		instr = sc.EchoInstruction
	}

	head := fmt.Sprintf("参考材料（编号 %s）：\n", sizingNonce)
	needChars := computeNeedChars(sc, instr, head, targetTokens, size, charsScale)

	// With a corpus configured, pad from real documents: repeated synthetic
	// filler compresses heavily in the tokenizer and its decode-side
	// speculative-acceptance behaviour does not resemble real material.
	filler, bounds := corpusFiller(corpus, needChars)
	if filler == "" {
		// Synthetic fallback: repeat the scenario filler to needChars runes.
		// One Repeat + one truncation pass, instead of appending copy by copy
		// and re-scanning the whole string each time (quadratic at 128K tiers).
		bounds = nil
		if needChars > 0 && sc.Filler != "" {
			fr := []rune(sc.Filler)
			filler = strings.Repeat(sc.Filler, (needChars+len(fr)-1)/len(fr))
			if rs := []rune(filler); len(rs) > needChars {
				filler = string(rs[:needChars])
			}
		}
	}

	// ADR-0016 bidirectional output guidance: repeat the length constraint at
	// the head (system) and the tail (user). System-only guidance was measured
	// to be ignored (early stops of 4~28 tokens), so the same constraint is
	// restated close to the generation start. aim = output budget in chars,
	// limit = budget × 1.2.
	system := sc.System
	hintSuffix := ""
	if sc.OutHint != "" && maxTokens > 0 && sc.OutCpt > 0 {
		aim := int(float64(maxTokens) * sc.OutCpt)
		limit := int(float64(maxTokens) * sc.OutCpt * 1.2)
		hint := strings.NewReplacer(
			"{aim}", strconv.Itoa(aim),
			"{limit}", strconv.Itoa(limit),
		).Replace(sc.OutHint)
		hintSuffix = "\n\n" + hint
		system += hintSuffix
	}

	plan := promptPlan{
		system:     system,
		filler:     filler,
		bounds:     bounds,
		instr:      instr,
		hintSuffix: hintSuffix,
		needChars:  needChars,
	}

	// Echo mode: the assistant prefill is the first ECHO_PREFILL_CHARS chars
	// of the rewrite region (the tail of the reference material, aligned to
	// a structural boundary), trimmed to a line end (LLM-SPEED ADR-0021).
	// It depends only on the filler, so it is computed once here.
	if replyMode == "echo" && sc.EchoInstruction != "" && len(filler) > 0 {
		// All echo-region math is rune-based: regions and prefill are char
		// counts (LLM-SPEED parity), and byte slicing would cut Chinese mid-glyph.
		fr := []rune(filler)
		region := minInt(len(fr), sc.EchoRegionChars)
		start := alignEchoRegion(filler, region, bounds)
		prefill := string(fr[start:minInt(start+ECHO_PREFILL_CHARS, len(fr))])
		if nl := strings.LastIndex(prefill, "\n"); nl >= 0 &&
			utf8.RuneCountInString(prefill[:nl]) >= ECHO_PREFILL_CHARS/2 {
			prefill = prefill[:nl+1]
		}
		if strings.TrimSpace(prefill) != "" {
			plan.echoPrefill = prefill
			plan.hasEchoPrefill = true
		}
	}
	return plan
}

// messages assembles one request's messages from the plan, embedding nonce
// in the user-message head. Only the head differs between concurrent
// requests of a point; everything else is shared (immutable strings, so
// sharing the filler is safe).
func (p promptPlan) messages(nonce string) []Message {
	head := fmt.Sprintf("参考材料（编号 %s）：\n", nonce)
	messages := []Message{
		{Role: "system", Content: p.system},
		{Role: "user", Content: head + p.filler + "\n\n任务：" + p.instr + p.hintSuffix},
	}
	if p.hasEchoPrefill {
		messages = append(messages, Message{Role: "assistant", Content: p.echoPrefill})
	}
	return messages
}

// buildMessages constructs the prompt messages for a benchmark request
// with no filler correction (charsScale 1): the density probe and tests
// use it; production points build through buildMessagesBatch, which keeps
// the per-tier correction scale.
// cpt is the chars-per-token used to size the filler: the runner passes its
// runtime calibration once learned, else 0 selects the scenario prior.
func buildMessages(scenario string, targetTokens int, nonce, replyMode string, corpus []string, size cptSizing, maxTokens int) ([]Message, int) {
	plan := planPrompt(scenario, targetTokens, nonce, replyMode, corpus, size, maxTokens, 1.0)
	return plan.messages(nonce), plan.needChars
}

// buildMessagesBatch builds one prompt per nonce from a single plan: the
// filler (and echo prefill) is constructed once for the whole batch instead
// of once per concurrent request. Sizing uses the first nonce's head length;
// nonce lengths differ by at most a digit, and sharing one sizing is what
// makes the batch's prompts identical apart from the nonce itself.
func buildMessagesBatch(scenario string, targetTokens int, nonces []string, replyMode string, corpus []string, size cptSizing, maxTokens int, charsScale float64) ([][]Message, int) {
	if len(nonces) == 0 {
		return nil, 0
	}
	plan := planPrompt(scenario, targetTokens, nonces[0], replyMode, corpus, size, maxTokens, charsScale)
	out := make([][]Message, len(nonces))
	for i, nonce := range nonces {
		out[i] = plan.messages(nonce)
	}
	return out, plan.needChars
}
