package bench

import (
	"testing"
)

func init() {
	// Initialize scenarios with filler streams before tests run
	InitScenarios()
}

func TestGetScenario(t *testing.T) {
	// Test known scenarios
	tests := []string{"creative", "code", "agent", "translate", "asr", "ocr", "tts"}

	for _, name := range tests {
		sc, ok := GetScenario(name)
		if !ok {
			t.Errorf("Scenario %s not found", name)
			continue
		}
		if sc.Label == "" {
			t.Errorf("Scenario %s has empty label", name)
		}
	}

	// Test unknown scenario
	_, ok := GetScenario("unknown")
	if ok {
		t.Errorf("Unknown scenario should not be found")
	}
}

func TestBuildMessagesCreative(t *testing.T) {
	// Test creative scenario with target tokens
	messages, estTokens, fillerChars := BuildMessages("creative", 1024, 1.5, "abcd", false)

	if len(messages) < 2 {
		t.Errorf("Expected at least 2 messages, got %d", len(messages))
	}

	// Check system message
	if messages[0].Role != "system" {
		t.Errorf("First message should be system, got %s", messages[0].Role)
	}

	// Check user message
	if messages[1].Role != "user" {
		t.Errorf("Second message should be user, got %s", messages[1].Role)
	}

	// Check that user message contains nonce
	if !contains(messages[1].Content, "abcd") {
		t.Errorf("User message should contain nonce 'abcd'")
	}

	// Check that user message contains instruction
	if !contains(messages[1].Content, "散文") {
		t.Errorf("User message should contain creative instruction")
	}

	// Check estimated tokens are reasonable
	if estTokens <= 0 {
		t.Errorf("Estimated tokens should be positive, got %f", estTokens)
	}

	// Check filler chars are reasonable
	if fillerChars < 0 {
		t.Errorf("Filler chars should be non-negative, got %d", fillerChars)
	}
}

func TestBuildMessagesCode(t *testing.T) {
	// Test code scenario
	messages, estTokens, fillerChars := BuildMessages("code", 2048, 3.9, "xyz7", false)

	if len(messages) < 2 {
		t.Errorf("Expected at least 2 messages, got %d", len(messages))
	}

	// Check that user message contains instruction
	if !contains(messages[1].Content, "功能模块") {
		t.Errorf("User message should contain code instruction")
	}

	// Check that user message contains nonce
	if !contains(messages[1].Content, "xyz7") {
		t.Errorf("User message should contain nonce 'xyz7'")
	}

	if estTokens <= 0 || fillerChars < 0 {
		t.Errorf("Invalid estimates: estTokens=%f, fillerChars=%d", estTokens, fillerChars)
	}
}

func TestBuildMessagesEcho(t *testing.T) {
	// Test echo mode for creative scenario
	messages, estTokens, fillerChars := BuildMessages("creative", 1024, 1.5, "echo1", true)

	// Echo mode should add assistant message
	if len(messages) != 3 {
		t.Errorf("Echo mode should have 3 messages (system, user, assistant), got %d", len(messages))
	}

	if len(messages) >= 3 {
		if messages[2].Role != "assistant" {
			t.Errorf("Third message should be assistant, got %s", messages[2].Role)
		}

		// Check that assistant prefill is not empty
		if messages[2].Content == "" {
			t.Errorf("Assistant prefill should not be empty")
		}
	}

	if estTokens <= 0 || fillerChars < 0 {
		t.Errorf("Invalid estimates: estTokens=%f, fillerChars=%d", estTokens, fillerChars)
	}
}

func TestBuildMessagesZeroInput(t *testing.T) {
	// Test zero input scenario (targetTokens = 0)
	messages, estTokens, fillerChars := BuildMessages("creative", 0, 1.5, "", false)

	// Should have only 2 messages (no filler)
	if len(messages) != 2 {
		t.Errorf("Zero input should have 2 messages, got %d", len(messages))
	}

	// Filler chars should be 0
	if fillerChars != 0 {
		t.Errorf("Zero input should have 0 filler chars, got %d", fillerChars)
	}

	// Check that user message contains zero instruction
	if !contains(messages[1].Content, "800字") {
		t.Errorf("Zero input user message should contain zero instruction")
	}

	if estTokens <= 0 {
		t.Errorf("Estimated tokens should be positive, got %f", estTokens)
	}
}

