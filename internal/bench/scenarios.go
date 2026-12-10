package bench

import (
	"fmt"
	"strconv"
	"strings"
)

// Scenario represents a benchmark scenario configuration
type Scenario struct {
	Label            string   `json:"label"`
	System           string   `json:"system"`
	Instruction      string   `json:"instruction"`
	EchoInstruction  string   `json:"echo_instruction,omitempty"`
	ZeroInstruction  string   `json:"zero_instruction"`
	FillerStream     string   `json:"filler_stream,omitempty"`
	FillerPool       []string `json:"filler_pool,omitempty"`
	FillerBlocks     []string `json:"filler_blocks,omitempty"`
	InCPT            float64  `json:"in_cpt"`
	OutCPT           float64  `json:"out_cpt"`
	OutHint          string   `json:"out_hint,omitempty"`
	MaxTokensDefault int      `json:"max_tokens_default"`

	// Agent-specific fields
	CacheLadder []int  `json:"cache_ladder,omitempty"`
	InstLadder  []int  `json:"inst_ladder,omitempty"`
	InstPrefix  string `json:"inst_prefix,omitempty"`
	InstSuffix  string `json:"inst_suffix,omitempty"`

	// Translate-specific fields
	Ladder   []int   `json:"ladder,omitempty"` // Character length ladder
	Unit     string  `json:"unit,omitempty"`
	OutRatio float64 `json:"out_ratio,omitempty"`

	// Media-specific fields
	Kind       string  `json:"kind,omitempty"` // "asr", "ocr", "tts"
	SpeechRate float64 `json:"speech_rate,omitempty"`
}

// InitScenarios initializes the scenario registry with filler streams
// This should be called once at startup
func InitScenarios() {
	// Set filler streams for scenarios that need them
	// In production, these would be loaded from corpus files
	// For now, we'll use simplified fallback streams

	// Creative: Chinese prose stream
	ScenarioRegistry["creative"].FillerStream = "红楼梦是中国古典文学的巅峰之作，以其细腻的笔触、丰富的人物塑造和深刻的社会洞察而闻名于世。书中描绘了贾府的兴衰历程，展现了封建社会的种种矛盾与冲突。"

	// Code: C/C++ code stream
	ScenarioRegistry["code"].FillerStream = "#include <stdio.h>\n#include <stdlib.h>\n\nint main() {\n    printf(\"Hello, World!\\n\");\n    return 0;\n}\n\nvoid process_data(int *arr, int size) {\n    for (int i = 0; i < size; i++) {\n        arr[i] = arr[i] * 2;\n    }\n}\n"

	// Agent: English execution trajectory stream
	ScenarioRegistry["agent"].FillerStream = "Task: Fix the crash when input is empty.\n\nStep 1: Read the source code file.\nObservation: The parser function does not handle empty input gracefully.\n\nStep 2: Identify the problematic line.\nObservation: Line 42 calls arr[0] without checking if arr is empty.\n\nStep 3: Plan the fix.\nObservation: Add a check at the beginning of the function to return early if input is empty.\n"

	// Translate: Reuse creative stream (Chinese prose)
	ScenarioRegistry["translate"].FillerStream = ScenarioRegistry["creative"].FillerStream

	// TTS: Reuse creative stream
	ScenarioRegistry["tts"].FillerStream = ScenarioRegistry["creative"].FillerStream
}

