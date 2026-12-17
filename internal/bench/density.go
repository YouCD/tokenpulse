package bench

import (
	"crypto/sha1" //nolint:gosec // G505: non-cryptographic corpus fingerprint — key stability across versions outweighs hash strength
	"encoding/hex"
	"io"
	"sort"
	"sync"
	"time"

	"github.com/youcd/toolkit/log"
)

// Cross-run persisted density ledger (LLM-SPEED density-ledger v2, ported to
// SQLite). One key per (model, scenario, corpus fingerprint); under a key sit
// one or more sub-tables — one per tokenizer caliber — each holding
// piecewise anchors (filler chars, measured prompt_tokens). Construction
// interpolates between the two anchors bracketing the target tier instead of
// extrapolating one slope across a density step (the +38.5% class of incident);
// below the smallest anchor it refuses to extrapolate, above the largest it
// follows the last segment.
//
// Attribution is by observed density, not an exact fingerprint: probe
// readings carry ~1% inherent jitter, so a 5% relative tolerance groups
// same-tokenizer deployments together and only a real vocabulary change
// opens a new sub-table (max 3, LRU by last use).
const (
	DensityLedgerMaxPoints    = 96   // anchor cap; thinning keeps the max anchor
	DensityLedgerMergeChars   = 64   // anchors within this char delta merge (new wins)
	DensityLedgerTol          = 0.05 // sub-table attribution tolerance
	DensityLedgerMaxSubtables = 3    // sub-tables per key, LRU evicted
	DensityLedgerCoverRatio   = 1.25 // tier up to 1.25× max anchor still covered
	// ledgerDownExtrapTol allows a multiplicative-anchor estimate when the target
	// sits just BELOW the smallest anchor (target >= minTok*tol). Tight on
	// purpose: large downward extrapolation once produced a +89.7% deviation, so
	// beyond this tolerance ledgerInterp still refuses and the caller falls back
	// to the prior; inside it density is treated as locally constant
	// (chars ≈ minChars * target / minTokens).
	ledgerDownExtrapTol = 0.95
)

// DensitySub is one tokenizer caliber's piecewise density table.
type DensitySub struct {
	Density float64      `json:"density"`          // caliber density at table creation
	Source  string       `json:"source,omitempty"` // deployment that created the table (never overwritten)
	Seen    float64      `json:"seen"`             // last-use timestamp for LRU
	Anchors [][2]float64 `json:"anchors"`          // [filler chars, prompt_tokens], char-ascending, token-monotonic
}

// DensityObs is one persisted density observation. The store is append-only:
// writers INSERT rows and never read-modify-write, so there is no
// load-merge-save window and concurrent runs cannot lose each other's
// observations. Sub-tables and anchors are a read-side materialization of
// these rows (ledgerNoteInto), never a second source of truth.
type DensityObs struct {
	Chars  float64 // filler chars of the observation
	Real   float64 // measured prompt_tokens
	Dens   float64 // observed chars/token (attribution key)
	Source string  // deployment that made the reading
	Seen   float64 // unix ts, LRU input
	// Tier is the scenario tier (prompt label) measured; 0 on legacy rows.
	// Corrections read a tier's own history through it (see CorrectionScales).
	Tier int
}

// DensityStore persists density observations (SQLite in production).
type DensityStore interface {
	LoadRaw(key string) ([]DensityObs, error)
	Append(key string, o DensityObs) error
}

// DensityLedger caches the materialized sub-tables per key for one run and
// appends every observation to the store as it is measured.
type DensityLedger struct {
	store DensityStore
	mu    sync.Mutex
	subs  map[string][]DensitySub // cached materialized view, lazily loaded
	// fps memoizes the corpus fingerprint per scenario. The corpus documents
	// for one scenario are fixed for the ledger's lifetime (loaded once per
	// run), and hashing them (sha1 over megabytes) on every needChars/note
	// call — sizing runs once per concurrent request of every point — was
	// pure waste.
	fps map[string]string
}

// NewDensityLedger wires the ledger to a store; a nil store disables it.
func NewDensityLedger(store DensityStore) *DensityLedger {
	if store == nil {
		return nil
	}
	return &DensityLedger{store: store, subs: map[string][]DensitySub{}, fps: map[string]string{}}
}

