package bench

import (
	"fmt"
	"sort"
	"strings"
)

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