// ScenarioRegistry holds all available scenarios
var ScenarioRegistry = map[string]*Scenario{
	"creative": {
		Label:            "创意写作",
		System:           "你是一位才华横溢的小说家，擅长创意写作，文风细腻，想象力丰富，善于刻画场景与人物情感。",
		Instruction:      "请基于上面的参考材料展开想象，写一篇约1500字的散文或短篇故事，要求有场景描写、人物对话和情感递进，语言优美流畅。",
		EchoInstruction:  "请输出参考材料末尾约1500字的改写润色版（保持情节与信息不变，逐句优化表达）。你已经开始作答，请从已输出内容之后直接继续，保持与原文一致、仅做润色；不要任何前言或说明。",
		ZeroInstruction:  "请写一篇约800字的散文，题材自定，要求有场景描写与情感递进，语言优美流畅。",
		InCPT:            1.5,
		OutCPT:           1.5,
		OutHint:          "篇幅要求：全文约 {aim} 字，不得超出 {limit} 字。",
		MaxTokensDefault: 1024,
	},

	"code": {
		Label:            "代码生成",
		System:           "你是一位资深软件工程师，精通 C/C++ 与 Python，熟悉推理引擎与系统设计，代码规范，注重注释与边界情况处理。",
		Instruction:      "请基于上面的参考材料（某真实开源推理引擎项目的部分源码），实现一个与参考代码风格一致的功能模块：包含数据结构、核心算法与单元测试，需有注释并考虑边界情况。",
		EchoInstruction:  "请输出参考材料末尾约4000字符代码的完整重构版（修复明显问题、补充注释与边界处理）。你已经开始作答，请从已输出内容之后直接继续，与参考材料保持一致、仅做必要修改；不要前言、解释或 markdown 标记。",
		ZeroInstruction:  "请用 Python 开发一个命令行待办事项（Todo）应用：支持增删改查与本地持久化存储，代码完整可运行，并有必要注释。",
		InCPT:            3.9,
		OutCPT:           3.4,
		OutHint:          "篇幅要求：回复总长度约 {aim} 字符，不得超出 {limit} 字符。",
		MaxTokensDefault: 1024,
	},

	"agent": {
		Label:            "Agent 调用",
		System:           "You are an autonomous software engineering agent solving GitHub issues. You explore the repository, reason about the problem, and edit code, one action at a time.",
		Instruction:      "The reference material above is a real execution trajectory of a SWE-agent solving GitHub issues (task description, tool calls, observations and code edits so far). Based on this trajectory, decide the next action: briefly analyze the current state, then output exactly one concrete action (a bash command or a file edit) with its expected outcome.",
		ZeroInstruction:  "You are assigned the GitHub issue: 'Empty input crashes the TOML config parser with IndexError instead of returning an empty Config'. Output your first action: a single bash command to locate the relevant code, with a one-sentence rationale.",
		CacheLadder:      []int{0, 4096, 8192, 16384, 32768, 65536, 131072, 262144},
		InstLadder:       []int{128, 256, 512, 1024, 2048, 4096, 8192, 16384},
		InstPrefix:       "New information from the ongoing task:\n\n",
		InstSuffix:       "\n\nRespond thoroughly and in detail: analyze the current state step by step, then decide the next action — one concrete action (a bash command or a file edit) with its exact command or patch and the expected outcome.",
		InCPT:            3.5,
		OutCPT:           3.4,
		OutHint:          "Length requirement: respond thoroughly and in detail, aiming for about {aim} characters; never exceed {limit} characters.",
		MaxTokensDefault: 512,
	},

	"translate": {
		Label:            "翻译（中→英）",
		System:           "你是专业翻译引擎，负责将用户给出的中文原文忠实、完整地翻译为英文。只输出英文译文，不输出原文、解释或任何注记。",
		Instruction:      "请将上面的中文原文完整翻译为英文，只输出译文。",
		ZeroInstruction:  "请将下面的中文句子翻译为英文，只输出译文：人生天地间，忽如远行客。",
		Ladder:           []int{50, 100, 200, 400, 800, 1600, 3200, 6400},
		Unit:             "字原文",
		InCPT:            1.5,
		OutCPT:           4.0,
		OutRatio:         2.0,
		OutHint:          "篇幅要求：译文与原文篇幅相称，全文控制在 {limit} 字符以内，不追加解释。",
		MaxTokensDefault: 512,
	},

	"asr": {
		Label:  "语音转写",
		Kind:   "asr",
		Ladder: []int{5, 15, 60, 300, 1800},
		Unit:   "秒音频",
		OutCPT: 1.5,
	},

	"ocr": {
		Label:            "图像识别",
		Kind:             "ocr",
		Ladder:           []int{1, 2, 4, 8, 16},
		Unit:             "张图片",
		System:           "你是严谨的 OCR 引擎，逐字识别图像中的文字，按图片顺序输出，不遗漏、不臆造。",
		Instruction:      "请识别上面 {n} 张图片中的全部文字，按图片顺序分块输出。",
		OutHint:          "篇幅要求：回复总长度控制在 {limit} 字符以内，不得超出。",
		InCPT:            3.0,
		OutCPT:           1.5,
		MaxTokensDefault: 1024,
	},

	"tts": {
		Label:      "语音合成",
		Kind:       "tts",
		Ladder:     []int{50, 200, 800, 3200},
		Unit:       "字文本",
		SpeechRate: 4.5,
		OutCPT:     1.5,
	},
}

