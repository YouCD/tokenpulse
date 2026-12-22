package bench

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// BenchmarkBuildMessagesLargeTier measures prompt construction cost for a big
// context tier (the per-request cost paid `conc` times per point).
func BenchmarkBuildMessagesLargeTier(b *testing.B) {
	corpus := LoadCorpus("", "code", maxCorpusFileBytes)
	for _, tier := range []int{4096, 32768, 131072} {
		b.Run(fmt.Sprintf("code/%dK", tier/1024), func(b *testing.B) {
			for b.Loop() {
				buildMessages("code", tier, "bench-nonce-0", "free", corpus, cptSizing{}, 512)
			}
		})
	}
	b.Run("creative/131072", func(b *testing.B) {
		corpus := LoadCorpus("", "creative", maxCorpusFileBytes)
		for b.Loop() {
			buildMessages("creative", 131072, "bench-nonce-0", "free", corpus, cptSizing{}, 512)
		}
	})
}

// BenchmarkBuildMessagesConcBurst simulates runPointOnce building msgsList
// for conc concurrent requests (the real call pattern): one plan, one
// assembly per nonce.
func BenchmarkBuildMessagesConcBurst(b *testing.B) {
	corpus := LoadCorpus("", "code", maxCorpusFileBytes)
	nonces := make([]string, 8)
	for i := range nonces {
		nonces[i] = fmt.Sprintf("nonce-%d", i)
	}
	b.ResetTimer()
	for b.Loop() {
		_, _ = buildMessagesBatch("code", 32768, nonces, "free", corpus, cptSizing{}, 512, 1)
	}
}

// BenchmarkStreamPreviewCopy measures consumeStream's per-token preview
// path after the capped-head fix: applyDelta grows the full builder but
// only the bounded head is copied for the preview.
func BenchmarkStreamPreviewCopy(b *testing.B) {
	for _, n := range []int{512, 4096} {
		b.Run(fmt.Sprintf("%dtokens", n), func(b *testing.B) {
			b.ResetTimer()
			for b.Loop() {
				st := &streamState{}
				for range n {
					applyDelta(map[string]any{"content": strings.Repeat("x", 4)}, st)
					pv := st.headContent.String()
					_ = trimPreview(pv)
				}
			}
		})
	}
}

// BenchmarkTrimPreview checks the per-token truncation cost.
func BenchmarkTrimPreview(b *testing.B) {
	long := strings.Repeat("你", 4000) // > maxPreviewBytes
	for b.Loop() {
		_ = trimPreview(long)
	}
}

// BenchmarkCorpusFP measures corpus fingerprinting (memoized in practice; this
// shows the cost when it is NOT memoized, e.g. LedgerKey's first call).
func BenchmarkCorpusFP(b *testing.B) {
	corpus := LoadCorpus("", "code", maxCorpusFileBytes)
	b.ResetTimer()
	for b.Loop() {
		_ = corpusFP(corpus)
	}
}

func BenchmarkLedgerAdd(b *testing.B) {
	anchors := make([][2]float64, 0, 96)
	for i := range 96 {
		anchors = append(anchors, [2]float64{float64(1000 * (i + 1)), float64(500 * (i + 1))})
	}
	b.ResetTimer()
	for b.Loop() {
		_ = ledgerAdd(anchors, 97000, 48500)
	}
}

func TestSanityTiming(t *testing.T) {
	corpus := LoadCorpus("", "code", maxCorpusFileBytes)
	start := time.Now()
	for i := range 8 {
		buildMessages("code", 131072, fmt.Sprintf("n-%d", i), "free", corpus, cptSizing{}, 512)
	}
	t.Logf("8x buildMessages @131072tok: %v", time.Since(start))
}
