package bench

import "testing"

// TestAlignEchoRegionParagraphBreakRuneSafe is a regression test for the
// 128K code tier empty-output failure. The paragraph-break layer of
// alignEchoRegion used to byte-slice the filler with a rune index and add a
// strings.Index byte offset back onto it, so when non-ASCII runes preceded
// the window the returned start was shifted off the real boundary and landed
// mid-identifier (a truncated enum continuation that drove llama.cpp to a
// 1-token empty EOS). The start must be a rune index immediately after the
// paragraph break that lies inside the alignment window.
func TestAlignEchoRegionParagraphBreakRuneSafe(t *testing.T) {
	const region = 1000
	const nl = rune(10)
	var fr []rune
	// 2000 CJK runes (3 bytes each in UTF-8) before the window make byte and
	// rune offsets diverge by 4000, so a byte-indexed window lands elsewhere.
	for i := 0; i < 2000; i++ {
		fr = append(fr, rune(0x5B57))
	}
	for i := 0; i < 1000; i++ {
		fr = append(fr, 'a')
	}
	// Paragraph break at a known rune index, inside [target, target+0.4*region).
	breakIdx := len(fr)
	fr = append(fr, nl, nl)
	// Tail sized so target = len-region lands 100 runes before breakIdx.
	for i := 0; i < region-102; i++ {
		fr = append(fr, 'b')
	}
	filler := string(fr)

	start := alignEchoRegion(filler, region, nil)
	got := []rune(filler)

	if start != breakIdx+2 {
		t.Fatalf("alignEchoRegion start = %d, want %d (immediately after the paragraph break at rune %d)", start, breakIdx+2, breakIdx)
	}
	if got[start-2] != nl || got[start-1] != nl {
		t.Errorf("start = %d is not after a paragraph break (runes %d, %d)", start, got[start-2], got[start-1])
	}
	// The rewritten prefill must begin at a line start, never mid-identifier.
	if got[start-1] != nl {
		t.Errorf("prefill at start = %d begins mid-line (previous rune %d)", start, got[start-1])
	}
}