// GetScenario returns the scenario configuration by name
func GetScenario(name string) (*Scenario, bool) {
	sc, ok := ScenarioRegistry[name]
	return sc, ok
}

// BuildMessages constructs messages for a regular scenario (creative, code, translate)
// Returns (messages, estimatedTokens, fillerChars)
func BuildMessages(scenarioName string, targetTokens int, cpt float64, nonce string, echo bool) ([]Message, float64, int) {
	sc, ok := GetScenario(scenarioName)
	if !ok {
		// Fallback to creative
		sc = ScenarioRegistry["creative"]
	}

	system := sc.System

	// Zero input scenario
	if targetTokens <= 0 {
		user := sc.ZeroInstruction
		messages := []Message{
			{Role: "system", Content: system},
			{Role: "user", Content: user},
		}
		estTokens := float64(len(system)+len(user)) / max(cpt, 0.1)
		return messages, estTokens, 0
	}

	// Select instruction based on echo mode
	instr := sc.Instruction
	if echo && sc.EchoInstruction != "" {
		instr = sc.EchoInstruction
	}

	// Build head with nonce
	head := fmt.Sprintf("参考材料（编号 %s）：\n", nonce)
	baseChars := len(system) + len(instr) + len(head) + 16

	// Calculate filler chars needed
	needChars := max(0, int(float64(targetTokens)*cpt)-baseChars)

	// Build filler from corpus stream
	filler := buildFiller(sc.FillerStream, needChars)

	// Build user message
	user := fmt.Sprintf("%s%s\n\n任务：%s", head, filler, instr)

	messages := []Message{
		{Role: "system", Content: system},
		{Role: "user", Content: user},
	}

	// Echo mode: add assistant prefill
	if echo && len(filler) > 0 && sc.EchoInstruction != "" {
		// Calculate echo region size
		region := minInt(len(filler), int(float64(sc.MaxTokensDefault)*sc.OutCPT))

		// Align to structural boundary (simplified: use last region chars of filler)
		start := maxInt(0, len(filler)-region)

		// Ensure we don't slice beyond the filler length
		prefillEnd := minInt(start+ECHO_PREFILL_CHARS, len(filler))
		if start < prefillEnd {
			prefill := filler[start:prefillEnd]

			// Truncate at last newline if reasonable
			nl := strings.LastIndex(prefill, "\n")
			if nl >= ECHO_PREFILL_CHARS/2 {
				prefill = prefill[:nl+1]
			}

			if strings.TrimSpace(prefill) != "" {
				messages = append(messages, Message{Role: "assistant", Content: prefill})
			}
		}
	}

	// Estimate tokens
	estTokens := float64(len(system)+len(user)) / max(cpt, 0.1)

	return messages, estTokens, len(filler)
}

// BuildAgentMessages constructs messages for the agent scenario (cache × instruction matrix)
// Returns (messages, estimatedTokens, contextChars, instructionChars)
func BuildAgentMessages(cacheTokens int, instTokens int, cpt float64, nonce string, prime bool) ([]Message, float64, int, int) {
	sc := ScenarioRegistry["agent"]
	system := sc.System

	head := fmt.Sprintf("参考材料（编号 %s）：\n", nonce)

	var ctx string

	// Build context (cached portion)
	if cacheTokens > 0 {
		ctxChars := maxInt(0, int(float64(cacheTokens)*cpt)-len(head)-16)
		ctx = buildFiller(sc.FillerStream, ctxChars)
	}

	ctxMsg := Message{Role: "user", Content: fmt.Sprintf("%s%s", head, ctx)}

	// Prime request: short task with context
	if prime {
		messages := []Message{
			{Role: "system", Content: system},
			ctxMsg,
			{Role: "user", Content: "Reply with OK."},
		}
		estTokens := float64(len(system)+len(ctx)) / max(cpt, 0.1)
		return messages, estTokens, len(ctx), 0
	}

	// Build instruction with new material after context
	pre := sc.InstPrefix
	suf := sc.InstSuffix

	instChars := max(1, int(float64(instTokens)*cpt)-len(pre)-len(suf))

	// Take instruction material from stream offset after context
	streamOffset := 0
	if len(sc.FillerStream) > 0 {
		streamOffset = (len(ctx) % len(sc.FillerStream))
	}

	stream := sc.FillerStream[streamOffset:]
	if len(stream) == 0 {
		stream = sc.FillerStream
	}

	seg := buildFiller(stream, instChars)

	messages := []Message{
		{Role: "system", Content: system},
		ctxMsg,
		{Role: "user", Content: fmt.Sprintf("%s%s%s", pre, seg, suf)},
	}

	// Estimate tokens
	totalChars := len(system) + len(ctxMsg.Content) + len(messages[2].Content)
	estTokens := float64(totalChars) / max(cpt, 0.1)

	return messages, estTokens, len(ctx), len(seg)
}

