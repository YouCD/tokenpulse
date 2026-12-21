package bench

import (
	"testing"
	"time"
)

// BenchmarkLoadCorpusMap measures what every Run() pays at startup: reading
// and sanitizing the embedded corpus (immutable for the process lifetime).
func BenchmarkLoadCorpusMap(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = loadCorpusMap("")
	}
}

func TestLoadCorpusMapCost(t *testing.T) {
	start := time.Now()
	docs := loadCorpusMap("")
	t.Logf("loadCorpusMap: %v, scenarios=%d", time.Since(start), len(docs))
	for id, d := range docs {
		chars := 0
		for _, s := range d {
			chars += len(s)
		}
		t.Logf("  %s: %d docs, %.1fMB", id, len(d), float64(chars)/1e6)
	}
}

// BenchmarkCheckBatch measures the O(n²) flush check at realistic conc.
func BenchmarkCheckBatch(b *testing.B) {
	ad := NewAnomalyDetector()
	mk := func(n int) []*RequestResult {
		out := make([]*RequestResult, n)
		for i := range n {
			out[i] = &RequestResult{
				ReqI: i, OutTokens: 512, TTFT: 200, DecodeWindow: 5000,
				DecodeSpeed: 100, PromptTokens: 4096, UsageReal: true,
			}
		}
		return out
	}
	for _, n := range []int{1, 4, 8, 16} {
		b.Run(map[int]string{1: "conc1", 4: "conc4", 8: "conc8", 16: "conc16"}[n], func(b *testing.B) {
			reqs := mk(n)
			for b.Loop() {
				_ = ad.CheckBatch(reqs, 512)
			}
		})
	}
}

// BenchmarkCorpusFillerLarge measures the filler builder at the top tier.
func BenchmarkCorpusFillerLarge(b *testing.B) {
	corpus := LoadCorpus("", "code", maxCorpusFileBytes)
	b.ReportAllocs()
	for b.Loop() {
		_, _ = corpusFiller(corpus, 500000) // ~128K-token tier sizing
	}
}

// TestCorpusSizeVsCaps checks whether the embedded corpus totals stay below
// both LoadCorpus truncation caps (LedgerKey uses 4MB, loadCorpusMap 8MB):
// if a scenario ever exceeds 4MB the two paths fingerprint DIFFERENT document
// sets and the recheck corrections read a different ledger key than the
// runner writes.
func TestCorpusSizeVsCaps(t *testing.T) {
	for _, id := range ScenarioIDs() {
		full := LoadCorpus("", id, maxCorpusFileBytes) // LedgerKey's cap (4MB)
		mapCap := LoadCorpus("", id, 8<<20)            // loadCorpusMap's cap (8MB)
		b := 0
		for _, s := range full {
			b += len(s)
		}
		t.Logf("%s: ledgerKeyCap=%d docs (%.2fMB), mapCap=%d docs", id, len(full), float64(b)/1e6, len(mapCap))
		if len(full) != len(mapCap) {
			t.Errorf("%s: TRUNCATION MISMATCH between 4MB and 8MB caps — fingerprint divergence", id)
		}
	}
}
