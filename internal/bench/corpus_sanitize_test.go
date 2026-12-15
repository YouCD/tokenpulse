package bench

import (
	"fmt"
	"strings"
	"testing"
)

// TestSanitizeNumericArraysBoundsKgridTable is the regression test for the
// code/131072 empty-EOS failure: a kgrid-style lookup table (512 integer
// entries) in the corpus became the echo rewrite region's tail, and every
// model/backend tested refused to generate on the degenerate "refactor this
// table" task. The sanitizer must bound the table while leaving the
// declaration, the first entries, and all surrounding code intact.
func TestSanitizeNumericArraysBoundsKgridTable(t *testing.T) {
	var doc strings.Builder
	doc.WriteString("static void some_helper(void) {\n    int x = 0;\n    (void) x;\n}\n\n")
	doc.WriteString("static const uint16_t kgrid_2bit_512[512] = {\n")
	for i := 0; i < 512; i++ {
		fmt.Fprintf(&doc, "    %d,\n", i)
	}
	doc.WriteString("};\n\nstatic int use_grid(void) { return kgrid_2bit_512[0]; }\n")
	src := doc.String()

	out := sanitizeNumericArrays(src)

	if !strings.Contains(out, "static const uint16_t kgrid_2bit_512[512] = {") {
		t.Fatal("declaration was lost")
	}
	if !strings.Contains(out, "further numeric entries elided") {
		t.Fatal("elision marker missing")
	}
	if !strings.Contains(out, "480 further numeric entries elided") {
		t.Errorf("elision count wrong: want 480 (512-32), got:\n%s", excerptAround(out, "elided"))
	}
	if !strings.Contains(out, "static int use_grid(void) { return kgrid_2bit_512[0]; }") {
		t.Fatal("code after the table was altered")
	}
	if !strings.Contains(out, "static void some_helper(void)") {
		t.Fatal("code before the table was altered")
	}
	// The bounded table must keep exactly sanitizeKeepEntries entries.
	entries := largestNumericInitializer(t, out)
	if entries != sanitizeKeepEntries {
		t.Errorf("bounded table has %d entries, want %d", entries, sanitizeKeepEntries)
	}
	// Entry 33+ values must be gone (kept entries are 0..31).
	if strings.Contains(out, "297") {
		t.Error("entries beyond the bound survived")
	}
	// Idempotence.
	if again := sanitizeNumericArrays(out); again != out {
		t.Error("sanitizeNumericArrays is not idempotent")
	}
}

// TestSanitizeNumericArraysLeavesNormalCodeAlone pins the conservative scope:
// small numeric arrays, struct/string initializers, and ordinary code pass
// through byte-identical.
func TestSanitizeNumericArraysLeavesNormalCodeAlone(t *testing.T) {
	cases := []string{
		// 10-entry numeric array: below the bound.
		"static const int masks[10] = {1, 2, 3, 4, 5, 6, 7, 8, 9, 10};\n",
		// Struct array: entries are not numeric.
		"static const struct kv pairs[] = {{1, \"a\"}, {2, \"b\"}};\n",
		// String initializer.
		"static const char *names[] = {\"alpha\", \"beta\"};\n",
		// Hex floats and suffixes in a small table stay untouched.
		"static const float w[8] = {0x1.0p3f, 0.5f, 1e-3, 2.0, -1.5, 3.0, 4.0, 5.0};\n",
		// Comparison operators must not be mistaken for initializers.
		"if (a == b) { c = d; }\n",
		// Nested brace depth: a 70-entry array of 2-element structs is not a
		// flat numeric table (entries contain braces → not numeric).
		"static const struct pt pts[70] = {" + strings.Repeat("{1, 2},", 70) + "};\n",
	}
	for _, src := range cases {
		if out := sanitizeNumericArrays(src); out != src {
			t.Errorf("input altered:\n--- got ---\n%s\n--- want ---\n%s", out, src)
		}
	}
}

