package bench

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// fillerOf extracts the filler segment from a user message: between the
// nonce head and the "\n\n任务：" instruction marker.
func fillerOf(t *testing.T, msgs []Message, nonce string) string {
	t.Helper()
	head := "参考材料（编号 " + nonce + "）：\n"
	if !strings.HasPrefix(msgs[1].Content, head) {
		t.Fatalf("user message does not start with nonce head %q", head)
	}
	rest := msgs[1].Content[len(head):]
	filler, _, ok := strings.Cut(rest, "\n\n任务：")
	if !ok {
		t.Fatal("user message missing task marker")
	}
	return filler
}

// A batch builds the filler once: every request's prompt is identical apart
// from the nonce, and the batch sizing matches a single build for the
// first nonce.
func TestBuildMessagesBatchSharesFiller(t *testing.T) {
	nonces := []string{"n1", "nonce-2-longer"}
	batch, nc := buildMessagesBatch("code", 4096, nonces, "echo", nil, cptSizing{}, 1024, 1)
	if len(batch) != len(nonces) {
		t.Fatalf("batch = %d messages sets, want %d", len(batch), len(nonces))
	}
	single, ncSingle := buildMessages("code", 4096, nonces[0], "echo", nil, cptSizing{}, 1024)
	if nc != ncSingle {
		t.Fatalf("batch needChars = %d, single (first nonce) = %d", nc, ncSingle)
	}
	if len(batch[0]) != len(single) || batch[0][0] != single[0] || batch[0][2] != single[2] {
		t.Fatalf("batch[0] differs from single build outside the nonce head")
	}
	if got := utf8.RuneCountInString(fillerOf(t, batch[0], nonces[0])); got != nc {
		t.Fatalf("filler runes = %d, want needChars %d", got, nc)
	}
	if fillerOf(t, batch[0], nonces[0]) != fillerOf(t, batch[1], nonces[1]) {
		t.Fatal("batch fillers differ between requests")
	}
	// Echo prefill is plan-level too: identical across the batch.
	if batch[0][2].Content != batch[1][2].Content {
		t.Fatal("echo prefill differs between batch requests")
	}
	if got, want := len(batch[1][1].Content), len(batch[0][1].Content); got-want != len(nonces[1])-len(nonces[0]) {
		t.Fatalf("user messages differ by %d bytes, want only the nonce delta %d", got-want, len(nonces[1])-len(nonces[0]))
	}
}

// The synthetic (no-corpus) fallback must land exactly on needChars runes
// at a large tier — the old append-and-rescan loop overshot/undershot
// depending on the filler length, and was quadratic besides.
func TestBuildMessagesSyntheticFillerExactAtLargeTier(t *testing.T) {
	msgs, nc := buildMessages("code", 131072, "n1", "free", nil, cptSizing{}, 0)
	if nc <= 0 {
		t.Fatalf("needChars = %d, want positive", nc)
	}
	if got := utf8.RuneCountInString(fillerOf(t, msgs, "n1")); got != nc {
		t.Fatalf("synthetic filler runes = %d, want needChars %d", got, nc)
	}
}

func TestBuildMessagesBatchEmptyNonces(t *testing.T) {
	if msgs, nc := buildMessagesBatch("code", 4096, nil, "free", nil, cptSizing{}, 1024, 1); msgs != nil || nc != 0 {
		t.Fatalf("empty batch = (%v, %d), want (nil, 0)", msgs, nc)
	}
}
