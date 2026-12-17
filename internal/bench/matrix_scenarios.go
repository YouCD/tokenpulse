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

// buildMessages constructs the prompt messages for a benchmark request.
// cpt is the chars-per-token used to size the filler: the runner passes its
// runtime calibration once learned, else 0 selects the scenario prior.
func buildMessages(scenario string, targetTokens int, nonce, replyMode string, corpus []string, size cptSizing, maxTokens int, charsScale float64) ([]Message, int) {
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

	// Build the user message with filler and instruction
	head := fmt.Sprintf("参考材料（编号 %s）：\n", nonce)

	// Size the filler from the scenario's chars-per-token prior so a context
	// tier lands on the same token count LLM-SPEED measures (their
	// target_tokens × in_cpt − base_chars formula).
	// Rune counts, not bytes: LLM-SPEED's prior is chars-per-token on the
	// decoded string, and Chinese text costs 3 bytes per rune in Go.
	cpt := size.cpt
	if cpt <= 0 {
		cpt = sc.InCpt
	}
	baseChars := utf8.RuneCountInString(sc.System) + utf8.RuneCountInString(instr) +
		utf8.RuneCountInString(head) + 16
	// Nested-prefix sizing (LLM-SPEED ADR-0005 root fix): once the ledger
	// carries a measured anchor (chars, tokens) and a marginal density for
	// increment segments, tiers beyond the anchor are built as known prefix +
	// increment × marginal — deviation stops scaling with tier size. The
	// overall-density path drifts whenever density steps along the stream.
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

	// With a corpus configured, pad from real documents: repeated synthetic
	// filler compresses heavily in the tokenizer and its decode-side
	// speculative-acceptance behaviour does not resemble real material.
	filler, bounds := corpusFiller(corpus, needChars)
	if filler == "" {
		// Repeat filler to reach target length
		filler = sc.Filler
		for utf8.RuneCountInString(filler) < needChars {
			filler += sc.Filler
		}
		bounds = nil
		// Snap the repeated synthetic filler back to needChars runes: the
		// repeat loop overshoots by up to one filler copy. The corpus path
		// needs no check here — corpusFiller truncates to needChars runes
		// itself — and converting its output to []rune per request was a
		// pure O(n) allocation (megabytes at the 128K tiers) for a condition
		// that is always false on that path.
		if rs := []rune(filler); len(rs) > needChars {
			filler = string(rs[:needChars])
		}
	}

	userMsg := fmt.Sprintf("%s%s\n\n任务：%s", head, filler, instr)

	messages := []Message{
		{Role: "system", Content: sc.System},
		{Role: "user", Content: userMsg},
	}

	// ADR-0016 bidirectional output guidance: repeat the length constraint at
	// the head (system) and the tail (user). System-only guidance was measured
	// to be ignored (early stops of 4~28 tokens), so the same constraint is
	// restated close to the generation start. aim = output budget in chars,
	// limit = budget × 1.2.
	if sc.OutHint != "" && maxTokens > 0 && sc.OutCpt > 0 {
		aim := int(float64(maxTokens) * sc.OutCpt)
		limit := int(float64(maxTokens) * sc.OutCpt * 1.2)
		hint := strings.NewReplacer(
			"{aim}", strconv.Itoa(aim),
			"{limit}", strconv.Itoa(limit),
		).Replace(sc.OutHint)
		messages[0].Content += "\n\n" + hint
		messages[1].Content += "\n\n" + hint
	}

	// Echo mode: add the assistant prefill. The rewrite region is the tail of
	// the reference material (~max_tokens_default × out_cpt chars), its start
	// aligned to a structural boundary so the model rewrites whole files / paragraphs,
	// and the prefill itself is the region's first ECHO_PREFILL_CHARS chars trimmed
	// to a line end (LLM-SPEED ADR-0021).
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
			messages = append(messages, Message{Role: "assistant", Content: prefill})
		}
	}

	return messages, needChars
}