// TestSanitizeNumericArraysHexTable checks hex integer tables (kvalues-style)
// are bounded too.
func TestSanitizeNumericArraysHexTable(t *testing.T) {
	var doc strings.Builder
	doc.WriteString("static const uint8_t kvalues[300] = {\n")
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&doc, "    0x%02X,\n", i%256)
	}
	doc.WriteString("};\n")
	out := sanitizeNumericArrays(doc.String())
	if !strings.Contains(out, "268 further numeric entries elided") {
		t.Errorf("hex table not bounded correctly:\n%s", excerptAround(out, "elided"))
	}
	if n := largestNumericInitializer(t, out); n != sanitizeKeepEntries {
		t.Errorf("hex table entries = %d, want %d", n, sanitizeKeepEntries)
	}
}

// TestEmbeddedCodeCorpusHasNoGiantNumericTables walks the real embedded code
// corpus and asserts no document retains an unbounded numeric table — the
// property that makes every possible window tail safe for echo mode.
func TestEmbeddedCodeCorpusHasNoGiantNumericTables(t *testing.T) {
	docs := LoadCorpus("", "code", 8<<20)
	if len(docs) == 0 {
		t.Fatal("embedded code corpus is empty")
	}
	quants := 0
	for _, d := range docs {
		if strings.Contains(d, "kgrid_2bit_512") {
			quants++
			// The kgrid declarations must survive, bounded.
			if !strings.Contains(d, "further numeric entries elided") {
				t.Error("ggml-quants.c kgrid table not bounded")
			}
		}
		if n := largestNumericInitializerOf(t, d); n > sanitizeMinEntries {
			t.Errorf("document still contains a %d-entry numeric table (bound is %d):\n%s",
				n, sanitizeMinEntries, excerptAround(d, "elided"))
		}
	}
	if quants == 0 {
		t.Error("expected the sanitized ggml-quants.c document in the corpus")
	}
}

// TestCodeEchoTailNotNumericTable is the end-to-end regression for the failing
// tier: for filler windows around the code/131072 sizing, the echo rewrite
// region (tail of the material, aligned like buildMessages does) must not be
// dominated by a numeric table.
func TestCodeEchoTailNotNumericTable(t *testing.T) {
	docs := LoadCorpus("", "code", 8<<20)
	if len(docs) == 0 {
		t.Fatal("embedded code corpus is empty")
	}
	for _, needChars := range []int{430_000, 455_949, 480_000} {
		filler, bounds := corpusFiller(docs, needChars)
		fr := []rune(filler)
		region := minInt(len(fr), scenarioDefs["code"].EchoRegionChars)
		start := alignEchoRegion(filler, region, bounds)
		tail := string(fr[start:])
		if n := largestNumericInitializerOf(t, tail); n > sanitizeMinEntries {
			t.Errorf("needChars=%d: echo region contains a %d-entry numeric table", needChars, n)
		}
		// And the raw window tail (what the model reads last) too.
		rawTail := string(fr[maxInt(0, len(fr)-6000):])
		if n := largestNumericInitializerOf(t, rawTail); n > sanitizeMinEntries {
			t.Errorf("needChars=%d: window tail contains a %d-entry numeric table", needChars, n)
		}
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// largestNumericInitializer returns the entry count of the largest numeric
// array literal in text (0 when none exceeds a handful of entries).
func largestNumericInitializer(t *testing.T, text string) int {
	t.Helper()
	best := 0
	pos := 0
	for {
		open := nextInitializer(text, pos)
		if open < 0 {
			return best
		}
		close := matchingBrace(text, open)
		if close < 0 {
			return best
		}
		entries := splitTopLevel(text[open+1 : close])
		if len(entries) > best && numericRatio(entries) >= sanitizeMinNumericRatio {
			best = len(entries)
		}
		pos = close + 1
	}
}

func largestNumericInitializerOf(t *testing.T, text string) int {
	t.Helper()
	return largestNumericInitializer(t, text)
}

func excerptAround(s, marker string) string {
	i := strings.Index(s, marker)
	if i < 0 {
		if len(s) > 300 {
			return s[:300] + "…"
		}
		return s
	}
	lo := i - 150
	if lo < 0 {
		lo = 0
	}
	hi := i + 150
	if hi > len(s) {
		hi = len(s)
	}
	return s[lo:hi]
}