// BuildTranslateMessages constructs messages for the translate scenario
// Returns (messages, estimatedTokens, sourceChars)
func BuildTranslateMessages(sourceChars int, cpt float64, nonce string) ([]Message, float64, int) {
	sc := ScenarioRegistry["translate"]
	system := sc.System

	// Build source text from corpus stream
	head := fmt.Sprintf("参考材料（编号 %s）：\n", nonce)

	sourceChars = maxInt(0, sourceChars-len(head)-16)
	source := buildFiller(sc.FillerStream, sourceChars)

	user := fmt.Sprintf("%s%s\n\n任务：%s", head, source, sc.Instruction)

	messages := []Message{
		{Role: "system", Content: system},
		{Role: "user", Content: user},
	}

	// Estimate tokens
	estTokens := float64(len(system)+len(user)) / max(cpt, 0.1)

	return messages, estTokens, len(source)
}

// BuildOCRMessages constructs messages for the OCR scenario
// Returns (messages, estimatedTokens, imageCount)
func BuildOCRMessages(imageCount int, cpt float64) ([]Message, float64, int) {
	sc := ScenarioRegistry["ocr"]
	system := sc.System

	// Build instruction with image count
	instruction := strings.ReplaceAll(sc.Instruction, "{n}", strconv.Itoa(imageCount))

	messages := []Message{
		{Role: "system", Content: system},
		{Role: "user", Content: instruction},
	}

	// Estimate tokens (simplified: assume ~500 tokens per image + instruction overhead)
	estTokens := float64(imageCount*500+len(system)+len(instruction)) / max(cpt, 0.1)

	return messages, estTokens, imageCount
}

// BuildTTSMessages constructs messages for the TTS scenario
// Returns (messages, estimatedTokens, textChars)
func BuildTTSMessages(textChars int, cpt float64, nonce string) ([]Message, float64, int) {
	sc := ScenarioRegistry["tts"]

	// Build text from corpus stream
	head := fmt.Sprintf("合成以下文本（编号 %s）：\n", nonce)

	textChars = max(0, textChars-len(head)-16)
	text := buildFiller(sc.FillerStream, textChars)

	messages := []Message{
		{Role: "system", Content: "你是专业语音合成引擎，将用户提供的文本转换为自然流畅的语音。"},
		{Role: "user", Content: fmt.Sprintf("%s%s", head, text)},
	}

	// Estimate tokens
	estTokens := float64(len(head)+len(text)) / max(cpt, 0.1)

	return messages, estTokens, len(text)
}

// GetScenarioLadder returns the ladder for a scenario (translate, asr, ocr, tts)
// For regular scenarios (creative, code), returns nil (uses ctx_list instead)
func GetScenarioLadder(scenarioName string) []int {
	sc, ok := GetScenario(scenarioName)
	if !ok {
		return nil
	}

	// Agent uses cache_ladder and inst_ladder (handled separately)
	if scenarioName == "agent" {
		return nil
	}

	return sc.Ladder
}

// GetScenarioUnit returns the unit for a scenario (字原文, 秒音频, etc.)
func GetScenarioUnit(scenarioName string) string {
	sc, ok := GetScenario(scenarioName)
	if !ok {
		return ""
	}
	return sc.Unit
}

// IsMediaScenario returns true if the scenario is a media scenario (asr, ocr, tts)
func IsMediaScenario(scenarioName string) bool {
	sc, ok := GetScenario(scenarioName)
	if !ok {
		return false
	}
	return sc.Kind != ""
}

// Constants
const (
	ECHO_PREFILL_CHARS = 2000 // Echo mode prefill region size
	OUT_HINT_FACTOR    = 1.2  // Output hint factor (aim = limit / factor)
)

// Helper functions (float versions to avoid type conflicts with int versions in one.go)
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
