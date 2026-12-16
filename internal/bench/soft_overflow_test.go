package bench

import (
	"strings"
	"testing"
)

// mkStream builds a streamState carrying the given content/reasoning text the
// way applyDelta would accumulate it, so isSoftCtxOverflow sees realistic state.
func mkStream(content, reasoning string) *streamState {
	st := &streamState{}
	if content != "" {
		st.textLen += len(content)
		st.previewContent.WriteString(content)
	}
	if reasoning != "" {
		st.reasonLen += len(reasoning)
		st.previewReason.WriteString(reasoning)
	}
	return st
}

func TestIsSoftCtxOverflow(t *testing.T) {
	cases := []struct {
		name      string
		content   string
		reasoning string
		want      bool
	}{
		{"exact placeholder", "prompt too long", "", true},
		{"case-insensitive", "Prompt Too Long", "", true},
		{"surrounding whitespace", "  prompt too long  ", "", true},
		{"placeholder in reasoning channel", "", "prompt too long", true},
		{"placeholder with trailing punctuation", "prompt too long.", "", true},
		{"empty stream", "", "", false},
		{"normal short answer", "Here is the story.", "", false},
		// A reply that merely contains the phrase but is longer than the gate
		// is a real answer, not the placeholder: length gate keeps it out.
		{"long reply containing phrase", strings.Repeat("a", 10) + "prompt too long" + strings.Repeat("b", 40), "", false},
		{"exactly at the char gate", "prompt too long!!!", "", true}, // 18 chars <= 32
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := isSoftCtxOverflow(mkStream(tc.content, tc.reasoning))
			if got != tc.want {
				t.Fatalf("isSoftCtxOverflow(content=%q, reasoning=%q) = %v, want %v",
					tc.content, tc.reasoning, got, tc.want)
			}
		})
	}
}

// TestSoftOverflowErrPrefixStable pins the contract between one.go (which writes
// the failure text) and point.go (which keys on a prefix to tag ctx_overflow).
// If the prefix drifts, the tag silently stops firing — so both sides must agree.
func TestSoftOverflowErrPrefixStable(t *testing.T) {
	if !strings.Contains(softCtxOverflowErrMsg, "context overflow (soft)") {
		t.Fatalf("softCtxOverflowErrMsg must contain the stable prefix point.go keys on; got %q", softCtxOverflowErrMsg)
	}
}