func TestBuildAgentMessages(t *testing.T) {
	// Test agent scenario with cache and instruction
	messages, estTokens, ctxChars, instChars := BuildAgentMessages(8192, 512, 3.5, "agent1", false)

	// Should have 3 messages: system, context, instruction
	if len(messages) != 3 {
		t.Errorf("Agent should have 3 messages, got %d", len(messages))
	}

	// Check roles
	if messages[0].Role != "system" || messages[1].Role != "user" || messages[2].Role != "user" {
		t.Errorf("Agent messages should be [system, user, user], got [%s, %s, %s]",
			messages[0].Role, messages[1].Role, messages[2].Role)
	}

	// Check that context message contains nonce
	if !contains(messages[1].Content, "agent1") {
		t.Errorf("Context message should contain nonce 'agent1'")
	}

	// Check that instruction message contains prefix and suffix
	if !contains(messages[2].Content, "New information from the ongoing task") {
		t.Errorf("Instruction message should contain prefix")
	}
	if !contains(messages[2].Content, "Respond thoroughly and in detail") {
		t.Errorf("Instruction message should contain suffix")
	}

	// Check that context and instruction chars are reasonable
	if ctxChars <= 0 || instChars <= 0 {
		t.Errorf("Invalid chars: ctxChars=%d, instChars=%d", ctxChars, instChars)
	}

	if estTokens <= 0 {
		t.Errorf("Estimated tokens should be positive, got %f", estTokens)
	}
}

func TestBuildAgentMessagesPrime(t *testing.T) {
	// Test agent prime request
	messages, estTokens, ctxChars, instChars := BuildAgentMessages(4096, 0, 3.5, "prime1", true)

	// Should have 3 messages: system, context, short task
	if len(messages) != 3 {
		t.Errorf("Prime should have 3 messages, got %d", len(messages))
	}

	// Check that last message is the short task
	if messages[2].Content != "Reply with OK." {
		t.Errorf("Prime last message should be 'Reply with OK.', got %s", messages[2].Content)
	}

	// Instruction chars should be 0 for prime
	if instChars != 0 {
		t.Errorf("Prime should have 0 instruction chars, got %d", instChars)
	}

	// Context chars should be positive
	if ctxChars <= 0 {
		t.Errorf("Prime should have positive context chars, got %d", ctxChars)
	}

	if estTokens <= 0 {
		t.Errorf("Estimated tokens should be positive, got %f", estTokens)
	}
}

func TestBuildAgentMessagesZeroCache(t *testing.T) {
	// Test agent with zero cache (bust mode)
	messages, estTokens, ctxChars, instChars := BuildAgentMessages(0, 128, 3.5, "bust1", false)

	// Should have 3 messages
	if len(messages) != 3 {
		t.Errorf("Zero cache should have 3 messages, got %d", len(messages))
	}

	// Context chars should be small (just head + nonce)
	if ctxChars > 50 {
		t.Errorf("Zero cache context chars should be small, got %d", ctxChars)
	}

	// Instruction chars should be positive
	if instChars <= 0 {
		t.Errorf("Instruction chars should be positive, got %d", instChars)
	}

	if estTokens <= 0 {
		t.Errorf("Estimated tokens should be positive, got %f", estTokens)
	}
}

func TestBuildTranslateMessages(t *testing.T) {
	// Test translate scenario
	messages, estTokens, sourceChars := BuildTranslateMessages(200, 1.5, "trans1")

	// Should have 2 messages
	if len(messages) != 2 {
		t.Errorf("Translate should have 2 messages, got %d", len(messages))
	}

	// Check that user message contains instruction
	if !contains(messages[1].Content, "完整翻译为英文") {
		t.Errorf("Translate user message should contain instruction")
	}

	// Check that user message contains nonce
	if !contains(messages[1].Content, "trans1") {
		t.Errorf("Translate user message should contain nonce 'trans1'")
	}

	// Check that source chars are reasonable
	if sourceChars <= 0 {
		t.Errorf("Source chars should be positive, got %d", sourceChars)
	}

	if estTokens <= 0 {
		t.Errorf("Estimated tokens should be positive, got %f", estTokens)
	}
}

