package bench

import (
	"embed"
	"io/fs"
	"math/rand"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// corpusdata holds the vendored real-world corpus material (creative:
// public-domain literature, code: MIT-licensed project sources). It is
// compiled into the binary so a standalone executable measures the same
// prompt material as LLM-SPEED without any external directory.
//
//go:embed all:corpusdata
var embeddedCorpus embed.FS

// embeddedCorpusRoot mirrors the vendored layout inside the embedded FS:
// corpusdata/<scenario> holds the documents for one scenario.
const embeddedCorpusRoot = "corpusdata"

// corpusExt lists the file extensions treated as corpus material. Anything
// outside this set (and the skip list below) is ignored so licensing noise
// and binaries never leak into a benchmark prompt.
var corpusExt = map[string]bool{
	".txt": true, ".md": true, ".c": true, ".h": true, ".cc": true,
	".cpp": true, ".py": true, ".go": true, ".rs": true, ".java": true,
	".json": true, ".yaml": true, ".yml": true,
}

// corpusSkip excludes provenance/licensing files that would pollute prompts.
var corpusSkip = map[string]bool{
	"license": true, "license.txt": true, "license-pg.txt": true,
	"provenance.md": true, "readme.md": true,
}

// maxCorpusFileBytes bounds a single document; larger files are skipped so a
// stray blob cannot dominate a prompt.
const maxCorpusFileBytes = 4 << 20

// LoadCorpus returns real text documents for one scenario. With an empty
// baseDir the corpus compiled into the binary is used; otherwise the
// directory is read from disk (baseDir/<scenario>, falling back to baseDir
// itself when the scenario subdirectory is absent). Files are sorted by path
// for determinism; returns nil when nothing usable is found.
func LoadCorpus(baseDir, scenario string, maxBytes int) []string {
	if baseDir == "" {
		return loadCorpusFS(embeddedCorpus, embeddedCorpusRoot, scenario, maxBytes)
	}
	return loadCorpusFS(os.DirFS(baseDir), ".", scenario, maxBytes)
}

// loadCorpusFS walks one scenario inside fsys (root-relative) and returns the
// documents in deterministic path order. Shared by the embedded and the
// on-disk loaders so both apply identical filtering rules.
func loadCorpusFS(fsys fs.FS, root, scenario string, maxBytes int) []string {
	if fsys == nil {
		return nil
	}
	base := root
	scenarioDir := path.Join(root, scenario)
	if fi, err := fs.Stat(fsys, scenarioDir); err == nil && fi.IsDir() {
		base = scenarioDir
	}

	var files []string
	_ = fs.WalkDir(fsys, base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // per-entry walk errors are skipped on purpose: the walk continues with the remaining entries
		}
		if d.IsDir() {
			// The walk root's own name can be "." (os.DirFS); only skip
			// dot-dirs strictly below the root.
			if p != base && strings.HasPrefix(d.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		name := strings.ToLower(d.Name())
		if corpusSkip[name] {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		if !corpusExt[ext] && ext != "" {
			return nil
		}
		if fi, err := d.Info(); err == nil && fi.Size() > 0 && fi.Size() <= maxCorpusFileBytes {
			files = append(files, p)
		}
		return nil
	})
	sort.Strings(files)

	entries := make([]corpusEntry, 0, len(files))
	for _, p := range files {
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			continue
		}
		s := strings.TrimSpace(string(b))
		if s == "" {
			continue
		}
		// Bound giant numeric lookup tables at load time (see
		// corpus_sanitize.go): the echo rewrite region is the window tail,
		// and a tier landing on a kgrid-style data table produced the
		// code/131072 empty-EOS failure. Sanitizing here keeps the vendored
		// corpus files pristine and shifts the corpus fingerprint so density
		// ledger anchors recalibrate from probes.
		entries = append(entries, corpusEntry{dir: path.Dir(p), name: filepath.Base(p), text: sanitizeNumericArrays(s)})
	}

	docs := prepareDocs(scenario, entries)
	total := 0
	kept := docs[:0:0]
	for _, d := range docs {
		kept = append(kept, d)
		total += len(d)
		if total >= maxBytes {
			break
		}
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

// corpusEntry is one loaded corpus file with its location metadata.
type corpusEntry struct{ dir, name, text string }

// corpusShuffleSeed fixes the block/line ordering so every run builds the
// same stream. LLM-SPEED shuffles with random.Random(0xC0DE); the exact
// ordering differs but the construction rules — block coherence, size
// filters, determinism — are the same (ADR-0005).
const corpusShuffleSeed = 0xC0DE

// prepareDocs turns raw corpus files into the per-scenario document stream:
//   - creative: line-level blocks (≥40 runes) shuffled with the fixed seed —
//     LLM-SPEED splits each file into lines and drops short ones;
//   - code: module blocks — same-dir files grouped, filename order inside a
//     block, ≥2000 runes, only the block order shuffled — so any window of
//     module scale stays internally coherent (header/implementation
//     adjacency keeps MTP-style speculative acceptance realistic);
//   - anything else: files in path order.
func prepareDocs(scenario string, entries []corpusEntry) []string {
	switch scenario {
	case "creative":
		var blocks []string
		for _, e := range entries {
			for line := range strings.SplitSeq(e.text, "\n") {
				if t := strings.TrimSpace(line); utf8.RuneCountInString(t) >= 40 {
					blocks = append(blocks, t)
				}
			}
		}
		rng := rand.New(rand.NewSource(corpusShuffleSeed)) //nolint:gosec // G404: deterministic seeded shuffle — reproducible corpus order, not a security boundary
		rng.Shuffle(len(blocks), func(i, j int) {
			blocks[i], blocks[j] = blocks[j], blocks[i]
		})
		return blocks
	case "code":
		byDir := map[string][]string{}
		for _, e := range entries {
			if utf8.RuneCountInString(e.text) < 2000 {
				continue // too short to carry long-range structure
			}
			byDir[e.dir] = append(byDir[e.dir], e.text)
		}
		dirs := make([]string, 0, len(byDir))
		for d := range byDir {
			dirs = append(dirs, d)
		}
		sort.Strings(dirs)
		blocks := make([][]string, 0, len(dirs))
		for _, d := range dirs {
			blocks = append(blocks, byDir[d])
		}
		rng := rand.New(rand.NewSource(corpusShuffleSeed)) //nolint:gosec // G404: deterministic seeded shuffle — reproducible corpus order, not a security boundary
		rng.Shuffle(len(blocks), func(i, j int) {
			blocks[i], blocks[j] = blocks[j], blocks[i]
		})
		docs := make([]string, 0, len(entries))
		for _, b := range blocks {
			docs = append(docs, b...)
		}
		return docs
	default:
		docs := make([]string, 0, len(entries))
		for _, e := range entries {
			docs = append(docs, e.text)
		}
		return docs
	}
}

// loadCorpusMap loads corpus documents for every known scenario id. An empty
// baseDir means the corpus embedded in the binary. Returns nil when no
// scenario yields material, so callers can keep the filler path.
func loadCorpusMap(baseDir string) map[string][]string {
	out := make(map[string][]string, len(ScenarioIDs()))
	for _, id := range ScenarioIDs() {
		if docs := LoadCorpus(baseDir, id, 8<<20); len(docs) > 0 {
			out[id] = docs
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// corpusFiller concatenates real corpus documents, cycling back to the first
// document when one pass is shorter than the target, to pad a prompt. It also
// returns the start offset of every placed document (ascending, stream head
// included) so the echo rewrite region can be aligned to a structural
// boundary instead of an arbitrary char offset.
func corpusFiller(docs []string, needChars int) (string, []int) {
	if len(docs) == 0 || needChars <= 0 {
		return "", nil
	}
	// Rune-based sizing: needChars is a char (rune) count, matching the
	// chars-per-token priors. Counting bytes here would shrink Chinese filler
	// to a third of the target tier.
	var sb strings.Builder
	sb.Grow(needChars * 4)
	var bounds []int
	pos := 0
	for i := 0; pos < needChars; i++ {
		if i > 0 {
			sb.WriteString("\n\n")
			pos += 2
		}
		bounds = append(bounds, pos)
		d := docs[i%len(docs)]
		sb.WriteString(d)
		pos += utf8.RuneCountInString(d)
	}
	s := sb.String()
	if rs := []rune(s); len(rs) > needChars {
		s = string(rs[:needChars])
	}
	return s, bounds
}

// alignEchoRegion returns the start index of the echo rewrite region:
// the tail `region` chars of the filler, moved forward to a structural
// boundary when one is available. Three-layer fallback (LLM-SPEED
// _align_echo_region): last document boundary leaving a region within
// [0.8×, 1.6×] the target; else the first paragraph break just after the
// raw tail start; else the raw tail start.
//
// Every offset here is a RUNE (char) index: `boundaries` are rune offsets
// (corpusFiller counts runes) and the caller slices []rune(filler) with the
// result. The paragraph-break search must therefore stay in rune space —
// byte-slicing the filler with `target` and adding a strings.Index byte
// offset back would shift the boundary by the extra bytes contributed by
// non-ASCII runes, landing the prefill start mid-identifier. That is exactly
// how the 128K-code tier produced a truncated "enum" continuation and a
// 1-token empty EOS on llama.cpp.
func alignEchoRegion(filler string, region int, boundaries []int) int {
	fr := []rune(filler)
	n := len(fr)
	if region > n {
		region = n
	}
	target := n - region
	best := -1
	for _, b := range boundaries {
		if b > n {
			break
		}
		// integer form of 0.8×region ≤ n-b ≤ 1.6×region (×5 both sides)
		if (n-b)*5 >= region*4 && (n-b)*5 <= region*8 {
			best = b
		}
	}
	if best >= 0 {
		return best
	}
	// Paragraph break ("\n\n") search, wholly in rune space.
	wEnd := minInt(target+int(0.4*float64(region)), n)
	for i := target; i+1 < wEnd; i++ {
		if fr[i] == '\n' && fr[i+1] == '\n' {
			return i + 2
		}
	}
	return target
}
