package bench

import (
	"fmt"
	"strings"
)

// Numeric-table bounding for corpus documents.
//
// Root cause of the code/131072 empty-EOS failure (2026-12-15 forensics,
// see /home/ycd/tmp/dsh/128k): the echo rewrite region is the tail of the
// reference material, and the filler window is always a prefix of the corpus
// stream (nested-prefix property, ADR-0005), so whatever sits at the window
// end becomes the echo target. The code corpus contains six giant numeric
// lookup tables in ggml/src/ggml-quants.c (kgrid_256/512, kgrid_2bit_256/512/
// 1024, kgrid_1bit_2048 — ~4600 integer entries, >30K chars). When a tier's
// window ended on one of them, the echo task ("refactor the last ~4000 chars
// of code") became degenerate: a lookup table cannot be meaningfully refactored
// and cannot fit the length guidance. Every backend/model tested reacted by
// refusing to generate — 1-token empty EOS on llama.cpp (Q4_K/IQ4_XS/IQ3_XXS)
// or 1024 tokens of pure deliberation until budget exhaustion on FP8 vLLM —
// while the same payloads with a code-dominated tail produced 1024 grounded
// tokens (single-variable bisection: cutting the window before the first
// kgrid table flipped the result at every cut point).
//
// The fix bounds every giant numeric array literal at corpus load time (in
// memory; the vendored files stay pristine): declarations and the first
// sanitizeKeepEntries entries survive, the rest collapses into an elision
// comment. No window of the sanitized stream can then end on a data table,
// regardless of tier, corpus ordering, or density calibration. The corpus
// fingerprint (corpusFP) changes, which invalidates old density anchors by
// design — the ledger recalibrates from probes on the next run.

const (
	// sanitizeMinEntries is the exclusive lower bound on initializer entry
	// count for bounding: real code has plenty of small numeric initializers
	// (mask tables, small enums); only lookup-scale tables are touched.
	sanitizeMinEntries = 64
	// sanitizeKeepEntries bounds what survives: enough of the table to keep
	// the declaration and the first entries realistic, few enough that the
	// literal cannot dominate an echo region.
	sanitizeKeepEntries = 32
	// sanitizeMinNumericRatio is the share of purely numeric entries above
	// which an initializer counts as a data table (0.9 tolerates a stray
	// comment or empty slot but rejects struct/string arrays).
	sanitizeMinNumericRatio = 0.9
)

// sanitizeNumericArrays rewrites every numeric array literal in text with more
// than sanitizeMinEntries top-level entries (and numeric ratio above
// sanitizeMinNumericRatio) down to sanitizeKeepEntries entries plus an elision
// comment. All other text is returned byte-identical; the function is
// idempotent.
func sanitizeNumericArrays(text string) string {
	var sb strings.Builder
	sb.Grow(len(text))
	pos := 0
	for {
		open := nextInitializer(text, pos)
		if open < 0 {
			sb.WriteString(text[pos:])
			return sb.String()
		}
		close := matchingBrace(text, open)
		if close < 0 { // unbalanced (scanner corruption or malformed C): skip this
			sb.WriteString(text[pos : open+1]) // brace and keep scanning after it
			pos = open + 1
			continue
		}
		body := text[open+1 : close]
		entries := splitTopLevel(body)
		if len(entries) <= sanitizeMinEntries || numericRatio(entries) < sanitizeMinNumericRatio {
			sb.WriteString(text[pos : close+1])
			pos = close + 1
			continue
		}
		// Bound the table: keep the first sanitizeKeepEntries entries
		// verbatim (body[:cutPos] ends right after their trailing comma),
		// then an elision comment; the original closing brace is kept.
		cutPos := entryCutPos(body, sanitizeKeepEntries)
		n := len(entries) - sanitizeKeepEntries
		sb.WriteString(text[pos : open+1])
		sb.WriteString(body[:cutPos])
		fmt.Fprintf(&sb, "\n\t/* … %d further numeric entries elided (lookup-table bound) … */\n\t", n)
		sb.WriteString(text[close : close+1]) // just the closing brace — not the rest of the doc
		pos = close + 1
	}
}

// nextInitializer returns the index of the `{` that opens the next array
// initializer at or after pos — a `{` whose preceding non-whitespace char is
// `=` (and not the second `=` of a comparison) — or -1. Scanning only for
// `=`-initializers skips compound literals and brace-enclosed blocks, which
// are never giant numeric tables.
func nextInitializer(text string, pos int) int {
	for i := pos; i < len(text); i++ {
		if text[i] != '{' {
			continue
		}
		j := i - 1
		for j >= 0 && isSpaceByte(text[j]) {
			j--
		}
		if j >= 0 && text[j] == '=' && (j == 0 || text[j-1] != '=') {
			return i
		}
	}
	return -1
}

func isSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// matchingBrace returns the index of the `}` matching the `{` at open, or -1
// when unbalanced. String/rune literals and comments are skipped so braces
// inside them cannot corrupt the match.
func matchingBrace(text string, open int) int {
	depth := 0
	for i := open; i < len(text); i++ {
		switch text[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		case '"':
			i = skipString(text, i, '"')
		case '\'':
			i = skipString(text, i, '\'')
		case '/':
			if i+1 < len(text) && text[i+1] == '/' {
				for i+1 < len(text) && text[i+1] != '\n' {
					i++
				}
			} else if i+1 < len(text) && text[i+1] == '*' {
				i += 2
				for i+1 < len(text) && !(text[i] == '*' && text[i+1] == '/') {
					i++
				}
				i++ // land on the comment's final '/'
			}
		}
	}
	return -1
}

// skipString returns the index of the closing quote of a string/rune literal
// starting at i (backslash escapes handled; the opening quote itself never
// matches). Returns len(text)-1 when unterminated; a newline ends the scan
// early for both literal kinds so a stray quote cannot swallow the document.
func skipString(text string, i int, quote byte) int {
	for j := i + 1; j < len(text); j++ {
		if text[j] == '\\' {
			j++
			continue
		}
		if text[j] == quote {
			return j
		}
		if text[j] == '\n' {
			return len(text) - 1
		}
	}
	return len(text) - 1
}

// splitTopLevel splits an initializer body on commas that sit at brace depth 0
// (and outside string/char literals and comments), returning one trimmed entry
// per non-empty slot. Empty slots (leading/trailing commas) are dropped so
// entry counts reflect real elements.
func splitTopLevel(body string) []string {
	var out []string
	depth := 0
	segStart := 0
	flush := func(commaIdx int) {
		if seg := strings.TrimSpace(body[segStart:commaIdx]); seg != "" &&
			!strings.HasPrefix(seg, "//") && !strings.HasPrefix(seg, "/*") {
			// comment-only slots are not elements (the elision marker itself
			// lands in such a slot after bounding)
			out = append(out, seg)
		}
		segStart = commaIdx + 1 // past the delimiter, so later segments stay clean
	}
	i := 0
	for i < len(body) {
		c := body[i]
		switch {
		case c == '{':
			depth++
			i++
		case c == '}':
			depth--
			i++
		case c == ',' && depth == 0:
			flush(i)
			i++
		case c == '"':
			i = skipString(body, i, '"') + 1
		case c == '\'':
			i = skipString(body, i, '\'') + 1
		case c == '/' && i+1 < len(body) && body[i+1] == '/':
			for i+1 < len(body) && body[i+1] != '\n' {
				i++
			}
			i++
		case c == '/' && i+1 < len(body) && body[i+1] == '*':
			i += 2
			for i+1 < len(body) && !(body[i] == '*' && body[i+1] == '/') {
				i++
			}
			i += 2
		default:
			i++
		}
	}
	flush(len(body))
	return out
}

// numericRatio is the share of entries that are pure numeric literals.
func numericRatio(entries []string) float64 {
	if len(entries) == 0 {
		return 0
	}
	num := 0
	for _, s := range entries {
		if isNumericLiteral(s) {
			num++
		}
	}
	return float64(num) / float64(len(entries))
}

// isNumericLiteral reports whether an initializer entry is a numeric literal:
// decimal or hex, optional sign, C digit separators and f/u/l suffixes.
func isNumericLiteral(s string) bool {
	s = strings.ReplaceAll(s, "_", "")
	if s == "" {
		return false
	}
	if s[0] == '+' || s[0] == '-' {
		s = s[1:]
	}
	if len(s) >= 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X') {
		return allHexDigits(s[2:])
	}
	dot, digits, exp := false, false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			digits = true
		case c == '.' && !dot && !exp:
			dot = true
		case (c == 'e' || c == 'E') && !exp && digits:
			exp = true
			if i+1 < len(s) && (s[i+1] == '+' || s[i+1] == '-') {
				i++
			}
		case c == 'f' || c == 'F' || c == 'u' || c == 'U' || c == 'l' || c == 'L':
			if i != len(s)-1 { // suffix only at the end
				return false
			}
		default:
			return false
		}
	}
	return digits
}

func allHexDigits(s string) bool {
	if s == "" {
		return false
	}
	n := len(s)
	if n >= 1 {
		c := s[n-1]
		if c == 'u' || c == 'U' || c == 'l' || c == 'L' {
			s = s[:n-1]
			n--
		}
	}
	if n >= 2 {
		c0, c1 := s[n-2], s[n-1]
		if (c0 == 'u' || c0 == 'U' || c0 == 'l' || c0 == 'L') && (c1 == 'u' || c1 == 'U' || c1 == 'l' || c1 == 'L') {
			s = s[:n-2]
		}
	}
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// entryCutPos returns the body offset just past the trailing comma of the
// k-th top-level entry (1-based), i.e. the cut point keeping the first k
// entries verbatim. Assumes the body has more than k top-level entries.
func entryCutPos(body string, k int) int {
	depth := 0
	count := 0
	for i := 0; i < len(body); i++ {
		c := body[i]
		switch {
		case c == '{':
			depth++
		case c == '}':
			depth--
		case c == ',':
			if depth == 0 {
				count++
				if count == k {
					return i + 1
				}
			}
		case c == '"':
			i = skipString(body, i, '"')
		case c == '\'':
			i = skipString(body, i, '\'')
		}
	}
	return len(body)
}