func TestBuildOCRMessages(t *testing.T) {
	// Test OCR scenario
	messages, estTokens, imageCount := BuildOCRMessages(4, 3.0)

	// Should have 2 messages
	if len(messages) != 2 {
		t.Errorf("OCR should have 2 messages, got %d", len(messages))
	}

	// Check that instruction contains image count
	if !contains(messages[1].Content, "4 张图片") {
		t.Errorf("OCR instruction should contain image count '4'")
	}

	// Check that image count is returned correctly
	if imageCount != 4 {
		t.Errorf("Expected image count 4, got %d", imageCount)
	}

	if estTokens <= 0 {
		t.Errorf("Estimated tokens should be positive, got %f", estTokens)
	}
}

func TestBuildTTSMessages(t *testing.T) {
	// Test TTS scenario
	messages, estTokens, textChars := BuildTTSMessages(200, 1.5, "tts1")

	// Should have 2 messages
	if len(messages) != 2 {
		t.Errorf("TTS should have 2 messages, got %d", len(messages))
	}

	// Check that user message contains nonce
	if !contains(messages[1].Content, "tts1") {
		t.Errorf("TTS user message should contain nonce 'tts1'")
	}

	// Check that text chars are reasonable
	if textChars <= 0 {
		t.Errorf("Text chars should be positive, got %d", textChars)
	}

	if estTokens <= 0 {
		t.Errorf("Estimated tokens should be positive, got %f", estTokens)
	}
}

func TestGetScenarioLadder(t *testing.T) {
	// Test translate ladder
	ladder := GetScenarioLadder("translate")
	if len(ladder) != 8 {
		t.Errorf("Translate ladder should have 8 items, got %d", len(ladder))
	}

	// Test asr ladder
	ladder = GetScenarioLadder("asr")
	if len(ladder) != 5 {
		t.Errorf("ASR ladder should have 5 items, got %d", len(ladder))
	}

	// Test ocr ladder
	ladder = GetScenarioLadder("ocr")
	if len(ladder) != 5 {
		t.Errorf("OCR ladder should have 5 items, got %d", len(ladder))
	}

	// Test tts ladder
	ladder = GetScenarioLadder("tts")
	if len(ladder) != 4 {
		t.Errorf("TTS ladder should have 4 items, got %d", len(ladder))
	}

	// Test creative (should return nil)
	ladder = GetScenarioLadder("creative")
	if ladder != nil {
		t.Errorf("Creative should not have a ladder, got %v", ladder)
	}

	// Test agent (should return nil)
	ladder = GetScenarioLadder("agent")
	if ladder != nil {
		t.Errorf("Agent should not have a ladder, got %v", ladder)
	}
}

func TestGetScenarioUnit(t *testing.T) {
	tests := map[string]string{
		"translate": "字原文",
		"asr":       "秒音频",
		"ocr":       "张图片",
		"tts":       "字文本",
		"creative":  "",
		"code":      "",
	}

	for scenario, expectedUnit := range tests {
		unit := GetScenarioUnit(scenario)
		if unit != expectedUnit {
			t.Errorf("Scenario %s: expected unit %q, got %q", scenario, expectedUnit, unit)
		}
	}
}

func TestIsMediaScenario(t *testing.T) {
	mediaScenarios := []string{"asr", "ocr", "tts"}
	nonMediaScenarios := []string{"creative", "code", "agent", "translate"}

	for _, scenario := range mediaScenarios {
		if !IsMediaScenario(scenario) {
			t.Errorf("Scenario %s should be a media scenario", scenario)
		}
	}

	for _, scenario := range nonMediaScenarios {
		if IsMediaScenario(scenario) {
			t.Errorf("Scenario %s should not be a media scenario", scenario)
		}
	}

	// Test unknown scenario
	if IsMediaScenario("unknown") {
		t.Errorf("Unknown scenario should not be a media scenario")
	}
}

// TestBuildFiller is already defined in calib_test.go, so we don't redefine it here
// The scenarios tests will use the existing buildFiller function and contains function

// contains function is already defined in one_test.go
// We'll use it here without redefining
