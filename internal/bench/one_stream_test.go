package bench

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// The live preview must be built from the capped head builders, not by
// copying the unbounded full-output builders on every chunk (quadratic).
// The head stays bounded while the full builders keep the whole output for
// the forensic artifact, and both previews trim to the same string.
func TestApplyDeltaPreviewHeadIsCapped(t *testing.T) {
	st := &streamState{}
	const chunk = "abcd"
	for range 2000 { // 8000 bytes of output, well past maxPreviewBytes
		if !applyDelta(map[string]any{"content": chunk}, st) {
			t.Fatal("applyDelta reported no content")
		}
	}
	if st.previewContent.Len() != 8000 {
		t.Fatalf("full preview = %d bytes, want 8000 (artifact path keeps everything)", st.previewContent.Len())
	}
	if st.headContent.Len() > maxPreviewBytes+len(chunk) {
		t.Fatalf("head preview = %d bytes, want <= %d (cap + one chunk overshoot)", st.headContent.Len(), maxPreviewBytes+len(chunk))
	}
	if got, want := trimPreview(st.headContent.String()), trimPreview(st.previewContent.String()); got != want {
		t.Fatalf("head preview trims to %q, full preview trims to %q", got, want)
	}

	// Reasoning channel mirrors the same cap.
	st2 := &streamState{}
	for range 2000 {
		applyDelta(map[string]any{"reasoning_content": chunk}, st2)
	}
	if st2.headReason.Len() > maxPreviewBytes+len(chunk) {
		t.Fatalf("reasoning head = %d bytes, want <= %d", st2.headReason.Len(), maxPreviewBytes+len(chunk))
	}
	if got, want := trimPreview(st2.headReason.String()), trimPreview(st2.previewReason.String()); got != want {
		t.Fatalf("reasoning head trims to %q, full trims to %q", got, want)
	}
}

// consumeStream emits one preview per content chunk, each bounded, and the
// last one equals the trimmed full output.
func TestConsumeStreamPreviewUsesCappedHead(t *testing.T) {
	const chunks = 2000
	var sb strings.Builder
	for range chunks {
		fmt.Fprintf(&sb, "data: {\"choices\":[{\"delta\":{\"content\":\"abcd\"}}]}\n\n")
	}
	sb.WriteString("data: [DONE]\n\n")

	var previews []string
	bc := &BenchmarkClient{}
	st, err := bc.consumeStream(context.Background(), RequestParams{
		OnPreview: func(p string) { previews = append(previews, p) },
	}, time.Now(), strings.NewReader(sb.String()))
	if err != nil {
		t.Fatalf("consumeStream: %v", err)
	}
	if len(previews) != chunks {
		t.Fatalf("previews = %d, want one per chunk (%d)", len(previews), chunks)
	}
	for i, p := range previews {
		if len(p) > maxPreviewBytes+len("…") {
			t.Fatalf("preview %d = %d bytes, exceeds cap", i, len(p))
		}
	}
	full := strings.Repeat("abcd", chunks)
	if got, want := previews[len(previews)-1], trimPreview(full); got != want {
		t.Fatalf("last preview = %q…, want %q…", got[:min(len(got), 20)], want[:min(len(want), 20)])
	}
	if st.previewContent.Len() != len(full) {
		t.Fatalf("stream state full preview = %d bytes, want %d", st.previewContent.Len(), len(full))
	}
}