// corpusFP fingerprints the embedded corpus stream for a scenario so content
// changes (vendored updates, fallback pool swaps) invalidate old tables
// instead of slicing new content with old densities.
func corpusFP(docs []string) string {
	if len(docs) == 0 {
		return ""
	}
	// Feed the hash doc-by-doc instead of Join-ing the whole corpus into one
	// allocation: the fingerprint byte sequence (and therefore the value) is
	// identical to strings.Join(docs, "\x00"), so existing ledger keys stay
	// valid, but the hot path no longer copies every corpus on each call.
	h := sha1.New() //nolint:gosec // G401: fingerprint only, not a security boundary
	for i, d := range docs {
		if i > 0 {
			h.Write([]byte{0})
		}
		_, _ = io.WriteString(h, d)
	}
	sum := h.Sum(nil)
	return hex.EncodeToString(sum)[:12]
}

func ledgerKey(model, scenario, fp string) string {
	return model + "|" + scenario + "@" + fp
}

// ledgerKeyFPMu/ledgerKeyFPs memoize the embedded-corpus fingerprint per
// scenario. The embedded corpus is immutable within the process, and
// LedgerKey is called per scenario on every recheck request (tierHistory),
// re-walking and re-hashing megabytes of corpus each time otherwise.
var (
	ledgerKeyFPMu sync.Mutex
	ledgerKeyFPs  = map[string]string{}
)

// LedgerKey returns the persisted ledger key for one (model, scenario) using
// the embedded corpus fingerprint, so server-side corrections can read a
// scenario's build history without a runner. ok=false when the scenario has
// no corpus material (nothing was ever persisted under a key).
func LedgerKey(model, scenario string) (string, bool) {
	ledgerKeyFPMu.Lock()
	fp, ok := ledgerKeyFPs[scenario]
	ledgerKeyFPMu.Unlock()
	if !ok {
		fp = corpusFP(LoadCorpus("", scenario, maxCorpusFileBytes))
		ledgerKeyFPMu.Lock()
		ledgerKeyFPs[scenario] = fp
		ledgerKeyFPMu.Unlock()
	}
	if fp == "" {
		return "", false
	}
	return ledgerKey(model, scenario, fp), true
}

// Subs returns the materialized sub-tables for a key (diagnostics/tests).
func (d *DensityLedger) Subs(model, scenario string, docs []string) []DensitySub {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	fp := d.fpFor(scenario, docs)
	if fp == "" {
		return nil
	}
	subs, _ := d.loadLocked(ledgerKey(model, scenario, fp))
	// Deep-copy: the cached view must not be mutable (or raceable) through the
	// slice handed to diagnostics/tests.
	out := make([]DensitySub, len(subs))
	for i, s := range subs {
		out[i] = s
		out[i].Anchors = append([][2]float64(nil), s.Anchors...)
	}
	return out
}

// fpFor returns the corpus fingerprint for a scenario, memoized after the
// first computation (callers must hold d.mu). See the fps field comment.
func (d *DensityLedger) fpFor(scenario string, docs []string) string {
	if fp, ok := d.fps[scenario]; ok {
		return fp
	}
	fp := corpusFP(docs)
	if d.fps == nil {
		d.fps = map[string]string{}
	}
	d.fps[scenario] = fp
	return fp
}

// note records one measured observation: appends it to the store (the only
// persistent write path) and folds it into the cached sub-tables so later
// tiers of the same run benefit immediately. Store errors are best-effort:
// the in-run cache stays authoritative for this run either way.
func (d *DensityLedger) note(model, scenario string, docs []string, needChars, promptTokens, tier int, source string) {
	if d == nil || needChars <= 0 || promptTokens <= 0 {
		return
	}
	now := float64(time.Now().Unix())
	d.mu.Lock()
	defer d.mu.Unlock()
	fp := d.fpFor(scenario, docs)
	if fp == "" {
		return
	}
	key := ledgerKey(model, scenario, fp)
	obs := DensityObs{
		Chars: float64(needChars), Real: float64(promptTokens),
		Dens: float64(needChars) / float64(promptTokens), Source: source, Seen: now,
		Tier: tier,
	}
	_ = d.store.Append(key, obs)
	subs, ok := d.loadLocked(key)
	if !ok {
		// The store load failed: the observation is persisted (the source of
		// truth), but do not cache a history-less view — the next access
		// retries the load instead of serving an empty ledger all run.
		return
	}
	d.subs[key] = ledgerNoteInto(subs, obs.Chars, obs.Real, obs.Dens, source, now)
}

