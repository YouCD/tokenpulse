package bench

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCorpusFillerCycles(t *testing.T) {
	got, bounds := corpusFiller([]string{"abc", "de"}, 7)
	if got != "abc\n\nde" {
		t.Errorf("corpusFiller() = %q, want %q", got, "abc\n\nde")
	}
	if len(bounds) != 2 || bounds[0] != 0 || bounds[1] != 5 {
		t.Errorf("corpusFiller() bounds = %v, want [0 5]", bounds)
	}
	if s, b := corpusFiller(nil, 10); s != "" || b != nil {
		t.Errorf("corpusFiller(nil) should be empty so callers fall back to filler")
	}
	if s, b := corpusFiller([]string{"x"}, 0); s != "" || b != nil {
		t.Errorf("corpusFiller(needChars=0) should be empty")
	}
}

func TestLoadCorpusSkipsNoise(t *testing.T) {
	dir := t.TempDir()
	// creative pools are line blocks ≥40 runes: this line qualifies, shorter
	// ones and noise files do not.
	line := "once upon a time in a distant land the traveler walked slowly along the road."
	if err := os.WriteFile(filepath.Join(dir, "story.txt"), []byte("short line\n"+line), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("noise"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "blob.bin"), []byte("binary"), 0o644); err != nil {
		t.Fatal(err)
	}
	docs := LoadCorpus(dir, "creative", 1<<20)
	if len(docs) != 1 || docs[0] != line {
		t.Errorf("LoadCorpus() = %v, want just the qualifying line", docs)
	}
	// An empty dir now means the corpus compiled into the binary.
	if len(LoadCorpus("", "creative", 1<<20)) == 0 {
		t.Errorf("empty dir should fall back to the embedded corpus")
	}
}

func TestLoadCorpusScenarioSubdir(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "code")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	// code pools drop files <2000 runes: this one qualifies.
	mainC := strings.Repeat("int f();\n", 300)
	if err := os.WriteFile(filepath.Join(sub, "main.c"), []byte(mainC), 0o644); err != nil {
		t.Fatal(err)
	}
	// Sibling scenario dir must not leak into the requested scenario.
	if err := os.WriteFile(filepath.Join(dir, "other.txt"), []byte("leak"), 0o644); err != nil {
		t.Fatal(err)
	}
	docs := LoadCorpus(dir, "code", 1<<20)
	if len(docs) != 1 || docs[0] != strings.TrimSpace(mainC) {
		t.Errorf("LoadCorpus(code) = %v, want only the code subdir document", docs)
	}
}

func TestBuildMessagesCorpusAndEcho(t *testing.T) {
	docs := []string{"材料甲", "材料乙"}
	// 512 tokens keeps the filler above the 100-byte assistant-prefill floor.
	msgs, _ := buildMessages("creative", 512, "n1", "echo", docs, cptSizing{}, 1024, 1)
	if len(msgs) < 3 {
		t.Fatalf("echo mode should append an assistant prefill, got %d messages", len(msgs))
	}
	if msgs[len(msgs)-1].Role != "assistant" {
		t.Errorf("last message should be the assistant prefill, got %q", msgs[len(msgs)-1].Role)
	}
	user := msgs[1].Content
	if !strings.Contains(user, "材料甲") || !strings.Contains(user, "材料乙") {
		t.Errorf("corpus documents missing from prompt: %q", user[:min(len(user), 120)])
	}
	if !strings.Contains(user, "你已经开始作答") {
		t.Errorf("echo instruction missing from prompt: %q", user[:min(len(user), 120)])
	}

	free, _ := buildMessages("creative", 64, "n2", "free", docs, cptSizing{}, 1024, 1)
	if strings.Contains(free[1].Content, "你已经开始作答") {
		t.Errorf("free mode must not use the echo instruction")
	}
}

func TestEmbeddedCorpusLoads(t *testing.T) {
	m := loadCorpusMap("")
	if m == nil {
		t.Fatal("embedded corpus missing: loadCorpusMap(\"\") returned nil")
	}
	if len(m["creative"]) == 0 || len(m["code"]) == 0 {
		t.Fatalf("embedded corpus incomplete: creative=%d code=%d", len(m["creative"]), len(m["code"]))
	}
	// Licensing noise must never leak into prompts: the vendored LICENSE /
	// PROVENANCE files are skipped by the loader.
	for _, docs := range m {
		for _, d := range docs {
			if strings.HasPrefix(d, "== Project Gutenberg") || strings.HasPrefix(d, "MIT License") {
				t.Fatalf("license text leaked into corpus docs: %.60s", d)
			}
		}
	}
	f, _ := corpusFiller(m["creative"], 5000)
	// Rune-based sizing: the filler must hit the char target, not the byte
	// target (Chinese is 3 bytes/rune — byte sizing would yield ~1667 runes).
	if got := utf8.RuneCountInString(f); got != 5000 {
		t.Fatalf("corpusFiller embedded runes=%d, want 5000", got)
	}
	// Stream-construction rules (LLM-SPEED ADR-0005): creative docs are line
	// blocks, code docs carry long-range structure (≥2000 runes).
	for _, d := range m["code"] {
		if utf8.RuneCountInString(d) < 2000 {
			t.Fatalf("code doc under 2000 runes leaked into pool: %.60s", d)
		}
	}
	for _, d := range m["creative"] {
		if strings.Contains(d, "\n") {
			t.Fatalf("creative doc should be a single line block: %.60s", d)
		}
	}
}