// loadLocked materializes a key's sub-tables from the store (lazy, cached).
// The bool reports whether the view loaded successfully: on a store error
// nothing is cached, so the next access retries instead of serving a silently
// empty ledger for the rest of the run (the old code cached the empty result
// and never logged, so a transient SQLite error looked like "no history").
func (d *DensityLedger) loadLocked(key string) ([]DensitySub, bool) {
	if subs, ok := d.subs[key]; ok {
		return subs, true
	}
	rows, err := d.store.LoadRaw(key)
	if err != nil {
		log.GetLogger().Warnf("density ledger: load %s failed (%v); retrying on next access", key, err)
		return []DensitySub{}, false
	}
	subs := []DensitySub{}
	for _, o := range rows {
		// Validate before folding: a corrupt row (non-positive chars/real, or
		// density outside the clamp) must not occupy a sub-table LRU slot —
		// ledgerPick would create one before ledgerAdd rejects the row.
		if o.Chars <= 0 || o.Real <= 0 || !(o.Dens >= 0.3 && o.Dens <= 20) {
			continue
		}
		subs = ledgerNoteInto(subs, o.Chars, o.Real, o.Dens, o.Source, o.Seen)
	}
	d.subs[key] = subs
	return subs, true
}

// needChars answers the piecewise-linear sizing question: how many filler
// chars does tier `target` prompt_tokens need, per the ledger? It reports
// false when no sub-table covers the tier or interpolation degenerates, so
// the caller falls back to the in-run marginal/overall paths.
func (d *DensityLedger) needChars(model, scenario string, docs []string, target int, fallback float64) (int, bool) {
	if d == nil || target <= 0 {
		return 0, false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	fp := d.fpFor(scenario, docs)
	if fp == "" {
		return 0, false
	}
	key := ledgerKey(model, scenario, fp)
	subs, _ := d.loadLocked(key)
	var best *DensitySub
	bestMatch := false
	for i := range subs {
		s := &subs[i]
		if len(s.Anchors) == 0 {
			continue
		}
		minTok := s.Anchors[0][1]
		maxTok := s.Anchors[len(s.Anchors)-1][1]
		// Only tables that can actually answer: ledgerInterp refuses targets far
		// below the smallest anchor (downward extrapolation beyond
		// ledgerDownExtrapTol) and the coverage ratio caps the top. A table whose
		// minTok is far above the target returns 0 even when a sparser table
		// could interpolate it; within the tolerance the multiplicative anchor
		// answers instead of falling back to the prior.
		if float64(target) < minTok*ledgerDownExtrapTol || float64(target) > maxTok*DensityLedgerCoverRatio {
			continue
		}
		// Prefer the table whose caliber density matches the in-run estimate
		// (the fallback coefficient); a density split across sub-tables otherwise
		// lets an anchor-rich wrong-caliber table win on count alone.
		match := fallback > 0 && abs(s.Density-fallback)/fallback <= DensityLedgerTol
		if best == nil {
			best, bestMatch = s, match
			continue
		}
		if match != bestMatch {
			if match {
				best, bestMatch = s, match
			}
			continue
		}
		if len(s.Anchors) > len(best.Anchors) ||
			(len(s.Anchors) == len(best.Anchors) && s.Seen > best.Seen) {
			best = s
		}
	}
	if best == nil {
		return 0, false
	}
	n := ledgerInterp(best.Anchors, target, fallback)
	if n > 0 {
		return n, true
	}
	return 0, false
}

// ledgerNoteInto folds one observation into a sub-table list (attribution by
// density tolerance, then anchor merge/monotonic/thin). The single merge
// entry point: run-start materialization and in-run notes share it, so the
// two calibers cannot diverge.
func ledgerNoteInto(subs []DensitySub, chars, realTok, density float64, source string, now float64) []DensitySub {
	subs, idx := ledgerPick(subs, density, source, now)
	subs[idx].Anchors = ledgerAdd(subs[idx].Anchors, chars, realTok)
	return subs
}

// ledgerPick attributes an observation to a sub-table (creating one when no
// existing table is within tolerance), evicting the least-recently-seen table
// beyond the cap.
func ledgerPick(subs []DensitySub, density float64, source string, now float64) ([]DensitySub, int) {
	if density > 0 {
		best, bestDev := -1, -1.0
		for i := range subs {
			d := subs[i].Density
			if d <= 0 {
				continue
			}
			dev := abs(density-d) / d
			if dev <= DensityLedgerTol && (bestDev < 0 || dev < bestDev) {
				best, bestDev = i, dev
			}
		}
		if best >= 0 {
			subs[best].Seen = now //nolint:gosec // G602: best is a range index into subs, in range by construction
			// Source is filled once and never overwritten: the machine that
			// created the table is its caliber provenance.
			if subs[best].Source == "" { //nolint:gosec // G602: best is a range index into subs, in range by construction
				subs[best].Source = source //nolint:gosec // G602: best is a range index into subs, in range by construction
			}
			return subs, best
		}
	}
	if len(subs) >= DensityLedgerMaxSubtables {
		lru := 0
		for i := 1; i < len(subs); i++ {
			if subs[i].Seen < subs[lru].Seen { //nolint:gosec // G602: lru only ever holds indices produced by the range loop
				lru = i
			}
		}
		subs = append(subs[:lru], subs[lru+1:]...)
	}
	subs = append(subs, DensitySub{Density: density, Source: source, Seen: now})
	return subs, len(subs) - 1
}

// ledgerAdd merges one observation into an anchor list: near points merge
// (new wins), char-ascending order, tokens forced monotonic (a reading that
// goes backwards signals a caliber mismatch and is dropped, never folded),
// density clamp, and equal-distance thinning that keeps the max anchor.
func ledgerAdd(anchors [][2]float64, chars, realTok float64) [][2]float64 {
	if chars <= 0 || realTok <= 0 {
		return anchors
	}
	if !(chars/realTok >= 0.3 && chars/realTok <= 20) {
		return anchors
	}
	pts := make([][2]float64, 0, len(anchors)+1)
	for _, p := range anchors {
		if abs(p[0]-chars) > DensityLedgerMergeChars {
			pts = append(pts, p)
		}
	}
	pts = append(pts, [2]float64{chars, realTok})
	sort.Slice(pts, func(i, j int) bool { return pts[i][0] < pts[j][0] })
	mono := make([][2]float64, 0, len(pts))
	for _, p := range pts {
		if len(mono) > 0 && p[1] <= mono[len(mono)-1][1] {
			continue
		}
		mono = append(mono, p)
	}
	// The new observation must survive the monotonic filter. If it regresses
	// against its neighbours it is dropped — but the merge above already
	// removed those neighbours, so committing anyway would net-delete history
	// (old bug: (5000,1400),(5200,1450) + rejected (5210,1395) lost BOTH 5200
	// anchors). On rejection, keep the pre-existing anchors untouched.
	survived := false
	for _, p := range mono {
		if p[0] == chars && p[1] == realTok {
			survived = true
			break
		}
	}
	if !survived {
		return anchors
	}
	if len(mono) > DensityLedgerMaxPoints {
		step := float64(len(mono)) / DensityLedgerMaxPoints
		kept := make([][2]float64, 0, DensityLedgerMaxPoints)
		for i := range DensityLedgerMaxPoints - 1 {
			idx := min(int(float64(i)*step), len(mono)-1)
			kept = append(kept, mono[idx])
		}
		if kept[len(kept)-1][0] < mono[len(mono)-1][0] {
			kept = append(kept, mono[len(mono)-1])
		}
		mono = kept
	}
	return mono
}

// ledgerInterp inverts the piecewise density table: filler chars needed for
// `target` prompt_tokens. Only the segment bracketing the target is used —
// new corpus segments describe themselves, not a neighbouring slope. Below
// the smallest anchor it returns 0 (no downward extrapolation: the first
// segment's slope skips intermediate density traps and produced +89.7%
// constructions on real hardware); above the largest it follows the last
// segment; single anchors and degenerate slopes return 0 so the caller falls
// back to the marginal/overall paths instead of pretending.
func ledgerInterp(anchors [][2]float64, target int, fallback float64) int {
	if len(anchors) < 2 {
		return 0
	}
	t := float64(target)
	if t <= anchors[0][1] {
		// Below the smallest anchor: allow a multiplicative-anchor estimate only
		// within ledgerDownExtrapTol (locally constant density); refuse larger
		// downward extrapolation (the +89.7% incident guard). The creative
		// regression case: target 131072 vs min anchor 131219 (0.11% below) now
		// gets 162702*131072/131219 ≈ 162520 chars instead of the prior.
		if anchors[0][1] > 0 && anchors[0][0] > 0 && t >= anchors[0][1]*ledgerDownExtrapTol {
			return int(anchors[0][0]*t/anchors[0][1] + 0.5)
		}
		return 0
	}
	for i := 0; i+1 < len(anchors); i++ {
		c1, t1 := anchors[i][0], anchors[i][1]
		c2, t2 := anchors[i+1][0], anchors[i+1][1]
		if t <= t2 {
			if c2 <= c1 || t2 <= t1 {
				return 0
			}
			return int(c1 + (t-t1)*(c2-c1)/(t2-t1) + 0.5)
		}
	}
	c1, t1 := anchors[len(anchors)-2][0], anchors[len(anchors)-2][1]
	c2, t2 := anchors[len(anchors)-1][0], anchors[len(anchors)-1][1]
	slope := fallback
	if t2 > t1 {
		slope = (c2 - c1) / (t2 - t1)
	}
	if slope <= 0 {
		return 0
	}
	return int(c2 + (t-t2)*slope + 0.5)
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}
